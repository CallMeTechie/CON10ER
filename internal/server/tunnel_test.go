package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// cloudflareStub answers the Cloudflare API calls of the API mode with one
// account and the zone example.de.
type cloudflareStub struct {
	mu      sync.Mutex
	tunnels int
	ingress []any
	records map[string]string // name → id
	calls   []string
}

func (c *cloudflareStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, r.Method+" "+r.URL.Path)
	ok := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": v}) }
	if r.Header.Get("Authorization") != "Bearer cf-api-token-0123456789abcdef" {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []any{map[string]any{"code": 9109, "message": "Invalid access token"}}})
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	p := r.URL.Path
	switch {
	case p == "/accounts":
		ok([]any{map[string]string{"id": "0123456789abcdef0123456789abcdef", "name": "Heim"}})
	case strings.HasSuffix(p, "/cfd_tunnel") && r.Method == http.MethodGet:
		ok([]any{})
	case strings.HasSuffix(p, "/cfd_tunnel") && r.Method == http.MethodPost:
		c.tunnels++
		ok(map[string]any{"id": "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", "name": body["name"]})
	case strings.HasSuffix(p, "/token"):
		ok("eyJ-api-created-token")
	case strings.HasSuffix(p, "/configurations"):
		c.ingress = body["config"].(map[string]any)["ingress"].([]any)
		ok(nil)
	case p == "/zones":
		if r.URL.Query().Get("name") == "example.de" {
			ok([]any{map[string]string{"id": "zone1", "name": "example.de"}})
			return
		}
		ok([]any{})
	case strings.HasSuffix(p, "/dns_records") && r.Method == http.MethodGet:
		ok([]any{})
	case strings.HasSuffix(p, "/dns_records") && r.Method == http.MethodPost:
		id := "rec-" + body["name"].(string)
		c.records[body["name"].(string)] = id
		ok(map[string]any{"id": id, "type": "CNAME", "name": body["name"], "content": body["content"]})
	case strings.Contains(p, "/dns_records/") && r.Method == http.MethodDelete:
		for n, id := range c.records {
			if strings.HasSuffix(p, "/"+id) {
				delete(c.records, n)
			}
		}
		ok(nil)
	case strings.HasSuffix(p, "/connections"):
		ok(nil)
	case strings.Contains(p, "/cfd_tunnel/") && r.Method == http.MethodDelete:
		c.tunnels--
		ok(nil)
	default:
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false})
	}
}

func tunnelToken(id string) string {
	b, _ := json.Marshal(map[string]string{"a": "0123456789abcdef0123456789abcdef", "t": id, "s": base64.StdEncoding.EncodeToString([]byte("geheimes-geheimnis-32-bytes-lang"))})
	return base64.StdEncoding.EncodeToString(b)
}

// TestTunnelAPI covers both setup modes, the secrets, permissions and the
// Cloudflare sync against a stub. The host has no Docker connection, so no
// container starts on the test machine.
func TestTunnelAPI(t *testing.T) {
	cf := &cloudflareStub{records: map[string]string{}}
	cfSrv := httptest.NewServer(cf)
	t.Cleanup(cfSrv.Close)
	e := newEnvWith(t, func(o *Options) { o.Proxy.Interval = -1; o.Proxy.CloudflareAPI = cfSrv.URL })
	ctx := context.Background()
	if err := e.db.CreateEnvironment(ctx, store.Environment{ID: "env-nas", Name: "nas-keller", Kind: store.EnvironmentAgent,
		CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer-tunnel", auth.RoleViewer)
	route := map[string]any{"environmentId": "env-nas", "kind": "http", "hostname": "cloud.example.de",
		"target": map[string]any{"kind": "service", "project": "nextcloud", "service": "app", "port": 80}}
	if code := admin.do("POST", "/proxy/routes", route, nil); code != 201 {
		t.Fatalf("route: %d", code)
	}
	tcp := map[string]any{"environmentId": "env-nas", "kind": "tcp", "hostname": "git.example.de", "entryPort": 2222, "tls": "none",
		"target": map[string]any{"kind": "service", "project": "gitea", "service": "server", "port": 22}}
	if code := admin.do("POST", "/proxy/routes", tcp, nil); code != 201 {
		t.Fatalf("tcp route: %d", code)
	}

	// Not configured: hostnames are listed as missing, TCP separately.
	var st api.ProxyTunnel
	if code := viewer.do("GET", "/environments/env-nas/proxy/tunnel", nil, &st); code != 200 || st.Configured ||
		st.Origin != "http://con10er-proxy:8880" || len(st.Hostnames) != 2 {
		t.Fatalf("empty: %d %+v", code, st)
	}
	for _, hn := range st.Hostnames {
		if hn.Hostname == "git.example.de" && hn.Status != "tcp" || hn.Hostname == "cloud.example.de" && hn.Status != "missing" {
			t.Fatalf("hostname %+v", hn)
		}
	}

	// Token mode: the command from the dashboard is accepted, the token is
	// sealed and never returned.
	id := "11111111-2222-3333-4444-555555555555"
	in := map[string]any{"mode": "token", "token": "sudo cloudflared service install " + tunnelToken(id)}
	if code := viewer.do("PUT", "/environments/env-nas/proxy/tunnel", in, nil); code != 403 {
		t.Fatalf("viewer configure: %d", code)
	}
	if code := admin.do("PUT", "/environments/env-nas/proxy/tunnel", map[string]any{"mode": "token", "token": "kaputt"}, nil); code != 400 {
		t.Fatalf("bad token: %d", code)
	}
	if code := admin.do("PUT", "/environments/env-nas/proxy/tunnel", in, &st); code != 200 || !st.Configured || st.TunnelId == nil ||
		*st.TunnelId != id || *st.CnameTarget != id+".cfargotunnel.com" {
		t.Fatalf("configure: %d %+v", code, st)
	}
	rec, err := e.db.GetProxyTunnel(ctx, "env-nas")
	if err != nil || len(rec.Token) == 0 || strings.Contains(string(rec.Token), "eyJ") {
		t.Fatalf("token not sealed: %v", err)
	}
	if ph, err := e.db.GetProxyHost(ctx, "env-nas"); err != nil || !ph.Enabled {
		t.Fatalf("proxy host not created: %+v %v", ph, err)
	}
	raw, _ := json.Marshal(st)
	if strings.Contains(string(raw), "eyJ") {
		t.Fatal("token in the response")
	}
	// Keeping the stored token without sending it again.
	if code := admin.do("PUT", "/environments/env-nas/proxy/tunnel", map[string]any{"mode": "token"}, nil); code != 200 {
		t.Fatalf("keep token: %d", code)
	}

	// The route list marks the HTTP route: TLS at Cloudflare.
	var routes []api.ProxyRoute
	admin.do("GET", "/proxy/routes", nil, &routes)
	for _, r := range routes {
		if r.Kind == "http" && r.Certificate.Status != api.ProxyRouteCertificateStatusEdge {
			t.Fatalf("certificate behind tunnel: %+v", r.Certificate)
		}
	}

	if code := admin.do("PUT", "/environments/env-nas/proxy/tunnel/enabled", map[string]any{"enabled": false}, &st); code != 200 ||
		st.Enabled || st.State != api.ProxyTunnelStateStopped {
		t.Fatalf("disable: %d %+v", code, st)
	}
	var list []api.ProxyTunnel
	if code := viewer.do("GET", "/proxy/tunnels", nil, &list); code != 200 || len(list) != 2 {
		t.Fatalf("list: %d %d", code, len(list))
	}

	// API mode: CON10ER creates tunnel, ingress and CNAME at Cloudflare.
	if code := admin.do("PUT", "/environments/env-nas/proxy/tunnel", map[string]any{"mode": "api", "apiToken": "zu kurz"}, nil); code != 400 {
		t.Fatalf("bad api token: %d", code)
	}
	apiIn := map[string]any{"mode": "api", "apiToken": "cf-api-token-0123456789abcdef"}
	if code := admin.do("PUT", "/environments/env-nas/proxy/tunnel", apiIn, &st); code != 200 || *st.Mode != api.ProxyTunnelModeApi ||
		*st.TunnelName != "con10er-nas-keller" {
		t.Fatalf("api mode: %d %+v", code, st)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		rec, _ = e.db.GetProxyTunnel(ctx, "env-nas")
		if rec.TunnelID == "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee" && len(rec.DNSRecords) == 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if rec.TunnelID != "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee" || len(rec.DNSRecords) != 1 || rec.DNSRecords[0].Hostname != "cloud.example.de" ||
		rec.AccountID != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("synced %+v", rec)
	}
	cf.mu.Lock()
	ingress := cf.ingress
	cf.mu.Unlock()
	if len(ingress) != 2 || ingress[0].(map[string]any)["service"] != "http://con10er-proxy:8880" {
		t.Fatalf("ingress %+v", ingress)
	}
	if code := admin.do("GET", "/environments/env-nas/proxy/tunnel", nil, &st); code != 200 || *st.DnsRecords != 1 {
		t.Fatalf("status: %+v", st)
	}
	for _, hn := range st.Hostnames {
		if hn.Hostname == "cloud.example.de" && hn.Status != "routed" {
			t.Fatalf("routed: %+v", hn)
		}
	}

	// Removing with cleanup deletes the record and the tunnel at Cloudflare.
	if code := admin.do("DELETE", "/environments/env-nas/proxy/tunnel?cleanup=true", nil, nil); code != 204 {
		t.Fatalf("remove: %d", code)
	}
	cf.mu.Lock()
	left, tunnels := len(cf.records), cf.tunnels
	cf.mu.Unlock()
	if left != 0 || tunnels != 0 {
		t.Fatalf("cleanup: records %d tunnels %d", left, tunnels)
	}
	if _, err := e.db.GetProxyTunnel(ctx, "env-nas"); !isStoreNotFound(err) {
		t.Fatalf("tunnel record: %v", err)
	}
	events, _ := e.db.ListAudit(ctx, store.AuditFilter{ActionPrefix: "proxy.tunnel."})
	if len(events) < 5 {
		t.Fatalf("audit events %d", len(events))
	}
	for _, ev := range events {
		if strings.Contains(ev.Details, "eyJ") || strings.Contains(ev.Details, "cf-api-token") {
			t.Fatalf("secret in audit: %s", ev.Details)
		}
	}
}
