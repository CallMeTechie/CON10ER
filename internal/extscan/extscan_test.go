package extscan

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// ---- fixtures (generated in the test) ----

type ca struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pool *x509.CertPool
}

func newCA(t *testing.T) *ca {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test Root", Organization: []string{"Test CA"}},
		NotBefore: time.Now().Add(-24 * time.Hour * 365), NotAfter: time.Now().Add(24 * time.Hour * 365), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &ca{cert: cert, key: key, pool: pool}
}

func (c *ca) leaf(t *testing.T, host string, notBefore, notAfter time.Time) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: notBefore, NotAfter: notAfter, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tpl, c.cert, &key.PublicKey, c.key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der, c.cert.Raw}, PrivateKey: key}
}

var allHeaders = map[string]string{
	HeaderHSTS: "max-age=31536000; includeSubDomains", HeaderCSP: "default-src 'self'; frame-ancestors 'none'",
	HeaderXCTO: "nosniff", HeaderReferrer: "strict-origin-when-cross-origin", HeaderPermissions: "camera=(), microphone=()",
}

// site is a fake domain: HTTPS and HTTP servers plus extra open ports, all
// on 127.0.0.1; the checker's dialer maps the domain's ports to them.
type site struct {
	https, http *httptest.Server
	open        map[int]net.Listener
	closed      string
}

func newSite(t *testing.T, cert tls.Certificate, tlsMin, tlsMax uint16, headers map[string]string, redirect bool, open ...int) *site {
	t.Helper()
	s := &site{open: map[int]net.Listener{}}
	s.https = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		_, _ = w.Write([]byte("ok"))
	}))
	s.https.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tlsMin, MaxVersion: tlsMax}
	if tlsMin < tls.VersionTLS12 {
		s.https.TLS.CipherSuites = allSuites()
	} else {
		// Mozilla "intermediate": ECDHE with AES-GCM or ChaCha20 only.
		s.https.TLS.CipherSuites = []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256, tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256}
	}
	s.https.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.https.StartTLS()
	t.Cleanup(s.https.Close)
	s.http = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if redirect {
			http.Redirect(w, r, "https://"+r.Host+r.URL.Path, http.StatusMovedPermanently)
			return
		}
		_, _ = w.Write([]byte("plain"))
	}))
	t.Cleanup(s.http.Close)
	for _, p := range open {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				_ = c.Close()
			}
		}()
		s.open[p] = l
	}
	// A port nobody listens on.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.closed = l.Addr().String()
	_ = l.Close()
	return s
}

func (s *site) checker(domain string, roots *x509.CertPool) *Checker {
	return &Checker{
		RootCAs: roots,
		Timeout: 2 * time.Second,
		Resolve: func(_ context.Context, host string) ([]string, error) {
			if host == domain {
				return []string{"127.0.0.1"}, nil
			}
			return nil, errors.New("no such host")
		},
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, _ := net.SplitHostPort(addr)
			if host != domain {
				return nil, errors.New("not a test target: " + addr)
			}
			target := s.closed
			switch port {
			case "443":
				target = s.https.Listener.Addr().String()
			case "80":
				target = s.http.Listener.Addr().String()
			default:
				for p, l := range s.open {
					if port == itoa(p) {
						target = l.Addr().String()
					}
				}
			}
			var d net.Dialer
			return d.DialContext(ctx, network, target)
		},
	}
}

func itoa(i int) string { return big.NewInt(int64(i)).String() }

func findingIDs(r Report) []string {
	var out []string
	for _, f := range r.Findings {
		out = append(out, f.ID)
	}
	return out
}

func portOf(r Report, p int) PortResult {
	for _, x := range r.Ports {
		if x.Port == p {
			return x
		}
	}
	return PortResult{}
}

// ---- tests ----

func TestGoodSiteGetsAPlus(t *testing.T) {
	root := newCA(t)
	d := "good.example.test"
	s := newSite(t, root.leaf(t, d, time.Now().Add(-time.Hour), time.Now().Add(60*24*time.Hour)), tls.VersionTLS12, 0, allHeaders, true, 80, 443)
	r := s.checker(d, root.pool).Check(context.Background(), d, []int{80, 443, 5432, 2375})
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	if r.Grade != "A+" {
		t.Fatalf("grade = %s, reasons %v, findings %v", r.Grade, r.Reasons, findingIDs(r))
	}
	if !r.TLS.Reachable || r.Certificate == nil || !r.Certificate.ChainValid || !r.Certificate.HostnameMatch || r.Certificate.DaysLeft < 58 {
		t.Fatalf("tls = %+v cert = %+v", r.TLS, r.Certificate)
	}
	if !r.Redirect.ToHTTPS || len(r.TLS.WeakCiphers) != 0 {
		t.Fatalf("redirect = %+v weak = %v", r.Redirect, r.TLS.WeakCiphers)
	}
	for _, v := range r.TLS.Versions {
		if (v.Version == "TLS 1.0" || v.Version == "TLS 1.1") && v.Supported {
			t.Fatalf("old version reported: %+v", r.TLS.Versions)
		}
	}
	if p := portOf(r, 5432); p.Open || p.Service != "PostgreSQL" {
		t.Fatalf("5432 = %+v", p)
	}
	if !portOf(r, 443).Open || portOf(r, 443).Risk != RiskOK {
		t.Fatalf("443 = %+v", portOf(r, 443))
	}
	if r.Certificate.Issuer != "Test CA · Test Root" {
		t.Fatalf("issuer = %s", r.Certificate.Issuer)
	}
}

func TestOldTLSAndOpenPortsGetC(t *testing.T) {
	root := newCA(t)
	d := "status.example.test"
	headers := map[string]string{HeaderXCTO: "nosniff", HeaderFrame: "DENY", "Server": "nginx/1.18.0"}
	s := newSite(t, root.leaf(t, d, time.Now().Add(-time.Hour), time.Now().Add(9*24*time.Hour+time.Hour)), tls.VersionTLS10, 0, headers, true,
		9090, 22)
	r := s.checker(d, root.pool).Check(context.Background(), d, []int{22, 443, 9090})
	if r.Grade != "C" {
		t.Fatalf("grade = %s, reasons %v", r.Grade, r.Reasons)
	}
	ids := findingIDs(r)
	for _, want := range []string{"ext-tls-old", "ext-tls-weak-ciphers", "ext-cert-expiring", "ext-port-9090", "ext-port-22",
		"ext-header-strict-transport-security", "ext-header-content-security-policy", "ext-header-referrer-policy", "ext-banner"} {
		if !slices.Contains(ids, want) {
			t.Errorf("missing %s in %v", want, ids)
		}
	}
	supported := map[string]bool{}
	for _, v := range r.TLS.Versions {
		supported[v.Version] = v.Supported
	}
	if !supported["TLS 1.0"] || !supported["TLS 1.1"] || !supported["TLS 1.2"] || !supported["TLS 1.3"] {
		t.Fatalf("versions = %+v", r.TLS.Versions)
	}
	if r.Certificate.DaysLeft != 9 {
		t.Fatalf("days left = %d", r.Certificate.DaysLeft)
	}
	if p := portOf(r, 9090); !p.Open || p.Risk != RiskCritical {
		t.Fatalf("9090 = %+v", p)
	}
	if r.Findings[0].Severity != SevCritical {
		t.Fatalf("not sorted: %+v", r.Findings[0])
	}
}

func TestExpiredCertificateGetsF(t *testing.T) {
	root := newCA(t)
	d := "alt.example.test"
	s := newSite(t, root.leaf(t, d, time.Now().Add(-60*24*time.Hour), time.Now().Add(-24*time.Hour)), tls.VersionTLS12, 0, allHeaders, true)
	r := s.checker(d, root.pool).Check(context.Background(), d, []int{443})
	if r.Grade != "F" || !r.Certificate.Expired || !r.Certificate.ChainValid {
		t.Fatalf("grade = %s cert = %+v", r.Grade, r.Certificate)
	}
	if ids := findingIDs(r); !slices.Contains(ids, "ext-cert-expired") || slices.Contains(ids, "ext-cert-chain") {
		t.Fatalf("findings = %v", ids)
	}
}

func TestUntrustedAndWrongHostGetF(t *testing.T) {
	root, other := newCA(t), newCA(t)
	d := "mail.example.test"
	s := newSite(t, other.leaf(t, "other.example.test", time.Now().Add(-time.Hour), time.Now().Add(90*24*time.Hour)), tls.VersionTLS12, 0,
		allHeaders, false)
	r := s.checker(d, root.pool).Check(context.Background(), d, []int{443})
	if r.Grade != "F" || r.Certificate.ChainValid || r.Certificate.HostnameMatch {
		t.Fatalf("grade = %s cert = %+v", r.Grade, r.Certificate)
	}
	ids := findingIDs(r)
	for _, want := range []string{"ext-cert-chain", "ext-cert-hostname", "ext-http-no-redirect"} {
		if !slices.Contains(ids, want) {
			t.Errorf("missing %s in %v", want, ids)
		}
	}
}

func TestDockerAPIOpenGetsF(t *testing.T) {
	root := newCA(t)
	d := "dock.example.test"
	s := newSite(t, root.leaf(t, d, time.Now().Add(-time.Hour), time.Now().Add(90*24*time.Hour)), tls.VersionTLS12, 0, allHeaders, true, 2375)
	r := s.checker(d, root.pool).Check(context.Background(), d, DefaultPorts)
	if r.Grade != "F" || !portOf(r, 2375).Open || portOf(r, 2375).Risk != RiskCritical {
		t.Fatalf("grade = %s port = %+v", r.Grade, portOf(r, 2375))
	}
	if len(r.Ports) != len(DefaultPorts) {
		t.Fatalf("ports = %d", len(r.Ports))
	}
}

func TestNoHTTPSAndNoDNS(t *testing.T) {
	c := &Checker{Timeout: time.Second, Resolve: func(context.Context, string) ([]string, error) { return nil, errors.New("nx") }}
	if r := c.Check(context.Background(), "gone.example.test", []int{443}); r.Error == "" || r.Grade != "" {
		t.Fatalf("report = %+v", r)
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := l.Addr().String()
	_ = l.Close()
	c = &Checker{Timeout: time.Second, Resolve: func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil },
		Dial: func(ctx context.Context, n, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, n, closed)
		}}
	r := c.Check(context.Background(), "down.example.test", []int{443})
	if r.Grade != "F" || r.TLS.Reachable || !slices.Contains(findingIDs(r), "ext-https-unreachable") {
		t.Fatalf("report = %+v", r)
	}
}

func TestEvaluateHeaders(t *testing.T) {
	h := http.Header{}
	h.Set(HeaderHSTS, "max-age=300")
	h.Set(HeaderCSP, "default-src 'self'; frame-ancestors 'self'")
	h.Set(HeaderReferrer, "unsafe-url")
	got := map[string]HeaderResult{}
	for _, x := range EvaluateHeaders(h) {
		got[x.Name] = x
	}
	if len(got) != 6 {
		t.Fatalf("headers = %v", got)
	}
	if got[HeaderHSTS].OK || !got[HeaderHSTS].Present || !strings.Contains(got[HeaderHSTS].Note, "zu kurz") {
		t.Errorf("hsts = %+v", got[HeaderHSTS])
	}
	if !got[HeaderFrame].OK || got[HeaderFrame].Value != "CSP frame-ancestors" {
		t.Errorf("frame = %+v", got[HeaderFrame])
	}
	if got[HeaderReferrer].OK || got[HeaderXCTO].OK || got[HeaderPermissions].OK || !got[HeaderCSP].OK {
		t.Errorf("headers = %+v", got)
	}
}

func TestGradeRubric(t *testing.T) {
	good := func() Report {
		hs := []HeaderResult{}
		for _, n := range []string{HeaderHSTS, HeaderCSP, HeaderXCTO, HeaderFrame, HeaderReferrer, HeaderPermissions} {
			hs = append(hs, HeaderResult{Name: n, Present: true, OK: true})
		}
		return Report{Domain: "x.test", TLS: &TLSInfo{Reachable: true, Versions: []VersionSupport{{"TLS 1.3", true}, {"TLS 1.2", true},
			{"TLS 1.1", false}, {"TLS 1.0", false}}}, Certificate: &CertInfo{DaysLeft: 60, HostnameMatch: true, ChainValid: true, KeyType: "ECDSA"},
			Redirect: &RedirectInfo{HTTPReachable: true, ToHTTPS: true}, Headers: hs, Ports: []PortResult{{Port: 443, Open: true, Risk: RiskOK}}}
	}
	cases := []struct {
		name   string
		change func(r *Report)
		want   string
	}{
		{"perfect", func(*Report) {}, "A+"},
		{"one header", func(r *Report) { r.Headers[5].OK = false }, "A"},
		{"ssh open", func(r *Report) { r.Ports = append(r.Ports, PortResult{Port: 22, Open: true, Risk: RiskReview}) }, "A"},
		{"three headers", func(r *Report) { r.Headers[0].OK, r.Headers[1].OK, r.Headers[2].OK = false, false, false }, "B"},
		{"no redirect", func(r *Report) { r.Redirect.ToHTTPS = false }, "B"},
		{"weak ciphers", func(r *Report) { r.TLS.WeakCiphers = []string{"TLS_RSA_WITH_AES_128_CBC_SHA"} }, "B"},
		{"expires soon", func(r *Report) { r.Certificate.DaysLeft = 9 }, "B"},
		{"telnet", func(r *Report) {
			r.Ports = append(r.Ports, PortResult{Port: 23, Open: true, Risk: RiskHigh, Service: "Telnet"})
		}, "B"},
		{"tls 1.0", func(r *Report) { r.TLS.Versions[3].Supported = true }, "C"},
		{"redis", func(r *Report) { r.Ports = append(r.Ports, PortResult{Port: 6379, Open: true, Risk: RiskCritical}) }, "C"},
		{"weak rsa", func(r *Report) { r.Certificate.KeyType, r.Certificate.KeyBits = "RSA", 1024 }, "C"},
		{"only old tls", func(r *Report) {
			r.TLS.Versions = []VersionSupport{{"TLS 1.3", false}, {"TLS 1.2", false}, {"TLS 1.1", true}, {"TLS 1.0", true}}
		}, "D"},
		{"docker tls", func(r *Report) { r.Ports = append(r.Ports, PortResult{Port: 2376, Open: true, Risk: RiskCritical}) }, "D"},
		{"docker", func(r *Report) { r.Ports = append(r.Ports, PortResult{Port: 2375, Open: true, Risk: RiskCritical}) }, "F"},
		{"expired", func(r *Report) { r.Certificate.Expired = true }, "F"},
		{"wrong host", func(r *Report) { r.Certificate.HostnameMatch = false }, "F"},
		{"untrusted", func(r *Report) { r.Certificate.ChainValid = false }, "F"},
		{"no https", func(r *Report) { r.TLS = &TLSInfo{}; r.Certificate = nil; r.Headers = nil }, "F"},
	}
	for _, c := range cases {
		r := good()
		c.change(&r)
		if g, reasons := Grade(r); g != c.want {
			t.Errorf("%s: grade %s, want %s (%v)", c.name, g, c.want, reasons)
		}
	}
	if g, reasons := Grade(good()); len(reasons) != 0 || g != "A+" {
		t.Errorf("reasons of a perfect report: %v", reasons)
	}
}

func TestNormalizeDomainAndPorts(t *testing.T) {
	if d, err := NormalizeDomain(" Shop.Example.DE. "); err != nil || d != "shop.example.de" {
		t.Fatalf("%q %v", d, err)
	}
	for _, bad := range []string{"", "localhost", "1.2.3.4", "a..b", "-a.de", "a.de:443", "ex ample.de", "*.example.de"} {
		if _, err := NormalizeDomain(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if p, err := ValidPorts(nil); err != nil || len(p) != len(DefaultPorts) {
		t.Fatal(p, err)
	}
	if p, _ := ValidPorts([]int{443, 80, 443}); len(p) != 2 || p[0] != 80 {
		t.Fatal(p)
	}
	if _, err := ValidPorts([]int{0}); err == nil {
		t.Fatal("port 0 accepted")
	}
}

type fakeTXT map[string][]string

func (f fakeTXT) LookupTXT(_ context.Context, name string) ([]string, error) {
	if v, ok := f[name]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func TestVerified(t *testing.T) {
	res := fakeTXT{
		"_con10er-verify.shop.example.de":  {"v=spf1 -all", "con10er-verify=tok123"},
		"_con10er-verify.example.org":      {"con10er-verify=tok123"},
		"_con10er-verify.other.example.de": {"con10er-verify=wrong"},
	}
	ctx := context.Background()
	if ok, at := Verified(ctx, res, "shop.example.de", "tok123"); !ok || at != "shop.example.de" {
		t.Fatalf("shop: %v %s", ok, at)
	}
	if ok, at := Verified(ctx, res, "a.b.example.org", "tok123"); !ok || at != "example.org" {
		t.Fatalf("parent: %v %s", ok, at)
	}
	if ok, _ := Verified(ctx, res, "other.example.de", "tok123"); ok {
		t.Fatal("wrong token accepted")
	}
	if ok, _ := Verified(ctx, res, "shop.example.de", ""); ok {
		t.Fatal("empty token accepted")
	}
	if VerifyValue("x") != "con10er-verify=x" {
		t.Fatal(VerifyValue("x"))
	}
}

func TestRemoteRunner(t *testing.T) {
	var got Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/scan/external/v1/scans" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		switch r.Header.Get("Authorization") {
		case "Bearer CNPR-KEY":
		case "Bearer CNPR-EMPTY":
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":{"code":"quota_empty","message":"Kontingent aufgebraucht"}}`))
			return
		default:
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get(HeaderInstallation) != "inst-1" || r.Header.Get(HeaderIdempotency) == "" || r.Header.Get(HeaderVersion) != "1.0.0" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(Response{SchemaVersion: SchemaVersion, Scanner: Scanner{Mode: ModeRemote, Location: "Frankfurt"},
			Results: []Report{
				{Domain: "shop.example.de", Grade: "B", Ports: []PortResult{{Port: 443, Service: "HTTPS", Open: true, Risk: RiskOK}}},
				{Domain: "foreign.example.com", Grade: "A"},
				{Domain: "status.example.de", TLS: &TLSInfo{Reachable: false}},
			}})
	}))
	defer srv.Close()
	r := Remote{Endpoint: srv.URL + "/api/scan/external/v1/", LicenceKey: "CNPR-KEY", Installation: "inst-1", Version: "1.0.0", HTTP: srv.Client()}
	if r.Mode() != ModeRemote {
		t.Fatal(r.Mode())
	}
	out, err := r.Scan(context.Background(), Request{Domains: []string{"shop.example.de", "status.example.de"}, Ports: []int{443}, VerifyToken: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got.Domains, ",") != "shop.example.de,status.example.de" || got.VerifyToken != "tok" || len(got.Ports) != 1 {
		t.Fatalf("request = %+v", got)
	}
	if len(out.Results) != 2 || out.Scanner.Location != "Frankfurt" {
		t.Fatalf("results = %+v", out)
	}
	if out.Results[1].Grade != "F" || out.Results[1].Findings == nil || out.Results[1].Headers == nil {
		t.Fatalf("missing grade not filled in: %+v", out.Results[1])
	}
	r.LicenceKey = "CNPR-EMPTY"
	_, err = r.Scan(context.Background(), Request{Domains: []string{"shop.example.de"}})
	var re *RemoteError
	if !errors.As(err, &re) || re.Status != http.StatusPaymentRequired || re.Code != "quota_empty" || !strings.Contains(err.Error(), "Kontingent") {
		t.Fatalf("err = %v", err)
	}
	r.LicenceKey = ""
	if _, err := r.Scan(context.Background(), Request{Domains: []string{"x.de"}}); !errors.Is(err, ErrNoLicence) {
		t.Fatalf("err = %v", err)
	}
	r.LicenceKey, r.Endpoint = "CNPR-KEY", srv.URL+"/wrong"
	if _, err := r.Scan(context.Background(), Request{Domains: []string{"x.de"}}); !errors.As(err, &re) || re.Status != http.StatusNotFound {
		t.Fatalf("err = %v", err)
	}
}

func TestLocalRunner(t *testing.T) {
	root := newCA(t)
	d := "local.example.test"
	s := newSite(t, root.leaf(t, d, time.Now().Add(-time.Hour), time.Now().Add(90*24*time.Hour)), tls.VersionTLS12, 0, allHeaders, true)
	l := Local{Checker: s.checker(d, root.pool)}
	out, err := l.Scan(context.Background(), Request{Domains: []string{d, "not a domain"}, Ports: []int{443}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Scanner.Mode != ModeLocal || out.SchemaVersion != SchemaVersion || len(out.Results) != 2 || out.Results[0].Grade == "" ||
		out.Results[1].Error == "" {
		t.Fatalf("out = %+v", out)
	}
	if _, err := l.Scan(context.Background(), Request{}); err == nil {
		t.Fatal("empty request accepted")
	}
}
