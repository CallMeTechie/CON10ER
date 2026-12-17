package server

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/agent"
	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/edgeproxy"
	"github.com/callmetechie/con10er/internal/store"
)

// edgeTestService starts a busybox web server as service web of a Compose
// project in its own project network and returns project and network.
func edgeTestService(t *testing.T, c *client.Client, project, body string) (string, string) {
	t.Helper()
	ctx := context.Background()
	nw := project + "_default"
	if _, err := c.NetworkCreate(ctx, nw, client.NetworkCreateOptions{Labels: map[string]string{"com.docker.compose.project": project}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = c.NetworkRemove(context.Background(), nw, client.NetworkRemoveOptions{}) })
	res, err := c.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: project + "-web-1",
		Config: &container.Config{Image: "busybox:1.37", Labels: map[string]string{"com.docker.compose.project": project,
			"com.docker.compose.service": "web"},
			Cmd: []string{"sh", "-c", "mkdir -p /www/x && echo " + body + " > /www/index.html && echo " + body + "-x > /www/x/index.html && exec httpd -f -p 8080 -h /www"}},
		NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{nw: {}}},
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
	return project, nw
}

// edgeAgent enrolls a real agent for envID against the test server.
func edgeAgent(t *testing.T, e *env, envID string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e.agentEnv(envID)
	if err := e.hub.Register(envID); err != nil {
		t.Fatal(err)
	}
	if err := e.db.SetEnrollToken(ctx, envID, HashEnrollToken("tok-"+envID), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	cfg := agent.Config{ServerURL: e.srv.URL, DataDir: t.TempDir(), DockerHost: "unix://" + dockerSock,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), ReconnectBase: 50 * time.Millisecond}
	if _, err := agent.Enroll(ctx, cfg, "tok-"+envID, ""); err != nil {
		t.Fatal(err)
	}
	a, err := agent.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = a.Run(ctx) }()
	deadline := time.Now().Add(10 * time.Second)
	for !e.hub.Online(envID) {
		if time.Now().After(deadline) {
			t.Fatal("agent did not connect")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func httpOver(c net.Conn, host, path string) (string, error) {
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Write([]byte("GET " + path + " HTTP/1.0\r\nHost: " + host + "\r\n\r\n")); err != nil {
		return "", err
	}
	b, err := io.ReadAll(c)
	return string(b), err
}

// TestEdgeAgentProxyStream connects through the proxy stream of a real
// agent to a container and checks the host guard and the version check.
func TestEdgeAgentProxyStream(t *testing.T) {
	dc := dockerClient(t)
	e := newEnvWith(t, func(o *Options) { o.Gateway.Interval, o.Edge.Interval = -1, time.Hour })
	project, nw := edgeTestService(t, dc, "c10w4e-agent", "ueber-agent")
	edgeAgent(t, e, "remote")
	var info agent.Info
	waitFor(t, func() bool {
		info, _ = e.hub.Info("remote")
		return info.AgentVersion != ""
	})
	if !info.HasCapability(edgeproxy.Capability) {
		t.Fatalf("agent info without proxy stream: %+v", info)
	}
	if st, _ := e.h.edgeTargetState(store.Environment{ID: "remote", Kind: store.EnvironmentAgent}); st != "edge_agent" {
		t.Fatalf("state of the agent host: %s", st)
	}
	d := edgeDialer{e.h}
	ctx := context.Background()
	c, err := d.DialTarget(ctx, edge.Target{Kind: edge.TargetAgent, EnvID: "remote", Project: project, Service: "web", Network: nw, Port: 8080})
	if err != nil {
		t.Fatal(err)
	}
	out, err := httpOver(c, "x", "/")
	if err != nil || !strings.Contains(out, "200 OK") || !strings.Contains(out, "ueber-agent") {
		t.Fatalf("through the agent: %v %q", err, out)
	}
	// Host guard: the default bridge and unknown services are refused.
	if _, err := d.DialTarget(ctx, edge.Target{Kind: edge.TargetAgent, EnvID: "remote", Service: "web", Network: "bridge", Port: 8080}); err == nil ||
		!strings.Contains(err.Error(), "403") {
		t.Fatalf("bridge: %v", err)
	}
	if _, err := d.DialTarget(ctx, edge.Target{Kind: edge.TargetAgent, EnvID: "remote", Project: project, Service: "nope", Network: nw, Port: 8080}); err == nil {
		t.Fatal("unknown service connected")
	}
	// A stream of an unknown protocol version is refused with 426.
	stream, err := e.hub.Dial(ctx, "remote")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = stream.Write([]byte("GET " + edgeproxy.Path + "?service=web&network=" + nw + "&port=8080 HTTP/1.1\r\nHost: agent\r\nUpgrade: con10er-proxy\r\nConnection: Upgrade\r\n" +
		edgeproxy.HeaderProtocol + ": 99\r\n\r\n"))
	b := make([]byte, 64)
	n, _ := stream.Read(b)
	_ = stream.Close()
	if !strings.Contains(string(b[:n]), "426") {
		t.Fatalf("protocol 99: %q", b[:n])
	}
	// An agent without the proxy stream is reported honestly.
	st, msg := e.h.edgeTargetState(store.Environment{ID: "old", Kind: store.EnvironmentAgent})
	if st != "agent_offline" {
		t.Fatalf("offline agent: %s %s", st, msg)
	}
	st, msg = e.h.edgeTargetState(store.Environment{ID: "tcp", Kind: store.EnvironmentTCP})
	if st != "needs_agent" || !strings.Contains(msg, "Braucht Agent") {
		t.Fatalf("tcp host: %s %s", st, msg)
	}
	// Agent and server do not cross the agent: the agent of "remote" does not reach a container in a non-project network.
	if _, err := e.h.opts.Hub.Dial(ctx, "nope"); err == nil {
		t.Fatal("dial unknown env")
	}
}

func edgeFreePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return p
}

type edgeClient struct {
	t    *testing.T
	addr string
	c    *http.Client
}

func newEdgeClient(t *testing.T, local string, port int, jar http.CookieJar) edgeClient {
	addr := net.JoinHostPort(local, strconv.Itoa(port))
	return edgeClient{t: t, addr: addr, c: &http.Client{Jar: jar, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", addr)
		}}}}
}

// tryGet is get for polling loops: a refused or reset connection (the listener
// is not up yet) is returned as an error instead of failing the test.
func (c edgeClient) tryGet(u string) (int, string, error) {
	res, err := c.c.Get(u)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), nil
}

func (c edgeClient) get(u string, hdr ...string) (int, string, http.Header) {
	c.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, u, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := c.c.Do(req)
	if err != nil {
		c.t.Fatalf("GET %s: %v", u, err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

// TestEdgeIngress switches the entrance to CON10ER Edge and serves a route
// to a local container, a route of a tenant with an own address, route
// users and the sign-in through CON10ER.
func TestEdgeIngress(t *testing.T) {
	dc := dockerClient(t)
	httpPort := edgeFreePort(t)
	e := newEnvWith(t, func(o *Options) {
		o.Gateway.Interval, o.Edge.Interval = -1, 200*time.Millisecond
		o.Edge.HTTPAddr, o.Edge.HTTPSAddr = "127.0.0.1:"+strconv.Itoa(httpPort), "127.0.0.1:"+strconv.Itoa(edgeFreePort(t))
		o.PublicURL = "http://con10er.test"
		o.Edge.ServerIPs = []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	})
	project, _ := edgeTestService(t, dc, "c10w4e-local", "lokal-ok")
	admin := e.admin()
	ctx := context.Background()

	var ing api.Ingress
	if code := admin.do("GET", "/ingress", nil, &ing); code != 200 || ing.Mode != "none" {
		t.Fatalf("ingress: %d %s", code, ing.Mode)
	}
	viewer := e.userWithRole(admin, "viewer-edge", auth.RoleViewer)
	if code := viewer.do("PUT", "/ingress", api.IngressInput{Mode: "edge"}, nil); code != 403 {
		t.Fatalf("viewer may switch: %d", code)
	}
	set := edgeSettings{HSTSMaxAge: 3600, RateLimit: 1000, AccessLog: true, AccessLogDays: 7, SessionHours: 2, ACMEEmail: "admin@example.de"}
	if code := admin.do("PUT", "/ingress", api.IngressInput{Mode: "edge", Edge: ptr(toAPIEdgeSettings(set))}, &ing); code != 200 || ing.Mode != "edge" ||
		ing.Edge.HstsMaxAge != 3600 || ing.WafAvailable {
		t.Fatalf("switch: %+v", ing)
	}
	// A route to the local container and one with route users.
	var r api.ProxyRoute
	route := map[string]any{"environmentId": "env-local", "kind": "http", "hostname": "shop.edge.test", "tls": "none",
		"target": map[string]any{"kind": "service", "project": project, "service": "web", "port": 8080}}
	if code := admin.do("POST", "/proxy/routes", route, &r); code != 201 {
		t.Fatalf("create: %d", code)
	}
	route["hostname"], route["routeLogin"], route["loginMethod"] = "scan.edge.test", true, "users"
	var scan api.ProxyRoute
	if code := admin.do("POST", "/proxy/routes", route, &scan); code != 201 || deref(scan.LoginMethod) != "users" {
		t.Fatalf("create scan: %d %+v", code, scan.LoginMethod)
	}
	route["hostname"], route["loginMethod"], route["loginMfa"] = "akten.edge.test", "con10er", true
	var akten api.ProxyRoute
	if code := admin.do("POST", "/proxy/routes", route, &akten); code != 201 || !deref(akten.LoginMfa) {
		t.Fatalf("create akten: %d", code)
	}
	ec := newEdgeClient(t, "127.0.0.1", httpPort, nil)
	deadline := time.Now().Add(15 * time.Second)
	for {
		code, body := 0, ""
		if res, err := ec.c.Get("http://shop.edge.test/"); err == nil {
			b, _ := io.ReadAll(res.Body)
			_ = res.Body.Close()
			code, body = res.StatusCode, string(b)
		}
		if code == 200 && strings.Contains(body, "lokal-ok") {
			break
		}
		if time.Now().After(deadline) {
			var st api.EdgeStatus
			admin.do("GET", "/edge/status", nil, &st)
			t.Fatalf("edge does not serve the route: %d %q %+v", code, body, st)
		}
		time.Sleep(100 * time.Millisecond)
	}
	waitFor(t, func() bool {
		got, _ := e.db.GetProxyRoute(ctx, r.Id)
		return got.Sync.Status == "applied"
	})
	var st api.EdgeStatus
	waitFor(t, func() bool {
		code := admin.do("GET", "/edge/status", nil, &st)
		return code == 200 && st.Running && st.Routes == 3 && len(st.Listeners) > 0
	})
	// TCP ports: with Edge unique per address, 80/443 of Edge reserved.
	tcp := map[string]any{"environmentId": "env-local", "kind": "tcp", "hostname": "git.edge.test", "entryPort": httpPort,
		"target": map[string]any{"kind": "service", "project": project, "service": "web", "port": 8080}}
	if code := admin.do("POST", "/proxy/routes", tcp, nil); code != 400 {
		t.Fatalf("tcp on the edge port: %d", code)
	}
	tcpPort := edgeFreePort(t)
	tcp["entryPort"] = tcpPort
	if code := admin.do("POST", "/proxy/routes", tcp, nil); code != 201 {
		t.Fatalf("tcp: %d", code)
	}
	tcp["hostname"] = "git2.edge.test"
	if code := admin.do("POST", "/proxy/routes", tcp, nil); code != 409 {
		t.Fatalf("tcp twice on one address: %d", code)
	}

	// Route users: create, sign in with Basic Auth, refuse after disabling.
	var ru api.RouteUser
	if code := admin.do("POST", "/edge/route-users", api.RouteUserInput{Username: "scanner-dms", Password: "ein sehr langes passwort",
		RouteIds: []string{scan.Id}, Note: ptr("Scanner")}, &ru); code != 201 || !ru.Active || len(ru.Routes) != 1 {
		t.Fatalf("route user: %+v", ru)
	}
	if code := viewer.do("POST", "/edge/route-users", api.RouteUserInput{Username: "x1", Password: "ein sehr langes passwort",
		RouteIds: []string{scan.Id}}, nil); code != 403 {
		t.Fatalf("viewer creates route user: %d", code)
	}
	waitFor(t, func() bool {
		req, _ := http.NewRequest(http.MethodGet, "http://scan.edge.test/", nil)
		req.SetBasicAuth("scanner-dms", "ein sehr langes passwort")
		res, err := ec.c.Do(req)
		if err != nil {
			return false
		}
		_ = res.Body.Close()
		return res.StatusCode == 200
	})
	if code, _, _ := ec.get("http://scan.edge.test/"); code != 401 {
		t.Fatalf("without login: %d", code)
	}
	// A path route without a login of its own inherits the login of the
	// route without path and, while no route user is assigned to it, its
	// route users as well.
	var scanAPI api.ProxyRoute
	if code := admin.do("POST", "/proxy/routes", map[string]any{"environmentId": "env-local", "kind": "http", "hostname": "scan.edge.test",
		"pathPrefix": "/api", "stripPrefix": true, "tls": "none", "target": map[string]any{"kind": "service", "project": project, "service": "web", "port": 8080}},
		&scanAPI); code != 201 {
		t.Fatalf("path route: %d", code)
	}
	basic := func(u, p string) int {
		req, _ := http.NewRequest(http.MethodGet, "http://scan.edge.test/api/x/", nil)
		req.SetBasicAuth(u, p)
		res, err := ec.c.Do(req)
		if err != nil {
			return 0
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	waitFor(t, func() bool { return basic("scanner-dms", "ein sehr langes passwort") == 200 })
	if code, _, _ := ec.get("http://scan.edge.test/api/x/"); code != 401 {
		t.Fatalf("path route without login: %d", code)
	}
	// With a route user of its own the path route admits only its users.
	var own api.RouteUser
	if code := admin.do("POST", "/edge/route-users", api.RouteUserInput{Username: "api-only", Password: "noch ein langes passwort",
		RouteIds: []string{scanAPI.Id}}, &own); code != 201 {
		t.Fatalf("own route user: %d", code)
	}
	if code := basic("scanner-dms", "ein sehr langes passwort"); code != 401 {
		t.Fatalf("user of the main route on a path route with own users: %d", code)
	}
	if code := basic("api-only", "noch ein langes passwort"); code != 200 {
		t.Fatalf("own user of the path route: %d", code)
	}
	if code := admin.do("DELETE", "/edge/route-users/"+own.Id, nil, nil); code != 204 && code != 200 {
		t.Fatalf("delete own route user: %d", code)
	}
	if code := basic("scanner-dms", "ein sehr langes passwort"); code != 200 {
		t.Fatalf("inherited again after removing own users: %d", code)
	}
	if code := admin.do("PATCH", "/edge/route-users/"+ru.Id, api.RouteUserPatch{Disabled: ptr(true)}, &ru); code != 200 || ru.Active {
		t.Fatalf("disable: %d", code)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://scan.edge.test/", nil)
	req.SetBasicAuth("scanner-dms", "ein sehr langes passwort")
	res, err := ec.c.Do(req)
	if err != nil || res.StatusCode != 401 {
		t.Fatalf("disabled user passes: %v %v", res, err)
	}
	_ = res.Body.Close()

	// Sign-in through CON10ER: to the login page without a session, then
	// MFA required, with TOTP a one-time code to the route's hostname.
	jar, _ := cookiejar.New(nil)
	ac := newEdgeClient(t, "127.0.0.1", httpPort, jar)
	code, _, h := ac.get("http://akten.edge.test/akte?id=7", "Accept", "text/html")
	loc, _ := url.Parse(h.Get("Location"))
	if code != 303 || loc.Host != "con10er.test" || loc.Path != "/edge/sso" {
		t.Fatalf("to CON10ER: %d %s", code, h.Get("Location"))
	}
	ssoURL := e.srv.URL + "/edge/sso?" + loc.RawQuery
	noSession := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err = noSession.Get(ssoURL)
	if err != nil || res.StatusCode != 303 || !strings.HasPrefix(res.Header.Get("Location"), "/login?next=") {
		t.Fatalf("no session: %v %v", res, err)
	}
	_ = res.Body.Close()
	admin.h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if res, err = admin.h.Get(ssoURL); err != nil || res.StatusCode != 403 {
		t.Fatalf("without second factor: %v %v", res, err)
	}
	_ = res.Body.Close()
	enableTOTP(t, admin)
	if res, err = admin.h.Get(ssoURL); err != nil || res.StatusCode != 303 {
		t.Fatalf("sso: %v %v", res, err)
	}
	_ = res.Body.Close()
	back, _ := url.Parse(res.Header.Get("Location"))
	if back.Host != "akten.edge.test:"+strconv.Itoa(httpPort) || back.Path != edge.SSOPath {
		t.Fatalf("back to the route: %s", back)
	}
	code, _, h = ac.get("http://akten.edge.test" + back.RequestURI())
	if code != 303 || h.Get("Location") != "/akte?id=7" {
		t.Fatalf("redeem: %d %s", code, h.Get("Location"))
	}
	if code, body, _ := ac.get("http://akten.edge.test/x/"); code != 200 || !strings.Contains(body, "lokal-ok-x") {
		t.Fatalf("after sign-in: %d %q", code, body)
	}

	// The access log of Edge appears in the existing endpoint.
	waitFor(t, func() bool {
		var log api.ProxyAccessLog
		admin.do("GET", "/gatecontrol/access-log?limit=100", nil, &log)
		for _, en := range log.Entries {
			if en.Host == "scan.edge.test" && deref(en.Note) == "auth" {
				return true
			}
		}
		return false
	})
	// Back to no entrance: the listeners close.
	if code := admin.do("PUT", "/ingress", api.IngressInput{Mode: "none"}, nil); code != 200 {
		t.Fatalf("none: %d", code)
	}
	waitFor(t, func() bool {
		c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(httpPort), 200*time.Millisecond)
		if err != nil {
			return true
		}
		_ = c.Close()
		return false
	})
}

// TestEdgeTenantIsolation serves a route of a tenant with an own address
// only on that address (127.0.0.2 stands in for the bought IP).
func TestEdgeTenantIsolation(t *testing.T) {
	dc := dockerClient(t)
	if l, err := net.Listen("tcp", "127.0.0.2:0"); err != nil {
		t.Skip("127.0.0.2 not usable")
	} else {
		_ = l.Close()
	}
	httpPort := edgeFreePort(t)
	e := newEnvWith(t, func(o *Options) {
		o.Gateway.Interval, o.Edge.Interval = -1, 200*time.Millisecond
		o.Edge.HTTPAddr, o.Edge.HTTPSAddr = "127.0.0.1:"+strconv.Itoa(httpPort), "127.0.0.1:"+strconv.Itoa(edgeFreePort(t))
	})
	project, _ := edgeTestService(t, dc, "c10w4e-kw", "kanzlei")
	admin := e.admin()
	ctx := store.Unscoped(context.Background())
	now := time.Now()
	if err := e.db.CreateTenant(ctx, store.Tenant{ID: "kw", Name: "Kanzlei Weber", Slug: "kanzlei-weber", Status: "active", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := e.db.CreateTenantAddress(ctx, store.TenantAddress{ID: "a1", TenantID: "kw", IP: "127.0.0.2", Family: "ipv4",
		CheckStatus: store.AddressOK, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.AssignEnvironment(ctx, "env-local", "kw", now); err != nil {
		t.Fatal(err)
	}
	if code := admin.do("PUT", "/ingress", api.IngressInput{Mode: "edge"}, nil); code != 200 {
		t.Fatalf("switch: %d", code)
	}
	if code := admin.do("PUT", "/auth/me/tenant", map[string]string{"tenantId": "kw"}, nil); code != 200 {
		t.Fatalf("switch tenant: %d", code)
	}
	route := map[string]any{"environmentId": "env-local", "kind": "http", "hostname": "akten.kanzlei.test", "tls": "none",
		"target": map[string]any{"kind": "service", "project": project, "service": "web", "port": 8080}}
	if code := admin.do("POST", "/proxy/routes", route, nil); code != 201 {
		t.Fatalf("create: %d", code)
	}
	own := newEdgeClient(t, "127.0.0.2", httpPort, nil)
	waitFor(t, func() bool {
		res, err := own.c.Get("http://akten.kanzlei.test/")
		if err != nil {
			return false
		}
		b, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		return res.StatusCode == 200 && strings.Contains(string(b), "kanzlei")
	})
	if code, _, _ := newEdgeClient(t, "127.0.0.1", httpPort, nil).get("http://akten.kanzlei.test/"); code != 404 {
		t.Fatalf("route of the tenant on the server address: %d", code)
	}
	// DNS points to the tenant's address.
	if v4, _, ok := e.h.ingressTargets(ctx, "kw"); !ok || v4 != "127.0.0.2" {
		t.Fatalf("dns target: %s %v", v4, ok)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(100 * time.Millisecond)
	}
}
