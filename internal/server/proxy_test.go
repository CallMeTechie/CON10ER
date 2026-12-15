package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/gatecontrol"
	"github.com/callmetechie/con10er/internal/gatecontrol/gctest"
	"github.com/callmetechie/con10er/internal/store"
)

const fakeGCToken = "gc_integration_test"

// connectFakeGC starts a fake GateControl and connects CON10ER to it.
func connectFakeGC(t *testing.T, admin *cl) *gctest.Fake {
	t.Helper()
	f := gctest.New(fakeGCToken)
	t.Cleanup(f.Close)
	var c api.GateControlConnection
	if code := admin.do("POST", "/gatecontrol/connect", map[string]any{"url": f.URL, "token": fakeGCToken}, &c); code != 200 || !c.Connected {
		t.Fatalf("connect: %d %+v", code, c)
	}
	return f
}

// TestProxyAPI covers routes, defaults and permissions without GateControl:
// the routes are only stored. The routes live on an environment without a
// Docker connection, so no gateway container is started.
func TestProxyAPI(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.Gateway.Interval = -1 })
	ctx := context.Background()
	if err := e.db.CreateEnvironment(ctx, store.Environment{ID: "env-far", Name: "srv-far", Kind: store.EnvironmentAgent,
		CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer-proxy", auth.RoleViewer)

	route := map[string]any{"environmentId": "env-far", "kind": "http", "hostname": "Shop.Example.de",
		"target":  map[string]any{"kind": "service", "project": "shop", "service": "web", "port": 8080},
		"ipAllow": []string{"10.0.0.0/8"}, "routeLogin": true}
	var r api.ProxyRoute
	if code := admin.do("POST", "/proxy/routes", route, &r); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if r.Hostname != "shop.example.de" || !r.RouteLogin || r.Certificate.Status != "pending" || r.Gateway == nil || r.Gateway.Configured ||
		!strings.Contains(deref(r.Problem), "kein Gateway") {
		t.Fatalf("route %+v", r)
	}
	if code := admin.do("POST", "/proxy/routes", route, nil); code != 409 {
		t.Fatalf("duplicate: %d", code)
	}
	// The hostname is unique over all hosts.
	other := map[string]any{"environmentId": "env-local", "kind": "http", "hostname": "shop.example.de",
		"target": map[string]any{"kind": "service", "project": "x", "service": "y", "port": 80}}
	if code := admin.do("POST", "/proxy/routes", other, nil); code != 409 {
		t.Fatalf("same hostname on another host: %d", code)
	}
	// A path of the hostname on another host is refused.
	other["pathPrefix"] = "/api"
	if code := admin.do("POST", "/proxy/routes", other, nil); code != 409 {
		t.Fatalf("path on another host: %d", code)
	}
	for name, bad := range map[string]map[string]any{
		"old tls":  {"environmentId": "env-far", "kind": "http", "hostname": "a.example.de", "tls": "dns01", "target": map[string]any{"kind": "service", "project": "shop", "service": "web", "port": 80}},
		"tcp 443":  {"environmentId": "env-far", "kind": "tcp", "hostname": "a.example.de", "entryPort": 443, "target": map[string]any{"kind": "service", "project": "shop", "service": "web", "port": 80}},
		"tcp waf":  {"environmentId": "env-far", "kind": "tcp", "hostname": "a.example.de", "entryPort": 2222, "waf": true, "target": map[string]any{"kind": "service", "project": "git", "service": "ssh", "port": 22}},
		"ui far":   {"environmentId": "env-far", "kind": "http", "hostname": "con10er.example.de", "target": map[string]any{"kind": "ui"}},
		"login l4": {"environmentId": "env-far", "kind": "tcp", "hostname": "a.example.de", "entryPort": 2222, "routeLogin": true, "target": map[string]any{"kind": "service", "project": "git", "service": "ssh", "port": 22}},
	} {
		if code := admin.do("POST", "/proxy/routes", bad, nil); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	// Path routes may strip their prefix; without a path it is dropped.
	path := map[string]any{"environmentId": "env-far", "kind": "http", "hostname": "shop.example.de", "pathPrefix": "/api",
		"stripPrefix": true, "target": map[string]any{"kind": "service", "project": "shop", "service": "api", "port": 3000}}
	var pr api.ProxyRoute
	if code := admin.do("POST", "/proxy/routes", path, &pr); code != 201 || !pr.StripPrefix || pr.PathPrefix != "/api" {
		t.Fatalf("path route: %d %+v", code, pr)
	}
	delete(path, "stripPrefix")
	if code := admin.do("PUT", "/proxy/routes/"+pr.Id, path, &pr); code != 200 || !pr.StripPrefix {
		t.Fatalf("strip prefix kept on update: %d %+v", code, pr)
	}
	path["stripPrefix"] = false
	if code := admin.do("PUT", "/proxy/routes/"+pr.Id, path, &pr); code != 200 || pr.StripPrefix {
		t.Fatalf("strip prefix off: %d %+v", code, pr)
	}
	if code := admin.do("DELETE", "/proxy/routes/"+pr.Id, nil, nil); code != 204 {
		t.Fatalf("delete path route: %d", code)
	}
	tcp := map[string]any{"environmentId": "env-far", "kind": "tcp", "hostname": "git.example.de", "entryPort": 2222,
		"target": map[string]any{"kind": "service", "project": "git", "service": "ssh", "port": 22}}
	var tr api.ProxyRoute
	if code := admin.do("POST", "/proxy/routes", tcp, &tr); code != 201 || tr.Tls != "none" || tr.Certificate.Status != "none" {
		t.Fatalf("tcp: %d %+v", code, tr)
	}
	tcp["environmentId"], tcp["hostname"] = "env-local", "other.example.de"
	if code := admin.do("POST", "/proxy/routes", tcp, nil); code != 409 {
		t.Fatalf("tcp port twice: %d", code)
	}
	route["hostname"], route["routeLogin"] = "www.example.de", false
	if code := admin.do("PUT", "/proxy/routes/"+r.Id, route, &r); code != 200 || r.RouteLogin || r.Hostname != "www.example.de" {
		t.Fatalf("update: %+v", r)
	}
	var list []api.ProxyRoute
	if code := viewer.do("GET", "/proxy/routes", nil, &list); code != 200 || len(list) != 2 {
		t.Fatalf("viewer list: %d %d", code, len(list))
	}
	if code := viewer.do("DELETE", "/proxy/routes/"+r.Id, nil, nil); code != 403 {
		t.Fatalf("viewer delete: %d", code)
	}
	// Without GateControl the sync marks the routes as not synced.
	if err := e.h.syncRoutes(ctx, false); err == nil {
		t.Fatal("sync without connection")
	}
	if got, _ := e.db.GetProxyRoute(ctx, r.Id); got.Sync.Status != "skipped" || got.Sync.Code != "not_connected" {
		t.Fatalf("sync state %+v", got.Sync)
	}
	var c api.GateControlConnection
	if code := viewer.do("GET", "/gatecontrol", nil, &c); code != 200 || c.Connected || c.InstallationId == "" || deref(c.GatewayImage) == "" {
		t.Fatalf("connection: %d %+v", code, c)
	}

	settings := map[string]any{"defaults": map[string]any{"redirectHttps": true, "hsts": false, "maxUploadMb": 100}}
	var s api.ProxySettings
	if code := admin.do("PUT", "/proxy/settings", settings, &s); code != 200 || s.Defaults.Hsts || s.Defaults.MaxUploadMb != 100 || s.Acme != nil {
		t.Fatalf("settings: %d %+v", code, s)
	}
	if code := viewer.do("PUT", "/proxy/settings", settings, nil); code != 403 {
		t.Fatalf("viewer settings: %d", code)
	}
	if code := admin.do("DELETE", "/proxy/routes/"+r.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	e.h.gc.wg.Wait()
	events, _ := e.db.ListAudit(ctx, store.AuditFilter{ActionPrefix: "proxy."})
	if len(events) < 5 {
		t.Fatalf("audit events %d", len(events))
	}
}

// TestGateControlAPI connects to a fake GateControl, sets up gateways on a
// host without Docker connection (state error, no container) and syncs the
// routes: mapping, conflict, an idempotent second run, certificates,
// access log and disconnect.
func TestGateControlAPI(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.Gateway.Interval = -1 })
	ctx := context.Background()
	if err := e.db.CreateEnvironment(ctx, store.Environment{ID: "env-far", Name: "srv-far", Kind: store.EnvironmentAgent,
		CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer-gc", auth.RoleViewer)
	if code := viewer.do("POST", "/gatecontrol/connect", map[string]any{"url": "https://gc.example.de", "token": "x"}, nil); code != 403 {
		t.Fatalf("viewer connect: %d", code)
	}
	if code := admin.do("POST", "/gatecontrol/connect", map[string]any{"url": "http://gc.example.de", "token": "x"}, nil); code != 400 {
		t.Fatalf("http url: %d", code)
	}
	f := gctest.New(fakeGCToken)
	defer f.Close()
	var tr api.GateControlTestResult
	if code := admin.do("POST", "/gatecontrol/test", map[string]any{"url": f.URL, "token": "wrong"}, &tr); code != 200 || tr.Ok ||
		deref(tr.ErrorCode) != gatecontrol.CodeUnauthorized {
		t.Fatalf("test wrong token: %d %+v", code, tr)
	}
	if code := admin.do("POST", "/gatecontrol/test", map[string]any{"url": f.URL, "token": fakeGCToken}, &tr); code != 200 || !tr.Ok ||
		deref(tr.Bound) || deref(tr.PublicIpv4) != "203.0.113.5" {
		t.Fatalf("test: %d %+v", code, tr)
	}
	f.Close()
	f = connectFakeGC(t, admin)
	var c api.GateControlConnection
	if code := viewer.do("GET", "/gatecontrol", nil, &c); code != 200 || !c.Connected || deref(c.PublicIpv4) != "203.0.113.5" ||
		c.License == nil || c.License.Plan != "pro" || deref(c.ApiLevel) != 1 || deref(c.Url) != f.URL {
		t.Fatalf("connection: %+v", c)
	}
	if !deref(c.Extended) || c.Token == nil || c.Token.CreatedAt == nil || c.Token.Scope != "integration" {
		t.Fatalf("token info: %+v %+v", c.Extended, c.Token)
	}
	if f.Bound != c.InstallationId {
		t.Fatalf("bound %q, installation %q", f.Bound, c.InstallationId)
	}
	stored, _, _ := e.db.LookupSetting(ctx, settingGCConnection)
	if strings.Contains(stored, fakeGCToken) {
		t.Fatal("token stored in plain text")
	}
	// A second server needs a disconnect first.
	if code := admin.do("POST", "/gatecontrol/connect", map[string]any{"url": "https://gc2.example.de", "token": "x"}, nil); code != 409 {
		t.Fatalf("second server: %d", code)
	}

	// Mode proposal: agent host without known public IPv4 → tunnel.
	var sug api.GatewaySuggestion
	if code := viewer.do("GET", "/environments/env-far/gateway/suggestion", nil, &sug); code != 200 || sug.Mode != "tunnel" ||
		sug.Reason != "no_public_ipv4" || deref(sug.GatecontrolIpv4) != "203.0.113.5" {
		t.Fatalf("suggestion: %d %+v", code, sug)
	}
	if code := viewer.do("PUT", "/environments/env-far/gateway", map[string]any{"mode": "tunnel"}, nil); code != 403 {
		t.Fatalf("viewer setup: %d", code)
	}
	if code := admin.do("PUT", "/environments/env-far/gateway", map[string]any{"mode": "direct"}, nil); code != 400 {
		t.Fatalf("direct without address: %d", code)
	}
	var gd api.GatewayDetail
	if code := admin.do("PUT", "/environments/env-far/gateway", map[string]any{"mode": "tunnel"}, &gd); code != 200 || !gd.Gateway.Configured {
		t.Fatalf("setup: %d %+v", code, gd)
	}
	e.h.gc.wg.Wait()
	// Created and paired in GateControl; the container cannot start (host not connected).
	g, err := e.db.GetGatewayHost(ctx, "env-far")
	if err != nil || g.GCGatewayID == 0 || len(g.EnvSecret) == 0 || g.State != "error" || !strings.Contains(g.Message, "nicht verbunden") {
		t.Fatalf("gateway %+v %v", g, err)
	}
	if plain, err := e.h.opts.Secrets.Open(g.EnvSecret, gatewayEnvAAD+"env-far"); err != nil || !strings.Contains(string(plain), "GC_TRANSPORT=tunnel") {
		t.Fatalf("gateway.env %q %v", plain, err)
	}
	if code := admin.do("GET", "/environments/env-far/gateway", nil, &gd); code != 200 || len(gd.Steps) != 6 || gd.Steps[0].State != "done" ||
		gd.Steps[1].State != "done" || gd.Steps[2].State != "failed" || len(gd.Checks) != 5 {
		t.Fatalf("detail %+v", gd.Steps)
	}

	// The test of the other direction (V0.2) fills the open checks.
	if code := admin.do("POST", "/environments/env-far/gateway/check", nil, &gd); code != 200 || gd.CheckedAt == nil {
		t.Fatalf("check: %d %+v", code, gd.Checks)
	}
	for _, c := range gd.Checks {
		if c.Id == "gc_to_gateway" && (c.State != "ok" || deref(c.LatencyMs) != 23) || c.Id == "probe" && c.State != "ok" {
			t.Fatalf("check %s: %+v", c.Id, c)
		}
	}
	var gws []api.Gateway
	if code := viewer.do("GET", "/gatecontrol/gateways", nil, &gws); code != 200 {
		t.Fatal(code)
	}
	for _, x := range gws {
		if x.EnvironmentId == "env-far" && (x.RequestsPerMinute == nil || *x.RequestsPerMinute != 12.5) {
			t.Fatalf("requests per minute %+v", x.RequestsPerMinute)
		}
	}
	// WAF as default for all routes; GateControl applies the routes without it (no license).
	f.Lock(func(f *gctest.Fake) { f.InfoValue.License.WAF = false })
	var ps api.ProxySettings
	if code := admin.do("PUT", "/proxy/settings", map[string]any{"defaults": map[string]any{"redirectHttps": true, "hsts": true,
		"maxUploadMb": 0, "waf": true}}, &ps); code != 200 || !deref(ps.Defaults.Waf) || !deref(ps.WafSupported) {
		t.Fatalf("waf default: %d %+v", code, ps)
	}

	// Routes: one HTTP with path, one TCP, one conflicting with a manual route in GateControl.
	f.Lock(func(f *gctest.Fake) { f.ManualDomains["status.example.de"] = true })
	mk := func(body map[string]any) api.ProxyRoute {
		var r api.ProxyRoute
		if code := admin.do("POST", "/proxy/routes", body, &r); code != 201 {
			t.Fatalf("route %v: %d", body["hostname"], code)
		}
		return r
	}
	main := mk(map[string]any{"environmentId": "env-far", "kind": "http", "hostname": "shop.example.de", "routeLogin": true,
		"target": map[string]any{"kind": "service", "project": "shop", "service": "web", "port": 8080}})
	api1 := mk(map[string]any{"environmentId": "env-far", "kind": "http", "hostname": "shop.example.de", "pathPrefix": "/api",
		"target": map[string]any{"kind": "service", "project": "shop", "service": "api", "port": 3000}})
	mk(map[string]any{"environmentId": "env-far", "kind": "tcp", "hostname": "git.example.de", "entryPort": 2222,
		"target": map[string]any{"kind": "service", "project": "gitea", "service": "server", "port": 22}})
	mqtt := mk(map[string]any{"environmentId": "env-far", "kind": "tcp", "hostname": "mqtt.example.de", "entryPort": 8883, "tls": "auto",
		"target": map[string]any{"kind": "service", "project": "shop", "service": "mqtt", "port": 1883}})
	conflict := mk(map[string]any{"environmentId": "env-far", "kind": "http", "hostname": "status.example.de",
		"target": map[string]any{"kind": "service", "project": "monitoring", "service": "uptime", "port": 3001}})
	e.h.gc.wg.Wait()
	if err := e.h.syncRoutes(ctx, false); err != nil {
		t.Fatal(err)
	}
	specs := f.Routes()
	sp, ok := specs[main.Id]
	if m := specs[mqtt.Id]; m.L4 == nil || m.L4.TLS != "terminate" {
		t.Fatalf("mqtt spec %+v", m.L4)
	}
	if sp.HTTP == nil || sp.HTTP.WAF == nil || !*sp.HTTP.WAF {
		t.Fatalf("waf not sent: %+v", sp.HTTP)
	}
	if got, _ := e.db.GetProxyRoute(ctx, main.Id); got.Sync.Code != "license_limit" {
		t.Fatalf("waf license hint: %+v", got.Sync)
	}
	if !ok || len(specs) != 3 || sp.GatewayID != g.GCGatewayID || !sp.HTTP.RouteLogin || sp.HTTP.Target.Host != "web.shop_default" ||
		len(sp.HTTP.Paths) != 1 || sp.HTTP.Paths[0].Prefix != "/api" || sp.HTTP.Paths[0].Target.Host != "api.shop_default" {
		t.Fatalf("specs %+v", specs)
	}
	var conflicts []api.GateControlConflict
	if code := viewer.do("GET", "/gatecontrol/conflicts", nil, &conflicts); code != 200 || len(conflicts) != 1 ||
		conflicts[0].Code != gatecontrol.CodeConflictDomain || deref(conflicts[0].RouteId) != conflict.Id {
		t.Fatalf("conflicts: %d %+v", code, conflicts)
	}
	got, _ := e.db.GetProxyRoute(ctx, api1.Id)
	if got.Sync.Status != gatecontrol.StatusApplied && got.Sync.Status != gatecontrol.StatusUnchanged || got.Sync.GCRouteID == 0 {
		t.Fatalf("path route sync %+v", got.Sync)
	}
	puts := f.CallCount("PUT /api/v1/integrations/con10er/routes")
	// Second run without changes: nothing is sent (the conflict is sent again).
	if err := e.h.syncRoutes(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := e.h.syncRoutes(ctx, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.db.GetProxyRoute(ctx, main.Id); got.Sync.Status != gatecontrol.StatusUnchanged || got.Sync.Protection == "{}" {
		t.Fatalf("second run %+v", got.Sync)
	}
	if f.CallCount("PUT /api/v1/integrations/con10er/routes") != puts+2 {
		t.Fatalf("puts %d → %d", puts, f.CallCount("PUT /api/v1/integrations/con10er/routes"))
	}
	var rl []api.ProxyRoute
	if code := viewer.do("GET", "/proxy/routes", nil, &rl); code != 200 {
		t.Fatal(code)
	}
	for _, r := range rl {
		if r.Id == main.Id && (r.Protection == nil || deref(r.Protection.RouteAuth) != "password" || r.Sync.UiUrl == nil) {
			t.Fatalf("protection %+v %+v", r.Protection, r.Sync)
		}
	}

	// Certificates come from GateControl; retry asks it again.
	na := time.Now().Add(10 * 24 * time.Hour).UTC()
	f.SetCertificate(gatecontrol.Certificate{Domain: "shop.example.de", Status: "valid", Issuer: "Let's Encrypt", NotAfter: &na})
	if err := e.h.syncCertificates(ctx); err != nil {
		t.Fatal(err)
	}
	var certs []api.ProxyCertificate
	if code := viewer.do("GET", "/proxy/certificates", nil, &certs); code != 200 || len(certs) != 2 || certs[1].Name != "shop.example.de" ||
		certs[1].Status != "expiring" || deref(certs[1].EnvironmentName) != "srv-far" || certs[0].Name != "mqtt.example.de" {
		t.Fatalf("certs: %d %+v", code, certs)
	}
	if code := viewer.do("POST", "/proxy/certificates/shop.example.de/retry", nil, nil); code != 403 {
		t.Fatalf("viewer retry: %d", code)
	}
	if code := admin.do("POST", "/proxy/certificates/shop.example.de/retry", nil, nil); code != 202 || len(f.Retried()) != 1 {
		t.Fatalf("retry: %d %v", code, f.Retried())
	}

	// Access log of the routes of this installation.
	f.Lock(func(f *gctest.Fake) {
		f.Access = []gatecontrol.AccessEntry{
			{TS: time.Now().UTC(), Domain: "shop.example.de", Path: "/api/x", Status: 200, Method: "GET", DurationMS: 12, GatewayID: g.GCGatewayID},
			{TS: time.Now().UTC().Add(-time.Second), Domain: "shop.example.de", Path: "/", Status: 401, Method: "GET", GatewayID: g.GCGatewayID},
		}
	})
	var al api.ProxyAccessLog
	if code := viewer.do("GET", "/gatecontrol/access-log", nil, &al); code != 200 || len(al.Entries) != 2 ||
		deref(al.Entries[0].Target) != "api:3000" || deref(al.Entries[1].Note) != "auth" || deref(al.RequestsPerMinute) != 2 {
		t.Fatalf("access log: %d %+v", code, al)
	}

	// Sync now, then remove the gateway: GateControl drops it with its routes.
	var sr api.GateControlSyncResult
	if code := admin.do("POST", "/gatecontrol/sync", nil, &sr); code != 202 || sr.Gateways != 1 {
		t.Fatalf("sync: %d %+v", code, sr)
	}
	e.h.gc.wg.Wait()
	if code := admin.do("DELETE", "/environments/env-far/gateway", nil, nil); code != 204 {
		t.Fatalf("remove gateway: %d", code)
	}
	e.h.gc.wg.Wait()
	if len(f.Gateways()) != 0 {
		t.Fatalf("gateways left in GateControl: %v", f.Gateways())
	}
	if code := admin.do("DELETE", "/gatecontrol", nil, &c); code != 200 || c.Connected {
		t.Fatalf("disconnect: %d %+v", code, c)
	}
	e.h.gc.wg.Wait()
	if len(f.Routes()) != 0 {
		t.Fatalf("routes left in GateControl: %v", f.Routes())
	}
	events, _ := e.db.ListAudit(ctx, store.AuditFilter{ActionPrefix: "gatecontrol."})
	if len(events) < 3 {
		t.Fatalf("audit events %d", len(events))
	}
	events, _ = e.db.ListAudit(ctx, store.AuditFilter{ActionPrefix: "gateway."})
	if len(events) < 3 {
		t.Fatalf("gateway audit events %d", len(events))
	}
}

func TestWithAllowTargets(t *testing.T) {
	env := []byte("GC_SERVER_URL=https://gc\nGC_ALLOW_TARGETS=old:1\n")
	got := string(withAllowTargets(env, []string{"host.docker.internal:8080"}))
	if got != "GC_SERVER_URL=https://gc\nGC_ALLOW_TARGETS=host.docker.internal:8080\n" {
		t.Fatalf("allow: %q", got)
	}
	if got := string(withAllowTargets(env, nil)); got != "GC_SERVER_URL=https://gc\n" {
		t.Fatalf("none: %q", got)
	}
}

// Against a GateControl without contract V0.2 the new checks stay unknown.
func TestGatewayChecksV01(t *testing.T) {
	g := store.GatewayHost{Mode: "direct"}
	for _, c := range gatewayChecks(g, gatewayRuntime{}, "https://gc", false) {
		if (c.Id == "gc_to_gateway" || c.Id == "probe" || c.Id == "port_outside") && (c.State != "unknown" || !strings.Contains(deref(c.Detail), "V0.2")) {
			t.Fatalf("%s: %+v", c.Id, c)
		}
	}
}

// The heartbeat check names the URL of GateControl with its real scheme.
func TestGatewayChecksServerURL(t *testing.T) {
	g := store.GatewayHost{Mode: "tunnel"}
	for _, tc := range []struct{ url, want string }{
		{"https://gc.example.de", "HTTPS an https://gc.example.de"},
		{"http://127.0.0.1:13000", "HTTP an http://127.0.0.1:13000"},
	} {
		rt := gatewayRuntime{report: &gatecontrol.Gateway{Paired: true, Alive: true}}
		c := gatewayChecks(g, rt, tc.url, true)[0]
		if c.Id != "gateway_to_gc" || deref(c.Detail) != tc.want || c.Values == nil || (*c.Values)[0] != tc.url {
			t.Fatalf("%s: %+v", tc.url, c)
		}
	}
}
