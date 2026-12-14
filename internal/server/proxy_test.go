package server

import (
	"context"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// TestProxyAPI covers routes, settings, DNS providers and permissions. The
// routes live on an environment without a Docker connection, so no proxy
// container is started on the test machine.
func TestProxyAPI(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.Proxy.Interval = -1 })
	ctx := context.Background()
	if err := e.db.CreateEnvironment(ctx, store.Environment{ID: "env-far", Name: "srv-far", Kind: store.EnvironmentAgent,
		CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer-proxy", auth.RoleViewer)

	route := map[string]any{"environmentId": "env-far", "kind": "http", "hostname": "Shop.Example.de",
		"target":  map[string]any{"kind": "service", "project": "shop", "service": "web", "port": 8080},
		"ipAllow": []string{"10.0.0.0/8"}, "basicAuth": []map[string]any{{"username": "chef", "password": "geheim-123"}}}
	var r api.ProxyRoute
	if code := admin.do("POST", "/proxy/routes", route, &r); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if r.Hostname != "shop.example.de" || len(r.BasicAuthUsers) != 1 || r.BasicAuthUsers[0] != "chef" || r.Certificate.Status != "pending" {
		t.Fatalf("route %+v", r)
	}
	stored, _ := e.db.GetProxyRoute(ctx, r.Id)
	if len(stored.BasicAuth) == 0 || string(stored.BasicAuth) == "chef" {
		t.Fatal("basic auth not sealed")
	}
	if code := admin.do("POST", "/proxy/routes", route, nil); code != 409 {
		t.Fatalf("duplicate: %d", code)
	}
	bad := map[string]any{"environmentId": "env-far", "kind": "http", "hostname": "a.example.de", "certDomain": "*.example.de", "tls": "http01",
		"target": map[string]any{"kind": "service", "project": "shop", "service": "web", "port": 80}}
	if code := admin.do("POST", "/proxy/routes", bad, nil); code != 400 {
		t.Fatalf("wildcard with http01: %d", code)
	}
	ui := map[string]any{"environmentId": "env-far", "kind": "http", "hostname": "con10er.example.de", "target": map[string]any{"kind": "ui"}}
	if code := admin.do("POST", "/proxy/routes", ui, nil); code != 400 {
		t.Fatalf("ui on a remote host: %d", code)
	}
	// Update without basicAuth keeps the users.
	route["hostname"], route["basicAuth"] = "www.example.de", nil
	delete(route, "basicAuth")
	if code := admin.do("PUT", "/proxy/routes/"+r.Id, route, &r); code != 200 || len(r.BasicAuthUsers) != 1 || r.Hostname != "www.example.de" {
		t.Fatalf("update: %+v", r)
	}
	var list []api.ProxyRoute
	if code := viewer.do("GET", "/proxy/routes", nil, &list); code != 200 || len(list) != 1 {
		t.Fatalf("viewer list: %d %d", code, len(list))
	}
	if code := viewer.do("DELETE", "/proxy/routes/"+r.Id, nil, nil); code != 403 {
		t.Fatalf("viewer delete: %d", code)
	}
	var hosts []api.ProxyHost
	if code := viewer.do("GET", "/proxy/hosts", nil, &hosts); code != 200 || len(hosts) != 2 {
		t.Fatalf("hosts: %d %d", code, len(hosts))
	}
	for _, h := range hosts {
		if h.EnvironmentId == "env-far" && (!h.Configured || h.RoutesHttp != 1) {
			t.Fatalf("host %+v", h)
		}
	}

	settings := map[string]any{"acme": map[string]any{"email": "admin@example.de", "defaultChallenge": "dns01", "staging": true},
		"defaults": map[string]any{"redirectHttps": true, "hsts": false, "securityHeaders": true, "maxUploadMb": 0, "accessLogDays": 7}}
	var s api.ProxySettings
	if code := admin.do("PUT", "/proxy/settings", settings, &s); code != 200 || !s.Acme.Staging || s.Defaults.Hsts || s.Defaults.AccessLogDays != 7 {
		t.Fatalf("settings: %d %+v", code, s)
	}
	if code := viewer.do("PUT", "/proxy/settings", settings, nil); code != 403 {
		t.Fatalf("viewer settings: %d", code)
	}
	prov := map[string]any{"zone": "example.de", "provider": "hetzner", "credentials": map[string]string{"HETZNER_API_KEY": "geheim"}}
	var p api.AcmeDnsProvider
	if code := admin.do("POST", "/proxy/dns-providers", prov, &p); code != 200 || len(p.Variables) != 1 {
		t.Fatalf("dns provider: %d %+v", code, p)
	}
	// With a DNS provider and DNS-01 as default, the route resolves to it.
	providers, err := e.h.dnsProviders(ctx)
	if err != nil || len(providers) != 1 || providers[0].Env["HETZNER_API_KEY"] != "geheim" {
		t.Fatalf("providers %+v %v", providers, err)
	}
	prov["credentials"] = map[string]string{"HETZNER_API_KEY": ""}
	if code := admin.do("POST", "/proxy/dns-providers", prov, nil); code != 400 {
		t.Fatalf("missing token: %d", code)
	}
	if code := admin.do("DELETE", "/proxy/routes/"+r.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	events, _ := e.db.ListAudit(ctx, store.AuditFilter{ActionPrefix: "proxy."})
	if len(events) < 5 {
		t.Fatalf("audit events %d", len(events))
	}
}
