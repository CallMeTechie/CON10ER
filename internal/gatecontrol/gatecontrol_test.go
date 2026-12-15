package gatecontrol_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/gatecontrol"
	"github.com/callmetechie/con10er/internal/gatecontrol/gctest"
	"github.com/callmetechie/con10er/internal/routes"
)

func bp(b bool) *bool { return &b }

func svc(id, host, path, service string, port int) routes.Route {
	return routes.Route{ID: id, Kind: routes.KindHTTP, Hostname: host, PathPrefix: path, TargetKind: routes.TargetService, Project: "shop",
		Service: service, Port: port, TLS: routes.TLSAuto, Enabled: true}
}

func TestBuildMapping(t *testing.T) {
	main := svc("r1", "shop.example.de", "", "web", 8080)
	main.RouteLogin = true
	main.Options.IPAllow = []string{"198.51.100.7", "10.1.2.3/8"}
	main.Options.HSTS = bp(false)
	api := svc("r2", "shop.example.de", "/api", "api", 3000)
	off := svc("r3", "shop.example.de", "/old", "old", 80)
	off.Enabled = false
	plain := svc("r4", "plain.example.de", "", "web", 80)
	plain.TLS = routes.TLSNone
	tcp := routes.Route{ID: "r5", Kind: routes.KindTCP, Hostname: "git.example.de", EntryPort: 2222, TargetKind: routes.TargetService,
		Project: "gitea", Service: "server", Port: 22, TLS: routes.TLSNone, Enabled: true}
	orphan := svc("r6", "lonely.example.de", "/x", "x", 80)
	nogw := svc("r7", "nogw.example.de", "", "web", 80)
	items := []gatecontrol.Item{
		{Route: main, GatewayID: 17, Target: gatecontrol.Target{Host: "shop-web-1", Port: 8080}},
		{Route: api, GatewayID: 17, Target: gatecontrol.Target{Host: "shop-api-1", Port: 3000}},
		{Route: off, GatewayID: 17, Target: gatecontrol.Target{Host: "shop-old-1", Port: 80}},
		{Route: plain, GatewayID: 17, Target: gatecontrol.Target{Host: "shop-web-1", Port: 80}},
		{Route: tcp, GatewayID: 18, Target: gatecontrol.Target{Host: "gitea-server-1", Port: 22}},
		{Route: orphan, GatewayID: 17, Target: gatecontrol.Target{Host: "x", Port: 80}},
		{Route: nogw, Target: gatecontrol.Target{Host: "y", Port: 80}},
	}
	res := gatecontrol.Build(items, routes.Defaults{RedirectHTTPS: true, HSTS: true, MaxUploadMB: 512})
	if len(res.Specs) != 3 {
		t.Fatalf("specs = %+v", res.Specs)
	}
	got, _ := json.Marshal(res.Specs[0])
	want := `{"external_ref":"r1","domain":"shop.example.de","type":"http","gateway_id":17,"enabled":true,` +
		`"http":{"target":{"host":"shop-web-1","port":8080},"paths":[{"prefix":"/api","target":{"host":"shop-api-1","port":3000},"strip_prefix":false}],` +
		`"backend_https":false,"https_redirect":true,"hsts":false,"max_body_mb":512,"route_login":true,"ip_allow":["198.51.100.7/32","10.0.0.0/8"]},"l4":null}`
	if string(got) != want {
		t.Fatalf("http spec\n got %s\nwant %s", got, want)
	}
	if p := res.Specs[1]; p.ExternalRef != "r4" || p.HTTP.HTTPSRedirect || p.HTTP.HSTS {
		t.Fatalf("tls none: %+v", p.HTTP)
	}
	l4, _ := json.Marshal(res.Specs[2])
	if string(l4) != `{"external_ref":"r5","domain":"git.example.de","type":"l4","gateway_id":18,"enabled":true,"http":null,`+
		`"l4":{"protocol":"tcp","listen_port":2222,"target":{"host":"gitea-server-1","port":22}}}` {
		t.Fatalf("l4 spec %s", l4)
	}
	if res.Ref["r2"] != "r1" || res.Ref["r3"] != "r1" || res.Ref["r6"] != "" || res.Ref["r7"] != "" {
		t.Fatalf("refs %v", res.Ref)
	}
	if !strings.Contains(res.Problems["r6"], "ohne Pfad") || !strings.Contains(res.Problems["r7"], "kein Gateway") {
		t.Fatalf("problems %v", res.Problems)
	}
	if res.Hash() != gatecontrol.Build(items, routes.Defaults{RedirectHTTPS: true, HSTS: true, MaxUploadMB: 512}).Hash() {
		t.Fatal("hash not stable")
	}
}

func TestSuggestMode(t *testing.T) {
	cases := []struct {
		hv4, hv6, gv4, gv6 string
		mode, reason       string
	}{
		{"203.0.113.5", "", "203.0.113.5", "2001:db8::5", gatecontrol.ModeLocal, gatecontrol.ReasonSameHost},
		{"", "2001:db8::5", "203.0.113.5", "2001:db8::5", gatecontrol.ModeLocal, gatecontrol.ReasonSameHost},
		{"", "2001:db8::9", "203.0.113.5", "", gatecontrol.ModeTunnel, gatecontrol.ReasonNoPublicV4},
		{"192.168.1.10", "", "203.0.113.5", "", gatecontrol.ModeTunnel, gatecontrol.ReasonNoPublicV4},
		{"100.64.1.2", "", "203.0.113.5", "", gatecontrol.ModeTunnel, gatecontrol.ReasonNoPublicV4},
		{"198.51.100.44", "", "203.0.113.5", "", gatecontrol.ModeDirect, gatecontrol.ReasonPublicV4},
	}
	for _, c := range cases {
		s := gatecontrol.SuggestMode(c.hv4, c.hv6, c.gv4, c.gv6)
		if s.Mode != c.mode || s.Reason != c.reason || s.LocalPossible != (c.mode == gatecontrol.ModeLocal) {
			t.Errorf("%+v → %+v", c, s)
		}
	}
}

func TestInfoLevel(t *testing.T) {
	if err := (gatecontrol.Info{APILevel: 1, APILevelMin: 1}).CheckLevel(); err != nil {
		t.Fatal(err)
	}
	if err := (gatecontrol.Info{APILevel: 3, APILevelMin: 1}).CheckLevel(); err != nil {
		t.Fatal(err)
	}
	if err := (gatecontrol.Info{APILevel: 0}).CheckLevel(); err == nil {
		t.Fatal("level 0 accepted")
	}
	if err := (gatecontrol.Info{APILevel: 3, APILevelMin: 2}).CheckLevel(); err == nil {
		t.Fatal("min 2 accepted")
	}
}

func TestNormalizeURL(t *testing.T) {
	for in, want := range map[string]string{"https://gc.example.de/": "https://gc.example.de", "http://127.0.0.1:8080": "http://127.0.0.1:8080"} {
		if got, err := gatecontrol.NormalizeURL(in); err != nil || got != want {
			t.Errorf("%s → %s, %v", in, got, err)
		}
	}
	for _, in := range []string{"http://gc.example.de", "ftp://x", "https://gc.example.de/x", "https://u:p@gc.example.de", "nope"} {
		if _, err := gatecontrol.NormalizeURL(in); err == nil {
			t.Errorf("%s accepted", in)
		}
	}
}

// The client against the fake: binding, gateways, pairing and the
// declarative sync with a conflict and an idempotent second run.
func TestClientSync(t *testing.T) {
	ctx := context.Background()
	f := gctest.New("gc_test")
	defer f.Close()
	f.Lock(func(f *gctest.Fake) { f.ManualDomains["status.example.de"] = true })
	c := &gatecontrol.Client{BaseURL: f.URL, Token: "gc_test", InstallationID: "inst-1"}
	if _, err := c.Gateways(ctx); !gatecontrol.IsCode(err, gatecontrol.CodeInstallationMismatch) {
		t.Fatalf("unbound: %v", err)
	}
	if err := c.Register(ctx, "con10er.example.de", "0.3.0"); err != nil {
		t.Fatal(err)
	}
	other := &gatecontrol.Client{BaseURL: f.URL, Token: "gc_test", InstallationID: "inst-2"}
	if err := other.Register(ctx, "x", "0.3.0"); !gatecontrol.IsCode(err, gatecontrol.CodeInstallationMismatch) {
		t.Fatalf("second installation: %v", err)
	}
	if _, err := (&gatecontrol.Client{BaseURL: f.URL, Token: "bad"}).Info(ctx); !gatecontrol.IsCode(err, gatecontrol.CodeUnauthorized) {
		t.Fatalf("bad token: %v", err)
	}
	info, err := c.Info(ctx)
	if err != nil || info.InstallationID == nil || *info.InstallationID != "inst-1" || info.CheckLevel() != nil {
		t.Fatalf("info %+v %v", info, err)
	}
	g, p, err := c.CreateGateway(ctx, gatecontrol.GatewayInput{ExternalRef: "env-1", Name: "srv", Transport: gatecontrol.ModeDirect,
		Endpoint: &gatecontrol.Endpoint{Host: "198.51.100.44", Port: 8443}})
	if err != nil || p.Code == "" {
		t.Fatalf("create %+v %v", g, err)
	}
	env, err := c.Pair(ctx, p.Code)
	if err != nil || !strings.Contains(string(env), "GC_TRANSPORT=direct") || !strings.Contains(string(env), "GC_DIRECT_PORT=8443") {
		t.Fatalf("pair %q %v", env, err)
	}
	if _, err := c.Pair(ctx, p.Code); err == nil {
		t.Fatal("code used twice")
	}
	items := []gatecontrol.Item{
		{Route: svc("r1", "shop.example.de", "", "web", 80), GatewayID: g.ID, Target: gatecontrol.Target{Host: "shop-web-1", Port: 80}},
		{Route: svc("r2", "status.example.de", "", "uptime", 3001), GatewayID: g.ID, Target: gatecontrol.Target{Host: "mon-uptime-1", Port: 3001}},
	}
	b := gatecontrol.Build(items, routes.DefaultDefaults())
	res, err := c.PutRoutes(ctx, b.Specs)
	if err != nil || len(res.Results) != 2 {
		t.Fatalf("put %+v %v", res, err)
	}
	by := map[string]gatecontrol.RouteResult{}
	for _, r := range res.Results {
		by[r.ExternalRef] = r
	}
	if by["r1"].Status != gatecontrol.StatusApplied || by["r2"].Status != gatecontrol.StatusConflict ||
		by["r2"].Error == nil || by["r2"].Error.Code != gatecontrol.CodeConflictDomain {
		t.Fatalf("results %+v", res.Results)
	}
	res, err = c.PutRoutes(ctx, b.Specs)
	if err != nil || res.Results[0].Status != gatecontrol.StatusUnchanged {
		t.Fatalf("second run %+v %v", res, err)
	}
	f.SetCertificate(gatecontrol.Certificate{Domain: "shop.example.de", Status: "valid", Issuer: "Let's Encrypt",
		NotAfter: ptr(time.Now().Add(60 * 24 * time.Hour))})
	certs, err := c.Certificates(ctx)
	if err != nil || len(certs) != 1 || certs[0].Status != "valid" {
		t.Fatalf("certs %+v %v", certs, err)
	}
	if err := c.RetryCertificate(ctx, "shop.example.de"); err != nil {
		t.Fatal(err)
	}
	if err := c.RetryCertificate(ctx, "other.example.de"); !gatecontrol.IsCode(err, gatecontrol.CodeNotFound) {
		t.Fatalf("retry foreign: %v", err)
	}
	if err := c.DeleteGateway(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.Routes()) != 0 {
		t.Fatalf("routes of the deleted gateway stay: %v", f.Routes())
	}
}

func ptr[T any](v T) *T { return &v }
