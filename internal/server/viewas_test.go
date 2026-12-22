package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// viewFixture is the tenant fixture with a plain user (lena, viewer) in tenant A.
type viewFixture struct {
	*tenantFixture
	lena   *cl
	lenaID string
}

func newViewFixture(t *testing.T) *viewFixture {
	t.Helper()
	f := &viewFixture{tenantFixture: newTenantFixture(t)}
	var u api.User
	if code := f.admin.do("POST", "/tenants/"+f.a.Id+"/users", api.CreateUserRequest{Username: ptr("lena"), DisplayName: ptr("Lena Fischer"),
		Password: ptr("user password 12"), Role: auth.RoleViewer}, &u); code != 201 {
		t.Fatalf("create lena: %d", code)
	}
	f.lenaID = u.Id
	f.lena = f.e.client()
	if code := f.lena.do("POST", "/auth/login", api.LoginRequest{Username: ptr("lena"), Password: "user password 12"}, nil); code != 200 {
		t.Fatalf("login lena: %d", code)
	}
	return f
}

func (f *viewFixture) startUserView(t *testing.T, mode api.ViewSessionStartMode, password string) api.ViewSession {
	t.Helper()
	var v api.ViewSession
	body := api.ViewSessionStart{Kind: api.ViewSessionStartKindUser, TenantId: f.a.Id, UserId: ptr(f.lenaID),
		Reason: "Ticket #2318: Lena sieht die Backups nicht", Minutes: 30, Mode: mode}
	if password != "" {
		body.Password = ptr(password)
	}
	if code := f.admin.do("POST", "/view-sessions", body, &v); code != 201 {
		t.Fatalf("start view: %d", code)
	}
	return v
}

func auditActions(t *testing.T, c *cl, query string) []api.AuditEvent {
	t.Helper()
	var page api.AuditPage
	if code := c.do("GET", "/audit?limit=200"+query, nil, &page); code != 200 {
		t.Fatalf("audit: %d", code)
	}
	return page.Items
}

func hasAction(items []api.AuditEvent, action string) *api.AuditEvent {
	for i := range items {
		if items[i].Action == action {
			return &items[i]
		}
	}
	return nil
}

// TestViewAsUserReadOnly: the operator sees the installation as Lena, with
// her permissions, refuses every change and is audited in both logs.
func TestViewAsUserReadOnly(t *testing.T) {
	f := newViewFixture(t)
	v := f.startUserView(t, api.ViewSessionStartModeRead, "")
	if v.Kind != api.ViewSessionKindUser || v.TargetName != "Lena Fischer" || v.TenantName != "Kanzlei Weber" || v.Mode != api.ViewSessionModeRead {
		t.Fatalf("view: %+v", v)
	}
	if v.Notified == nil || !slices.Contains(*v.Notified, "Lena Fischer") || !slices.Contains(*v.Notified, "anna") {
		t.Fatalf("notified: %+v", v.Notified)
	}

	// The operator's session now is Lena's view: her identity and permissions, her tenant.
	var me api.Me
	if code := f.admin.do("GET", "/auth/me", nil, &me); code != 200 {
		t.Fatalf("me: %d", code)
	}
	if me.View == nil || me.View.Id != v.Id || me.User.Id != f.lenaID || me.Tenant == nil || me.Tenant.ActiveId != f.a.Id || me.Tenant.PlatformAdmin {
		t.Fatalf("me in view: %+v %+v", me.User, me.Tenant)
	}
	var lenaMe api.Me
	f.lena.do("GET", "/auth/me", nil, &lenaMe)
	if !slices.Equal(me.Permissions, lenaMe.Permissions) {
		t.Fatalf("view permissions %v, Lena's %v", me.Permissions, lenaMe.Permissions)
	}
	if ids := envIDs(t, f.admin); !slices.Equal(ids, []string{f.hostA}) {
		t.Fatalf("hosts in the view: %v", ids)
	}
	// Tenants of others and the server do not exist in the view.
	if code := f.admin.do("GET", "/tenants/"+f.b.Id, nil, nil); code != 403 {
		t.Fatalf("tenant detail in view: %d", code)
	}

	// Every operation that changes something is refused before it reaches a handler.
	allowed := map[string]bool{"POST /auth/logout": true, "DELETE /view-sessions/current": true,
		"POST /view-sessions/current/extend": true, "POST /view-sessions/current/events": true}
	n := 0
	for _, op := range apiOperations() {
		if op.Method == "GET" || allowed[op.Method+" "+op.Path] {
			continue
		}
		path := strings.NewReplacer("{envId}", f.hostA, "{tenantId}", f.a.Id).Replace(op.Path)
		for strings.Contains(path, "{") {
			i := strings.Index(path, "{")
			j := strings.Index(path[i:], "}")
			path = path[:i] + "x" + path[i+j+1:]
		}
		code, _, body := f.admin.raw(op.Method, path, "application/json", strings.NewReader("{}"), nil)
		if c := apiCode(body); code != 403 || (c != "view_read_only" && c != "view_blocked") {
			t.Fatalf("%s %s in a read-only view: %d %s", op.Method, path, code, body)
		}
		n++
	}
	if n < 250 {
		t.Fatalf("only %d operations checked", n)
	}
	// Routes outside the generated API: uploads, terminals, shells, downloads.
	for _, x := range []struct{ method, path string }{
		{"POST", "/environments/" + f.hostA + "/containers/c1/files/upload"},
		{"GET", "/environments/" + f.hostA + "/containers/c1/files/download?path=/etc/hosts"},
		{"GET", "/environments/" + f.hostA + "/volumes/v1/files/download?path=/x"},
		{"GET", "/environments/" + f.hostA + "/containers/c1/exec"},
		{"GET", "/environments/" + f.hostA + "/host-shell"},
		{"GET", "/environments/" + f.hostA + "/kubernetes/pods/ns/p/exec"},
	} {
		code, _, body := f.admin.raw(x.method, x.path, "", nil, nil)
		if code != 403 || apiCode(body) != "view_read_only" {
			t.Fatalf("%s %s: %d %s", x.method, x.path, code, body)
		}
	}
	// Reading works.
	for _, p := range []string{"/environments/" + f.hostA + "/stacks", "/environments", "/view-sessions/current"} {
		if code := f.admin.do("GET", p, nil, nil); code != 200 {
			t.Fatalf("GET %s in view: %d", p, code)
		}
	}
	// No second view from within a view, no assistant, no own account.
	for _, x := range []struct{ method, path string }{{"GET", "/assistant/conversations"}, {"GET", "/auth/sessions"}, {"GET", "/view-sessions"}} {
		if code, _, body := f.admin.raw(x.method, x.path, "", nil, nil); code != 403 || apiCode(body) != "view_blocked" {
			t.Fatalf("%s %s: %d %s", x.method, x.path, code, body)
		}
	}
	// A page view is recorded.
	if code := f.admin.do("POST", "/view-sessions/current/events", api.ViewEvent{Kind: api.ViewEventKindPage, Path: "/backups"}, nil); code != 204 {
		t.Fatalf("event: %d", code)
	}

	// The audit: in the tenant's log (as its administrator sees it) and in the server log.
	if code := f.admin.do("DELETE", "/view-sessions/current", nil, nil); code != 204 {
		t.Fatalf("end: %d", code)
	}
	var back api.Me
	if code := f.admin.do("GET", "/auth/me", nil, &back); code != 200 || back.View != nil || back.User.Username != "admin" {
		t.Fatalf("back to the own view: %+v", back)
	}
	var tenantLog []api.AuditEvent
	for _, a := range []string{"viewas.start", "viewas.page", "viewas.blocked", "viewas.end"} {
		tenantLog = append(tenantLog, auditActions(t, f.adminA, "&action="+a)...)
		ev := hasAction(tenantLog, a)
		if ev == nil {
			t.Fatalf("tenant log misses %s: %+v", a, tenantLog)
		}
		if ev.ActorName != "admin" {
			t.Fatalf("%s attributed to %q", a, ev.ActorName)
		}
	}
	page := hasAction(tenantLog, "viewas.page")
	if va, _ := (*page.Details)["viewAs"].(map[string]any); va["for"] != "Lena Fischer" || va["mode"] != "read" {
		t.Fatalf("page event: %+v", page.Details)
	}
	serverLog := append(auditActions(t, f.admin, "&action=viewas.start&scope=server"), auditActions(t, f.admin, "&action=viewas.blocked&scope=server")...)
	if hasAction(serverLog, "viewas.start") == nil || hasAction(serverLog, "viewas.blocked") == nil {
		t.Fatalf("server log: %+v", serverLog)
	}
	if ev := hasAction(serverLog, "viewas.start"); ev.TenantId == nil || *ev.TenantId != f.a.Id ||
		(*ev.Details)["reason"] != "Ticket #2318: Lena sieht die Backups nicht" {
		t.Fatalf("start event: %+v", ev)
	}

	// Lena and the tenant's administrator got a notice; it shows the end.
	for _, c := range []*cl{f.lena, f.adminA} {
		var ns []api.UserNotice
		if code := c.do("GET", "/auth/me/notices", nil, &ns); code != 200 || len(ns) != 1 || ns[0].Kind != api.UserNoticeKindViewas {
			t.Fatalf("notices: %d %+v", code, ns)
		}
		if ns[0].Data["endedAt"] == nil || ns[0].Data["mode"] != "read" {
			t.Fatalf("notice data: %+v", ns[0].Data)
		}
	}
	if code := f.lena.do("POST", "/auth/me/notices/read", nil, nil); code != 204 {
		t.Fatalf("read: %d", code)
	}
}

// TestViewAsPermissionsNeverMoreThanOperator: a permission the target holds
// but the operator does not (here host:shell on a host) is not in the view.
func TestViewAsPermissionsNeverMoreThanOperator(t *testing.T) {
	f := newViewFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := f.e.db.CreateRole(ctx, store.RoleDef{Name: "shell", Permissions: []string{auth.PermHostShell}, CreatedAt: now, UpdatedAt: now,
		TenantID: f.a.Id}); err != nil {
		t.Fatal(err)
	}
	if err := f.e.db.CreateBinding(ctx, store.RoleBinding{ID: uuid.NewString(), SubjectType: store.SubjectUser, SubjectID: f.lenaID,
		Role: "shell", EnvironmentID: f.hostA, CreatedAt: now, CreatedBy: "test"}); err != nil {
		t.Fatal(err)
	}
	var lenaMe api.Me
	f.lena.do("GET", "/auth/me", nil, &lenaMe)
	if lenaMe.EnvironmentPermissions == nil || !slices.Contains((*lenaMe.EnvironmentPermissions)[f.hostA], auth.PermHostShell) {
		t.Fatalf("Lena's own permissions: %+v", lenaMe.EnvironmentPermissions)
	}
	f.startUserView(t, api.ViewSessionStartModeWrite, "admin password 1")
	var me api.Me
	f.admin.do("GET", "/auth/me", nil, &me)
	if me.EnvironmentPermissions != nil && slices.Contains((*me.EnvironmentPermissions)[f.hostA], auth.PermHostShell) {
		t.Fatalf("the view holds host:shell the operator does not have: %+v", me.EnvironmentPermissions)
	}

	// Unit level: platform permissions never survive in a view.
	g := auth.ComputeGrants(auth.RoleSet{"a": {Permissions: auth.AdministratorPermissions()}}, "a", nil)
	g = g.Intersect(g).ForView()
	for _, p := range []string{auth.PermTenantManage, auth.PermSupportViewAs, auth.PermSettingsManage, auth.PermSystemUpdate} {
		if g.Has(p) {
			t.Fatalf("view keeps %s", p)
		}
	}
	if g.PlatformAdmin() || g.RequireMFA || !g.Has(auth.PermUserManage) {
		t.Fatalf("view grants: %+v", g.Global())
	}
}

// TestViewAsWriteMode: "Ändern erlauben" needs a confirmation, runs with
// the target's permissions and is audited with both names.
func TestViewAsWriteMode(t *testing.T) {
	f := newViewFixture(t)
	body := api.ViewSessionStart{Kind: api.ViewSessionStartKindTenant, TenantId: f.a.Id, Reason: "Einrichtung", Minutes: 15,
		Mode: api.ViewSessionStartModeWrite}
	if st, code := errCode(t, f.admin, "POST", "/view-sessions", body); st != 403 || code != "password_required" {
		t.Fatalf("without confirmation: %d %s", st, code)
	}
	body.Password = ptr("wrong password!")
	if st, code := errCode(t, f.admin, "POST", "/view-sessions", body); st != 400 || code != "invalid_password" {
		t.Fatalf("wrong password: %d %s", st, code)
	}
	body.Password = ptr("admin password 1")
	var v api.ViewSession
	if code := f.admin.do("POST", "/view-sessions", body, &v); code != 201 || v.ConfirmedAt == nil || v.TargetName != "Kanzlei Weber" {
		t.Fatalf("start: %d %+v", code, v)
	}
	// As the tenant's administrators: users of the tenant, nothing of the platform.
	var u api.User
	if code := f.admin.do("POST", "/users", api.CreateUserRequest{Username: ptr("sabine"), Password: ptr("user password 12"), Role: auth.RoleViewer}, &u); code != 201 {
		t.Fatalf("create user in view: %d", code)
	}
	if su, err := f.e.db.GetUser(context.Background(), u.Id); err != nil || su.TenantID != f.a.Id {
		t.Fatalf("user created in view: %+v %v", su, err)
	}
	if code := f.admin.do("POST", "/tenants", api.TenantInput{Name: "Neu"}, nil); code != 403 {
		t.Fatalf("platform action in view: %d", code)
	}
	ev := hasAction(auditActions(t, f.adminA, "&action=user.create"), "user.create")
	if ev == nil || ev.ActorName != "admin" {
		t.Fatalf("user.create: %+v", ev)
	}
	if va, _ := (*ev.Details)["viewAs"].(map[string]any); va["kind"] != "tenant" || va["mode"] != "write" {
		t.Fatalf("attribution: %+v", ev.Details)
	}
	// Secrets and decisions in someone else's name stay closed even here.
	if code, _, b := f.admin.raw("POST", "/stacks/x/secrets/y/reveal", "application/json", strings.NewReader("{}"), nil); code != 403 ||
		apiCode(b) != "view_blocked" {
		t.Fatalf("reveal: %d %s", code, b)
	}
	if code, _, b := f.admin.raw("POST", "/support/bundle", "application/json", strings.NewReader("{}"), nil); code != 403 ||
		apiCode(b) != "view_blocked" {
		t.Fatalf("bundle: %d %s", code, b)
	}
}

// TestViewAsRules: who may, reasons, durations, changes switch, tokens.
func TestViewAsRules(t *testing.T) {
	f := newViewFixture(t)
	var rules api.SupportAccessRules
	if code := f.admin.do("GET", "/support-access", nil, &rules); code != 200 || rules.MaxMinutes != 60 || !rules.ReasonRequired ||
		!rules.AllowChanges || !rules.NotifyUser || !rules.NotifyAdmins || rules.ProvidersMay {
		t.Fatalf("default rules: %d %+v", code, rules)
	}
	start := api.ViewSessionStart{Kind: api.ViewSessionStartKindUser, TenantId: f.a.Id, UserId: ptr(f.lenaID), Minutes: 30,
		Mode: api.ViewSessionStartModeRead}
	if st, code := errCode(t, f.admin, "POST", "/view-sessions", start); st != 400 || code != "reason_required" {
		t.Fatalf("no reason: %d %s", st, code)
	}
	start.Reason = "Ticket"
	start.Minutes = 240
	if st, _ := errCode(t, f.admin, "POST", "/view-sessions", start); st != 400 {
		t.Fatalf("too long: %d", st)
	}
	rules.AllowChanges, rules.MaxMinutes = false, 240
	if code := f.admin.do("PUT", "/support-access", rules, &rules); code != 200 {
		t.Fatalf("save rules: %d", code)
	}
	start.Mode = api.ViewSessionStartModeWrite
	if st, code := errCode(t, f.admin, "POST", "/view-sessions", start); st != 403 || code != "view_changes_off" {
		t.Fatalf("changes off: %d %s", st, code)
	}
	// Tenant administrators and plain users may not take over views.
	start.Mode = api.ViewSessionStartModeRead
	for _, c := range []*cl{f.adminA, f.lena} {
		if st := c.do("POST", "/view-sessions", start, nil); st != 403 {
			t.Fatalf("non-operator starts a view: %d", st)
		}
	}
	// API tokens never start views.
	var tok api.ApiTokenCreated
	if code := f.admin.do("POST", "/auth/tokens", api.CreateTokenRequest{Name: "ci"}, &tok); code != 201 {
		t.Fatalf("token: %d", code)
	}
	if st, code := errCode(t, f.e.withToken(tok.Secret), "POST", "/view-sessions", start); st != 403 || code != "session_required" {
		t.Fatalf("token starts a view: %d %s", st, code)
	}
	// Operator accounts are not taken over.
	start.TenantId, start.UserId = store.DefaultTenantID, ptr(adminID(t, f.admin))
	if st := f.admin.do("POST", "/view-sessions", start, nil); st != 400 && st != 409 {
		t.Fatalf("own account: %d", st)
	}
}

func adminID(t *testing.T, c *cl) string {
	t.Helper()
	var me api.Me
	c.do("GET", "/auth/me", nil, &me)
	return me.User.Id
}

// TestViewAsBoundToSession: a view only exists in the operator's session,
// ends with it and expires on its own.
func TestViewAsBoundToSession(t *testing.T) {
	f := newViewFixture(t)
	v := f.startUserView(t, api.ViewSessionStartModeRead, "")
	// The same operator in another session is in the own view.
	other := f.e.client()
	if code := other.do("POST", "/auth/login", api.LoginRequest{Username: ptr("admin"), Password: "admin password 1"}, nil); code != 200 {
		t.Fatalf("login: %d", code)
	}
	var me api.Me
	other.do("GET", "/auth/me", nil, &me)
	if me.View != nil || me.User.Username != "admin" {
		t.Fatalf("other session: %+v", me)
	}
	var list []api.ViewSession
	if code := other.do("GET", "/view-sessions", nil, &list); code != 200 || len(list) != 1 || list[0].Id != v.Id {
		t.Fatalf("active views: %d %+v", code, list)
	}

	// Expiry: the next request is the operator's own again.
	ctx := context.Background()
	if _, err := f.e.db.ExecContext(ctx, sqlFor(f.e.db, `UPDATE view_sessions SET expires_at = ? WHERE id = ?`), time.Now().Add(-time.Second).UnixMicro(), v.Id); err != nil {
		t.Fatal(err)
	}
	me = api.Me{}
	f.admin.do("GET", "/auth/me", nil, &me)
	if me.View != nil || me.User.Username != "admin" {
		t.Fatalf("after expiry: %+v", me)
	}
	got, err := f.e.db.GetViewSession(ctx, v.Id)
	if err != nil || got.EndedAt == nil || got.EndReason != "expired" {
		t.Fatalf("expired view: %+v %v", got, err)
	}

	// The end of the operator's session ends the view.
	v2 := f.startUserView(t, api.ViewSessionStartModeRead, "")
	var sessions []api.Session
	other.do("GET", "/auth/sessions", nil, &sessions)
	for _, s := range sessions {
		if !s.Current {
			if code := other.do("DELETE", "/auth/sessions/"+s.Id, nil, nil); code != 204 {
				t.Fatalf("revoke: %d", code)
			}
		}
	}
	if code := f.admin.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("revoked session still works: %d", code)
	}
	f.e.h.sweepViews(ctx)
	got, err = f.e.db.GetViewSession(ctx, v2.Id)
	if err != nil || got.EndedAt == nil || got.EndReason != "session_ended" {
		t.Fatalf("orphaned view: %+v %v", got, err)
	}
	// Ending someone else's view from Support-Zugänge.
	f.admin = f.e.client()
	if code := f.admin.do("POST", "/auth/login", api.LoginRequest{Username: ptr("admin"), Password: "admin password 1"}, nil); code != 200 {
		t.Fatalf("login: %d", code)
	}
	v3 := f.startUserView(t, api.ViewSessionStartModeRead, "")
	if code := other.do("DELETE", "/view-sessions/"+v3.Id, nil, nil); code != 204 {
		t.Fatalf("end other view: %d", code)
	}
	me = api.Me{}
	f.admin.do("GET", "/auth/me", nil, &me)
	if me.View != nil {
		t.Fatalf("view still active: %+v", me.View)
	}
	// Signing out in a view ends the view and the session.
	f.startUserView(t, api.ViewSessionStartModeRead, "")
	if code := f.admin.do("POST", "/auth/logout", nil, nil); code != 204 {
		t.Fatalf("logout: %d", code)
	}
	if code := f.admin.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("after logout: %d", code)
	}
}

// TestViewAsExplain: "Warum sieht sie das?" from Lena's real bindings.
func TestViewAsExplain(t *testing.T) {
	f := newViewFixture(t)
	f.startUserView(t, api.ViewSessionStartModeRead, "")
	var ex api.ViewExplanation
	if code := f.admin.do("GET", "/view-sessions/current/explain?perm=backup:read&perm=backup:run", nil, &ex); code != 200 {
		t.Fatalf("explain: %d", code)
	}
	if ex.Name != "Lena Fischer" || ex.Role != auth.RoleViewer || len(ex.Permissions) != 2 || len(ex.Environments) != 1 {
		t.Fatalf("explanation: %+v", ex)
	}
	if p := ex.Permissions[0]; !p.Global || !slices.Contains(p.Sources, "role=viewer") {
		t.Fatalf("backup:read: %+v", p)
	}
	if p := ex.Permissions[1]; p.Global || len(p.Missing) != 1 || len(p.Sources) != 0 {
		t.Fatalf("backup:run: %+v", p)
	}
	if ex.Admins == nil || !slices.Contains(*ex.Admins, "anna") {
		t.Fatalf("admins: %+v", ex.Admins)
	}
}

// TestProviderSubTenants: a provider administrator manages sub-tenants within
// the quota, switches only in the own tree and, if allowed, takes over views there.
func TestProviderSubTenants(t *testing.T) {
	f := newViewFixture(t)
	// Tenant B becomes a provider with a quota.
	if code := f.admin.do("PATCH", "/tenants/"+f.b.Id, api.TenantPatch{Provider: ptr(true),
		Quota: &api.TenantQuota{Hosts: 3, Tenants: ptr(2)}}, nil); code != 200 {
		t.Fatalf("make provider: %d", code)
	}
	if code := f.admin.do("PATCH", "/tenants/"+store.DefaultTenantID, api.TenantPatch{Provider: ptr(true)}, nil); code != 400 {
		t.Fatalf("default as provider: %d", code)
	}
	prov := f.adminB // tobias administers B
	var ov api.ProviderOverview
	if code := prov.do("GET", "/provider", nil, &ov); code != 200 || ov.Provider.Id != f.b.Id || ov.Quota.Tenants != 2 || ov.Usage.Hosts != 1 {
		t.Fatalf("overview: %d %+v", code, ov)
	}
	if code := f.adminA.do("GET", "/provider", nil, nil); code != 403 {
		t.Fatalf("non-provider overview: %d", code)
	}
	var s1, s2 api.Tenant
	if code := prov.do("POST", "/provider/sub-tenants", api.TenantInput{Name: "Bäckerei Lutz Filiale", Quota: &api.TenantQuota{Hosts: 2}}, &s1); code != 201 ||
		s1.ParentId == nil || *s1.ParentId != f.b.Id {
		t.Fatalf("sub-tenant: %d %+v", code, s1)
	}
	if st, code := errCode(t, prov, "POST", "/provider/sub-tenants", api.TenantInput{Name: "Zu groß", Quota: &api.TenantQuota{Hosts: 2}}); st != 409 ||
		code != "quota_exceeded" {
		t.Fatalf("over the host quota: %d %s", st, code)
	}
	if code := prov.do("POST", "/provider/sub-tenants", api.TenantInput{Name: "Praxis Dr. Sommer", Quota: &api.TenantQuota{Hosts: 1}}, &s2); code != 201 {
		t.Fatalf("second: %d", code)
	}
	if st, code := errCode(t, prov, "POST", "/provider/sub-tenants", api.TenantInput{Name: "Dritter", Quota: &api.TenantQuota{Hosts: 1}}); st != 409 ||
		code != "quota_exceeded" {
		t.Fatalf("over the sub-tenant quota: %d %s", st, code)
	}
	if code := prov.do("PATCH", "/provider/sub-tenants/"+f.a.Id, api.TenantPatch{Name: ptr("x")}, nil); code != 404 {
		t.Fatalf("foreign tenant: %d", code)
	}
	var u api.User
	if code := prov.do("POST", "/provider/sub-tenants/"+s2.Id+"/users", api.CreateUserRequest{Username: ptr("eva"), Password: ptr("user password 12"),
		Role: auth.RoleAdministrator}, &u); code != 201 {
		t.Fatalf("sub-tenant admin: %d", code)
	}
	if su, err := f.e.db.GetUser(context.Background(), u.Id); err != nil || su.TenantID != s2.Id {
		t.Fatalf("sub-tenant admin tenant: %+v %v", su, err)
	}

	// The switcher: the provider and its sub-tenants, nothing else.
	var me api.Me
	prov.do("GET", "/auth/me", nil, &me)
	if me.Tenant.ProviderId == nil || me.Tenant.Tenants == nil || len(*me.Tenant.Tenants) != 3 {
		t.Fatalf("provider switcher: %+v", me.Tenant)
	}
	if code := prov.do("PUT", "/auth/me/tenant", api.SwitchTenantRequest{TenantId: s1.Id}, &me); code != 200 || me.Tenant.ActiveId != s1.Id ||
		!slices.Contains(me.Permissions, auth.PermUserManage) {
		t.Fatalf("switch to sub-tenant: %d %+v", code, me.Tenant)
	}
	for _, other := range []string{f.a.Id, store.DefaultTenantID, ""} {
		if code := prov.do("PUT", "/auth/me/tenant", api.SwitchTenantRequest{TenantId: other}, nil); code != 403 {
			t.Fatalf("switch to %q: %d", other, code)
		}
	}
	// The operator sees the tree.
	var list api.TenantList
	f.admin.do("GET", "/tenants", nil, &list)
	n := 0
	for _, x := range list.Tenants {
		if x.ParentId != nil && *x.ParentId == f.b.Id {
			n++
		}
		if x.Id == f.b.Id && (x.Usage.Tenants == nil || *x.Usage.Tenants != 2) {
			t.Fatalf("provider usage: %+v", x.Usage)
		}
	}
	if n != 2 {
		t.Fatalf("sub-tenants in the operator's list: %d", n)
	}
	// Ending provider status with sub-tenants is refused.
	if code := f.admin.do("PATCH", "/tenants/"+f.b.Id, api.TenantPatch{Provider: ptr(false)}, nil); code != 409 {
		t.Fatalf("unset provider: %d", code)
	}

	// Views: only when the operator allows it, only in the own sub-tenants.
	start := api.ViewSessionStart{Kind: api.ViewSessionStartKindUser, TenantId: s2.Id, UserId: ptr(u.Id), Reason: "Ticket", Minutes: 15,
		Mode: api.ViewSessionStartModeRead}
	if code := prov.do("POST", "/view-sessions", start, nil); code != 403 {
		t.Fatalf("provider view without permission: %d", code)
	}
	rules := defaultSupportRules()
	rules.ProvidersMay = true
	if code := f.admin.do("PUT", "/support-access", rules, nil); code != 200 {
		t.Fatalf("rules: %d", code)
	}
	if code := prov.do("POST", "/view-sessions", start, nil); code != 201 {
		t.Fatalf("provider view: %d", code)
	}
	prov.do("GET", "/auth/me", nil, &me)
	if me.View == nil || me.User.Username != "eva" || me.Tenant.ActiveId != s2.Id {
		t.Fatalf("provider in view: %+v", me)
	}
	if code := prov.do("DELETE", "/view-sessions/current", nil, nil); code != 204 {
		t.Fatalf("end: %d", code)
	}
	start.TenantId, start.UserId = f.a.Id, ptr(f.lenaID)
	if code := prov.do("POST", "/view-sessions", start, nil); code != 403 {
		t.Fatalf("provider view of a foreign tenant: %d", code)
	}

	// The operator's provider view moves within the provider's tree only.
	pv := api.ViewSessionStart{Kind: api.ViewSessionStartKindProvider, TenantId: f.b.Id, Reason: "Ticket", Minutes: 15, Mode: api.ViewSessionStartModeRead}
	if code := f.admin.do("POST", "/view-sessions", pv, nil); code != 201 {
		t.Fatalf("provider view: %d", code)
	}
	f.admin.do("GET", "/auth/me", nil, &me)
	if me.Tenant.Tenants == nil || len(*me.Tenant.Tenants) != 3 {
		t.Fatalf("provider view switcher: %+v", me.Tenant)
	}
	if code := f.admin.do("PUT", "/auth/me/tenant", api.SwitchTenantRequest{TenantId: s1.Id}, &me); code != 200 || me.Tenant.ActiveId != s1.Id {
		t.Fatalf("provider view switch: %d %+v", code, me.Tenant)
	}
	if code := f.admin.do("PUT", "/auth/me/tenant", api.SwitchTenantRequest{TenantId: f.a.Id}, nil); code != 403 {
		t.Fatalf("provider view leaves the tree: %d", code)
	}
}

// TestProviderEditionRequired: providers need the Provider edition.
func TestProviderEditionRequired(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	e.h.lic = nil // Community
	if st, code := errCode(t, admin, "POST", "/tenants", api.TenantInput{Name: "NetHost", Provider: ptr(true)}); st != 403 || code != "license_required" {
		t.Fatalf("provider without edition: %d %s", st, code)
	}
}

// TestSupportBundleRedactsVaultValues: values the server knows as secret
// never leave it in a support bundle, wherever they appear.
func TestSupportBundleRedactsVaultValues(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.DataDir = t.TempDir() })
	admin := e.admin()
	const secret = "Tresor-Wert-7f3a9c"
	if code := admin.do("POST", "/vault", map[string]any{"name": "SMTP", "kind": "secret", "value": secret}, nil); code != 201 {
		t.Fatalf("vault: %d", code)
	}
	e.h.log.Info("connecting with " + secret)
	e.h.opts.Config = map[string]any{"Note": "value " + secret}
	var prev api.SupportBundlePreview
	if code := admin.do("POST", "/support/bundle/preview", api.SupportBundleRequest{Logs: true, Settings: true, Status: true}, &prev); code != 200 {
		t.Fatalf("preview: %d", code)
	}
	b, _ := json.Marshal(prev)
	if strings.Contains(string(b), secret) {
		t.Fatalf("bundle contains a Tresor value: %s", b)
	}
	if !strings.Contains(string(b), "[REDACTED]") {
		t.Fatalf("nothing redacted: %s", b)
	}
	_ = io.Discard
	_ = http.MethodGet
}
