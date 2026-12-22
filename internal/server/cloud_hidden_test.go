package server

import (
	"context"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/store"
)

// apiPaths lists the paths of the API with a method.
func apiPaths(t *testing.T, method string) []string {
	t.Helper()
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var out []string
	for p, ops := range doc.Paths {
		if _, ok := ops[method]; ok {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// No answer to a customer names the host its stacks run on: every GET of the
// API, while the host is there and while it is gone, and what happened to
// the host before.
func TestCloudHostStaysHidden(t *testing.T) {
	s := newStackCloud(t, 10)
	b := cloudOrder("lena")
	b.Plan = "team"
	ct, jana := s.order(t, b)
	st, code, _ := s.stack(t, jana, "shop")
	if code != 201 {
		t.Fatalf("stack: %d", code)
	}
	sl := s.slot(t, st.EnvironmentId)
	host := s.hosts["env-cloudhost-1"]
	host.add(sl.Prefix, "shop")
	ctx := store.Unscoped(context.Background())
	// Things that happen around the host.
	if code := s.admin.do("PATCH", "/cloud/hosts/env-cloudhost-1", map[string]any{"maxStacks": 11}, nil); code != 200 {
		t.Fatalf("host: %d", code)
	}
	if err := s.db.AddCloudBackup(ctx, store.CloudBackup{ID: "b1", StackID: *st.Id, TenantID: ct.TenantId, RepositoryID: "r", Status: "ok",
		Volumes: []string{"shop_data"}, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.SetCloudNotice(ctx, *st.Id, "memory", 1000, 1024, time.Now()); err != nil {
		t.Fatal(err)
	}
	if code := jana.do("POST", "/environments/"+sl.EnvID+"/routes", nil, nil); code == 500 {
		t.Error("routes: 500")
	}
	params := map[string]string{"envId": sl.EnvID, "stackId": *st.Id, "containerId": "shop-web-1", "volumeName": "shop_data", "networkId": "shop_default",
		"tenantId": ct.TenantId, "revision": "1"}
	re := regexp.MustCompile(`\{([a-zA-Z]+)\}`)
	crawl := func(when string) {
		seen := 0
		for _, p := range apiPaths(t, "get") {
			for _, env := range []string{sl.EnvID, "env-cloudhost-1", cloudTarget} {
				if env != sl.EnvID && !strings.Contains(p, "{envId}") {
					continue
				}
				path := re.ReplaceAllStringFunc(p, func(m string) string {
					n := m[1 : len(m)-1]
					if n == "envId" {
						return env
					}
					if v := params[n]; v != "" {
						return v
					}
					return "x"
				})
				if strings.Contains(p, "/oidc/") || strings.HasSuffix(p, "/files") {
					path += "?path=/"
				}
				code, body := jana.keyed(http.MethodGet, path, nil, "")
				if code < 300 {
					seen++
				}
				if env == "env-cloudhost-1" {
					body = strings.ReplaceAll(body, "env-cloudhost-1", "") // what was asked for
					if code < 300 {
						t.Errorf("%s: GET %s: %d %s", when, path, code, body)
					}
				}
				noHostSecrets(t, when+": GET "+path, body)
				if strings.Contains(body, sl.Prefix) {
					i := strings.Index(body, sl.Prefix)
					t.Errorf("%s: GET %s shows the prefix: …%s…", when, path, body[max(0, i-100):min(len(body), i+60)])
				}
				if code >= 500 && code != 501 && code != 503 {
					t.Errorf("%s: GET %s: %d %s", when, path, code, body)
				}
			}
		}
		if seen < 60 {
			t.Errorf("%s: only %d answers", when, seen)
		}
	}
	crawl("online")
	var envs []api.Environment
	jana.do("GET", "/environments", nil, &envs)
	if len(envs) != 1 || envs[0].Name != "CON10ER Cloud" || envs[0].Kind != api.EnvironmentKindCloud || envs[0].Status != api.EnvironmentStatusOnline ||
		envs[0].Containers == nil || envs[0].Containers.Running != 1 {
		t.Errorf("environments: %s", asJSON(envs))
	}
	host.set(false)
	crawl("offline")
	jana.do("GET", "/environments", nil, &envs)
	if len(envs) != 1 || envs[0].Status != api.EnvironmentStatusOffline || deref(envs[0].StatusCode) != api.EnvironmentStatusCodeCloudUnreachable {
		t.Errorf("offline: %s", asJSON(envs))
	}
	if code, body := jana.keyed("GET", "/environments/"+sl.EnvID+"/containers", nil, ""); code != 503 || !strings.Contains(body, "CON10ER Cloud") {
		t.Errorf("containers while offline: %d %s", code, body)
	}
	// What happened to the host is written down for the operator only.
	for _, a := range s.audits(t, "cloud.host") {
		if a.TenantID != store.DefaultTenantID && a.TenantID != "" {
			t.Errorf("audit %s went to %s", a.Action, a.TenantID)
		}
	}
}

// What a shared host cannot have is refused, also functions nobody thought
// of: the list says what works.
func TestCloudSlotFunctions(t *testing.T) {
	s := newStackCloud(t, 10)
	_, jana := s.order(t, cloudOrder("lena"))
	st, code, _ := s.stack(t, jana, "shop")
	if code != 201 {
		t.Fatalf("stack: %d", code)
	}
	env := "/environments/" + st.EnvironmentId
	for _, x := range [][2]string{
		{"GET", "/stats"}, {"GET", "/host-shell"}, {"GET", "/container-stats"}, {"GET", "/containers/shop-web-1/stats/stream"},
		{"PATCH", ""}, {"DELETE", ""}, {"POST", "/enrollment"}, {"POST", "/ports/check"}, {"GET", "/swarm/services"}, {"GET", "/something/new"},
		{"POST", "/images/prune"}, {"POST", "/scans"}, {"DELETE", "/images/x"}, {"POST", "/volumes"}, {"POST", "/networks"},
	} {
		if code, body := jana.keyed(x[0], env+x[1], map[string]any{}, ""); code != 403 && code != 404 || code == 403 && !strings.Contains(body, "cloud_not_supported") {
			t.Errorf("%s %s: %d %s", x[0], x[1], code, body)
		}
	}
	for _, typ := range []string{"system_prune", "scan", "backup", "host_cis_scan"} {
		if code, body := jana.keyed("POST", "/jobs", map[string]any{"type": typ, "environmentId": st.EnvironmentId, "target": map[string]any{}}, ""); code < 400 {
			t.Errorf("job %s: %d %s", typ, code, body)
		}
	}
	// A bind to the host, everything at once in one answer.
	bad := "services:\n  web:\n    image: alpine\n    privileged: true\n    volumes: [\"/:/host\"]\n"
	var d api.StackDetail
	if code := jana.do("POST", env+"/stacks", api.CreateStackRequest{Name: "bad", Compose: bad}, &d); code != 201 {
		t.Fatalf("draft: %d", code)
	}
	code, body := jana.keyed("POST", "/stacks/"+*d.Id+"/deploy", map[string]any{}, "")
	if code != 422 || !strings.Contains(body, "cloud_compose") || !strings.Contains(body, "privileged") || !strings.Contains(body, "Ordner und Dateien des Hosts") {
		t.Errorf("deploy: %d %s", code, body)
	}
	noHostSecrets(t, "deploy", body)
}

// Deleting while the host is gone: the customer is done at once, the rest is
// removed as soon as the host is back, and only the things of this customer.
func TestCloudDeleteOffline(t *testing.T) {
	s := newStackCloud(t, 10)
	lena, jana := s.order(t, cloudOrder("lena"))
	_, bert := s.order(t, cloudOrder("beta"))
	mine, _, _ := s.stack(t, jana, "shop")
	mine2, _, _ := s.stack(t, jana, "blog")
	other, _, _ := s.stack(t, bert, "shop")
	host := s.hosts["env-cloudhost-1"]
	sl, slB := s.slot(t, mine.EnvironmentId), s.slot(t, other.EnvironmentId)
	host.add(sl.Prefix, "shop")
	host.add(sl.Prefix, "blog")
	host.add(slB.Prefix, "shop")
	host.add("operator-", "shop")
	ctx := context.Background()

	host.set(false)
	if code := jana.do("DELETE", "/stacks/"+*mine.Id, nil, nil); code != 204 {
		t.Fatalf("delete while offline: %d", code)
	}
	list, _ := s.db.ListCloudCleanups(ctx)
	if len(list) != 1 || list[0].Project != sl.Prefix+"shop" {
		t.Fatalf("cleanups: %+v", list)
	}
	s.h.cloudCleanups(ctx)
	if list, _ = s.db.ListCloudCleanups(ctx); len(list) != 1 || list[0].Attempts != 0 {
		t.Errorf("a host that is gone is not a failed try: %+v", list)
	}
	// The operator sees what waits, the name is not free before it is gone.
	var hosts api.CloudHostOverview
	if code := s.admin.do("GET", "/cloud/hosts", nil, &hosts); code != 200 || len(hosts.PendingCleanups) != 1 {
		t.Errorf("hosts: %d %s", code, asJSON(hosts))
	}
	host.set(true)
	s.h.cloudCleanups(ctx)
	if list, _ = s.db.ListCloudCleanups(ctx); len(list) != 0 {
		t.Errorf("left: %+v", list)
	}
	if got := host.left(sl.Prefix + "shop"); len(got) != 1 || !strings.HasSuffix(got[0], "_data") {
		t.Errorf("after the stack: %v (only the volume stays)", got)
	}
	if got := host.left(sl.Prefix + "blog"); len(got) != 3 {
		t.Errorf("the other stack lost something: %v", got)
	}
	// With volumes.
	if code := jana.do("DELETE", "/stacks/"+*mine2.Id+"?down=true&volumes=true", nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	s.h.cloudCleanups(ctx)
	if got := host.left(sl.Prefix + "blog"); len(got) != 0 {
		t.Errorf("after deleting with volumes: %v", got)
	}

	// A volume that another stack uses stays for good, not only while that
	// stack has a container.
	shared, _, _ := s.stack(t, jana, "shared")
	host.add(sl.Prefix, "shared")
	host.add(sl.Prefix, "user")
	host.do(func() { host.uses = map[string]string{sl.Prefix + "user-web-1": sl.Prefix + "shared_data"} })
	if code := jana.do("DELETE", "/stacks/"+*shared.Id+"?down=true&volumes=true", nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	s.h.cloudCleanups(ctx)
	if list, _ = s.db.ListCloudCleanups(ctx); len(list) != 0 {
		t.Errorf("the job stays open: %+v", list)
	}
	if got := host.left(sl.Prefix + "shared"); len(got) != 1 || !strings.HasSuffix(got[0], "_data") {
		t.Errorf("left: %v (only the volume)", got)
	}
	host.do(func() { host.uses = nil })

	// The whole customer, offline again.
	host.add(sl.Prefix, "rest")
	host.set(false)
	if code := s.shop.do("DELETE", "/cloud/tenants/"+lena.TenantId+"", nil, nil); code >= 300 {
		t.Fatalf("delete the tenant: %d", code)
	}
	s.h.waitBackground(t)
	s.h.cloudCleanups(ctx)
	if list, _ = s.db.ListCloudCleanups(ctx); len(list) == 0 {
		t.Fatal("nothing remembered for the tenant")
	}
	host.set(true)
	s.h.cloudCleanups(ctx)
	if got := host.left(sl.Prefix); len(got) != 0 {
		t.Errorf("after the tenant: %v", got)
	}
	if a, b := host.left(slB.Prefix), host.left("operator-"); len(a) != 3 || len(b) != 3 {
		t.Errorf("things of others are gone: %v %v", a, b)
	}
	if list, _ = s.db.ListCloudCleanups(ctx); len(list) != 0 {
		t.Errorf("left: %+v", list)
	}
}

// Nobody gets a domain of another customer, of the operator or one below the
// app domain that is meant for somebody else.
func TestCloudDomainTakeover(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	if err := s.db.SetSetting(ctx, settingIngress, IngressEdge); err != nil {
		t.Fatal(err)
	}
	var set api.CloudSettings
	s.admin.do("GET", "/cloud/settings", nil, &set)
	set.AppDomain = "apps.example.net"
	if code := s.admin.do("PUT", "/cloud/settings", set, nil); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	_, jana := s.order(t, cloudOrder("lena"))
	_, bert := s.order(t, cloudOrder("a-lena"))
	mine, _, _ := s.stack(t, jana, "shop")
	theirs, _, _ := s.stack(t, bert, "shop")
	route := func(c *cl, st api.StackDetail, host string, more map[string]any) (int, string) {
		b := map[string]any{"environmentId": st.EnvironmentId, "kind": "http", "hostname": host,
			"target": map[string]any{"kind": "service", "project": "shop", "service": "web", "port": 80}}
		for k, v := range more {
			b[k] = v
		}
		return c.keyed("POST", "/proxy/routes", b, "")
	}
	for _, x := range []struct {
		who  string
		c    *cl
		st   api.StackDetail
		host string
		more map[string]any
		code int
	}{
		{"own domain", jana, mine, "shop.lena.example", nil, 201},
		{"own app address", jana, mine, "shop-lena.apps.example.net", nil, 201},
		{"domain of another customer", bert, theirs, "shop.lena.example", nil, 409},
		{"as an alias", bert, theirs, "fine.example", map[string]any{"aliases": []string{"shop.lena.example"}}, 409},
		{"app address of another customer", bert, theirs, "blog-lena.apps.example.net", nil, 409},
		// "x-a-lena" is of "a-lena", although it ends with "-lena".
		{"longer short name", jana, mine, "x-a-lena.apps.example.net", nil, 409},
		{"its owner", bert, theirs, "x-a-lena.apps.example.net", nil, 201},
		{"app domain itself", bert, theirs, "apps.example.net", nil, 409},
		{"below an app address", bert, theirs, "a.shop-lena.apps.example.net", nil, 409},
		{"own TCP port", bert, theirs, "tcp.example", map[string]any{"kind": "tcp", "entryPort": 2525}, 403},
		{"web interface as target", bert, theirs, "ui.example", map[string]any{"target": map[string]any{"kind": "ui"}}, 400},
	} {
		code, body := route(x.c, x.st, x.host, x.more)
		if code != x.code {
			t.Errorf("%s: %d %s, want %d", x.who, code, body, x.code)
		}
		if code == 409 && (strings.Contains(body, "Firma") || strings.Contains(body, "shop\"")) {
			t.Errorf("%s names somebody: %s", x.who, body)
		}
	}
	for _, x := range []struct {
		path string
		body map[string]any
	}{
		{"/dns/zones", map[string]any{"name": "apps.example.net", "mode": "authoritative"}},
		{"/dns/zones", map[string]any{"name": "x.apps.example.net", "mode": "authoritative"}},
		{"/edge/wildcards", map[string]any{"domain": "*.apps.example.net", "method": "cname"}},
	} {
		if code, body := bert.keyed("POST", x.path, x.body, ""); code < 400 || code >= 500 {
			t.Errorf("POST %s %v: %d %s", x.path, x.body, code, body)
		}
	}
	// Edge connects to the real host with the real names.
	cfg, problems, _, _, err := s.h.buildEdgeConfig(ctx, s.h.loadEdgeSettings(ctx))
	if err != nil {
		t.Fatal(err)
	}
	sl := s.slot(t, mine.EnvironmentId)
	found := false
	for _, r := range cfg.Routes {
		if r.Hostname == "shop.lena.example" {
			found = r.Target.EnvID == "env-cloudhost-1" && r.Target.Project == sl.Prefix+"shop" && r.Target.Network == sl.Prefix+"shop_default"
			if !found {
				t.Errorf("target: %+v", r.Target)
			}
		}
	}
	if !found {
		t.Errorf("no route to the stack; problems %v", problems)
	}
}

// The state of CON10ER Edge tells a customer nothing about the others and
// the operator, and the own addresses do not claim to be unreachable.
func TestCloudEdgeStatusOwnOnly(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	if err := s.db.SetSetting(ctx, settingIngress, IngressEdge); err != nil {
		t.Fatal(err)
	}
	if err := s.db.SetSetting(ctx, settingEdge, `{"acmeEmail":"betrieb@operator.example"}`); err != nil {
		t.Fatal(err)
	}
	ct, jana := s.order(t, cloudOrder("lena"))
	st, _, _ := s.stack(t, jana, "shop")
	route := map[string]any{"environmentId": st.EnvironmentId, "kind": "http", "hostname": "shop.lena.example",
		"target": map[string]any{"kind": "service", "project": "shop", "service": "web", "port": 80}}
	if code, body := jana.keyed("POST", "/proxy/routes", route, ""); code != 201 {
		t.Fatalf("route: %d %s", code, body)
	}
	if code, body := jana.keyed("GET", "/ingress", nil, ""); code != 200 || strings.Contains(body, "operator.example") {
		t.Errorf("ingress: %d %s", code, body)
	}
	if code, body := s.admin.keyed("GET", "/ingress", nil, ""); code != 200 || !strings.Contains(body, "operator.example") {
		t.Errorf("ingress of the operator: %d %s", code, body)
	}
	var rs []api.ProxyRoute
	if code := jana.do("GET", "/proxy/routes", nil, &rs); code != 200 || len(rs) != 1 || rs[0].Gateway != nil {
		t.Errorf("routes: %d %s", code, asJSON(rs))
	}

	// What the running Edge reports, with an own address of another customer.
	out := api.EdgeStatus{Running: true, Routes: 7, Certificates: 6, CertificatesValid: 5, ServerAddress: ptr("203.0.113.9"),
		AcmeDirectory: ptr("https://ca.operator.example/dir"), Listeners: []api.EdgeListener{{Addr: "10.0.0.2:443"},
			{Addr: "203.0.113.10:443", TenantId: ptr("other"), TenantName: ptr("Firma Bert")}, {Addr: "203.0.113.11:443", TenantId: ptr(ct.TenantId)}}}
	customerEdgeStatus(&out, ct.TenantId, []store.ProxyRoute{{Hostname: "shop.lena.example", Enabled: true},
		{Hostname: "shop.lena.example", PathPrefix: "/api", Enabled: true}, {Hostname: "neu.lena.example", Enabled: true}, {Hostname: "aus.lena.example"}},
		map[string]edge.CertStatus{"shop.lena.example": {Status: edge.CertValid}, "neu.lena.example": {}, "bert.example": {Status: edge.CertValid}})
	if len(out.Listeners) != 1 || deref(out.Listeners[0].TenantId) != ct.TenantId || out.Routes != 3 || out.Certificates != 2 ||
		out.CertificatesValid != 1 || out.AcmeDirectory != nil || deref(out.ServerAddress) != "203.0.113.9" {
		t.Errorf("state for a customer: %s", asJSON(out))
	}
}
