package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// A Komplettsicherung moves stacks into CON10ER Cloud: within the plan, with
// a place found on import, without names of others and without what a shared
// host cannot have.
func TestCloudFullBackupImport(t *testing.T) {
	s := newStackCloud(t, 10)
	s.hosts["env-cloudhost-1"].set(true)
	lt, jana := s.order(t, cloudOrder("lena"))
	for _, n := range []string{"shop", "blog"} {
		if _, code, _ := s.stack(t, jana, n); code != 201 {
			t.Fatalf("stack: %d", code)
		}
	}
	st, _, _ := s.stack(t, jana, "wiki")
	if code, body := jana.keyed("POST", "/proxy/routes", map[string]any{"environmentId": st.EnvironmentId, "kind": "http", "hostname": "shop.lena.example",
		"target": map[string]any{"kind": "service", "project": "shop", "service": "web", "port": 80}}, ""); code != 201 {
		t.Fatalf("route: %d %s", code, body)
	}
	var rec api.FullBackupFile
	code, body := jana.keyed("POST", "/full-backups", map[string]any{"kind": "tenant", "encryption": "passphrase", "passphrase": fbPass, "destination": "download"}, "")
	if code != 202 {
		t.Fatalf("export: %d %s", code, body)
	}
	if err := json.Unmarshal([]byte(body), &rec); err != nil {
		t.Fatal(err)
	}
	rec = fbWaitFile(t, jana, rec.Id)
	_, data := jana.fbRaw("GET", "/full-backups/files/"+rec.Id+"/download", nil, nil)

	// The workspace ends. Somebody else takes the domain, a new workspace of
	// the same name gets the file.
	if code := s.shop.do("DELETE", "/cloud/tenants/"+lt.TenantId, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	s.h.waitBackground(t)
	_, eve := s.order(t, cloudOrder("eve"))
	es, _, _ := s.stack(t, eve, "shop")
	if code, body := eve.keyed("POST", "/proxy/routes", map[string]any{"environmentId": es.EnvironmentId, "kind": "http", "hostname": "shop.lena.example",
		"target": map[string]any{"kind": "service", "project": "shop", "service": "web", "port": 80}}, ""); code != 201 {
		t.Fatalf("route: %d %s", code, body)
	}
	again := cloudOrder("lena")
	again.ExternalRef, again.AdminEmail = "lena-again", "neu@lena.example"
	bt, bert := s.order(t, again)

	open := func() api.FullBackupImport {
		t.Helper()
		var imp api.FullBackupImport
		up := fbUpload(t, bert, data, "")
		if code := bert.do("POST", "/full-backups/imports", api.FullBackupImportRequest{UploadId: &up}, &imp); code != 201 {
			t.Fatalf("import: %d", code)
		}
		if code, body := bert.keyed("POST", "/full-backups/imports/"+imp.Id+"/unlock", api.FullBackupSecretRequest{Secret: fbPass}, ""); code != 200 {
			t.Fatalf("unlock: %d %s", code, body)
		}
		if code := bert.do("GET", "/full-backups/imports/"+imp.Id, nil, &imp); code != 200 {
			t.Fatalf("get: %d", code)
		}
		return imp
	}
	imp := open()
	noHostSecrets(t, "import", asJSON(imp))
	for _, to := range deref(imp.Settings.Environments) {
		if to != cloudTarget {
			t.Errorf("proposed target %q", to)
		}
	}
	if it := planItem(imp.Plan, "proxy_routes", "shop.lena.example"); it == nil || it.Action != "skip" {
		t.Errorf("domain of another customer: %s", asJSON(it))
	}
	// Two stacks here already: with three more it is over the plan.
	for _, n := range []string{"eins", "zwei"} {
		if _, code, _ := s.stack(t, bert, n); code != 201 {
			t.Fatalf("stack: %d", code)
		}
	}
	code, body = bert.keyed("POST", "/full-backups/imports/"+imp.Id+"/apply", nil, "")
	if code != 403 || !strings.Contains(body, "plan_limit") {
		t.Fatalf("over the plan: %d %s", code, body)
	}
	count := func() int {
		u, err := s.db.CloudUsageOf(store.Unscoped(context.Background()), bt.TenantId)
		if err != nil {
			t.Fatal(err)
		}
		return u.Stacks
	}
	if n := count(); n != 2 {
		t.Errorf("%d stacks after a refused import", n)
	}
	s.patch(t, bt.TenantId, map[string]any{"plan": "team"})
	code, body = bert.keyed("POST", "/full-backups/imports/"+imp.Id+"/apply", nil, "")
	if code != 202 {
		t.Fatalf("apply: %d %s", code, body)
	}
	done := fbWaitImport(t, bert, imp.Id)
	if done.Status != api.FullBackupImportStatusDone {
		t.Fatalf("import: %s", asJSON(done))
	}
	noHostSecrets(t, "report", asJSON(done))
	if n := count(); n != 5 {
		t.Errorf("%d stacks after the import, want 5", n)
	}
	var list []api.StackSummary
	bert.do("GET", "/environments/cloud/stacks", nil, &list)
	if len(list) != 5 {
		t.Errorf("list: %s", asJSON(list))
	}
}

// Who may do what in the cloud: a role for the whole workspace reaches
// places that are made later, a role for one host does not.
func TestCloudStackRoles(t *testing.T) {
	s := newStackCloud(t, 10)
	b := cloudOrder("lena")
	b.Plan = "business"
	_, jana := s.order(t, b)
	person := func(name, role string) (*cl, string) {
		t.Helper()
		var u api.User
		if code, body := jana.keyed("POST", "/users", map[string]any{"email": name + "@lena.example", "password": "user password 12", "role": role}, ""); code != 201 {
			t.Fatalf("user: %d %s", code, body)
		}
		var list []api.User
		jana.do("GET", "/users", nil, &list)
		for _, x := range list {
			if deref(x.Email) == name+"@lena.example" {
				u = x
			}
		}
		c := s.client()
		if code := c.do("POST", "/auth/login", api.LoginRequest{Username: ptr(name + "@lena.example"), Password: "user password 12"}, nil); code != 200 {
			t.Fatalf("login: %d", code)
		}
		return c, u.Id
	}
	op, _ := person("olga", auth.RoleOperator)
	st, code, er := s.stack(t, op, "shop")
	if code != 201 {
		t.Fatalf("operator: %d %+v", code, er)
	}
	var d api.StackDetail
	if code := op.do("GET", "/stacks/"+*st.Id, nil, &d); code != 200 {
		t.Errorf("the own new stack: %d", code)
	}
	view, _ := person("vera", auth.RoleViewer)
	if _, code, _ := s.stack(t, view, "x"); code != 403 {
		t.Errorf("viewer: %d", code)
	}
	var list []api.StackSummary
	if code := view.do("GET", "/environments/cloud/stacks", nil, &list); code != 200 || len(list) != 1 {
		t.Errorf("viewer sees: %d %d", code, len(list))
	}
	// Bound to one own host only.
	host, code2, _ := s.host(t, jana, "eigener")
	if code2 != 201 {
		t.Fatalf("own host: %d", code2)
	}
	one, id := person("hans", auth.RoleViewer)
	// As after a sign-in with SSO: no role of its own, only bindings.
	if _, err := s.db.ExecContext(context.Background(), `UPDATE users SET role = '' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if code, body := jana.keyed("POST", "/role-bindings", api.CreateRoleBindingRequest{SubjectType: api.SubjectTypeUser, SubjectId: id,
		Role: auth.RoleOperator, EnvironmentId: &host}, ""); code != 201 {
		t.Fatalf("bind: %d %s", code, body)
	}
	if code := one.do("GET", "/environments/"+host, nil, nil); code != 200 {
		t.Errorf("the own host: %d", code)
	}
	if _, code, _ := s.stack(t, one, "x"); code != 403 {
		t.Errorf("role for one host: %d", code)
	}
	if code := one.do("GET", "/environments/cloud/stacks", nil, nil); code != 403 {
		t.Errorf("role for one host lists the cloud: %d", code)
	}
	if code := one.do("GET", "/stacks/"+*st.Id, nil, nil); code != 404 && code != 403 {
		t.Errorf("role for one host opens a stack: %d", code)
	}
	// Nor does another customer.
	_, bert := s.order(t, cloudOrder("beta"))
	for _, p := range []string{"/stacks/" + *st.Id, "/environments/" + st.EnvironmentId, "/environments/" + st.EnvironmentId + "/containers", "/environments/" + st.EnvironmentId + "/stats"} {
		if code := bert.do("GET", p, nil, nil); code != 404 && code != 403 {
			t.Errorf("another customer: GET %s: %d", p, code)
		}
	}
}

// Without CON10ER Cloud there is no target "cloud", nothing is refused and
// nothing is counted.
func TestCloudOffNothingChanges(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	if code := admin.do("POST", "/environments/cloud/stacks", api.CreateStackRequest{Name: "x", Compose: cloudCompose}, nil); code != 404 && code != 403 {
		t.Errorf("target cloud: %d", code)
	}
	for i := range 5 {
		if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: "app-" + itoa(i), Compose: cloudCompose}, nil); code != 201 {
			t.Errorf("stack: %d", code)
		}
	}
	for _, p := range []string{"/cloud/hosts", "/cloud/settings", "/cloud/workspace"} {
		if code := admin.do("GET", p, nil, nil); code < 400 {
			t.Errorf("GET %s: %d", p, code)
		}
	}
	if code, body := admin.keyed("DELETE", "/environments/nope", nil, ""); code != 404 {
		t.Errorf("delete: %d %s", code, body)
	}
}
