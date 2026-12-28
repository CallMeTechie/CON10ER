package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/store"
)

type setupCloud struct {
	*stackCloud
	lena *cl
	ctx  context.Context
}

func newSetupCloud(t *testing.T) *setupCloud {
	t.Helper()
	if testCompose(t) == nil {
		t.Skip("docker compose is missing")
	}
	s := &setupCloud{stackCloud: newStackCloud(t, 20), ctx: store.Unscoped(context.Background())}
	set := defaultCloudConfig()
	set.AppDomain = "apps.example.net"
	if err := s.h.saveCloudSettings(s.ctx, set); err != nil {
		t.Fatal(err)
	}
	_, s.lena = s.order(t, cloudOrder("lena"))
	return s
}

func (s *setupCloud) install(t *testing.T, app, stack string) store.Stack {
	t.Helper()
	code, body := s.lena.keyed("POST", "/apps/"+app+"/install", map[string]any{"environmentId": "cloud", "stackName": stack,
		"values": map[string]any{}, "deploy": false, "routeLogin": false}, "")
	var r api.AppInstallResult
	if json.Unmarshal([]byte(body), &r) != nil || code != 201 {
		t.Fatalf("%s: %d %s", app, code, body)
	}
	st, err := s.db.GetStack(s.ctx, r.StackId)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// logins are the HTTP routes of a stack with their login.
func (s *setupCloud) logins(t *testing.T, st store.Stack) map[string]bool {
	t.Helper()
	rs, err := s.db.ListProxyRoutes(s.ctx, st.EnvironmentID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, r := range projectRoutes(rs, st.Name) {
		out[r.Hostname] = r.RouteLogin
	}
	return out
}

func (s *setupCloud) state(t *testing.T, st store.Stack) string {
	t.Helper()
	i, err := s.db.GetAppInstall(s.ctx, st.ID)
	if err != nil {
		t.Fatal(err)
	}
	return i.Setup
}

// TestAppSetupProtected: an app whose first visitor could take it over is
// behind the login from the start and nothing but the decision of its owner
// opens it.
func TestAppSetupProtected(t *testing.T) {
	s := newSetupCloud(t)
	st := s.install(t, "gitea", "git")
	if l := s.logins(t, st); len(l) != 1 || !l["git-lena.apps.example.net"] || s.state(t, st) != store.AppSetupPending {
		t.Fatalf("after the installation: %v %s", l, s.state(t, st))
	}
	var e api.StackEntry
	if code := s.lena.do("GET", "/stacks/"+st.ID+"/entry", nil, &e); code != 200 || deref(e.Url) != "https://git-lena.apps.example.net" ||
		!e.Protected || deref(e.Setup) != "pending" || deref(e.AppName) != "Gitea" || e.State != "stopped" || e.FirstLogin != nil {
		t.Errorf("entry: %d %s", code, asJSON(e))
	}
	var list []api.StackSummary
	if s.lena.do("GET", "/environments/cloud/stacks", nil, &list); len(list) != 1 || deref(list[0].SetupApp) != "Gitea" {
		t.Errorf("list: %s", asJSON(list))
	}

	// Another domain, with the login switched off in the request.
	apply := map[string]any{"domain": "git.lena.example", "deploy": false,
		"services": []map[string]any{{"service": "server", "mode": "main", "port": 3000, "routeLogin": false}}}
	if code, body := s.lena.keyed("POST", "/stacks/"+st.ID+"/domains", apply, ""); code != 200 && code != 202 {
		t.Fatalf("domain: %d %s", code, body)
	}
	if l := s.logins(t, st); len(l) != 1 || !l["git.lena.example"] {
		t.Errorf("after the change of the domain: %v", l)
	}
	// Routes by hand: a new one without a word about the login, one that
	// asks to be open, the one that is there, and past the login over TCP.
	route := func(host string, extra map[string]any) map[string]any {
		r := map[string]any{"environmentId": st.EnvironmentID, "kind": "http", "hostname": host,
			"target": map[string]any{"kind": "service", "project": "git", "service": "server", "port": 3000}}
		for k, v := range extra {
			r[k] = v
		}
		return r
	}
	if code, body := s.lena.keyed("POST", "/proxy/routes", route("zwei.lena.example", nil), ""); code != 201 || !strings.Contains(body, `"routeLogin":true`) {
		t.Errorf("new route: %d %s", code, body)
	}
	if code, body := s.lena.keyed("POST", "/proxy/routes", route("drei.lena.example", map[string]any{"routeLogin": false}), ""); code != 409 ||
		!strings.Contains(body, "app_setup_pending") {
		t.Errorf("open route: %d %s", code, body)
	}
	rs, _ := s.db.ListProxyRoutes(s.ctx, st.EnvironmentID)
	for _, r := range rs {
		if code, body := s.lena.keyed("PUT", "/proxy/routes/"+r.ID, route(r.Hostname, map[string]any{"routeLogin": false}), ""); code != 409 {
			t.Errorf("open %s: %d %s", r.Hostname, code, body)
		}
	}
	env, err := s.db.GetEnvironment(s.ctx, st.EnvironmentID)
	if err != nil {
		t.Fatal(err)
	}
	tcp := store.ProxyRoute{EnvironmentID: env.ID, Kind: "tcp", TargetKind: "service", TargetProject: "git", TargetService: "server", TargetPort: 3000}
	if err := s.h.guardSetup(s.ctx, &tcp, nil); err == nil {
		t.Error("the web interface is reachable over TCP")
	}
	tcp.TargetPort = 22
	if err := s.h.guardSetup(s.ctx, &tcp, nil); err != nil {
		t.Errorf("git over SSH: %v", err)
	}

	// Without the right for routes nobody opens it.
	if code, body := s.lena.keyed("POST", "/users", map[string]any{"email": "max@lena.example", "password": "user password 12", "role": "viewer"}, ""); code != 201 {
		t.Fatalf("viewer: %d %s", code, body)
	}
	guest := s.client()
	if code := guest.do("POST", "/auth/login", map[string]any{"username": "max@lena.example", "password": "user password 12"}, nil); code != 200 {
		t.Fatalf("login: %d", code)
	}
	if code := guest.do("POST", "/stacks/"+st.ID+"/entry/setup", map[string]any{"open": true}, nil); code != 403 {
		t.Errorf("viewer opens: %d", code)
	}
	for h, on := range s.logins(t, st) {
		if !on {
			t.Errorf("%s is open", h)
		}
	}

	if code := s.lena.do("POST", "/stacks/"+st.ID+"/entry/setup", map[string]any{"open": true}, &e); code != 200 || e.Protected || deref(e.Setup) != "open" {
		t.Fatalf("open: %d %s", code, asJSON(e))
	}
	for h, on := range s.logins(t, st) {
		if on {
			t.Errorf("%s still asks for the login", h)
		}
	}
	sd, _ := s.db.GetStackDomain(s.ctx, st.ID)
	if strings.Contains(sd.Choices, `"routeLogin":true`) {
		t.Errorf("the saved domain: %s", sd.Choices)
	}
	evs, err := s.db.ListAudit(s.ctx, store.AuditFilter{ActionPrefix: "app.setup."})
	if err != nil || len(evs) != 1 || evs[0].Action != "app.setup.open" || evs[0].ActorName == "" || evs[0].TenantID != env.TenantID {
		t.Errorf("audit: %+v %v", evs, err)
	}

	// The data goes, the first setup comes back: so does the login.
	if err := s.h.setupAgain(s.ctx, st); err != nil {
		t.Fatal(err)
	}
	for h, on := range s.logins(t, st) {
		if !on {
			t.Errorf("%s is open again", h)
		}
	}
}

// TestAppSetupKept: who keeps the login keeps it over a change of the
// domain, and may still switch it off there.
func TestAppSetupKept(t *testing.T) {
	s := newSetupCloud(t)
	st := s.install(t, "mealie", "kochbuch")
	var e api.StackEntry
	if s.lena.do("GET", "/stacks/"+st.ID+"/entry", nil, &e); e.FirstLogin == nil || e.FirstLogin.User != "changeme@example.com" {
		t.Errorf("first login: %s", asJSON(e))
	}
	e = api.StackEntry{}
	if code := s.lena.do("POST", "/stacks/"+st.ID+"/entry/setup", map[string]any{"open": false}, &e); code != 200 || !e.Protected ||
		deref(e.Setup) != "kept" || e.FirstLogin != nil {
		t.Fatalf("keep: %d %s", code, asJSON(e))
	}
	apply := func(domain string, svc map[string]any) {
		t.Helper()
		svc["service"], svc["mode"], svc["port"] = "mealie", "main", 9000
		if code, body := s.lena.keyed("POST", "/stacks/"+st.ID+"/domains", map[string]any{"domain": domain, "deploy": false,
			"services": []map[string]any{svc}}, ""); code != 200 && code != 202 {
			t.Fatalf("domain: %d %s", code, body)
		}
	}
	apply("essen.lena.example", map[string]any{})
	if l := s.logins(t, st); len(l) != 1 || !l["essen.lena.example"] {
		t.Errorf("kept: %v", l)
	}
	apply("essen.lena.example", map[string]any{"routeLogin": false})
	if l := s.logins(t, st); len(l) != 1 || l["essen.lena.example"] || s.state(t, st) != store.AppSetupOpen {
		t.Errorf("switched off: %v %s", l, s.state(t, st))
	}
}

// Apps with a login set at the installation keep what their template says.
func TestAppSetupOthers(t *testing.T) {
	s := newSetupCloud(t)
	st := s.install(t, "paperless-ngx", "akten")
	if l := s.logins(t, st); len(l) != 1 || l["akten-lena.apps.example.net"] || s.state(t, st) != "" {
		t.Errorf("paperless: %v %q", l, s.state(t, st))
	}
	if code, body := s.lena.keyed("POST", "/stacks/"+st.ID+"/entry/setup", map[string]any{"open": true}, ""); code != 409 || !strings.Contains(body, "no_setup") {
		t.Errorf("nothing to finish: %d %s", code, body)
	}
}

// TestAppSetupOldRoute: a route from an earlier stack of the same name does
// not leave the new app open.
func TestAppSetupOldRoute(t *testing.T) {
	s := newSetupCloud(t)
	first := s.install(t, "paperless-ngx", "erster") // gives lena a place
	old := store.ProxyRoute{ID: "old", EnvironmentID: first.EnvironmentID, Kind: "http", Hostname: "alt.lena.example", TargetKind: "service",
		TargetProject: "git", TargetService: "server", TargetPort: 3000, TLSMode: "auto", Enabled: true, Source: "manual", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := s.db.CreateProxyRoute(s.ctx, old); err != nil {
		t.Fatal(err)
	}
	st := s.install(t, "gitea", "git")
	if st.EnvironmentID != first.EnvironmentID {
		t.Skip("another place")
	}
	if l := s.logins(t, st); len(l) != 2 || !l["alt.lena.example"] {
		t.Errorf("routes: %v", l)
	}
}

// TestAppSetupImport: an app imported without its data starts over, and a
// file cannot open one that was pending.
func TestAppSetupImport(t *testing.T) {
	s := newSetupCloud(t)
	done, pending := s.install(t, "gitea", "git"), s.install(t, "n8n", "ablauf")
	if err := s.h.setSetup(s.ctx, done, store.AppSetupOpen, false); err != nil {
		t.Fatal(err)
	}
	rs, _ := s.db.ListProxyRoutes(s.ctx, pending.EnvironmentID)
	for _, r := range projectRoutes(rs, pending.Name) {
		r.RouteLogin = false
		if err := s.db.UpdateProxyRoute(s.ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	s.h.fbProtectApps(s.ctx, &fbImport{}, &fbApplyResult{stacks: []string{done.ID, pending.ID}}, true)
	for _, st := range []store.Stack{done, pending} {
		for h, on := range s.logins(t, st) {
			if !on || s.state(t, st) != store.AppSetupPending {
				t.Errorf("%s is open", h)
			}
		}
	}
}

func TestSetupProtectsChoices(t *testing.T) {
	cs := []domains.Choice{{Mode: domains.ModeMain}, {Mode: domains.ModeInternal}, {Mode: domains.ModeTCP}, {Mode: domains.ModePath}}
	(&domainContext{setup: store.AppSetupPending}).protect(cs)
	if !cs[0].RouteLogin || cs[1].RouteLogin || cs[2].RouteLogin || !cs[3].RouteLogin {
		t.Errorf("%+v", cs)
	}
}

// TestAppAnswers: the button to open the app waits until the app answers.
func TestAppAnswers(t *testing.T) {
	status, host, path := 0, "", ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, path = r.Host, r.URL.Path
		w.WriteHeader(status)
	}))
	defer srv.Close()
	dial := func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}
	r := store.ProxyRoute{Hostname: "git.example.net", TLSMode: "auto"}
	for code, want := range map[int]bool{200: true, 302: true, 401: true, 404: true, 500: false, 502: false, 503: false} {
		if status = code; appAnswers(t.Context(), r, false, dial) != want {
			t.Errorf("%d: want %v", code, want)
		}
	}
	if host != "git.example.net" || path != "/" {
		t.Errorf("asked %s%s", host, path)
	}
	status, r.PathPrefix = 200, "/git"
	if !appAnswers(t.Context(), r, false, dial) || path != "/git/" {
		t.Errorf("path: %s", path)
	}
	if appAnswers(t.Context(), r, false, func(context.Context) (net.Conn, error) { return nil, net.ErrClosed }) {
		t.Error("nobody there, but ready")
	}
}

// TestStackEntryLogin: the entry names the generated passwords of the app and
// its user, never a value; only who may read secrets is offered to see them.
func TestStackEntryLogin(t *testing.T) {
	e := newAppsEnv(t, officialFiles(t), nil)
	admin, ctx, now := e.admin(), context.Background(), time.Now()
	viewer := e.userWithRole(admin, "entryviewer", auth.RoleViewer)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.db.CreateStack(ctx, store.Stack{ID: "s1", EnvironmentID: e.envID, Name: "grafana", CreatedAt: now, DraftUpdatedAt: now}))
	must(e.db.PutAppInstall(ctx, store.AppInstall{StackID: "s1", SourceID: officialSource, AppID: "grafana", TemplateVersion: 1,
		Params: `{"GF_ADMIN_USER":"chefin"}`, InstalledAt: now, UpdatedAt: now}))
	get := func(c *cl) (api.StackEntry, string) {
		t.Helper()
		var out api.StackEntry
		if code := c.do("GET", "/stacks/s1/entry", nil, &out); code != 200 {
			t.Fatalf("entry: %d", code)
		}
		return out, asJSON(out)
	}
	if out, raw := get(admin); out.Secrets != nil || out.LoginUser != nil {
		t.Fatalf("the secret is gone: %s", raw)
	}
	must(e.db.SetStackSecret(ctx, store.StackSecret{StackID: "s1", Name: "GF_ADMIN_PASSWORD",
		Value: e.h.opts.Secrets.Seal([]byte("sehr-geheim-1"), "s1/GF_ADMIN_PASSWORD"), UpdatedAt: now}))
	for _, c := range []struct {
		who *cl
		can bool
	}{{admin, true}, {viewer, false}} {
		out, raw := get(c.who)
		if deref(out.LoginUser) != "chefin" || out.Secrets == nil || len(*out.Secrets) != 1 || strings.Contains(raw, "sehr-geheim") {
			t.Fatalf("entry: %s", raw)
		}
		s := (*out.Secrets)[0]
		if s.Name != "GF_ADMIN_PASSWORD" || s.Label == nil || s.Label.En != "Admin password" || s.CanReveal != c.can {
			t.Errorf("secret: %s", raw)
		}
		want := 200
		if !c.can {
			want = 403
		}
		if code := c.who.do("POST", "/stacks/s1/secrets/GF_ADMIN_PASSWORD/reveal", nil, nil); code != want {
			t.Errorf("reveal: %d, want %d", code, want)
		}
	}
}
