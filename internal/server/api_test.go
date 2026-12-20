package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/config"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/hoststats"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/pki"
	"github.com/callmetechie/con10er/internal/store"
)

type env struct {
	h     *handlers
	t     *testing.T
	srv   *httptest.Server
	db    *store.DB
	auth  *auth.Service
	envID string
	token string
	hub   *Hub
}

const dockerSock = "/var/run/docker.sock"

func newEnv(t *testing.T) *env { return newEnvWith(t, nil) }

// newEnvWith lets a test adjust the server options.
func newEnvWith(t *testing.T, mod func(*Options)) *env {
	t.Helper()
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(ctx, config.DriverSQLite, filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(ctx, log); err != nil {
		t.Fatal(err)
	}
	box := testBox(t)
	svc, err := auth.NewService(auth.Options{DB: db, Logger: log, Argon2: auth.Argon2Params{Memory: 1024, Time: 1, Threads: 1}, Secrets: box})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.PrepareSetup(ctx); err != nil {
		t.Fatal(err)
	}
	reg := docker.NewRegistry()
	t.Cleanup(reg.Close)
	e := store.Environment{ID: "env-local", Name: "local", Kind: store.EnvironmentLocal, DockerHost: "unix://" + dockerSock, CreatedAt: time.Now()}
	if err := db.CreateEnvironment(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err := reg.AddLocal(e.ID, e.DockerHost); err != nil {
		t.Fatal(err)
	}
	ca, err := pki.LoadOrCreateCA(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hub := NewHub(db, ca, reg, log)
	o := Options{Logger: log, DB: db, DBDriver: "sqlite", Store: db, Auth: svc, Docker: reg, CookieSecure: "auto", StartedAt: time.Now(),
		Hub: hub, Compose: testCompose(t), Secrets: box, SocketDir: t.TempDir(), TerminalRecordingDir: filepath.Join(t.TempDir(), "rec"), LocalStats: hoststats.NewSampler("/proc", t.TempDir())}
	o.JobPollInterval, o.ScheduleTick = 200*time.Millisecond, time.Second
	// Tests run unrestricted unless they test the licence (license_test.go).
	// Scanner modules are add-ons: off unless a test switches them on.
	o.License = LicenseOptions{Limits: license.With(license.Unrestricted(), map[string]int{license.ScanSecrets: 0, license.ScanConfig: 0,
		license.ScanHostCIS: 0, license.ScanSBOM: 0}), NoLoop: true}
	if mod != nil {
		mod(&o)
	}
	// Cancelled before waiting for the background loops, whatever context
	// the test passed in.
	parent := o.Background
	if parent == nil {
		parent = context.Background()
	}
	bg, cancel := context.WithCancel(parent)
	o.Background = bg
	hs, h := newServer(o)
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		hs.loops.Wait()
		hs.gc.wg.Wait()
		if hs.notifier != nil {
			hs.notifier.close()
		}
	})
	return &env{t: t, srv: srv, db: db, auth: svc, envID: e.ID, token: setupToken(svc), hub: hub, h: hs}
}

func setupToken(s *auth.Service) string { return s.PendingSetupToken() }

type cl struct {
	t      *testing.T
	e      *env
	h      *http.Client
	bearer string // API token sent instead of cookies
}

func (e *env) client() *cl {
	jar, _ := cookiejar.New(nil)
	return &cl{t: e.t, e: e, h: &http.Client{Jar: jar}}
}

func (c *cl) do(method, path string, body any, out any) int {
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
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	res, err := c.h.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, _ := io.ReadAll(res.Body)
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			c.t.Fatalf("%s %s: decode %q: %v", method, path, data, err)
		}
	}
	return res.StatusCode
}

func (e *env) admin() *cl {
	c := e.client()
	if code := c.do("POST", "/auth/setup", api.SetupRequest{SetupToken: e.token, Username: ptr("admin"), Password: "admin password 1"}, nil); code != 201 {
		e.t.Fatalf("setup: %d", code)
	}
	return c
}

func (e *env) userWithRole(admin *cl, name string, role api.Role) *cl {
	if code := admin.do("POST", "/users", api.CreateUserRequest{Username: ptr(name), Password: ptr("user password 12"), Role: role}, nil); code != 201 {
		e.t.Fatalf("create %s: %d", name, code)
	}
	c := e.client()
	if code := c.do("POST", "/auth/login", api.LoginRequest{Username: ptr(name), Password: "user password 12"}, nil); code != 200 {
		e.t.Fatalf("login %s: %d", name, code)
	}
	return c
}

func TestAuthFlow(t *testing.T) {
	e := newEnv(t)
	anon := e.client()
	var st api.AuthStatus
	anon.do("GET", "/auth/status", nil, &st)
	if !st.SetupRequired || st.Authenticated {
		t.Fatalf("status: %+v", st)
	}
	if code := anon.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("me without session: %d", code)
	}
	if code := anon.do("POST", "/auth/setup", api.SetupRequest{SetupToken: "nope", Username: ptr("x"), Password: "admin password 1"}, nil); code != 403 {
		t.Fatalf("bad setup token: %d", code)
	}
	if code := anon.do("POST", "/auth/setup", api.SetupRequest{SetupToken: e.token, Username: ptr("admin"), Password: "short"}, nil); code != 400 {
		t.Fatalf("weak password: %d", code)
	}
	admin := e.admin()
	var me api.Me
	if code := admin.do("GET", "/auth/me", nil, &me); code != 200 || me.User.Role != auth.RoleAdministrator || len(me.Permissions) == 0 {
		t.Fatalf("me: %d %+v", code, me)
	}
	if code := anon.do("POST", "/auth/setup", api.SetupRequest{SetupToken: e.token, Username: ptr("x"), Password: "admin password 1"}, nil); code != 409 {
		t.Fatalf("second setup: %d", code)
	}
	if code := anon.do("POST", "/auth/login", api.LoginRequest{Username: ptr("admin"), Password: "wrong password!"}, nil); code != 401 {
		t.Fatalf("wrong password: %d", code)
	}
	other := e.client()
	if code := other.do("POST", "/auth/login", api.LoginRequest{Username: ptr("admin"), Password: "admin password 1"}, nil); code != 200 {
		t.Fatalf("login: %d", code)
	}
	var sessions []api.Session
	admin.do("GET", "/auth/sessions", nil, &sessions)
	if len(sessions) != 2 {
		t.Fatalf("sessions: %+v", sessions)
	}
	if code := admin.do("PUT", "/auth/me/password", api.ChangePasswordRequest{CurrentPassword: "admin password 1", NewPassword: "new admin password"}, nil); code != 204 {
		t.Fatalf("change password: %d", code)
	}
	if code := other.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("other session should end: %d", code)
	}
	if code := admin.do("POST", "/auth/logout", nil, nil); code != 204 {
		t.Fatalf("logout: %d", code)
	}
	if code := admin.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("after logout: %d", code)
	}
}

func TestCookieAttributes(t *testing.T) {
	e := newEnv(t)
	b, _ := json.Marshal(api.SetupRequest{SetupToken: e.token, Username: ptr("admin"), Password: "admin password 1"})
	res, err := http.Post(e.srv.URL+"/api/v1/auth/setup", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	sc := res.Header.Get("Set-Cookie")
	for _, want := range []string{SessionCookie + "=", "HttpOnly", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(sc, want) {
			t.Errorf("Set-Cookie %q lacks %q", sc, want)
		}
	}
	if strings.Contains(sc, "Secure") {
		t.Errorf("plain HTTP must not set Secure in auto mode: %q", sc)
	}
}

func TestCrossOriginRejected(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/auth/logout", nil)
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	res, err := admin.h.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site POST: %d", res.StatusCode)
	}
}

func TestPermissionsAndUsers(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer", auth.RoleViewer)
	auditor := e.userWithRole(admin, "auditor", auth.RoleAuditor)

	if code := viewer.do("GET", "/users", nil, nil); code != 403 {
		t.Fatalf("viewer lists users: %d", code)
	}
	if code := viewer.do("GET", "/audit", nil, nil); code != 403 {
		t.Fatalf("viewer reads audit: %d", code)
	}
	if code := viewer.do("POST", "/environments/"+e.envID+"/containers/x/actions/stop", nil, nil); code != 403 {
		t.Fatalf("viewer stops container: %d", code)
	}
	if code := auditor.do("GET", "/audit", nil, nil); code != 200 {
		t.Fatalf("auditor reads audit: %d", code)
	}
	if code := admin.do("POST", "/users", api.CreateUserRequest{Username: ptr("VIEWER"), Password: ptr("user password 12"), Role: auth.RoleViewer}, nil); code != 409 {
		t.Fatalf("duplicate user: %d", code)
	}

	var users []api.User
	admin.do("GET", "/users", nil, &users)
	if len(users) != 3 {
		t.Fatalf("users: %+v", users)
	}
	var adminID, viewerID string
	for _, u := range users {
		switch u.Username {
		case "admin":
			adminID = u.Id
		case "viewer":
			viewerID = u.Id
		}
	}
	if code := admin.do("PATCH", "/users/"+adminID, api.UpdateUserRequest{Disabled: ptr(true)}, nil); code != 409 {
		t.Fatalf("disable self: %d", code)
	}
	if code := admin.do("DELETE", "/users/"+adminID, nil, nil); code != 409 {
		t.Fatalf("delete self: %d", code)
	}
	if code := admin.do("PATCH", "/users/"+viewerID, api.UpdateUserRequest{Disabled: ptr(true)}, nil); code != 200 {
		t.Fatalf("disable viewer: %d", code)
	}
	if code := viewer.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("disabled user still signed in: %d", code)
	}
	if code := admin.do("PATCH", "/users/"+viewerID, api.UpdateUserRequest{Role: ptr(auth.RoleAdministrator), Disabled: ptr(false)}, nil); code != 200 {
		t.Fatalf("promote: %d", code)
	}
	// Now there are two admins; demoting the other one is fine, the last one is protected.
	if code := admin.do("PATCH", "/users/"+viewerID, api.UpdateUserRequest{Role: ptr(auth.RoleViewer)}, nil); code != 200 {
		t.Fatalf("demote: %d", code)
	}
	if code := admin.do("DELETE", "/users/"+viewerID, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}

	var page api.AuditPage
	admin.do("GET", "/audit?limit=500", nil, &page)
	actions := map[string]int{}
	for _, ev := range page.Items {
		actions[ev.Action]++
	}
	for _, want := range []string{"auth.setup", "auth.login", "user.create", "user.update", "user.delete"} {
		if actions[want] == 0 {
			t.Errorf("audit lacks %s: %v", want, actions)
		}
	}
	var v api.AuditVerification
	if code := admin.do("GET", "/audit/verify", nil, &v); code != 200 || !v.Ok || v.Checked < 5 {
		t.Fatalf("verify: %d %+v", code, v)
	}
}

func dockerClient(t *testing.T) *client.Client {
	t.Helper()
	if _, err := os.Stat(dockerSock); err != nil {
		t.Skip("no Docker socket")
	}
	c, err := client.New(client.WithHost("unix://" + dockerSock))
	if err != nil {
		t.Fatal(err)
	}
	if err := docker.Ping(context.Background(), c); err != nil {
		t.Skipf("Docker not reachable: %v", err)
	}
	if _, err := c.ImageInspect(context.Background(), "busybox:1.37"); err != nil {
		t.Skip("image busybox:1.37 not present")
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func runBusybox(t *testing.T, c *client.Client, name string, labels map[string]string, cmd ...string) string {
	t.Helper()
	ctx := context.Background()
	res, err := c.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name:   name,
		Config: &container.Config{Image: "busybox:1.37", Cmd: cmd, Labels: labels, Env: []string{"DB_PASSWORD=hunter2", "TZ=UTC"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = c.ContainerRemove(context.Background(), res.ID, client.ContainerRemoveOptions{Force: true})
	})
	if _, err := c.ContainerStart(ctx, res.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatal(err)
	}
	return res.ID
}

func TestContainers(t *testing.T) {
	dc := dockerClient(t)
	e := newEnv(t)
	admin := e.admin()
	name := "c10-test-" + strings.ReplaceAll(t.Name(), "/", "-")
	id := runBusybox(t, dc, name, map[string]string{docker.ComposeProjectLabel: "demo"},
		"sh", "-c", "i=0; while true; do echo line $i; echo err $i >&2; i=$((i+1)); sleep 0.2; done")
	prot := runBusybox(t, dc, name+"-self", map[string]string{docker.ProtectedLabel: "server"}, "sleep", "300")

	var envs []api.Environment
	if code := admin.do("GET", "/environments", nil, &envs); code != 200 || len(envs) != 1 || envs[0].Status != api.EnvironmentStatusOnline {
		t.Fatalf("environments: %d %+v", code, envs)
	}
	var list []api.ContainerSummary
	admin.do("GET", "/environments/"+e.envID+"/containers", nil, &list)
	var found *api.ContainerSummary
	for i := range list {
		if list[i].Id == id {
			found = &list[i]
		}
	}
	if found == nil || found.Name != name || found.State != api.ContainerStateRunning || deref(found.Stack) != "demo" {
		t.Fatalf("container not listed correctly: %+v", found)
	}
	var d api.ContainerDetail
	if code := admin.do("GET", "/environments/"+e.envID+"/containers/"+name, nil, &d); code != 200 || d.Id != id {
		t.Fatalf("detail: %d %+v", code, d)
	}
	for _, v := range d.Env {
		if v.Name == "DB_PASSWORD" && (!v.Masked || v.Value != "") {
			t.Fatalf("secret not masked: %+v", v)
		}
	}
	if code := admin.do("GET", "/environments/"+e.envID+"/containers/does-not-exist", nil, nil); code != 404 {
		t.Fatalf("missing container: %d", code)
	}

	// Live logs over WebSocket.
	wsURL := "ws" + strings.TrimPrefix(e.srv.URL, "http") + "/api/v1/environments/" + e.envID + "/containers/" + id + "/logs/stream?tail=5"
	hdr := http.Header{}
	for _, ck := range admin.h.Jar.Cookies(mustURL(e.srv.URL)) {
		hdr.Add("Cookie", ck.Name+"="+ck.Value)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws, wsRes, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr})
	if wsRes != nil && wsRes.Body != nil {
		_ = wsRes.Body.Close()
	}
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	streams := map[string]bool{}
	for len(streams) < 2 {
		_, b, err := ws.Read(ctx)
		if err != nil {
			t.Fatalf("ws read: %v", err)
		}
		var m logMessage
		_ = json.Unmarshal(b, &m)
		if !strings.Contains(m.Line, " ") {
			t.Fatalf("unexpected line %q", m.Line)
		}
		streams[m.Stream] = true
	}
	_ = ws.Close(websocket.StatusNormalClosure, "")

	// Anonymous WebSocket is refused.
	_, anonRes, err := websocket.Dial(ctx, wsURL, nil)
	if anonRes != nil && anonRes.Body != nil {
		_ = anonRes.Body.Close()
	}
	if err == nil || anonRes == nil || anonRes.StatusCode != 401 {
		t.Fatalf("anonymous ws should be 401: %v", err)
	}

	for _, a := range []string{"pause", "unpause", "stop", "start", "restart"} {
		if code := admin.do("POST", "/environments/"+e.envID+"/containers/"+id+"/actions/"+a, api.ContainerActionRequest{TimeoutSeconds: ptr(1)}, nil); code != 204 {
			t.Fatalf("%s: %d", a, code)
		}
	}
	if code := admin.do("POST", "/environments/"+e.envID+"/containers/"+prot+"/actions/stop", nil, nil); code != 409 {
		t.Fatalf("stop protected: %d", code)
	}
	if code := admin.do("DELETE", "/environments/"+e.envID+"/containers/"+prot+"?force=true", nil, nil); code != 409 {
		t.Fatalf("remove protected: %d", code)
	}
	if code := admin.do("DELETE", "/environments/"+e.envID+"/containers/"+id, nil, nil); code != 409 {
		t.Fatalf("remove running without force: %d", code)
	}

	res, err := admin.h.Get(e.srv.URL + "/api/v1/environments/" + e.envID + "/containers/" + id + "/logs?tail=3")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(body), "line") || !strings.Contains(res.Header.Get("Content-Disposition"), name) {
		t.Fatalf("logs download: %d %q %q", res.StatusCode, body, res.Header.Get("Content-Disposition"))
	}

	if code := admin.do("DELETE", "/environments/"+e.envID+"/containers/"+id+"?force=true", nil, nil); code != 204 {
		t.Fatalf("remove: %d", code)
	}
	var page api.AuditPage
	admin.do("GET", "/audit?action=container.", nil, &page)
	got := map[string]string{}
	for _, ev := range page.Items {
		k := ev.Action + "/" + deref(ev.ResourceName)
		if _, seen := got[k]; !seen { // newest first: keep the latest outcome
			got[k] = string(ev.Outcome)
		}
	}
	if got["container.stop/"+name+"-self"] != "denied" || got["container.remove/"+name] != "success" || got["container.logs.download/"+name] != "success" {
		t.Fatalf("audit: %v", got)
	}
}

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}
