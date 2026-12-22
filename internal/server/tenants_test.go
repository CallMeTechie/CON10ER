package server

import (
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// tenantFixture is an installation with two tenants (A, B), one host each
// and an administrator in each tenant.
type tenantFixture struct {
	e                *env
	admin            *cl // platform administrator (setup)
	a, b             api.Tenant
	adminA, adminB   *cl
	hostA, hostB     string
	userAID, userBID string
}

func newTenantFixture(t *testing.T) *tenantFixture { return newTenantFixtureWith(t, nil) }

// newTenantFixtureWith lets a test adjust the server options as well.
func newTenantFixtureWith(t *testing.T, mod func(*Options)) *tenantFixture {
	t.Helper()
	e := newEnvWith(t, func(o *Options) {
		if mod != nil {
			mod(o)
		}
		o.InterfaceAddrs = func() ([]InterfaceAddr, error) {
			return []InterfaceAddr{
				{IP: netip.MustParseAddr("203.0.113.10"), Prefix: 24, Interface: "ens3"},
				{IP: netip.MustParseAddr("203.0.113.21"), Prefix: 32, Interface: "ens3"},
				{IP: netip.MustParseAddr("2001:db8:10::21"), Prefix: 64, Interface: "ens3"},
			}, nil
		}
	})
	f := &tenantFixture{e: e, admin: e.admin()}
	for _, x := range []struct {
		name string
		out  *api.Tenant
	}{{"Kanzlei Weber", &f.a}, {"Bäckerei Lutz", &f.b}} {
		if code := f.admin.do("POST", "/tenants", api.TenantInput{Name: x.name}, x.out); code != 201 {
			t.Fatalf("create tenant %s: %d", x.name, code)
		}
	}
	if f.a.Slug != "kanzlei-weber" || f.b.Slug != "baeckerei-lutz" {
		t.Fatalf("slugs: %s %s", f.a.Slug, f.b.Slug)
	}
	for _, x := range []struct {
		tenant string
		name   string
		host   *string
	}{{f.a.Id, "kw-app-01", &f.hostA}, {f.b.Id, "bl-app-01", &f.hostB}} {
		var env api.Environment
		if code := f.admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: x.name, TenantId: ptr(x.tenant)}, &env); code != 201 {
			t.Fatalf("create host %s: %d", x.name, code)
		}
		if env.TenantId == nil || *env.TenantId != x.tenant {
			t.Fatalf("host tenant: %+v", env)
		}
		*x.host = env.Id
	}
	for _, x := range []struct {
		tenant, name string
		cl           **cl
		id           *string
	}{{f.a.Id, "anna", &f.adminA, &f.userAID}, {f.b.Id, "tobias", &f.adminB, &f.userBID}} {
		var u api.User
		if code := f.admin.do("POST", "/tenants/"+x.tenant+"/users", api.CreateUserRequest{Username: ptr(x.name), Password: ptr("user password 12"),
			Role: auth.RoleAdministrator}, &u); code != 201 {
			t.Fatalf("create tenant admin %s: %d", x.name, code)
		}
		*x.id = u.Id
		c := e.client()
		if code := c.do("POST", "/auth/login", api.LoginRequest{Username: ptr(x.name), Password: "user password 12"}, nil); code != 200 {
			t.Fatalf("login %s: %d", x.name, code)
		}
		*x.cl = c
	}
	return f
}

func envIDs(t *testing.T, c *cl) []string {
	t.Helper()
	var envs []api.Environment
	if code := c.do("GET", "/environments", nil, &envs); code != 200 {
		t.Fatalf("list environments: %d", code)
	}
	var out []string
	for _, e := range envs {
		out = append(out, e.Id)
	}
	return out
}

// TestTenantIsolation checks for every kind of resource that a tenant
// neither sees nor touches what belongs to another tenant.
func TestTenantIsolation(t *testing.T) {
	f := newTenantFixture(t)
	ctx := context.Background()
	ctxA := store.WithTenant(ctx, f.a.Id)
	now := time.Now().UTC()

	// Hosts: each tenant sees its own host only; the server's own engine
	// stays with the default tenant.
	if ids := envIDs(t, f.adminA); !slices.Equal(ids, []string{f.hostA}) {
		t.Fatalf("tenant A hosts: %v", ids)
	}
	if ids := envIDs(t, f.adminB); !slices.Equal(ids, []string{f.hostB}) {
		t.Fatalf("tenant B hosts: %v", ids)
	}
	for _, path := range []string{"/environments/" + f.hostA, "/environments/" + f.e.envID} {
		if code := f.adminB.do("GET", path, nil, nil); code != 404 {
			t.Fatalf("B reads %s: %d", path, code)
		}
	}
	if code := f.adminB.do("PATCH", "/environments/"+f.hostA, api.UpdateEnvironmentRequest{Name: ptr("x")}, nil); code != 403 && code != 404 {
		t.Fatalf("B renames A's host: %d", code)
	}

	// Users.
	var users []api.User
	f.adminA.do("GET", "/users", nil, &users)
	if len(users) != 1 || users[0].Id != f.userAID {
		t.Fatalf("A users: %+v", users)
	}
	for _, m := range []string{"GET", "DELETE"} {
		if code := f.adminA.do(m, "/users/"+f.userBID, nil, nil); code != 404 {
			t.Fatalf("A %s user of B: %d", m, code)
		}
	}
	if code := f.adminA.do("PATCH", "/users/"+f.userBID, api.UpdateUserRequest{Disabled: ptr(true)}, nil); code != 404 {
		t.Fatalf("A disables user of B: %d", code)
	}

	// Groups and memberships.
	var gA api.Group
	if code := f.adminA.do("POST", "/groups", api.GroupRequest{Name: "kanzlei-team"}, &gA); code != 201 {
		t.Fatalf("A group: %d", code)
	}
	var groups []api.Group
	f.adminB.do("GET", "/groups", nil, &groups)
	if len(groups) != 0 {
		t.Fatalf("B sees groups: %+v", groups)
	}
	if code := f.adminB.do("GET", "/groups/"+gA.Id, nil, nil); code != 404 {
		t.Fatalf("B reads A's group: %d", code)
	}
	if code := f.adminA.do("PUT", "/groups/"+gA.Id+"/members/"+f.userBID, nil, nil); code != 404 {
		t.Fatalf("A adds B's user to a group: %d", code)
	}

	// Roles: custom roles stay in their tenant, built-in roles are shared and only platform administrators change them.
	if code := f.adminA.do("POST", "/roles", api.CreateRoleRequest{Name: "kw-ops", Permissions: []string{auth.PermContainerRead}}, nil); code != 201 {
		t.Fatalf("A role: %d", code)
	}
	if code := f.adminB.do("GET", "/roles/kw-ops", nil, nil); code != 404 {
		t.Fatalf("B reads A's role: %d", code)
	}
	if code := f.adminB.do("PATCH", "/roles/kw-ops", api.UpdateRoleRequest{Description: ptr("x")}, nil); code != 404 {
		t.Fatalf("B changes A's role: %d", code)
	}
	if code := f.adminA.do("PATCH", "/roles/"+auth.RoleViewer, api.UpdateRoleRequest{Description: ptr("x")}, nil); code != 403 {
		t.Fatalf("tenant admin changes a built-in role: %d", code)
	}

	// Role bindings: A cannot bind B's user, B does not see or delete A's binding.
	var bA api.RoleBinding
	if code := f.adminA.do("POST", "/role-bindings", api.CreateRoleBindingRequest{SubjectType: api.SubjectTypeGroup, SubjectId: gA.Id,
		Role: auth.RoleViewer}, &bA); code != 201 || bA.Scope == nil || *bA.Scope != api.RoleBindingScopeTenant {
		t.Fatalf("A binding: %d %+v", code, bA)
	}
	if code := f.adminA.do("POST", "/role-bindings", api.CreateRoleBindingRequest{SubjectType: api.SubjectTypeUser, SubjectId: f.userBID,
		Role: auth.RoleViewer}, nil); code != 400 {
		t.Fatalf("A binds B's user: %d", code)
	}
	if code := f.adminA.do("POST", "/role-bindings", api.CreateRoleBindingRequest{SubjectType: api.SubjectTypeGroup, SubjectId: gA.Id,
		Role: auth.RoleViewer, EnvironmentId: ptr(f.hostB)}, nil); code != 400 {
		t.Fatalf("A binds on B's host: %d", code)
	}
	if code := f.adminA.do("POST", "/role-bindings", api.CreateRoleBindingRequest{SubjectType: api.SubjectTypeGroup, SubjectId: gA.Id,
		Role: auth.RoleViewer, Scope: ptr(api.CreateRoleBindingRequestScopeGlobal)}, nil); code != 403 {
		t.Fatalf("tenant admin creates a global binding: %d", code)
	}
	var bindings []api.RoleBinding
	f.adminB.do("GET", "/role-bindings", nil, &bindings)
	if slices.ContainsFunc(bindings, func(b api.RoleBinding) bool { return b.Id == bA.Id }) {
		t.Fatalf("B sees A's binding")
	}
	if code := f.adminB.do("DELETE", "/role-bindings/"+bA.Id, nil, nil); code != 404 {
		t.Fatalf("B deletes A's binding: %d", code)
	}

	// Git credentials.
	if code := f.adminA.do("POST", "/git-credentials", api.CreateGitCredentialRequest{Name: "kw-git", Kind: api.GitCredentialKindHttps,
		Username: ptr("kw"), Secret: ptr("token-a")}, nil); code != 201 {
		t.Fatalf("A git credential: %d", code)
	}
	var creds []api.GitCredential
	f.adminB.do("GET", "/git-credentials", nil, &creds)
	if len(creds) != 0 {
		t.Fatalf("B sees git credentials: %+v", creds)
	}
	f.adminA.do("GET", "/git-credentials", nil, &creds)
	if len(creds) != 1 {
		t.Fatalf("A git credentials: %+v", creds)
	}
	if code := f.adminB.do("DELETE", "/git-credentials/"+creds[0].Id, nil, nil); code != 404 {
		t.Fatalf("B deletes A's git credential: %d", code)
	}

	// Notification channels and rules.
	var ch api.NotificationChannel
	if code := f.adminA.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "kw-hook", Kind: api.NotificationChannelRequestKindWebhook,
		Config: map[string]any{"url": "https://hooks.example.com/kw"}}, &ch); code != 201 {
		t.Fatalf("A channel: %d", code)
	}
	var chans []api.NotificationChannel
	f.adminB.do("GET", "/notification-channels", nil, &chans)
	if len(chans) != 0 {
		t.Fatalf("B sees channels: %+v", chans)
	}
	if code := f.adminB.do("GET", "/notification-channels/"+ch.Id, nil, nil); code != 404 {
		t.Fatalf("B reads A's channel: %d", code)
	}
	if code := f.adminB.do("POST", "/notification-rules", api.NotificationRuleRequest{ChannelId: ch.Id}, nil); code != 400 && code != 404 {
		t.Fatalf("B adds a rule to A's channel: %d", code)
	}
	var rule api.NotificationRule
	if code := f.adminA.do("POST", "/notification-rules", api.NotificationRuleRequest{ChannelId: ch.Id, Events: []string{"job.failed"}}, &rule); code != 201 {
		t.Fatalf("rule: %d", code)
	}
	if code := f.adminB.do("DELETE", "/notification-rules/"+rule.Id, nil, nil); code != 404 {
		t.Errorf("B deletes A's rule: %d", code)
	}
	if code := f.adminA.do("DELETE", "/notification-rules/"+rule.Id, nil, nil); code != 204 {
		t.Errorf("A deletes the own rule: %d", code)
	}

	// Rows on hosts and other tenant tables, written directly.
	stack := store.Stack{ID: "st-kw", EnvironmentID: f.hostA, Name: "dms-prod", CreatedAt: now, CreatedBy: "anna", DraftCompose: "services: {}\n"}
	if err := f.e.db.CreateStack(ctx, stack); err != nil {
		t.Fatal(err)
	}
	if err := f.e.db.CreateSchedule(ctx, store.Schedule{ID: "sch-kw", Name: "nightly", JobType: "image_prune", EnvironmentID: f.hostA,
		Cron: "0 3 * * *", Timezone: "UTC", CreatedBy: "anna", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := f.e.db.CreateJob(ctxA, store.Job{ID: "job-kw", Type: "image_prune", EnvironmentID: f.hostA, CreatedBy: "anna", ActorType: "user",
		CreatedAt: now, RunAfter: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	route := store.ProxyRoute{ID: "r-kw", EnvironmentID: f.hostA, Kind: routes.KindHTTP, Hostname: "dms.kanzlei-weber.de",
		TargetKind: routes.TargetService, TargetProject: "dms-prod", TargetService: "web", TargetPort: 80, TLSMode: "auto", Options: "{}",
		Enabled: true, Source: "manual", CreatedAt: now, UpdatedAt: now}
	if err := f.e.db.CreateProxyRoute(ctx, route); err != nil {
		t.Fatal(err)
	}
	if err := f.e.db.CreateDNSZone(ctxA, store.DNSZone{ID: "z-kw", Name: "kanzlei-weber.de", Mode: "provider", State: "ready",
		CreatedBy: "anna", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := f.e.db.CreateBackupRepository(ctxA, store.BackupRepository{ID: "repo-kw", Name: "kw-backup", Kind: "local", Config: "{}",
		CreatedBy: "anna", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/stacks/st-kw", "/schedules/sch-kw", "/jobs/job-kw", "/proxy/routes/r-kw", "/dns/zones/z-kw",
		"/backup-repositories/repo-kw"} {
		if code := f.adminA.do("GET", path, nil, nil); code != 200 {
			t.Errorf("A reads own %s: %d", path, code)
		}
		if code := f.adminB.do("GET", path, nil, nil); code != 404 && code != 403 {
			t.Errorf("B reads %s: %d", path, code)
		}
	}
	for _, path := range []string{"/stacks/st-kw", "/schedules/sch-kw", "/proxy/routes/r-kw", "/dns/zones/z-kw", "/backup-repositories/repo-kw"} {
		if code := f.adminB.do("DELETE", path, nil, nil); code != 404 && code != 403 {
			t.Errorf("B deletes %s: %d", path, code)
		}
	}
	for _, x := range []struct{ path, id string }{{"/schedules", "sch-kw"}, {"/proxy/routes", "r-kw"}, {"/dns/zones", "z-kw"},
		{"/backup-repositories", "repo-kw"}} {
		var list []map[string]any
		f.adminB.do("GET", x.path, nil, &list)
		if slices.ContainsFunc(list, func(m map[string]any) bool { return m["id"] == x.id }) {
			t.Errorf("B lists %s of A", x.path)
		}
	}
	var jobs api.JobPage
	f.adminB.do("GET", "/jobs", nil, &jobs)
	if slices.ContainsFunc(jobs.Items, func(j api.Job) bool { return j.Id == "job-kw" }) {
		t.Error("B lists A's job")
	}
	if code := f.adminB.do("GET", "/environments/"+f.hostA+"/stacks", nil, nil); code != 404 {
		t.Errorf("B lists stacks on A's host: %d", code)
	}
	var tenantOf string
	if err := f.e.db.QueryRowContext(ctx, `SELECT tenant_id FROM stacks WHERE id = 'st-kw'`).Scan(&tenantOf); err != nil || tenantOf != f.a.Id {
		t.Fatalf("stack tenant by trigger: %q %v", tenantOf, err)
	}

	// Service accounts and tokens.
	var sa api.User
	if code := f.adminA.do("POST", "/service-accounts", api.CreateServiceAccountRequest{Name: "svc-backup", Role: auth.RoleViewer}, &sa); code != 201 {
		t.Fatalf("A service account: %d", code)
	}
	var tok api.ApiTokenCreated
	if code := f.adminA.do("POST", "/service-accounts/"+sa.Id+"/tokens", api.CreateTokenRequest{Name: "ci"}, &tok); code != 201 ||
		tok.Token.TenantId == nil || *tok.Token.TenantId != f.a.Id {
		t.Fatalf("A token: %d %+v", code, tok.Token)
	}
	if code := f.adminB.do("GET", "/service-accounts/"+sa.Id, nil, nil); code != 404 {
		t.Fatalf("B reads A's service account: %d", code)
	}
	if code := f.adminB.do("DELETE", "/api-tokens/"+tok.Token.Id, nil, nil); code != 404 {
		t.Fatalf("B revokes A's token: %d", code)
	}
	var toks []api.ApiToken
	f.adminB.do("GET", "/api-tokens", nil, &toks)
	if slices.ContainsFunc(toks, func(x api.ApiToken) bool { return x.Id == tok.Token.Id }) {
		t.Fatal("B lists A's token")
	}
	// The token works in its tenant only.
	bot := f.e.withToken(tok.Secret)
	if ids := envIDs(t, bot); !slices.Equal(ids, []string{f.hostA}) {
		t.Fatalf("token of A sees hosts %v", ids)
	}
	if code := bot.do("GET", "/stacks/st-kw", nil, nil); code != 200 {
		t.Fatalf("token of A reads A's stack: %d", code)
	}
	if code := bot.do("GET", "/environments/"+f.hostB, nil, nil); code != 404 {
		t.Fatalf("token of A reads B's host: %d", code)
	}

	// Approvals (plans).
	var plan api.ApprovalRequest
	if code := f.adminA.do("POST", "/approvals", api.CreateApprovalRequest{Title: "Neustart", Steps: []api.PlanStepInput{{Tool: "container_restart",
		Arguments: &map[string]any{"environmentId": f.hostA, "containerId": "web"}}}}, &plan); code != 201 {
		t.Fatalf("A plan: %d", code)
	}
	if code := f.adminB.do("GET", "/approvals/"+plan.Id, nil, nil); code != 404 {
		t.Fatalf("B reads A's plan: %d", code)
	}
	if code := f.adminB.do("POST", "/approvals/"+plan.Id+"/approve", api.ApprovalDecisionRequest{}, nil); code != 404 {
		t.Fatalf("B approves A's plan: %d", code)
	}
	if code := f.adminB.do("POST", "/approvals", api.CreateApprovalRequest{Title: "x", Steps: []api.PlanStepInput{{Tool: "container_restart",
		Arguments: &map[string]any{"environmentId": f.hostA, "containerId": "web"}}}}, nil); code < 400 {
		t.Fatalf("B plans on A's host: %d", code)
	}

	// Audit: A's events are not in B's log; the platform view filters by tenant.
	var page api.AuditPage
	f.adminB.do("GET", "/audit?limit=500", nil, &page)
	for _, ev := range page.Items {
		if ev.TenantId == nil || *ev.TenantId != f.b.Id {
			t.Fatalf("B sees audit event of another tenant: %+v", ev)
		}
		if ev.ResourceName != nil && (*ev.ResourceName == "kanzlei-team" || *ev.ResourceName == "kw-ops") {
			t.Fatalf("B sees A's audit event %s", ev.Action)
		}
	}
	f.adminA.do("GET", "/audit?action=group.create", nil, &page)
	if len(page.Items) != 1 {
		t.Fatalf("A audit: %+v", page.Items)
	}

	// Tenant management stays with platform administrators.
	var list api.TenantList
	f.adminA.do("GET", "/tenants", nil, &list)
	if len(list.Tenants) != 1 || list.Tenants[0].Id != f.a.Id {
		t.Fatalf("A lists tenants: %+v", list.Tenants)
	}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/tenants", api.TenantInput{Name: "x"}},
		{"GET", "/tenants/" + f.b.Id, nil},
		{"PATCH", "/tenants/" + f.a.Id, api.TenantPatch{Quota: &api.TenantQuota{Hosts: 99}}},
		{"PUT", "/tenants/" + f.a.Id + "/hosts/" + f.hostB, nil},
		// Reading the own IPs is allowed since 0.6.0 (TestTenantReadsOwnAddresses), adding not.
		{"POST", "/tenant-addresses", api.TenantAddressInput{TenantId: f.a.Id, Ip: "203.0.113.21"}},
		{"PUT", "/auth/me/tenant", api.SwitchTenantRequest{TenantId: f.b.Id}},
		{"PUT", "/auth/me/tenant", api.SwitchTenantRequest{TenantId: ""}},
		{"PUT", "/settings/auth", api.AuthSettings{MfaPolicy: api.AuthSettingsMfaPolicyOff}},
		{"POST", "/environments", api.CreateEnvironmentRequest{Name: "own-host"}},
	} {
		if code := f.adminA.do(c.method, c.path, c.body, nil); code != 403 {
			t.Errorf("tenant admin %s %s: %d", c.method, c.path, code)
		}
	}
}

// TestTenantPlatformView covers switching tenants, assigning hosts,
// quotas, suspension and the own addresses.
func TestTenantPlatformView(t *testing.T) {
	f := newTenantFixture(t)
	me := f.admin.me()
	if me.Tenant == nil || !me.Tenant.PlatformAdmin || me.Tenant.ActiveId != store.DefaultTenantID || me.Tenant.Tenants == nil ||
		len(*me.Tenant.Tenants) != 3 {
		t.Fatalf("platform admin: %+v", me.Tenant)
	}
	if ids := envIDs(t, f.admin); !slices.Equal(ids, []string{f.e.envID}) {
		t.Fatalf("default tenant hosts: %v", ids)
	}
	var sw api.Me
	if code := f.admin.do("PUT", "/auth/me/tenant", api.SwitchTenantRequest{TenantId: f.a.Id}, &sw); code != 200 || sw.Tenant.ActiveId != f.a.Id ||
		sw.Tenant.ActiveName != "Kanzlei Weber" {
		t.Fatalf("switch to A: %d %+v", code, sw.Tenant)
	}
	if ids := envIDs(t, f.admin); !slices.Equal(ids, []string{f.hostA}) {
		t.Fatalf("A as platform admin: %v", ids)
	}
	if code := f.admin.do("PUT", "/auth/me/tenant", api.SwitchTenantRequest{TenantId: ""}, &sw); code != 200 || sw.Tenant.ActiveId != "" {
		t.Fatalf("switch to all: %d", code)
	}
	if ids := envIDs(t, f.admin); len(ids) != 3 {
		t.Fatalf("all tenants: %v", ids)
	}

	// Quota: A may have one host; a second is refused with a clear message.
	if code := f.admin.do("PATCH", "/tenants/"+f.a.Id, api.TenantPatch{Quota: &api.TenantQuota{Hosts: 1, Stacks: 1}}, nil); code != 200 {
		t.Fatalf("quota: %d", code)
	}
	var er api.Error
	if code := f.admin.do("PUT", "/tenants/"+f.a.Id+"/hosts/"+f.hostB, nil, &er); code != 409 || er.Code != "quota_exceeded" ||
		er.Message == "" {
		t.Fatalf("over quota: %d %+v", code, er)
	}
	if code := f.adminA.do("POST", "/environments/"+f.hostA+"/stacks", api.CreateStackRequest{Name: "one", Compose: "services: {}\n",
		Adopt: ptr(true)}, nil); code != 201 && code != 409 {
		t.Fatalf("first stack: %d", code)
	}
	if code := f.adminA.do("POST", "/environments/"+f.hostA+"/stacks", api.CreateStackRequest{Name: "two", Compose: "services: {}\n",
		Adopt: ptr(true)}, &er); code != 409 || er.Code != "quota_exceeded" {
		t.Fatalf("stack over quota: %d %+v", code, er)
	}
	// The server's own engine cannot leave the default tenant.
	if code := f.admin.do("PUT", "/tenants/"+f.b.Id+"/hosts/"+f.e.envID, nil, &er); code != 409 || er.Code != "server_engine" {
		t.Fatalf("assign server engine: %d %+v", code, er)
	}
	// Moving A's host to B: A loses it, B gets it, bindings on it are gone.
	f.e.bind(f.admin, api.SubjectTypeUser, f.userAID, auth.RoleViewer, f.hostA)
	var th api.TenantHost
	if code := f.admin.do("PUT", "/tenants/"+f.b.Id+"/hosts/"+f.hostA, nil, &th); code != 200 || th.TenantId != f.b.Id {
		t.Fatalf("move host: %d %+v", code, th)
	}
	if ids := envIDs(t, f.adminA); len(ids) != 0 {
		t.Fatalf("A after the move: %v", ids)
	}
	if ids := envIDs(t, f.adminB); len(ids) != 2 {
		t.Fatalf("B after the move: %v", ids)
	}
	var left []api.RoleBinding
	f.admin.do("GET", "/role-bindings?environmentId="+f.hostA, nil, &left)
	if len(left) != 0 {
		t.Fatalf("bindings on the moved host: %+v", left)
	}
	var page api.AuditPage
	f.admin.do("GET", "/audit?action=tenant.host&tenantId="+f.b.Id, nil, &page)
	if len(page.Items) == 0 || page.Items[0].Action != "tenant.host.assign" {
		t.Fatalf("assign audit: %+v", page.Items)
	}

	// Suspended: the tenant's people are refused, the platform admin is not.
	if code := f.admin.do("PATCH", "/tenants/"+f.b.Id, api.TenantPatch{Status: ptr(api.TenantPatchStatusSuspended)}, nil); code != 200 {
		t.Fatalf("suspend: %d", code)
	}
	if code := f.adminB.do("GET", "/environments", nil, &er); code != 403 || er.Code != "tenant_suspended" {
		t.Fatalf("suspended tenant: %d %+v", code, er)
	}
	if code := f.admin.do("DELETE", "/tenants/"+f.b.Id, nil, &er); code != 409 || er.Code != "tenant_not_empty" {
		t.Fatalf("delete non-empty: %d %+v", code, er)
	}

	// Own addresses: checked against the server's interfaces.
	var a1, a2 api.TenantAddress
	if code := f.admin.do("POST", "/tenant-addresses", api.TenantAddressInput{TenantId: f.a.Id, Ip: "203.0.113.21"}, &a1); code != 201 ||
		a1.CheckStatus != api.TenantAddressCheckStatusOk || a1.Family != api.TenantAddressFamilyIpv4 || deref(a1.Interface) != "ens3" {
		t.Fatalf("address ok: %d %+v", code, a1)
	}
	if code := f.admin.do("POST", "/tenant-addresses", api.TenantAddressInput{TenantId: f.a.Id, Ip: "2001:db8:10::22"}, &a2); code != 201 ||
		a2.CheckStatus != api.TenantAddressCheckStatusMissing {
		t.Fatalf("address missing: %d %+v", code, a2)
	}
	if code := f.admin.do("POST", "/tenant-addresses", api.TenantAddressInput{TenantId: f.b.Id, Ip: "203.0.113.21"}, nil); code != 409 {
		t.Fatalf("address twice: %d", code)
	}
	if code := f.admin.do("POST", "/tenant-addresses", api.TenantAddressInput{TenantId: f.a.Id, Ip: "127.0.0.1"}, nil); code != 400 {
		t.Fatalf("loopback: %d", code)
	}
	var al api.TenantAddressList
	if code := f.admin.do("POST", "/tenant-addresses/check", nil, &al); code != 200 || len(al.Addresses) != 2 || len(al.Server) != 3 ||
		!al.Server[0].Primary || al.Server[1].Primary {
		t.Fatalf("check: %d %+v", code, al)
	}
	var detail api.TenantDetail
	if code := f.admin.do("GET", "/tenants/"+f.a.Id, nil, &detail); code != 200 || len(detail.Addresses) != 2 || len(detail.Users) != 1 ||
		!detail.Users[0].Admin {
		t.Fatalf("detail: %d %+v", code, detail)
	}
	if code := f.admin.do("DELETE", "/tenant-addresses/"+a2.Id, nil, nil); code != 204 {
		t.Fatalf("delete address: %d", code)
	}

	// Users of a tenant: platform administrators manage them from "Alle
	// Mandanten" through /users/{id}; tenant administrators of another
	// tenant still do not find them.
	var extra api.User
	if code := f.admin.do("POST", "/tenants/"+f.a.Id+"/users", api.CreateUserRequest{Username: ptr("praktikant"), Password: ptr("user password 12"),
		Role: auth.RoleViewer}, &extra); code != 201 {
		t.Fatalf("extra user: %d", code)
	}
	if code := f.adminB.do("PATCH", "/users/"+extra.Id, api.UpdateUserRequest{Disabled: ptr(true)}, nil); code != 404 && code != 403 {
		t.Fatalf("other tenant admin changes user: %d", code)
	}
	var got api.User
	if code := f.admin.do("GET", "/users/"+extra.Id, nil, &got); code != 200 || got.Username != "praktikant" {
		t.Fatalf("platform admin reads user of A: %d %+v", code, got)
	}
	if code := f.admin.do("PATCH", "/users/"+extra.Id, api.UpdateUserRequest{Disabled: ptr(true)}, &got); code != 200 || !got.Disabled {
		t.Fatalf("platform admin disables user of A: %d %+v", code, got)
	}
	if code := f.admin.do("DELETE", "/users/"+extra.Id, nil, nil); code != 204 {
		t.Fatalf("platform admin deletes user of A: %d", code)
	}
	f.admin.do("GET", "/audit?action=user.delete&tenantId="+f.a.Id, nil, &page)
	if len(page.Items) == 0 || page.Items[0].ResourceName == nil || *page.Items[0].ResourceName != "praktikant" {
		t.Fatalf("delete audit in A: %+v", page.Items)
	}
	if code := f.adminA.do("GET", "/users/"+f.userBID, nil, nil); code != 404 {
		t.Fatalf("tenant admin reads user of B: %d", code)
	}
}

// TestTenantLicense checks the licence limits through LicenseLimits.
func TestTenantLicense(t *testing.T) {
	e := newEnvWith(t, func(o *Options) {
		o.License = LicenseOptions{Limits: fakeLicense{limits: map[string]int{"max_tenants": 2}}, NoLoop: true}
	})
	admin := e.admin()
	if code := admin.do("POST", "/tenants", api.TenantInput{Name: "Eins"}, nil); code != 201 {
		t.Fatalf("first tenant: %d", code)
	}
	var er api.Error
	if code := admin.do("POST", "/tenants", api.TenantInput{Name: "Zwei"}, &er); code != 409 || er.Code != "tenant_limit" {
		t.Fatalf("second tenant: %d %+v", code, er)
	}
	// The tenant page shows the refused attempt as such, not as done work.
	var dt api.TenantDetail
	admin.do("GET", "/tenants/"+store.DefaultTenantID, nil, &dt)
	found := map[string]api.TenantAuditEntry{}
	for _, a := range dt.Audit {
		if a.Action == "tenant.create" {
			found[deref(a.ResourceName)] = a
		}
	}
	if a := found["Zwei"]; a.Outcome == nil || *a.Outcome != api.TenantAuditEntryOutcomeDenied || deref(a.Reason) != "tenant_limit" {
		t.Fatalf("refused attempt in the audit box: %+v", dt.Audit)
	}
	for _, a := range dt.Audit {
		if a.Action == "auth.setup" && (a.Outcome == nil || *a.Outcome != api.TenantAuditEntryOutcomeSuccess || a.Reason != nil) {
			t.Fatalf("successful entry: %+v", a)
		}
	}
	var list api.TenantList
	admin.do("GET", "/tenants", nil, &list)
	if list.Limits.MaxTenants != 2 || list.Limits.TenantIps || list.Limits.FourEyes {
		t.Fatalf("limits: %+v", list.Limits)
	}
	if code := admin.do("POST", "/tenant-addresses", api.TenantAddressInput{TenantId: list.Tenants[1].Id, Ip: "203.0.113.9"}, &er); code != 403 ||
		er.Code != "tenant_ips_not_licensed" {
		t.Fatalf("address without licence: %d %+v", code, er)
	}
	if code := admin.do("PUT", "/approval-rules/deploy", api.ApprovalRuleInput{Enabled: true}, &er); code != 403 || er.Code != "four_eyes_not_licensed" {
		t.Fatalf("four eyes without licence: %d %+v", code, er)
	}
}

type fakeLicense struct {
	limits map[string]int
	has    map[string]bool
}

func (l fakeLicense) Limit(k string) int {
	if v, ok := l.limits[k]; ok {
		return v
	}
	return -1
}
func (l fakeLicense) Has(k string) bool { return l.has[k] }

// TestFourEyesRules covers the rules: off by default, deploy and restore
// filed as requests, only flagged people approve and never their own request.
func TestFourEyesRules(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	var rl api.ApprovalRuleList
	if code := admin.do("GET", "/approval-rules", nil, &rl); code != 200 || len(rl.Rules) != 5 || !rl.Licensed {
		t.Fatalf("rules: %d %+v", code, rl)
	}
	for _, r := range rl.Rules {
		if r.Enabled {
			t.Fatalf("rule %s on by default", r.Rule)
		}
	}
	ctx := context.Background()
	now := time.Now().UTC()
	if err := e.db.CreateStack(ctx, store.Stack{ID: "st-web", EnvironmentID: e.envID, Name: "web", CreatedAt: now, CreatedBy: "admin",
		DraftCompose: "services: {}\n"}); err != nil {
		t.Fatal(err)
	}
	op := e.userWithRole(admin, "lea", auth.RoleOperator)
	jonas := e.userWithRole(admin, "jonas", auth.RoleOperator)
	if code := op.do("PUT", "/approval-rules/deploy", api.ApprovalRuleInput{Enabled: true}, nil); code != 403 {
		t.Fatalf("operator switches a rule: %d", code)
	}
	if code := admin.do("PUT", "/approval-rules/deploy", api.ApprovalRuleInput{Enabled: true, Tags: &[]string{"env=prod"}}, nil); code != 200 {
		t.Fatalf("deploy rule: %d", code)
	}
	// The host has no tag env=prod: deploys go through directly.
	var er api.Error
	if code := op.do("POST", "/stacks/st-web/deploy", api.DeployRequest{}, &er); er.Code == "four_eyes_required" {
		t.Fatalf("deploy without tag: %d %+v", code, er)
	}
	loc := ""
	if code := admin.do("PATCH", "/environments/"+e.envID, api.UpdateEnvironmentRequest{Location: &loc, Labels: &[]string{"env=prod"}}, nil); code != 200 {
		t.Fatalf("label: %d", code)
	}
	if code := op.do("POST", "/stacks/st-web/deploy", api.DeployRequest{Comment: ptr("Release 22")}, &er); code != 409 || er.Code != "four_eyes_required" {
		t.Fatalf("deploy on env=prod: %d %+v", code, er)
	}
	var pending []api.ApprovalRequest
	admin.do("GET", "/approvals?status=pending", nil, &pending)
	if len(pending) != 1 || pending[0].FourEyes == nil || !*pending[0].FourEyes || deref(pending[0].Rule) != "deploy" ||
		pending[0].Steps[0].Tool != toolFourEyesDeploy {
		t.Fatalf("request: %+v", pending)
	}
	id := pending[0].Id
	// Nobody approves their own request, and only flagged people approve.
	if st, code := errCode(t, op, "POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{}); st != 403 || code != "own_request" {
		t.Fatalf("own request: %d %s", st, code)
	}
	if st, code := errCode(t, jonas, "POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{}); st != 403 || code != "not_approver" {
		t.Fatalf("not flagged: %d %s", st, code)
	}
	if code := op.do("PATCH", "/users/"+userID(t, admin, "jonas"), api.UpdateUserRequest{CanApprove: ptr(true)}, nil); code != 403 {
		t.Fatalf("operator sets the flag: %d", code)
	}
	if code := admin.do("PATCH", "/users/"+userID(t, admin, "jonas"), api.UpdateUserRequest{CanApprove: ptr(true)}, nil); code != 200 {
		t.Fatalf("admin sets the flag: %d", code)
	}
	admin.do("GET", "/approval-rules", nil, &rl)
	if len(rl.Approvers) != 1 || rl.Approvers[0].Username != "jonas" {
		t.Fatalf("approvers: %+v", rl.Approvers)
	}
	jonas = e.client()
	jonas.do("POST", "/auth/login", api.LoginRequest{Username: ptr("jonas"), Password: "user password 12"}, nil)
	var a api.ApprovalRequest
	if code := jonas.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{}, &a); code != 200 {
		t.Fatalf("flagged approves: %d", code)
	}
	var decisions []api.UserApprovalDecision
	if code := admin.do("GET", "/users/"+userID(t, admin, "jonas")+"/approvals", nil, &decisions); code != 200 || len(decisions) != 1 ||
		decisions[0].Decision != api.UserApprovalDecisionDecisionApprove {
		t.Fatalf("decisions: %d %+v", code, decisions)
	}

	// Host terminal: the internal tool is always a four-eyes request.
	if code := admin.do("PUT", "/approval-rules/host_terminal", api.ApprovalRuleInput{Enabled: true}, nil); code != 200 {
		t.Fatalf("terminal rule: %d", code)
	}
	p := &principal{User: store.User{ID: userID(t, admin, "lea")}, Grants: auth.ComputeGrants(auth.RoleSet{}, "", nil)}
	if err := e.h.hostTerminalAllowed(store.WithTenant(ctx, store.DefaultTenantID), p, e.envID); err == nil {
		t.Fatal("terminal without grant allowed")
	}
	if err := e.db.CreateApprovalGrant(ctx, store.ApprovalGrant{ID: "g1", UserID: p.User.ID, Area: store.RuleHostTerminal, EnvironmentID: e.envID,
		CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := e.h.hostTerminalAllowed(store.WithTenant(ctx, store.DefaultTenantID), p, e.envID); err != nil {
		t.Fatalf("terminal with grant: %v", err)
	}
}

// TestTenantAssistant checks that the assistant stays in the tenant of its
// token (MCP and its tools).
func TestTenantAssistant(t *testing.T) {
	f := newTenantFixture(t)
	var sa api.User
	if code := f.adminA.do("POST", "/service-accounts", api.CreateServiceAccountRequest{Name: "kw-assistant", Role: auth.RoleAssistant}, &sa); code != 201 {
		t.Fatalf("assistant account: %d", code)
	}
	var tok api.ApiTokenCreated
	if code := f.adminA.do("POST", "/service-accounts/"+sa.Id+"/tokens", api.CreateTokenRequest{Name: "mcp"}, &tok); code != 201 {
		t.Fatalf("token: %d", code)
	}
	res := f.e.mcpTool(tok.Secret, "list_environments", map[string]any{})
	text := res.Content[0].Text
	if !strings.Contains(text, f.hostA) || strings.Contains(text, f.hostB) || strings.Contains(text, f.e.envID) {
		t.Fatalf("assistant of A sees: %s", text)
	}
	res = f.e.mcpTool(tok.Secret, "tenant_list", map[string]any{})
	if strings.Contains(res.Content[0].Text, f.b.Id) || !strings.Contains(res.Content[0].Text, f.a.Id) {
		t.Fatalf("tenant_list of A's assistant: %s", res.Content[0].Text)
	}
	// A plan on B's host is refused already when it is proposed.
	code, r := f.e.mcpCall(tok.Secret, "tools/call", map[string]any{"name": "container_restart",
		"arguments": map[string]any{"environmentId": f.hostB, "containerId": "web"}}, 9)
	var out toolCallResult
	_ = json.Unmarshal(r.Result, &out)
	if code != 200 || !out.IsError {
		t.Fatalf("plan on B's host: %d %s", code, r.Result)
	}
}

// TestFourEyesGitAndActions: with the deploy rule, applying Git, automatic
// Git deploys and stack actions become four-eyes requests.
func TestFourEyesGitAndActions(t *testing.T) {
	e := newGitEnv(t)
	admin := e.admin()
	ctx := context.Background()
	now := time.Now().UTC()
	if err := e.db.CreateStack(ctx, store.Stack{ID: "st-git", EnvironmentID: e.envID, Name: "c10-fe-git", CreatedAt: now, CreatedBy: "admin",
		DraftCompose: "services: {}\n"}); err != nil {
		t.Fatal(err)
	}
	repo := newTestRepo(t)
	c1 := repo.commit("first", map[string]string{"compose.yaml": "services:\n  app:\n    image: busybox:1.37\n"})
	if code := admin.do("PUT", "/stacks/st-git/git", api.PutStackGitRequest{RepoUrl: repo.url()}, nil); code != 200 {
		t.Fatalf("connect: %d", code)
	}
	if code := admin.do("PUT", "/approval-rules/deploy", api.ApprovalRuleInput{Enabled: true}, nil); code != 200 {
		t.Fatalf("rule: %d", code)
	}
	pending := func() []api.ApprovalRequest {
		var list []api.ApprovalRequest
		admin.do("GET", "/approvals?status=pending", nil, &list)
		return list
	}
	var er api.Error
	if code := admin.do("POST", "/stacks/st-git/git/apply", api.GitApplyRequest{}, &er); code != 409 || er.Code != "four_eyes_required" {
		t.Fatalf("apply: %d %+v", code, er)
	}
	list := pending()
	if len(list) != 1 || !deref(list[0].FourEyes) || list[0].Steps[0].Tool != toolFourEyesDeploy ||
		list[0].Steps[0].Arguments["gitCommit"] != c1 {
		t.Fatalf("apply request: %+v", list)
	}
	for _, action := range []string{"stop", "restart", "down"} {
		if code := admin.do("POST", "/stacks/st-git/actions/"+action, api.StackActionRequest{}, &er); code != 409 || er.Code != "four_eyes_required" {
			t.Fatalf("%s: %d %+v", action, code, er)
		}
	}
	if list = pending(); len(list) != 4 || list[0].Steps[0].Tool != toolFourEyesAction || deref(list[0].Rule) != "deploy" {
		t.Fatalf("action requests: %+v", list)
	}
	// Automatic deploy (polling/webhook): a request instead of a deploy, filed once.
	if code := admin.do("PUT", "/stacks/st-git/git", api.PutStackGitRequest{RepoUrl: repo.url(), AutoDeploy: ptr(true)}, nil); code != 200 {
		t.Fatalf("auto deploy: %d", code)
	}
	c2 := repo.commit("second", map[string]string{"compose.yaml": "services:\n  app:\n    image: busybox:1.36\n"})
	for range 2 {
		e.h.gitAutomatic(ctx, "st-git", "poll")
	}
	var auto []api.ApprovalRequest
	for _, a := range pending() {
		if strings.HasPrefix(a.Title, "Git-Deploy c10-fe-git ("+c2[:12]) {
			auto = append(auto, a)
		}
	}
	if len(auto) != 1 || auto[0].RequestedBy != "admin" || !deref(auto[0].FourEyes) {
		t.Fatalf("automatic request: %+v", auto)
	}
	if s, _ := e.db.GetStack(ctx, "st-git"); s.ActiveRevision != nil {
		t.Fatal("deployed without four eyes")
	}
}

// TestLicenceLapseKeepsData: without the features nothing is deleted;
// rules that are on keep applying, only new tenants, IPs and switching on
// are refused.
func TestLicenceLapseKeepsData(t *testing.T) {
	lic := &switchLicense{fixed: map[string]int{"max_tenants": -1, "tenant_ips": 1, "four_eyes": 1}}
	e := newEnvWith(t, func(o *Options) { o.License = LicenseOptions{Limits: lic, NoLoop: true} })
	admin := e.admin()
	var tn api.Tenant
	if code := admin.do("POST", "/tenants", api.TenantInput{Name: "Kanzlei"}, &tn); code != 201 {
		t.Fatalf("tenant: %d", code)
	}
	if code := admin.do("POST", "/tenant-addresses", api.TenantAddressInput{TenantId: tn.Id, Ip: "203.0.113.21"}, nil); code != 201 {
		t.Fatalf("address: %d", code)
	}
	if code := admin.do("PUT", "/approval-rules/deploy", api.ApprovalRuleInput{Enabled: true}, nil); code != 200 {
		t.Fatalf("rule: %d", code)
	}
	lic.set(map[string]int{"max_tenants": 1})
	var list api.TenantList
	admin.do("GET", "/tenants", nil, &list)
	if len(list.Tenants) != 2 || len(list.Tenants[0].Addresses) != 1 {
		t.Fatalf("data after lapse: %+v", list.Tenants)
	}
	var er api.Error
	for _, c := range []struct {
		path, code string
		body       any
	}{
		{"/tenants", "tenant_limit", api.TenantInput{Name: "Neu"}},
		{"/tenant-addresses", "tenant_ips_not_licensed", api.TenantAddressInput{TenantId: tn.Id, Ip: "203.0.113.22"}},
	} {
		if code := admin.do("POST", c.path, c.body, &er); code < 400 || er.Code != c.code {
			t.Fatalf("%s after lapse: %d %+v", c.path, code, er)
		}
	}
	if code := admin.do("PUT", "/approval-rules/backup_restore", api.ApprovalRuleInput{Enabled: true}, &er); code != 403 {
		t.Fatalf("switch on after lapse: %d", code)
	}
	var rl api.ApprovalRuleList
	admin.do("GET", "/approval-rules", nil, &rl)
	if rl.Licensed || !rl.Rules[1].Enabled {
		t.Fatalf("rules after lapse: %+v", rl)
	}
	if _, on := e.h.fourEyesRule(store.WithTenant(context.Background(), store.DefaultTenantID), store.RuleDeploy, e.envID); !on {
		t.Fatal("deploy rule stopped applying after the lapse")
	}
}

type switchLicense struct {
	mu    sync.Mutex
	fixed map[string]int
}

func (l *switchLicense) set(m map[string]int) { l.mu.Lock(); l.fixed = m; l.mu.Unlock() }
func (l *switchLicense) Limit(k string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if v, ok := l.fixed[k]; ok {
		return v
	}
	return 0
}
func (l *switchLicense) Has(k string) bool { return l.Limit(k) != 0 }
