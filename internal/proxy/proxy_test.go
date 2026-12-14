package proxy

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"
)

func bp(b bool) *bool { return &b }
func ip(i int) *int   { return &i }

func httpRoute(id, host string) Route {
	return Route{ID: id, Kind: KindHTTP, Hostname: host, TargetKind: TargetService, Project: "shop", Service: "web", Port: 8080,
		TLS: TLSAuto, Enabled: true}
}

func TestValidate(t *testing.T) {
	ok := []Route{
		httpRoute("a", "shop.example.de"),
		{ID: "b", Kind: KindTCP, Hostname: "mqtt.example.de", EntryPort: 8883, TargetKind: TargetService, Project: "shop",
			Service: "mqtt", Port: 8883, TLS: TLSHTTP01, Enabled: true},
		{ID: "c", Kind: KindHTTP, Hostname: "con10er.example.de", TargetKind: TargetUI, TLS: TLSAuto},
		func() Route {
			r := httpRoute("d", "api.shop.example.de")
			r.CertDomain, r.TLS, r.PathPrefix = "*.shop.example.de", TLSDNS01, "/v1"
			r.Options.IPAllow = []string{"10.0.0.0/8", "192.0.2.7"}
			r.BasicAuth = []string{"chef:$2a$10$abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ012"}
			return r
		}(),
	}
	for _, r := range ok {
		if err := r.Validate(); err != nil {
			t.Errorf("%s: %v", r.ID, err)
		}
	}
	bad := map[string]Route{
		"uppercase":        httpRoute("x", "Shop.example.de"),
		"single label":     httpRoute("x", "localhost"),
		"tcp without port": {ID: "x", Kind: KindTCP, Hostname: "a.example.de", TargetKind: TargetService, Project: "p", Service: "s", Port: 1, TLS: TLSNone},
		"wildcard http01": func() Route {
			r := httpRoute("x", "a.example.de")
			r.CertDomain, r.TLS = "*.example.de", TLSHTTP01
			return r
		}(),
		"cert not covering": func() Route {
			r := httpRoute("x", "a.b.example.de")
			r.CertDomain, r.TLS = "*.example.de", TLSDNS01
			return r
		}(),
		"bad ip": func() Route {
			r := httpRoute("x", "a.example.de")
			r.Options.IPAllow = []string{"10.0.0.300"}
			return r
		}(),
		"path injection": func() Route { r := httpRoute("x", "a.example.de"); r.PathPrefix = "/a`) || Host(`x"; return r }(),
		"plain auth":     func() Route { r := httpRoute("x", "a.example.de"); r.BasicAuth = []string{"chef:geheim"}; return r }(),
		"ui with port":   {ID: "x", Kind: KindHTTP, Hostname: "a.example.de", TargetKind: TargetUI, Port: 80, TLS: TLSAuto},
	}
	for name, r := range bad {
		if err := r.Validate(); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestResolverFor(t *testing.T) {
	provs := []DNSProvider{{ID: "p1", Zone: "example.de", Provider: "hetzner"}, {ID: "p2", Zone: "apps.example.de", Provider: "rfc2136"}}
	r := httpRoute("a", "grafana.apps.example.de")
	if res, p := ResolverFor(r, ACME{DefaultChallenge: ChallengeHTTP01}, provs); res != ResolverHTTP || p != "" {
		t.Errorf("auto/http01: %s %q", res, p)
	}
	if res, _ := ResolverFor(r, ACME{DefaultChallenge: ChallengeDNS01}, provs); res != "le-dns-p2" {
		t.Errorf("auto/dns01 should use the longest zone: %s", res)
	}
	other := httpRoute("b", "www.other.de")
	if res, p := ResolverFor(other, ACME{DefaultChallenge: ChallengeDNS01}, provs); res != ResolverHTTP || p != "" {
		t.Errorf("auto/dns01 without provider falls back: %s %q", res, p)
	}
	other.CertDomain, other.TLS = "*.other.de", TLSDNS01
	if res, p := ResolverFor(other, ACME{}, provs); res != "" || p == "" {
		t.Errorf("wildcard without provider: %s %q", res, p)
	}
	none := httpRoute("c", "a.example.de")
	none.TLS = TLSNone
	if res, _ := ResolverFor(none, ACME{}, provs); res != "" {
		t.Error("tls none has a resolver")
	}
}

func TestBuild(t *testing.T) {
	auth := httpRoute("auth", "admin.shop.example.de")
	auth.BasicAuth = []string{"chef:$2a$10$abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ012"}
	auth.Options.IPAllow = []string{"10.0.0.0/8"}
	auth.Options.MaxUploadMB = ip(0)
	plain := httpRoute("plain", "intern.example.de")
	plain.TLS = TLSNone
	noRedirect := httpRoute("noredir", "legacy.example.de")
	noRedirect.Options.RedirectHTTPS = bp(false)
	tcp := Route{ID: "tcp", Kind: KindTCP, Hostname: "git.example.de", EntryPort: 2222, TargetKind: TargetService, Project: "gitea",
		Service: "server", Port: 22, TLS: TLSNone, Enabled: true}
	ui := Route{ID: "ui", Kind: KindHTTP, Hostname: "con10er.example.de", TargetKind: TargetUI, TLS: TLSAuto, Enabled: true}
	off := httpRoute("off", "off.example.de")
	off.Enabled = false
	res := Build(BuildInput{Routes: []Route{auth, plain, noRedirect, tcp, ui, off}, Defaults: DefaultDefaults(),
		ACME: ACME{DefaultChallenge: ChallengeHTTP01}, Upstreams: map[string]Upstream{"auth": {Addresses: []string{"shop-adminer-1:8080"}},
			"tcp": {Addresses: []string{"gitea_server:22"}}}, UIUpstream: "con10er:8080", HTTPSPort: 18443})
	var cfg struct {
		HTTP struct {
			Routers     map[string]map[string]any `json:"routers"`
			Services    map[string]map[string]any `json:"services"`
			Middlewares map[string]map[string]any `json:"middlewares"`
		} `json:"http"`
		TCP struct {
			Routers map[string]map[string]any `json:"routers"`
		} `json:"tcp"`
	}
	if err := json.Unmarshal(res.JSON(), &cfg); err != nil {
		t.Fatal(err)
	}
	r := cfg.HTTP.Routers
	if _, ok := r["r-off"]; ok {
		t.Error("disabled route configured")
	}
	main := r["r-auth"]
	if main["rule"] != "Host(`admin.shop.example.de`)" || main["tls"].(map[string]any)["certResolver"] != ResolverHTTP {
		t.Errorf("auth router %v", main)
	}
	mws := main["middlewares"].([]any)
	if len(mws) != 4 || mws[0] != "r-auth-ip" || mws[1] != "r-auth-auth" || slices.Contains(mws, any("r-auth-upload")) {
		t.Errorf("middlewares %v (upload 0 must not limit)", mws)
	}
	if r["r-auth-http"]["middlewares"].([]any)[0] != mwRedirect {
		t.Error("http router does not redirect")
	}
	if got := cfg.HTTP.Middlewares[mwRedirect]["redirectScheme"].(map[string]any)["port"]; got != "18443" {
		t.Errorf("redirect port %v", got)
	}
	if _, ok := r["r-plain-http"]; ok || r["r-plain"]["entryPoints"].([]any)[0] != "web" {
		t.Error("route without TLS must only listen on web")
	}
	if slices.Contains(r["r-noredir-http"]["middlewares"].([]any), any(mwRedirect)) {
		t.Error("redirect not overridden")
	}
	if cfg.TCP.Routers["r-tcp"]["rule"] != "HostSNI(`*`)" {
		t.Errorf("tcp router %v", cfg.TCP.Routers["r-tcp"])
	}
	if !strings.Contains(string(res.JSON()), "http://con10er:8080") {
		t.Error("ui upstream missing")
	}
	if _, ok := cfg.HTTP.Middlewares["r-noredir-upload"]["buffering"]; !ok {
		t.Error("default upload limit missing")
	}
}

func TestStatic(t *testing.T) {
	s := StaticInput{HTTPPort: 18180, HTTPSPort: 18443, TCPPorts: []int{8883, 2222, 8883}, ACME: ACME{Email: "a@example.de", Staging: true},
		Providers: []DNSProvider{{ID: "z", Zone: "example.de", Provider: "cloudflare", Env: map[string]string{"CF_DNS_API_TOKEN": "t"}}},
		CAPEM:     "x"}
	args := strings.Join(s.Args(), " ")
	for _, want := range []string{"--entrypoints.tcp-2222.address=:2222", "caserver=" + LetsEncryptStaging,
		"--certificatesresolvers.le-dns-z.acme.dnschallenge.provider=cloudflare", "acme.email=a@example.de"} {
		if !strings.Contains(args, want) {
			t.Errorf("args lack %s", want)
		}
	}
	if strings.Count(args, "tcp-8883.address") != 1 {
		t.Error("duplicate entry point")
	}
	env := s.Env()
	if !slices.Contains(env, "CF_DNS_API_TOKEN=t") || !slices.Contains(env, "LEGO_CA_CERTIFICATES="+CAFile) {
		t.Errorf("env %v", env)
	}
	h1 := s.Hash("img")
	s.Providers[0].Env["CF_DNS_API_TOKEN"] = "u"
	if s.Hash("img") == h1 {
		t.Error("hash ignores credentials")
	}
	conf := ProviderConflicts([]DNSProvider{{ID: "a", Zone: "a.de", Provider: "hetzner", Env: map[string]string{"HETZNER_API_KEY": "1"}},
		{ID: "b", Zone: "b.de", Provider: "hetzner", Env: map[string]string{"HETZNER_API_KEY": "2"}}})
	if len(conf) != 1 || conf[0] != "b.de" {
		t.Errorf("conflicts %v", conf)
	}
	if err := ValidateDNSProvider(DNSProvider{Zone: "example.de", Provider: "inwx", Env: map[string]string{"INWX_USERNAME": "u"}}); err == nil {
		t.Error("missing password accepted")
	}
}

func testCert(t *testing.T, names ...string) string {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		Issuer: pkix.Name{CommonName: "Test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestACMEFile(t *testing.T) {
	file := `{"le-http": {"Account": {"Email": "a@example.de", "Registration": {"body": {"status": "valid"}}, "PrivateKey": "secret"},
		"Certificates": [{"domain": {"main": "shop.example.de"}, "certificate": "` + testCert(t, "shop.example.de") + `", "key": "k", "Store": "default"},
		{"domain": {"main": "*.apps.example.de"}, "certificate": "` + testCert(t, "*.apps.example.de") + `", "key": "k", "Store": "default"}]}}`
	certs, accounts, err := ParseACME([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if len(certs) != 2 || len(accounts) != 1 || accounts[0].Status != "valid" {
		t.Fatalf("%+v %+v", certs, accounts)
	}
	if !certs[0].Covers("grafana.apps.example.de") || certs[0].Covers("a.b.apps.example.de") || certs[0].NotAfter.Before(time.Now()) {
		t.Errorf("wildcard %+v", certs[0])
	}
	next, removed, err := RemoveCertificate([]byte(file), "shop.example.de")
	if err != nil || !removed {
		t.Fatal(err, removed)
	}
	certs, _, _ = ParseACME(next)
	if len(certs) != 1 || certs[0].Main != "*.apps.example.de" || !strings.Contains(string(next), `"PrivateKey": "secret"`) {
		t.Errorf("after remove: %+v", certs)
	}
}

func TestParseLogs(t *testing.T) {
	logs := `{"ClientHost":"203.0.113.5","DownstreamStatus":200,"Duration":12000000,"RequestHost":"shop.example.de","RequestMethod":"GET","RequestPath":"/","RequestScheme":"https","RouterName":"r-abc@file","ServiceAddr":"172.18.0.4:8443","StartUTC":"2026-12-14T21:14:02.1Z"}
{"level":"info","message":"Configuration loaded from file"}
not json
{"DownstreamStatus":301,"Duration":100,"RequestHost":"shop.example.de","RequestMethod":"GET","RequestPath":"/","RequestScheme":"http","RouterName":"r-abc-http@file","StartUTC":"2026-12-14T21:14:03Z"}
{"level":"error","providerName":"le-http.acme","error":"too many certificates","domains":["shop.example.de"],"time":"2026-12-14T21:15:00Z","message":"Unable to obtain ACME certificate for domains"}
`
	entries, failures, err := ParseLogs(strings.NewReader(logs))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].RouteID != "abc" || entries[1].RouteID != "abc" || entries[0].DurationMS != 12 || entries[0].ClientIP != "203.0.113.5" {
		t.Errorf("entries %+v", entries)
	}
	if len(failures) != 1 || failures[0].Resolver != "le-http" || failures[0].Domains[0] != "shop.example.de" ||
		!strings.Contains(failures[0].Message, "too many certificates") {
		t.Errorf("failures %+v", failures)
	}
}

func TestTunnel(t *testing.T) {
	s := StaticInput{HTTPPort: 80, HTTPSPort: 443}
	h := s.Hash("img")
	if strings.Contains(strings.Join(s.Args(), " "), "entrypoints.tunnel") {
		t.Fatal("tunnel entry point without tunnel")
	}
	s.Tunnel = true
	args := strings.Join(s.Args(), " ")
	if !strings.Contains(args, "--entrypoints.tunnel.address=:8880") || !strings.Contains(args, "entrypoints.tunnel.forwardedheaders.insecure=true") ||
		s.Hash("img") == h {
		t.Fatalf("args %s", args)
	}

	web := httpRoute("web", "shop.example.de")
	web.Options.IPAllow = []string{"192.0.2.0/24"}
	dns := httpRoute("dns", "app.example.de")
	dns.TLS = TLSDNS01
	tcp := Route{ID: "tcp", Kind: KindTCP, Hostname: "git.example.de", EntryPort: 2222, TargetKind: TargetService, Project: "gitea",
		Service: "server", Port: 22, TLS: TLSNone, Enabled: true}
	providers := []DNSProvider{{ID: "p", Zone: "example.de", Provider: "hetzner", Env: map[string]string{"HETZNER_API_KEY": "k"}}}
	acme := ACME{DefaultChallenge: ChallengeHTTP01}
	res := Build(BuildInput{Routes: []Route{web, dns, tcp}, Defaults: DefaultDefaults(), ACME: acme, Providers: providers, Tunnel: true,
		Upstreams: map[string]Upstream{"web": {Addresses: []string{"shop-web-1:80"}}}})
	var cfg struct {
		HTTP struct {
			Routers     map[string]map[string]any `json:"routers"`
			Middlewares map[string]map[string]any `json:"middlewares"`
		} `json:"http"`
		TCP struct {
			Routers map[string]map[string]any `json:"routers"`
		} `json:"tcp"`
	}
	if err := json.Unmarshal(res.JSON(), &cfg); err != nil {
		t.Fatal(err)
	}
	tr := cfg.HTTP.Routers["r-web-tunnel"]
	if tr == nil || tr["entryPoints"].([]any)[0] != EntryPointTunnel || tr["tls"] != nil || tr["service"] != "s-web" {
		t.Fatalf("tunnel router %v", tr)
	}
	mws := tr["middlewares"].([]any)
	if mws[0] != "r-web-ip-tunnel" || slices.Contains(mws, any(mwRedirect)) || !slices.Contains(mws, any(mwHSTSTunnel)) ||
		cfg.HTTP.Middlewares[mwHSTSTunnel]["headers"].(map[string]any)["forceSTSHeader"] != true {
		t.Fatalf("tunnel middlewares %v", mws)
	}
	if cfg.HTTP.Middlewares["r-web-ip-tunnel"]["ipAllowList"].(map[string]any)["ipStrategy"] == nil {
		t.Fatal("ip allow list behind the tunnel checks the connector")
	}
	// HTTP-01 cannot pass the tunnel: no resolver; DNS-01 stays.
	if _, ok := cfg.HTTP.Routers["r-web"]["tls"].(map[string]any)["certResolver"]; ok {
		t.Fatal("HTTP-01 behind the tunnel")
	}
	if cfg.HTTP.Routers["r-dns"]["tls"].(map[string]any)["certResolver"] != "le-dns-p" {
		t.Fatal("DNS-01 lost")
	}
	if _, ok := cfg.TCP.Routers["r-tcp-tunnel"]; ok {
		t.Fatal("TCP route through the tunnel")
	}
	if !EdgeTLS(web, acme, providers) || EdgeTLS(dns, acme, providers) || EdgeTLS(tcp, acme, providers) {
		t.Fatal("EdgeTLS")
	}
}
