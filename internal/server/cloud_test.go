package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/agent"
	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/store"
)

// fakeClock is the clock of the lifecycle job.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

// cloudTest is a server with CON10ER Cloud, a mailbox, the operator and the
// service account of the shop.
type cloudTest struct {
	*env
	mb    *mailbox
	admin *cl
	shop  *cl
	clock *fakeClock
}

func newCloudTest(t *testing.T, mod func(*Options)) *cloudTest {
	t.Helper()
	clock := &fakeClock{t: time.Now()}
	e := newEnvWith(t, func(o *Options) {
		o.DataDir = t.TempDir()
		o.NotifyPolicy = netguard.Policy{AllowPrivate: true}
		o.Cloud = CloudOptions{Enabled: true, LifecycleInterval: -1, Now: clock.now}
		o.Apps = AppOptions{Files: officialFiles(t), Keys: []ed25519.PublicKey{testCatalogKey(t).Public().(ed25519.PublicKey)}, Interval: -1}
		if mod != nil {
			mod(o)
		}
	})
	mb := startMailbox(t)
	admin := e.admin()
	if code := admin.do("PUT", "/settings/system-email", api.SystemEmailRequest{Host: "127.0.0.1", Port: ptr(mb.port()),
		Tls: api.SystemEmailTlsNone, From: "CON10ER <noreply@example.com>"}, nil); code != 200 {
		t.Fatalf("system email: %d", code)
	}
	return &cloudTest{env: e, mb: mb, admin: admin, shop: e.cloudToken(t, "shopbot", auth.PermCloudManage), clock: clock}
}

// cloudToken creates a service account whose role holds perms in a global
// binding and returns a client with its token.
func (e *env) cloudToken(t *testing.T, name string, perms ...string) *cl {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	if err := e.db.CreateRole(ctx, store.RoleDef{Name: name + "-role", Permissions: perms, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	u, err := e.auth.CreateServiceAccount(ctx, name, "", name+"-role")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.db.CreateBinding(ctx, store.RoleBinding{ID: name + "-binding", SubjectType: store.SubjectUser, SubjectID: u.ID,
		Role: name + "-role", CreatedAt: now, Global: true}); err != nil {
		t.Fatal(err)
	}
	_, raw, err := e.auth.CreateToken(ctx, u, auth.TokenRequest{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	c := e.client()
	c.bearer = raw
	return c
}

// keyed sends a request with an Idempotency-Key and returns status and body.
func (c *cl) keyed(method, path string, body any, key string) (int, string) {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.e.srv.URL+"/api/v1"+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	res, err := c.h.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func cloudOrder(slug string) api.CloudTenantCreate {
	return api.CloudTenantCreate{Slug: slug, Name: "Firma " + slug, ExternalRef: "sub_" + slug, Plan: "start",
		AdminEmail: "it@" + slug + ".example", AdminName: "Jana Albers"}
}

const cloudPass = "jana password 12"

// order creates a cloud tenant, accepts the invitation and signs its admin in.
func (e *cloudTest) order(t *testing.T, b api.CloudTenantCreate) (api.CloudTenant, *cl) {
	t.Helper()
	var ct api.CloudTenant
	if code := e.shop.do("POST", "/cloud/tenants", b, &ct); code != 201 {
		t.Fatalf("create %s: %d", b.Slug, code)
	}
	tok := mailToken(t, e.mb.wait(t, b.AdminEmail, 1)[0])
	if code := e.client().do("POST", "/auth/password/reset", api.ResetPasswordRequest{Token: tok, NewPassword: cloudPass}, nil); code != 204 {
		t.Fatalf("accepting the invitation: %d", code)
	}
	return ct, e.signIn(t, b.AdminEmail)
}

func (e *cloudTest) signIn(t *testing.T, email string) *cl {
	t.Helper()
	c := e.client()
	if code := c.do("POST", "/auth/login", api.LoginRequest{Username: ptr(email), Password: cloudPass}, nil); code != 200 {
		t.Fatalf("sign-in of %s: %d", email, code)
	}
	return c
}

func (e *cloudTest) patch(t *testing.T, id string, body map[string]any) api.CloudTenant {
	t.Helper()
	var out api.CloudTenant
	if code := e.shop.do("PATCH", "/cloud/tenants/"+id, body, &out); code != 200 {
		t.Fatalf("patch %v: %d", body, code)
	}
	return out
}

func (e *cloudTest) audits(t *testing.T, action string) []store.AuditEvent {
	t.Helper()
	list, err := e.db.ListAudit(context.Background(), store.AuditFilter{ActionPrefix: action, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestCloudDisabledAndPermissions(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	paths := [][2]string{{"GET", "/cloud/tenants"}, {"GET", "/cloud/tenants/x"}, {"PATCH", "/cloud/tenants/x"}, {"DELETE", "/cloud/tenants/x"},
		{"POST", "/cloud/tenants/x/invitation"}, {"GET", "/cloud/slug-available?slug=acme"}, {"GET", "/cloud/email-available?email=a@b.example"},
		{"POST", "/cloud/tenants"}}
	person := [][2]string{{"GET", "/cloud/shop-link"}, {"POST", "/cloud/shop-link"}, {"POST", "/cloud/shop-link/rotate"}, {"POST", "/cloud/shop-link/disconnect"}}
	body := func(p [2]string) any {
		switch {
		case p[0] == "PATCH":
			return map[string]any{}
		case p[0] == "POST" && p[1] == "/cloud/tenants":
			return cloudOrder("acme")
		case p[0] == "POST" && strings.HasPrefix(p[1], "/cloud/shop-link"):
			return map[string]any{"stackId": "x"}
		}
		return nil
	}
	for _, p := range append(append([][2]string{}, paths...), person...) {
		if st, code := errCode(t, admin, p[0], p[1], body(p)); st != 404 || code != "cloud_disabled" {
			t.Errorf("switched off: %v = %d %s", p, st, code)
		}
	}
	var me api.Me
	if admin.do("GET", "/auth/me", nil, &me); me.Tenant == nil || me.Tenant.CloudEnabled != nil {
		t.Errorf("me shows CON10ER Cloud although it is off: %+v", me.Tenant)
	}

	c := newCloudTest(t, nil)
	ct, jana := c.order(t, cloudOrder("acme"))
	// Every other permission is not enough; an administrator of a tenant neither.
	var others []string
	for _, p := range auth.Catalog {
		if p.Name != auth.PermCloudManage {
			others = append(others, p.Name)
		}
	}
	weak := c.cloudToken(t, "weak", others...)
	for _, p := range paths {
		p[1] = strings.Replace(p[1], "/x", "/"+ct.TenantId, 1)
		for who, cl := range map[string]*cl{"all other permissions": weak, "tenant administrator": jana} {
			if st, code := errCode(t, cl, p[0], p[1], body(p)); st != 403 || code != "forbidden" {
				t.Errorf("%s: %v = %d %s", who, p, st, code)
			}
		}
		if st, _ := errCode(t, c.client(), p[0], p[1], body(p)); st != 401 {
			t.Errorf("nobody: %v = %d", p, st)
		}
	}
	// The token of the shop can do nothing else.
	for _, p := range [][2]string{{"GET", "/users"}, {"GET", "/audit"}, {"GET", "/service-accounts"}, {"GET", "/settings/system-email"}} {
		if st := c.shop.do(p[0], p[1], nil, nil); st != 403 {
			t.Errorf("token of the shop: %v = %d", p, st)
		}
	}
	// A role of a tenant cannot hand it out.
	if st, code := errCode(t, jana, "POST", "/roles", map[string]any{"name": "sneaky", "permissions": []string{auth.PermCloudManage}}); st < 400 {
		if st := jana.do("GET", "/cloud/tenants", nil, nil); st != 403 {
			t.Errorf("tenant role with cloud:manage: %d %s", st, code)
		}
	}
}

func TestCloudCreate(t *testing.T) {
	e := newCloudTest(t, nil)
	trial := time.Now().Add(14 * 24 * time.Hour).UTC().Truncate(time.Second)
	b := cloudOrder("acme")
	b.TrialEndsAt = &trial
	ct, jana := e.order(t, b)
	if ct.State != "trial" || ct.TrialEndsAt == nil || !ct.TrialEndsAt.Equal(trial) || ct.Limits.Stacks != 3 || ct.Limits.Users != 3 || ct.PlanLimits != ct.Limits ||
		ct.LimitsOverridden || ct.Features.Sso || ct.Features.FourEyes || ct.Features.Alerts || ct.Features.AuditExport ||
		ct.Usage.Stacks != 0 || ct.Usage.Users != 1 || ct.Admin.Email != "it@acme.example" || ct.Admin.InviteStatus != "sent" || ct.StateSince.IsZero() {
		t.Fatalf("created: %+v", ct)
	}
	// The same subscription again: 200 with the tenant, no second mail.
	st, body := e.shop.keyed("POST", "/cloud/tenants", b, "")
	var again api.CloudTenant
	if err := json.Unmarshal([]byte(body), &again); err != nil || st != 200 || again.TenantId != ct.TenantId || again.Admin.InviteStatus != "accepted" {
		t.Errorf("same externalRef: %d %s", st, body)
	}
	if n := len(e.mb.to("it@acme.example")); n != 1 {
		t.Errorf("%d invitations", n)
	}
	var one api.CloudTenant
	if st := e.shop.do("GET", "/cloud/tenants/"+ct.TenantId, nil, &one); st != 200 || one.Slug != "acme" {
		t.Errorf("get: %d %+v", st, one)
	}
	for q, want := range map[string]int{"externalRef=sub_acme": 1, "externalRef=sub_other": 0, "state=trial": 1, "state=active": 0, "": 1} {
		var list []api.CloudTenant
		if st := e.shop.do("GET", "/cloud/tenants?"+q, nil, &list); st != 200 || len(list) != want {
			t.Errorf("list %q: %d, %d tenants", q, st, len(list))
		}
	}

	for name, c := range map[string]struct {
		mod    func(*api.CloudTenantCreate)
		status int
		code   string
	}{
		"slug taken":           {func(b *api.CloudTenantCreate) { b.Slug = "acme" }, 409, "slug_taken"},
		"e-mail taken":         {func(b *api.CloudTenantCreate) { b.AdminEmail = "IT@acme.example" }, 409, "email_taken"},
		"slug reserved":        {func(b *api.CloudTenantCreate) { b.Slug = "admin" }, 422, "invalid_slug"},
		"slug too short":       {func(b *api.CloudTenantCreate) { b.Slug = "ab" }, 422, "invalid_slug"},
		"slug upper case":      {func(b *api.CloudTenantCreate) { b.Slug = "Beta" }, 422, "invalid_slug"},
		"slug ends in hyphen":  {func(b *api.CloudTenantCreate) { b.Slug = "beta-" }, 422, "invalid_slug"},
		"slug starts in digit": {func(b *api.CloudTenantCreate) { b.Slug = "1beta" }, 422, "invalid_slug"},
		"unknown plan":         {func(b *api.CloudTenantCreate) { b.Plan = "gold" }, 422, "invalid_plan"},
		"negative limit":       {func(b *api.CloudTenantCreate) { b.Limits = &api.CloudLimits{Stacks: -2, Users: 1} }, 422, "invalid_limits"},
		"no reference":         {func(b *api.CloudTenantCreate) { b.ExternalRef = " " }, 400, "bad_request"},
		"bad address":          {func(b *api.CloudTenantCreate) { b.AdminEmail = "nope" }, 400, "bad_request"},
	} {
		o := cloudOrder("beta")
		c.mod(&o)
		if st, code := errCode(t, e.shop, "POST", "/cloud/tenants", o); st != c.status || code != c.code {
			t.Errorf("%s: %d %s, want %d %s", name, st, code, c.status, c.code)
		}
	}
	if ts, _ := e.db.ListTenants(context.Background()); len(ts) != 2 {
		t.Errorf("refused orders left tenants behind: %d", len(ts))
	}

	for q, want := range map[string]string{"slug-available?slug=acme": "taken", "slug-available?slug=admin": "reserved", "slug-available?slug=A": "invalid",
		"slug-available?slug=beta": "", "email-available?email=it@ACME.example": "taken", "email-available?email=x": "invalid", "email-available?email=new@acme.example": ""} {
		var a api.CloudAvailability
		if st := e.shop.do("GET", "/cloud/"+q, nil, &a); st != 200 || a.Available != (want == "") || deref(a.Reason) != want {
			t.Errorf("%s: %d %+v", q, st, a)
		}
	}

	// The administrator works in their tenant only, sees the plan and may connect hosts.
	var me api.Me
	jana.do("GET", "/auth/me", nil, &me)
	if me.Tenant == nil || me.Tenant.ActiveId != ct.TenantId || me.Tenant.PlatformAdmin || me.Tenant.Cloud == nil || me.Tenant.Cloud.Plan != "start" ||
		me.Tenant.CloudEnabled != nil {
		t.Fatalf("me: %+v", me.Tenant)
	}
	var ws api.CloudWorkspace
	if st := jana.do("GET", "/cloud/workspace", nil, &ws); st != 200 || ws.Usage.Users != 1 || len(ws.Plans) != 3 ||
		ws.UpgradeUrl != "https://con10er.com/de/konto/cloud" {
		t.Fatalf("workspace: %d %+v", st, ws)
	}
	if st, code := errCode(t, e.admin, "GET", "/cloud/workspace", nil); st != 404 || code != "not_cloud" {
		t.Errorf("workspace of the operator: %d %s", st, code)
	}
	if st := jana.do("GET", "/environments/env-local", nil, nil); st != 404 {
		t.Errorf("host of the operator: %d", st)
	}
	// Cloud tenants go through the cloud API only.
	if st, code := errCode(t, e.admin, "DELETE", "/tenants/"+ct.TenantId, nil); st != 409 || code != "cloud_tenant" {
		t.Errorf("deleting through the tenant page: %d %s", st, code)
	}
	if n := len(e.audits(t, "cloud.tenant.create")); n != 1 {
		t.Errorf("%d create entries", n)
	}
}

func TestCloudIdempotencyKey(t *testing.T) {
	e := newCloudTest(t, nil)
	b := cloudOrder("acme")
	st, first := e.shop.keyed("POST", "/cloud/tenants", b, "stripe:evt_1")
	if st != 201 {
		t.Fatalf("create: %d %s", st, first)
	}
	if st, again := e.shop.keyed("POST", "/cloud/tenants", b, "stripe:evt_1"); st != 201 || again != first {
		t.Errorf("replay: %d\n%s\n%s", st, again, first)
	}
	other := b
	other.Name = "Andere"
	if st, body := e.shop.keyed("POST", "/cloud/tenants", other, "stripe:evt_1"); st != 409 || !strings.Contains(body, "idempotency_conflict") {
		t.Errorf("other body: %d %s", st, body)
	}
	var ct api.CloudTenant
	_ = json.Unmarshal([]byte(first), &ct)
	path := "/cloud/tenants/" + ct.TenantId
	if st, body := e.shop.keyed("PATCH", path, map[string]any{"plan": "team"}, "stripe:evt_1"); st != 409 {
		t.Errorf("key of another operation: %d %s", st, body)
	}
	// A replayed PATCH does not undo what came after it.
	if st, _ := e.shop.keyed("PATCH", path, map[string]any{"plan": "team"}, "k2"); st != 200 {
		t.Fatal(st)
	}
	e.patch(t, ct.TenantId, map[string]any{"plan": "business"})
	if st, _ := e.shop.keyed("PATCH", path, map[string]any{"plan": "team"}, "k2"); st != 200 {
		t.Fatal(st)
	}
	if e.shop.do("GET", path, nil, &ct); ct.Plan != "business" {
		t.Errorf("a replay ran again: %s", ct.Plan)
	}
	// A failed request does not use up its key.
	bad := cloudOrder("beta")
	bad.Slug = "acme"
	if st, _ := e.shop.keyed("POST", "/cloud/tenants", bad, "k3"); st != 409 {
		t.Fatal(st)
	}
	if st, body := e.shop.keyed("POST", "/cloud/tenants", cloudOrder("beta"), "k3"); st != 201 {
		t.Errorf("after a failure: %d %s", st, body)
	}
	// Two callers do not share keys.
	second := e.cloudToken(t, "second", auth.PermCloudManage)
	if st, _ := second.keyed("POST", "/cloud/tenants", cloudOrder("gamma"), "stripe:evt_1"); st != 201 {
		t.Errorf("key of another account: %d", st)
	}
	// The same order at the same time: one tenant.
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _ = e.shop.keyed("POST", "/cloud/tenants", cloudOrder("delta"), "")
		}()
	}
	wg.Wait()
	created := 0
	for _, c := range codes {
		if c == 201 {
			created++
		} else if c != 200 {
			t.Errorf("parallel order: %d", c)
		}
	}
	if created != 1 {
		t.Errorf("parallel orders created %d tenants: %v", created, codes)
	}
	// Stored answers go after a day.
	e.clock.set(time.Now().Add(25 * time.Hour))
	e.h.cloudLifecycle(context.Background())
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM cloud_idempotency`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d stored answers left, %v", n, err)
	}
}

// host creates an agent host as c.
func (e *cloudTest) host(t *testing.T, c *cl, name string) (string, int, api.Error) {
	t.Helper()
	st, body := c.keyed("POST", "/environments", api.CreateEnvironmentRequest{Name: name}, "")
	var env api.Environment
	var er api.Error
	_ = json.Unmarshal([]byte(body), &env)
	_ = json.Unmarshal([]byte(body), &er)
	return env.Id, st, er
}

// enroll registers an agent for a host like the command of the wizard does.
func (e *cloudTest) enroll(t *testing.T, c *cl, envID string) (string, error) {
	t.Helper()
	var en api.Enrollment
	if st := c.do("POST", "/environments/"+envID+"/enrollment", nil, &en); st != 201 {
		t.Fatalf("enrollment: %d", st)
	}
	if left := time.Until(en.ExpiresAt); left < 23*time.Hour || left > 24*time.Hour {
		t.Errorf("token of a cloud host is valid for %s", left)
	}
	return en.Token, e.enrollWith(t, en.Token)
}

func (e *cloudTest) enrollWith(t *testing.T, token string) error {
	t.Helper()
	cfg := agent.Config{ServerURL: e.srv.URL, DataDir: t.TempDir(), DockerHost: "unix://" + dockerSock, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	_, err := agent.Enroll(context.Background(), cfg, token, "")
	return err
}

// Own hosts are part of the plans Team and Business; their number is not limited.
func TestCloudOwnHosts(t *testing.T) {
	e := newCloudTest(t, nil)
	ct, jana := e.order(t, cloudOrder("acme"))
	b := cloudOrder("beta")
	b.Plan = "team"
	_, other := e.order(t, b)
	// The plan Start runs in the CON10ER Cloud only.
	_, st, er := e.host(t, jana, "h1")
	if st != 403 || er.Code != "plan_feature" || deref(er.Plan) != "start" || deref(er.UpgradeUrl) != "https://con10er.com/de/konto/cloud" {
		t.Fatalf("own host on Start: %d %+v", st, er)
	}
	// Another tenant is not affected.
	if _, st, _ := e.host(t, other, "h1-beta"); st != 201 {
		t.Errorf("host of another tenant: %d", st)
	}
	// After the upgrade hosts come without a limit of their own.
	if up := e.patch(t, ct.TenantId, map[string]any{"plan": "team"}); up.Limits.Stacks != 10 || !up.Features.OwnHosts || !up.Features.Sso {
		t.Fatalf("upgrade: %+v", up)
	}
	var ids []string
	for _, n := range []string{"h1", "h2"} {
		id, st, er := e.host(t, jana, n)
		if st != 201 {
			t.Fatalf("host %s: %d %+v", n, st, er)
		}
		ids = append(ids, id)
	}
	for i := range 10 {
		if _, st, er := e.host(t, jana, fmt.Sprintf("more%d", i)); st != 201 {
			t.Fatalf("host %d of Team: %d %+v", i+3, st, er)
		}
	}
	if _, err := e.enroll(t, jana, ids[0]); err != nil {
		t.Fatalf("agent on Team: %v", err)
	}
	var en api.Enrollment
	if st := jana.do("POST", "/environments/"+ids[1]+"/enrollment", nil, &en); st != 201 {
		t.Fatalf("enrollment: %d", st)
	}
	// Going down turns nothing off, but an agent that never registered stays out …
	if down := e.patch(t, ct.TenantId, map[string]any{"plan": "start"}); down.Usage.OwnHosts != 1 || down.Features.OwnHosts {
		t.Fatalf("downgrade: %+v", down)
	}
	if err := e.enrollWith(t, en.Token); err == nil {
		t.Fatal("a new agent registered on a plan without own hosts")
	}
	env2, _ := e.db.GetEnvironment(context.Background(), ids[1])
	if env2.AgentCertSerial != "" {
		t.Fatal("the refused agent has a certificate")
	}
	if l := e.audits(t, "agent.enroll"); len(l) == 0 || l[0].Outcome != outcomeDenied || l[0].TenantID != ct.TenantId {
		t.Errorf("refusal not audited: %+v", l)
	}
	// … a host registered before always comes back.
	if _, err := e.enroll(t, jana, ids[0]); err != nil {
		t.Errorf("a host registered before was turned off: %v", err)
	}
	if _, st, _ := e.host(t, jana, "h6"); st != 403 {
		t.Errorf("new host after the downgrade: %d", st)
	}
	// The same command works after the next upgrade.
	e.patch(t, ct.TenantId, map[string]any{"plan": "team"})
	if err := e.enrollWith(t, en.Token); err != nil {
		t.Errorf("same command after the upgrade: %v", err)
	}
	// Only agents: the server never connects into the network of a customer.
	for _, b := range []map[string]any{{"name": "s", "connection": "socket", "socket": "/var/run/docker.sock"},
		{"name": "t", "connection": "tcp-tls", "host": "10.0.0.1", "port": 2376}} {
		if st, code := errCode(t, other, "POST", "/environments", b); st != 403 || code != "cloud_agent_only" {
			t.Errorf("%v: %d %s", b, st, code)
		}
	}
	for _, p := range []string{"/kubernetes-environments", "/kubernetes-connection-tests"} {
		if st, code := errCode(t, other, "POST", p, map[string]any{"name": "k", "kubeconfig": "x"}); st != 403 || code != "cloud_agent_only" {
			t.Errorf("%s: %d %s", p, st, code)
		}
	}
}

func TestCloudUserLimit(t *testing.T) {
	e := newCloudTest(t, nil)
	ct, jana := e.order(t, cloudOrder("acme"))
	invite := func(c *cl, mail string) (int, api.Error) {
		var er api.Error
		st := c.do("POST", "/users", api.CreateUserRequest{Email: ptr(mail), DisplayName: ptr("Kollegin"), Role: "operator", Invite: ptr(true)}, &er)
		return st, er
	}
	for _, m := range []string{"a@acme.example", "b@acme.example"} {
		if st, er := invite(jana, m); st != 201 {
			t.Fatalf("%s: %d %+v", m, st, er)
		}
	}
	st, er := invite(jana, "c@acme.example")
	if st != 403 || er.Code != "plan_limit" || er.Resource == nil || *er.Resource != "users" || deref(er.Limit) != 3 || deref(er.Used) != 3 ||
		deref(er.UpgradeUrl) == "" {
		t.Fatalf("fourth person: %d %+v", st, er)
	}
	// Service accounts are no people.
	if st := jana.do("POST", "/service-accounts", map[string]any{"name": "acme-ci", "role": "viewer"}, nil); st != 201 {
		t.Errorf("service account: %d", st)
	}
	// Sign-up through SSO counts the same: refused without SSO in the plan …
	ctx := store.WithTenant(context.Background(), ct.TenantId)
	idp := store.IdentityProvider{ID: "idp1", Name: "Entra", Kind: store.IDPKindOIDC, Enabled: true, Config: "{}", JITProvisioning: true, DefaultRole: "viewer",
		CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := e.db.CreateIdentityProvider(context.Background(), idp); err != nil {
		t.Fatal(err)
	}
	signUp := func(name string) error {
		_, err := e.h.resolveExternalUser(ctx, idp, &externalIdentity{externalID: "ext-" + name, username: name, name: name})
		return err
	}
	if err := signUp("sso1"); !errors.Is(err, errSSOPlanFeature) {
		t.Errorf("SSO on a plan without it: %v", err)
	}
	// … and above the limit with it.
	e.patch(t, ct.TenantId, map[string]any{"plan": "team", "limits": map[string]any{"stacks": 10, "users": 4}})
	if err := signUp("sso1"); err != nil {
		t.Errorf("SSO sign-up within the plan: %v", err)
	}
	if err := signUp("sso2"); !errors.Is(err, errSSOPlanLimit) {
		t.Errorf("SSO sign-up above the plan: %v", err)
	}
	if err := signUp("sso1"); err != nil {
		t.Errorf("a person linked before: %v", err)
	}
	var one api.CloudTenant
	if e.shop.do("GET", "/cloud/tenants/"+ct.TenantId, nil, &one); one.Usage.Users != 4 {
		t.Errorf("usage: %+v", one.Usage)
	}
	// Restoring a Komplettsicherung with more people is checked, too.
	if err := e.h.cloudCheckNewUsers(ctx, ct.TenantId, 0); err != nil {
		t.Errorf("a backup without new people: %v", err)
	}
	if err := e.h.cloudCheckNewUsers(ctx, ct.TenantId, 1); err == nil {
		t.Error("a backup with one more person than the plan was accepted")
	}
	// -1 is unlimited.
	if up := e.patch(t, ct.TenantId, map[string]any{"plan": "business", "limits": map[string]any{"stacks": 30, "users": -1}}); up.LimitsOverridden {
		t.Errorf("limits of the plan are no override: %+v", up)
	}
	if st, er := invite(jana, "c@acme.example"); st != 201 {
		t.Errorf("unlimited: %d %+v", st, er)
	}
	// A suspended tenant refuses SSO as well.
	e.patch(t, ct.TenantId, map[string]any{"state": "suspended"})
	if err := signUp("sso1"); !errors.Is(err, errSSOSuspended) {
		t.Errorf("SSO of a suspended tenant: %v", err)
	}
}

func TestCloudUpdate(t *testing.T) {
	e := newCloudTest(t, nil)
	ct, _ := e.order(t, cloudOrder("acme"))
	path := "/cloud/tenants/" + ct.TenantId
	for name, c := range map[string]struct {
		body map[string]any
		code string
	}{
		"plan":    {map[string]any{"plan": "gold"}, "invalid_plan"},
		"state":   {map[string]any{"state": "paused"}, "invalid_state"},
		"deleted": {map[string]any{"state": "deleted"}, "invalid_state"},
		"limits":  {map[string]any{"limits": map[string]any{"stacks": -5, "users": 1}}, "invalid_limits"},
	} {
		if st, code := errCode(t, e.shop, "PATCH", path, c.body); st != 422 || code != c.code {
			t.Errorf("%s: %d %s", name, st, code)
		}
	}
	// Overridden limits survive a plan change; features follow the plan.
	up := e.patch(t, ct.TenantId, map[string]any{"limits": map[string]any{"stacks": 12, "users": 5}, "reason": "Kulanz bis März"})
	if !up.LimitsOverridden || up.Limits.Stacks != 12 {
		t.Fatalf("override: %+v", up)
	}
	if up = e.patch(t, ct.TenantId, map[string]any{"plan": "business"}); up.Limits.Stacks != 12 || !up.Features.AuditExport {
		t.Errorf("plan change with overridden limits: %+v", up)
	}
	if up = e.patch(t, ct.TenantId, map[string]any{"limits": map[string]any{"stacks": 30, "users": -1}}); up.LimitsOverridden {
		t.Errorf("override not ended: %+v", up)
	}
	if l := e.audits(t, "cloud.tenant.update"); len(l) != 3 || !strings.Contains(l[2].Details, "Kulanz bis März") {
		t.Errorf("audit of the update: %d %+v", len(l), l)
	}
	// Name: tenant and cloud row.
	e.patch(t, ct.TenantId, map[string]any{"name": "ACME Neu"})
	if tn, _ := e.db.GetTenant(context.Background(), ct.TenantId); tn.Name != "ACME Neu" {
		t.Errorf("name of the tenant: %q", tn.Name)
	}
	// State changes; a cancelled cancellation takes its dates along.
	del := time.Now().Add(30 * 24 * time.Hour).UTC()
	for _, s := range []string{"trial", "past_due", "active"} {
		if up = e.patch(t, ct.TenantId, map[string]any{"state": s}); string(up.State) != s {
			t.Errorf("state %s: %s", s, up.State)
		}
	}
	since := up.StateSince
	if up = e.patch(t, ct.TenantId, map[string]any{"state": "active"}); !up.StateSince.Equal(since) {
		t.Error("the same state again moved its date")
	}
	up = e.patch(t, ct.TenantId, map[string]any{"state": "read_only", "readOnlyUntil": del, "deleteAt": del})
	if up.DeleteAt == nil || up.ReadOnlyUntil == nil {
		t.Fatalf("read_only: %+v", up)
	}
	// Suspending keeps the plan to delete, going on with the subscription does not.
	if up = e.patch(t, ct.TenantId, map[string]any{"state": "suspended"}); up.DeleteAt == nil {
		t.Error("suspending dropped deleteAt")
	}
	if up = e.patch(t, ct.TenantId, map[string]any{"state": "active"}); up.DeleteAt != nil || up.ReadOnlyUntil != nil {
		t.Errorf("dates of the old cancellation stay: %+v", up)
	}
	if l := e.audits(t, "cloud.tenant.state"); len(l) != 6 || !strings.Contains(l[0].Details, `"from":"suspended"`) {
		t.Errorf("audit of the states: %d %+v", len(l), l)
	}
	// The invitation: accepted here, sent again for somebody who has not.
	if st, code := errCode(t, e.shop, "POST", path+"/invitation", nil); st != 409 || code != "invite_accepted" {
		t.Errorf("accepted invitation: %d %s", st, code)
	}
	var beta api.CloudTenant
	e.shop.do("POST", "/cloud/tenants", cloudOrder("beta"), &beta)
	if st := e.shop.do("POST", "/cloud/tenants/"+beta.TenantId+"/invitation", nil, nil); st != 204 {
		t.Errorf("resend: %d", st)
	}
	e.mb.wait(t, "it@beta.example", 2)
	if st, code := errCode(t, e.shop, "PATCH", "/cloud/tenants/nobody", map[string]any{}); st != 404 || code != "not_found" {
		t.Errorf("unknown tenant: %d %s", st, code)
	}
}

func TestCloudReadOnly(t *testing.T) {
	e := newCloudTest(t, nil)
	ct, jana := e.order(t, cloudOrder("acme"))
	b := cloudOrder("beta")
	b.Plan = "team"
	_, other := e.order(t, b)
	e.patch(t, ct.TenantId, map[string]any{"plan": "team"}) // own hosts
	envID, _, _ := e.host(t, jana, "h1")
	waiting, _, _ := e.host(t, jana, "h2")
	if _, err := e.enroll(t, jana, envID); err != nil {
		t.Fatal(err)
	}
	var en api.Enrollment
	jana.do("POST", "/environments/"+waiting+"/enrollment", nil, &en)
	var tok api.ApiTokenCreated
	if st := jana.do("POST", "/auth/tokens", map[string]any{"name": "ci"}, &tok); st != 201 {
		t.Fatal(st)
	}
	bot := e.client()
	bot.bearer = tok.Secret

	e.patch(t, ct.TenantId, map[string]any{"state": "read_only"})
	// Sessions go on, everything can be read, nothing changed: by people and by tokens.
	for who, c := range map[string]*cl{"session": jana, "token": bot, "new sign-in": e.signIn(t, "it@acme.example")} {
		for _, p := range []string{"/auth/me", "/environments", "/users", "/cloud/workspace", "/full-backups"} {
			if st := c.do("GET", p, nil, nil); st != 200 {
				t.Errorf("%s: GET %s = %d", who, p, st)
			}
		}
		for _, r := range [][2]string{{"POST", "/environments"}, {"POST", "/users"}, {"DELETE", "/environments/" + envID}, {"PATCH", "/environments/" + envID},
			{"POST", "/environments/" + envID + "/stacks"}, {"POST", "/environments/" + envID + "/enrollment"}, {"POST", "/vault/entries"},
			{"POST", "/full-backups/imports"}, {"POST", "/full-backups/uploads"}, {"GET", "/environments/" + envID + "/host-shell"},
			{"GET", "/environments/" + envID + "/containers/x/exec"}} {
			var body any
			if r[0] != "GET" && r[0] != "DELETE" {
				body = map[string]any{}
			}
			if st, code := errCode(t, c, r[0], r[1], body); st != 403 || code != "tenant_read_only" {
				t.Errorf("%s: %v = %d %s", who, r, st, code)
			}
		}
	}
	// The own account and the Komplettsicherung.
	if st := jana.do("PUT", "/auth/me/password", api.ChangePasswordRequest{CurrentPassword: cloudPass, NewPassword: "another password 1"}, nil); st != 204 {
		t.Errorf("own password: %d", st)
	}
	var key api.FullBackupKeySetup
	if st := jana.do("PUT", "/full-backups/key", api.FullBackupKeySetupRequest{Passphrase: fbPass}, &key); st != 200 {
		t.Errorf("backup key: %d", st)
	}
	var rec api.FullBackupFile
	if st := jana.do("POST", "/full-backups", api.FullBackupCreateRequest{Kind: "tenant", Encryption: "key", Destination: "download"}, &rec); st != 202 {
		t.Fatalf("Komplettsicherung: %d", st)
	}
	e.h.fb.wg.Wait()
	if st, body := jana.keyed("POST", "/full-backups/files/"+rec.Id+"/check", nil, ""); st != 200 {
		t.Errorf("check of the export: %d %s", st, body)
	}
	if st, body := jana.keyed("POST", "/full-backups/files/"+rec.Id+"/test-restore", map[string]any{"secret": fbPass}, ""); st != 200 {
		t.Errorf("test restore of the export: %d %s", st, body)
	}
	if st, body := jana.keyed("GET", "/full-backups/files/"+rec.Id+"/download", nil, ""); st != 200 || len(body) < 100 {
		t.Errorf("download: %d, %d bytes", st, len(body))
	}
	// Jobs on the hosts are refused, when queued and when they run.
	if err := e.h.cloudJobAllowed(context.Background(), envID); err == nil || err.Error() != errReadOnly.Error() {
		t.Errorf("job: %v", err)
	}
	ran := false
	e.h.registerJobKind(jobKind{name: "cloudtest", run: func(context.Context, *jobs.Run) (any, error) { ran = true; return nil, nil },
		prepare: func(context.Context, string, json.RawMessage) (json.RawMessage, string, error) { return nil, "", nil }})
	typ, _ := e.h.runner.Type("cloudtest")
	if _, err := typ.Handler(context.Background(), &jobs.Run{Job: store.Job{EnvironmentID: envID}}); err == nil || ran {
		t.Errorf("a queued job ran on a read-only tenant: %v", err)
	}
	if _, err := typ.Handler(context.Background(), &jobs.Run{Job: store.Job{EnvironmentID: e.envID}}); err != nil || !ran {
		t.Errorf("job of the operator: %v", err)
	}
	// No agent registers any more.
	if err := e.enrollWith(t, en.Token); err == nil {
		t.Error("an agent registered in a read-only tenant")
	}
	// Other tenants and the operator work on.
	if _, st, _ := e.host(t, other, "h"); st != 201 {
		t.Errorf("other tenant: %d", st)
	}
	// The assistant's internal API is guarded, too.
	req, _ := http.NewRequest("POST", "/users", strings.NewReader("{}"))
	u, _ := e.db.GetUser(context.Background(), ct.Admin.UserId)
	g, err := e.auth.Grants(context.Background(), u, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := newBufferedResponse()
	e.h.internalAPI().ServeHTTP(w, req.WithContext(store.WithTenant(context.WithValue(req.Context(), ctxPrincipal, &principal{User: u, Grants: g}), ct.TenantId)))
	if w.status != 403 || !strings.Contains(w.body.String(), "tenant_read_only") {
		t.Errorf("tool call: %d %s", w.status, w.body.String())
	}
	// Going on with the subscription opens everything again.
	e.patch(t, ct.TenantId, map[string]any{"state": "active"})
	if _, st, _ := e.host(t, jana, "h3"); st != 201 {
		t.Errorf("active again: %d", st)
	}
}

type bufferedResponse struct {
	h      http.Header
	status int
	body   bytes.Buffer
}

func newBufferedResponse() *bufferedResponse            { return &bufferedResponse{h: http.Header{}, status: 200} }
func (b *bufferedResponse) Header() http.Header         { return b.h }
func (b *bufferedResponse) WriteHeader(s int)           { b.status = s }
func (b *bufferedResponse) Write(p []byte) (int, error) { return b.body.Write(p) }

func TestCloudSuspended(t *testing.T) {
	e := newCloudTest(t, nil)
	ct, jana := e.order(t, cloudOrder("acme"))
	_, other := e.order(t, cloudOrder("beta"))
	e.patch(t, ct.TenantId, map[string]any{"plan": "team"}) // own hosts
	envID, _, _ := e.host(t, jana, "h1")
	var tok api.ApiTokenCreated
	jana.do("POST", "/auth/tokens", map[string]any{"name": "ci"}, &tok)
	bot := e.client()
	bot.bearer = tok.Secret
	if st := bot.do("GET", "/environments", nil, nil); st != 200 {
		t.Fatal(st)
	}
	e.patch(t, ct.TenantId, map[string]any{"state": "suspended"})
	if st := jana.do("GET", "/auth/me", nil, nil); st != 401 {
		t.Errorf("session of a suspended tenant: %d", st)
	}
	if st, code := errCode(t, bot, "GET", "/environments", nil); st != 403 || code != "tenant_suspended" {
		t.Errorf("token of a suspended tenant: %d %s", st, code)
	}
	if st, code := errCode(t, e.client(), "POST", "/auth/login", api.LoginRequest{Username: ptr("it@acme.example"), Password: cloudPass}); st != 403 || code != "tenant_suspended" {
		t.Errorf("sign-in: %d %s", st, code)
	}
	// A wrong password does not tell that the tenant is suspended.
	if st, code := errCode(t, e.client(), "POST", "/auth/login", api.LoginRequest{Username: ptr("it@acme.example"), Password: "wrong password 1"}); st != 401 {
		t.Errorf("wrong password: %d %s", st, code)
	}
	var n int
	if err := e.db.QueryRow(sqlFor(e.db, `SELECT COUNT(*) FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.tenant_id = ?`), ct.TenantId).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d sessions left, %v", n, err)
	}
	if err := e.h.cloudJobAllowed(context.Background(), envID); err == nil {
		t.Error("a job may run in a suspended tenant")
	}
	if st := other.do("GET", "/auth/me", nil, nil); st != 200 {
		t.Errorf("another tenant: %d", st)
	}
	// The operator looks at the suspended tenant and leaves it again.
	if st, code := errCode(t, e.admin, "POST", "/view-sessions", map[string]any{"kind": "tenant", "tenantId": ct.TenantId, "mode": "read",
		"reason": "Zahlung offen", "minutes": 15}); st != 201 {
		t.Fatalf("view: %d %s", st, code)
	}
	if st := e.admin.do("GET", "/environments", nil, nil); st != 200 {
		t.Errorf("reading in the view: %d", st)
	}
	if st := e.admin.do("DELETE", "/view-sessions/current", nil, nil); st >= 300 {
		t.Errorf("ending the view: %d", st)
	}
	e.patch(t, ct.TenantId, map[string]any{"state": "active"})
	e.signIn(t, "it@acme.example")
	if st := bot.do("GET", "/environments", nil, nil); st != 200 {
		t.Errorf("token after unlocking: %d", st)
	}
}

func TestCloudPlanFeatures(t *testing.T) {
	// The licence of the server has everything; the plan decides.
	e := newCloudTest(t, nil)
	ct, jana := e.order(t, cloudOrder("acme"))
	rule := func() (int, string) {
		return errCode(t, jana, "PUT", "/approval-rules/deploy", map[string]any{"enabled": true, "expiryMinutes": 60})
	}
	if st, code := rule(); st != 403 || code != "plan_feature" {
		t.Errorf("four eyes on start: %d %s", st, code)
	}
	if st, code := errCode(t, jana, "GET", "/audit/export", nil); st != 403 || code != "plan_feature" {
		t.Errorf("audit export on start: %d %s", st, code)
	}
	ctx := store.WithTenant(context.Background(), ct.TenantId)
	if e.h.tenantFeature(ctx, license.MonitoringAlerts) || e.h.tenantFeature(ctx, license.SSO) {
		t.Error("alerts or SSO on start")
	}
	e.patch(t, ct.TenantId, map[string]any{"plan": "team"})
	if st, code := rule(); st != 200 {
		t.Errorf("four eyes on team: %d %s", st, code)
	}
	if !e.h.tenantFeature(ctx, license.MonitoringAlerts) || !e.h.tenantFeature(ctx, license.SSO) {
		t.Error("no alerts or SSO on team")
	}
	if st, _ := errCode(t, jana, "GET", "/audit/export", nil); st != 403 {
		t.Errorf("audit export on team: %d", st)
	}
	e.patch(t, ct.TenantId, map[string]any{"plan": "business"})
	st, csv := jana.keyed("GET", "/audit/export", nil, "")
	if st != 200 || !strings.HasPrefix(csv, "time,actorType") || !strings.Contains(csv, "approval.rule.update") {
		t.Errorf("audit export on business: %d %.200s", st, csv)
	}
	// Only the own tenant is in the file.
	if strings.Contains(csv, "system.email") || strings.Contains(csv, "auth.setup") {
		t.Error("the export holds entries of the operator")
	}
	// Outside CON10ER Cloud the export is free.
	if st, _ := e.admin.keyed("GET", "/audit/export", nil, ""); st != 200 {
		t.Errorf("export of the operator: %d", st)
	}
}

func TestCloudLifecycle(t *testing.T) {
	e := newCloudTest(t, nil)
	ctx := context.Background()
	ct, jana := e.order(t, cloudOrder("acme"))
	beta, _ := e.order(t, cloudOrder("beta"))
	e.patch(t, ct.TenantId, map[string]any{"plan": "team"}) // own hosts
	envID, _, _ := e.host(t, jana, "h1")
	del := time.Now().Add(30 * 24 * time.Hour).UTC()
	e.patch(t, ct.TenantId, map[string]any{"state": "read_only", "readOnlyUntil": del, "deleteAt": del})
	mails := func() int { return len(e.mb.to("it@acme.example")) - 1 } // without the invitation
	at := func(before time.Duration) {
		t.Helper()
		e.clock.set(del.Add(-before))
		e.h.cloudLifecycle(ctx)
		e.h.waitBackground(t)
	}
	at(8 * 24 * time.Hour)
	if n := mails(); n != 0 {
		t.Fatalf("%d mails before the first reminder", n)
	}
	at(7*24*time.Hour - time.Minute)
	at(6 * 24 * time.Hour) // not again
	e.mb.wait(t, "it@acme.example", 2)
	if n := mails(); n != 1 {
		t.Fatalf("%d mails after 7 days, want 1", n)
	}
	at(24*time.Hour - time.Minute)
	at(time.Hour)
	m := e.mb.wait(t, "it@acme.example", 3)
	if n := mails(); n != 2 {
		t.Fatalf("%d mails after 1 day, want 2", n)
	}
	if !strings.Contains(m[1].body, "/backups") || !strings.Contains(m[2].body, "/backups") {
		t.Error("the reminder does not link to the Komplettsicherung")
	}
	for _, x := range m[1:3] {
		if !strings.Contains(x.body, "Wieder aktivieren") || !strings.Contains(x.body, "/de/konto/cloud") {
			t.Errorf("the reminder does not say how to go on: %s", x.body)
		}
	}
	var notices []map[string]any
	if st := jana.do("GET", "/auth/me/notices", nil, &notices); st != 200 || !strings.Contains(asJSON(notices), "delete_7d") || !strings.Contains(asJSON(notices), "delete_1d") {
		t.Errorf("notices: %d %s", st, asJSON(notices))
	}
	if st := e.shop.do("GET", "/cloud/tenants/"+ct.TenantId, nil, nil); st != 200 {
		t.Fatal(st)
	}

	// Files of the tenant: one on disk, one in its backup target, one of another tenant.
	dir := t.TempDir()
	put := func(id, tenant, local, snap string) string {
		t.Helper()
		f := store.FullBackupFile{ID: id, Scope: store.FullBackupTenantScope(tenant), TenantID: tenant, Kind: "tenant", Origin: "auto", Name: id + ".c10backup",
			Summary: "{}", Status: store.FullBackupOK, SnapshotID: snap, CreatedAt: time.Now()}
		if snap != "" {
			f.RepositoryID = "repo-" + tenant
		}
		if local != "" {
			f.LocalPath = filepath.Join(dir, local)
			if err := os.WriteFile(f.LocalPath, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := e.db.CreateFullBackupFile(ctx, f); err != nil {
			t.Fatal(err)
		}
		return f.LocalPath
	}
	own := put("f-local", ct.TenantId, "own", "")
	both := put("f-both", ct.TenantId, "both", "snap1")
	put("f-lost", ct.TenantId, "", "snap2")
	foreign := put("f-beta", beta.TenantId, "beta", "snap3")
	rec := filepath.Join(dir, "terminal.cast")
	if err := os.WriteFile(rec, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.db.CreateTerminalSession(ctx, store.TerminalSession{ID: "ts1", Kind: "container", UserID: ct.Admin.UserId, EnvironmentID: envID, StartedAt: time.Now(), Recording: rec}); err != nil {
		t.Fatal(err)
	}
	var forgotten []string
	e.h.fb.forget = func(_ context.Context, f store.FullBackupFile) error {
		forgotten = append(forgotten, f.SnapshotID)
		if f.SnapshotID == "snap2" {
			return errors.New("target offline")
		}
		return nil
	}
	// A running Komplettsicherung delays the deletion, it is tried again.
	if err := e.h.fbClaim(store.FullBackupTenantScope(ct.TenantId), "test"); err != nil {
		t.Fatal(err)
	}
	at(0)
	if c, _ := e.db.GetCloudTenant(ctx, ct.TenantId); c.State != store.CloudReadOnly {
		t.Fatalf("deleted during a backup: %s", c.State)
	}
	e.h.fbRelease(store.FullBackupTenantScope(ct.TenantId))

	at(0)
	var gone api.CloudTenant
	if st := e.shop.do("GET", "/cloud/tenants/"+ct.TenantId, nil, &gone); st != 200 || gone.State != "deleted" || gone.Admin.Email != "" || gone.ExternalRef != "sub_acme" {
		t.Fatalf("tombstone: %d %+v", st, gone)
	}
	for _, p := range []string{own, both, rec} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s is still on disk", filepath.Base(p))
		}
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Errorf("file of another tenant: %v", err)
	}
	if strings.Join(forgotten, ",") != "snap1,snap2" && strings.Join(forgotten, ",") != "snap2,snap1" {
		t.Errorf("removed from targets: %v", forgotten)
	}
	if _, err := e.db.GetTenant(ctx, ct.TenantId); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("tenant still there: %v", err)
	}
	if st := jana.do("GET", "/auth/me", nil, nil); st != 401 {
		t.Errorf("session of a deleted person: %d", st)
	}
	l := e.audits(t, "cloud.tenant.delete")
	if len(l) != 1 || l[0].TenantID != store.DefaultTenantID || !strings.Contains(l[0].Details, `"by":"lifecycle"`) ||
		!strings.Contains(l[0].Details, "snapshot snap2") || strings.Contains(l[0].Details, "snap1") || strings.Contains(l[0].Details, "f-lost") {
		t.Errorf("audit at the operator: %+v", l)
	}
	// Again: nothing more happens, the shop gets the tombstone, the names are free.
	at(-time.Hour)
	if n := len(e.audits(t, "cloud.tenant.delete")); n != 1 {
		t.Errorf("%d deletions", n)
	}
	if st, body := e.shop.keyed("POST", "/cloud/tenants", cloudOrder("acme"), ""); st != 200 || !strings.Contains(body, `"deleted"`) {
		t.Errorf("order of the deleted subscription: %d %s", st, body)
	}
	if st, code := errCode(t, e.shop, "PATCH", "/cloud/tenants/"+ct.TenantId, map[string]any{"state": "active"}); st != 409 || code != "tenant_deleted" {
		t.Errorf("patch of a deleted tenant: %d %s", st, code)
	}
	back := cloudOrder("acme")
	back.ExternalRef = "sub_acme_2"
	if st := e.shop.do("POST", "/cloud/tenants", back, nil); st != 201 {
		t.Errorf("customer comes back: %d", st)
	}
	if res, err := e.db.VerifyAudit(ctx); err != nil || !res.OK {
		t.Errorf("audit chain: %+v %v", res, err)
	}
	if one, err := e.db.GetCloudTenant(ctx, beta.TenantId); err != nil || one.State != store.CloudActive {
		t.Errorf("other tenant: %+v %v", one, err)
	}
}

func asJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// waitBackground waits for mails sent in the background.
func (h *handlers) waitBackground(t *testing.T) {
	t.Helper()
	time.Sleep(50 * time.Millisecond)
}

func TestCloudTrialAndDelete(t *testing.T) {
	e := newCloudTest(t, nil)
	ctx := context.Background()
	end := time.Now().Add(14 * 24 * time.Hour).UTC()
	b := cloudOrder("acme")
	b.TrialEndsAt = &end
	ct, _ := e.order(t, b)
	notices := func() int {
		var l []map[string]any
		e.admin.do("GET", "/auth/me/notices", nil, &l)
		return strings.Count(asJSON(l), "trial_overdue")
	}
	e.clock.set(end.Add(3*24*time.Hour - time.Minute))
	e.h.cloudLifecycle(ctx)
	if n := notices(); n != 0 {
		t.Errorf("notice before the grace is over: %d", n)
	}
	for range 2 {
		e.clock.set(end.Add(3*24*time.Hour + time.Minute))
		e.h.cloudLifecycle(ctx)
	}
	if n := notices(); n != 1 {
		t.Errorf("%d notices, want 1", n)
	}
	// Only a notice: the tenant is untouched.
	if c, _ := e.db.GetCloudTenant(ctx, ct.TenantId); c.State != store.CloudTrial {
		t.Errorf("state: %s", c.State)
	}
	// deleteAt alone deletes nothing: only read_only tenants go.
	past := time.Now().Add(-time.Hour).UTC()
	e.patch(t, ct.TenantId, map[string]any{"deleteAt": past})
	e.h.cloudLifecycle(ctx)
	if c, _ := e.db.GetCloudTenant(ctx, ct.TenantId); c.State != store.CloudTrial {
		t.Errorf("a tenant that is not read-only was deleted: %s", c.State)
	}
	// DELETE at once, twice.
	for range 2 {
		if st := e.shop.do("DELETE", "/cloud/tenants/"+ct.TenantId, nil, nil); st != 204 {
			t.Errorf("delete: %d", st)
		}
	}
	if n := len(e.audits(t, "cloud.tenant.delete")); n != 1 {
		t.Errorf("%d delete entries", n)
	}
	// Tenants that are no cloud tenants cannot be reached at all.
	if err := e.db.CreateTenant(ctx, store.Tenant{ID: "normal", Name: "Normal", Slug: "normal", CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"normal", store.DefaultTenantID} {
		if st, _ := errCode(t, e.shop, "DELETE", "/cloud/tenants/"+id, nil); st != 404 {
			t.Errorf("deleting %s through the cloud API: %d", id, st)
		}
		if st, _ := errCode(t, e.shop, "PATCH", "/cloud/tenants/"+id, map[string]any{"state": "suspended"}); st != 404 {
			t.Errorf("suspending %s through the cloud API: %d", id, st)
		}
	}
}

// Terminals open when a tenant becomes read-only end; the rest of the
// server keeps its connections.
func TestCloudClosesTerminals(t *testing.T) {
	e := newCloudTest(t, nil)
	acme, _ := e.order(t, cloudOrder("acme"))
	beta, _ := e.order(t, cloudOrder("beta"))
	open := func(ct api.CloudTenant) *bufio.Reader {
		t.Helper()
		u, err := e.db.GetUser(context.Background(), ct.Admin.UserId)
		if err != nil {
			t.Fatal(err)
		}
		g, err := e.auth.Grants(context.Background(), u, nil)
		if err != nil {
			t.Fatal(err)
		}
		held := make(chan net.Conn, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), ctxPrincipal, &principal{User: u, Grants: g})
			e.h.cloudGuard(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				conn, _, err := http.NewResponseController(w).Hijack()
				if err != nil {
					t.Errorf("hijack: %v", err)
					return
				}
				_, _ = io.WriteString(conn, "open\n")
				held <- conn
			})).ServeHTTP(w, r.WithContext(ctx))
		}))
		t.Cleanup(srv.Close)
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, _ = io.WriteString(conn, "GET /api/v1/environments/x/exec HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		r := bufio.NewReader(conn)
		if l, err := r.ReadString('\n'); err != nil || l != "open\n" {
			t.Fatalf("terminal: %q %v", l, err)
		}
		c := <-held
		t.Cleanup(func() { _ = c.Close() })
		return r
	}
	a, b := open(acme), open(beta)
	e.patch(t, acme.TenantId, map[string]any{"state": "read_only"})
	if _, err := a.ReadByte(); !errors.Is(err, io.EOF) {
		t.Errorf("terminal of the read-only tenant: %v", err)
	}
	var ne net.Error
	if _, err := b.ReadByte(); !errors.As(err, &ne) || !ne.Timeout() {
		t.Errorf("terminal of another tenant: %v", err)
	}
}

// Restoring a Komplettsicherung counts the people it adds.
func TestCloudImportPeople(t *testing.T) {
	p := &fbPlan{Items: []*fbItem{
		{Table: "users", Action: fbActNew, file: store.Row{"kind": store.UserKindUser}},
		{Table: "users", Action: fbActCopy, file: store.Row{"kind": store.UserKindUser}},
		{Table: "users", Action: fbActReplace, file: store.Row{"kind": store.UserKindUser}},
		{Table: "users", Action: fbActNew, file: store.Row{"kind": store.UserKindService}},
		{Table: "stacks", Action: fbActNew, file: store.Row{}},
	}}
	if n := p.newPeople(); n != 2 {
		t.Errorf("%d new people, want 2", n)
	}
}

// The command for an empty server is for the operator alone and only while
// CON10ER Cloud is on.
func TestCloudHostCommand(t *testing.T) {
	e := newCloudTest(t, nil)
	enrollment := func(c *cl, name string) api.Enrollment {
		t.Helper()
		id, st, er := e.host(t, c, name)
		if st != 201 {
			t.Fatalf("host %s: %d %+v", name, st, er)
		}
		var en api.Enrollment
		if st := c.do("POST", "/environments/"+id+"/enrollment", nil, &en); st != 201 {
			t.Fatalf("enrollment of %s: %d", name, st)
		}
		return en
	}
	en := enrollment(e.admin, "cloud-01")
	cmd := deref(en.CloudHostCommand)
	for _, want := range []string{"{ echo CON10ER_ENROLL_TOKEN=" + en.Token + "\n", "/cloud-host.sh\n} | sh -s -- --server " + en.ServerUrl + " ",
		"--fingerprint " + en.CaFingerprint + " ", "--image " + DefaultAgentImage()} {
		if !strings.Contains(cmd, want) {
			t.Errorf("%q is missing in\n%s", want, cmd)
		}
	}
	b := cloudOrder("beta")
	b.Plan = "team"
	_, customer := e.order(t, b)
	if en := enrollment(customer, "own"); en.CloudHostCommand != nil {
		t.Error("a customer got the command for cloud hosts")
	}
	for v, want := range map[string]string{"0.12.0": "/download/v0.12.0/", "v0.12.0-rc.1": "/download/v0.12.0-rc.1/", "dev": "/latest/download/", "": "/latest/download/"} {
		if u := cloudHostScriptURL(v); u != releaseURL+want+"cloud-host.sh" {
			t.Errorf("%q: %s", v, u)
		}
	}
}
