package edge

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMatchAndStrip(t *testing.T) {
	cases := []struct {
		prefix, path string
		match        bool
		strip        string
	}{
		{"/api", "/api", true, "/"},
		{"/api", "/api/x", true, "/x"},
		{"/api", "/apix", false, ""},
		{"/api/", "/api/v1", true, "/v1"},
		{"", "/anything", true, "/anything"},
	}
	for _, c := range cases {
		if got := MatchPrefix(c.prefix, c.path); got != c.match {
			t.Errorf("MatchPrefix(%q, %q) = %v", c.prefix, c.path, got)
		}
		if c.match && c.prefix != "" {
			if got := StripPath(c.prefix, c.path); got != c.strip {
				t.Errorf("StripPath(%q, %q) = %q", c.prefix, c.path, got)
			}
		}
	}
}

func TestCompileLongestPrefixAndPorts(t *testing.T) {
	a, b := netip.MustParseAddr("203.0.113.21"), netip.MustParseAddr("203.0.113.22")
	cfg := Config{TenantAddrs: map[string][]netip.Addr{"kw": {a}, "bl": {b}}, Routes: []Route{
		{ID: "1", TenantID: "default", Kind: KindHTTP, Hostname: "shop.example.de"},
		{ID: "2", TenantID: "default", Kind: KindHTTP, Hostname: "shop.example.de", PathPrefix: "/api"},
		{ID: "3", TenantID: "default", Kind: KindHTTP, Hostname: "shop.example.de", PathPrefix: "/api/admin"},
		{ID: "4", TenantID: "kw", Kind: KindHTTP, Hostname: "akten.kanzlei.de"},
		{ID: "5", TenantID: "kw", Kind: KindTCP, EntryPort: 2222},
		{ID: "6", TenantID: "bl", Kind: KindTCP, EntryPort: 2222},
		{ID: "7", TenantID: "default", Kind: KindTCP, EntryPort: 2222},
		{ID: "8", TenantID: "other", Kind: KindTCP, EntryPort: 2222}, // no own IP: server group, taken by 7
		{ID: "9", TenantID: "kw", Kind: KindTCP, EntryPort: 443},     // reserved
		{ID: "a", TenantID: "bl", Kind: KindHTTP, Hostname: "akten.kanzlei.de"},
	}}
	tb := Compile(cfg, []int{80, 443})
	server := netip.MustParseAddr("198.51.100.1")
	for path, want := range map[string]string{"/": "1", "/api": "2", "/api/x": "2", "/apix": "1", "/api/admin/y": "3"} {
		if r := tb.HTTP(server, "Shop.Example.de", path); r == nil || r.ID != want {
			t.Errorf("%s → %v, want %s", path, r, want)
		}
	}
	// Routes of a tenant with own addresses answer only there.
	if tb.HTTP(server, "akten.kanzlei.de", "/") != nil || tb.HTTP(b, "akten.kanzlei.de", "/") != nil {
		t.Error("route of kw reachable outside its address")
	}
	if r := tb.HTTP(a, "akten.kanzlei.de", "/"); r == nil || r.ID != "4" {
		t.Errorf("kw route on its address: %v", r)
	}
	if tb.HTTP(a, "shop.example.de", "/") != nil {
		t.Error("server route reachable on a tenant address")
	}
	// TCP ports are unique per address group.
	for local, want := range map[netip.Addr]string{a: "5", b: "6", server: "7"} {
		if r := tb.TCP(local, 2222); r == nil || r.ID != want {
			t.Errorf("tcp on %s: %v, want %s", local, r, want)
		}
	}
	for _, id := range []string{"8", "9", "a"} {
		if tb.Problems[id] == "" {
			t.Errorf("route %s should have a problem", id)
		}
	}
}

// ---- end-to-end on loopback (high ports only) ----

type memStore struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (s *memStore) Get(_ context.Context, k string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[k]
	if !ok {
		return nil, errors.New("not found")
	}
	return v, nil
}

func (s *memStore) Put(_ context.Context, k string, v []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = v
	return nil
}

// fakeDialer connects targets to backends by service name.
type fakeDialer struct{ addrs map[string]string }

func (d fakeDialer) DialTarget(ctx context.Context, t Target) (net.Conn, error) {
	a, ok := d.addrs[t.Service]
	if !ok {
		return nil, fmt.Errorf("%w: no backend %s", ErrOffline, t.Service)
	}
	var nd net.Dialer
	return nd.DialContext(ctx, "tcp", a)
}

type fakeAuth struct {
	signIn string
}

func (a fakeAuth) CheckUser(_ context.Context, r *Route, u, p string) (string, bool) {
	return "ru-" + u, u == "scanner" && p == "richtig-langes-passwort" && r.ID == "users"
}

func (a fakeAuth) Allowed(_ context.Context, _ *Route, method, user string) bool {
	return user != "revoked" && (method == LoginUsers && user == "ru-scanner" || method == LoginCON10ER)
}

func (a fakeAuth) SignInURL(r *Route, returnTo string) string {
	return a.signIn + "?route=" + r.ID + "&rd=" + url.QueryEscape(returnTo)
}

func freePort(t *testing.T, host string) int {
	t.Helper()
	l, err := net.Listen("tcp", host+":0")
	if err != nil {
		t.Skipf("cannot listen on %s: %v", host, err)
	}
	p := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return p
}

func selfSigned(t *testing.T, host string) []byte {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, _ := x509.MarshalECPrivateKey(k)
	return append(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
}

func backend(t *testing.T, name string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			n, _ := io.Copy(io.Discard, r.Body)
			_, _ = fmt.Fprintf(w, "%s got %d", name, n)
			return
		}
		_, _ = fmt.Fprintf(w, "%s %s %s %s", name, r.URL.Path, r.Host, r.Header.Get("X-Forwarded-Proto"))
	}))
	t.Cleanup(s.Close)
	return s
}

func tcpEcho(t *testing.T, name string) string {
	t.Helper()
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
			go func() {
				defer func() { _ = c.Close() }()
				line, _ := bufio.NewReader(c).ReadString('\n')
				_, _ = c.Write([]byte(name + ":" + line))
			}()
		}
	}()
	return l.Addr().String()
}

type testEdge struct {
	s          *Server
	httpPort   int
	tlsPort    int
	logs       chan Access
	serverAddr string
}

func startEdge(t *testing.T, cfg Config, certs map[string][]byte) *testEdge {
	t.Helper()
	httpPort, tlsPort := freePort(t, "127.0.0.1"), freePort(t, "127.0.0.1")
	store := &memStore{m: map[string][]byte{}}
	cm := NewCertManager(store, slog.New(slog.NewTextHandler(io.Discard, nil)), NewHTTP01())
	cm.cfg.DirectoryURL = "https://acme.invalid/dir"
	for h, pemData := range certs {
		store.m[cm.prefix()+"cert/"+h] = pemData
	}
	logs := make(chan Access, 100)
	addrs := map[string]string{}
	for _, r := range cfg.Routes {
		if r.Target.Network != "" {
			addrs[r.Target.Service] = r.Target.Network // test: Network carries the backend address
		}
	}
	s := New(Options{HTTPAddr: "127.0.0.1:" + strconv.Itoa(httpPort), HTTPSAddr: "127.0.0.1:" + strconv.Itoa(tlsPort),
		Dialer: fakeDialer{addrs}, Certs: cm, HTTP01: NewHTTP01(), Auth: fakeAuth{signIn: "https://con10er.example/edge/sso"},
		AccessLog: func(a Access) { logs <- a }, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		UI: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("CON10ER UI")) })})
	st := s.Apply(context.Background(), cfg)
	for _, l := range st.Listeners {
		if l.Error != "" {
			s.Stop()
			t.Skipf("listener %s: %s", l.Addr, l.Error)
		}
	}
	t.Cleanup(s.Stop)
	return &testEdge{s: s, httpPort: httpPort, tlsPort: tlsPort, logs: logs, serverAddr: "127.0.0.1"}
}

func (e *testEdge) client(local string, secure bool, jar http.CookieJar) *http.Client {
	port := e.httpPort
	if secure {
		port = e.tlsPort
	}
	addr := net.JoinHostPort(local, strconv.Itoa(port))
	return &http.Client{Jar: jar, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", addr)
		}, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec // test
}

func get(t *testing.T, c *http.Client, u string, hdr ...string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, u, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", u, err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

func target(service, addr string) Target {
	return Target{Kind: TargetLocal, Service: service, Network: addr, Port: 1}
}

func TestEdgeRoutingIsolationAndTLS(t *testing.T) {
	a := netip.MustParseAddr("127.0.0.2")
	b := netip.MustParseAddr("127.0.0.3")
	freePort(t, "127.0.0.2") // skips when the loopback address is not usable
	web, api, akten, bl := backend(t, "web"), backend(t, "api"), backend(t, "akten"), backend(t, "baecker")
	tcpA, tcpB := tcpEcho(t, "A"), tcpEcho(t, "B")
	tcpPort := freePort(t, "127.0.0.1")
	cfg := Config{TenantAddrs: map[string][]netip.Addr{"kw": {a}, "bl": {b}}, HSTSMaxAge: 15552000, Routes: []Route{
		{ID: "web", TenantID: "default", Kind: KindHTTP, Hostname: "shop.example.de", TLS: true, RedirectHTTPS: true, HSTS: true,
			Target: target("web", web.Listener.Addr().String())},
		{ID: "api", TenantID: "default", Kind: KindHTTP, Hostname: "shop.example.de", PathPrefix: "/api", StripPrefix: true, TLS: true,
			Target: target("api", api.Listener.Addr().String())},
		{ID: "plain", TenantID: "default", Kind: KindHTTP, Hostname: "plain.example.de", MaxBodyBytes: 10, RateLimit: 3,
			IPAllow: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}, Target: target("web", web.Listener.Addr().String())},
		{ID: "denied", TenantID: "default", Kind: KindHTTP, Hostname: "intern.example.de",
			IPAllow: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}, Target: target("web", web.Listener.Addr().String())},
		{ID: "ui", TenantID: "default", Kind: KindHTTP, Hostname: "con10er.example.de", Target: Target{Kind: TargetUI}},
		{ID: "akten", TenantID: "kw", Kind: KindHTTP, Hostname: "akten.kanzlei.de", Target: target("akten", akten.Listener.Addr().String())},
		{ID: "bl", TenantID: "bl", Kind: KindHTTP, Hostname: "shop.baecker.de", Target: target("baecker", bl.Listener.Addr().String())},
		{ID: "tcpA", TenantID: "kw", Kind: KindTCP, EntryPort: tcpPort, Target: target("tcpa", tcpA)},
		{ID: "tcpB", TenantID: "bl", Kind: KindTCP, EntryPort: tcpPort, Hostname: "git.baecker.de", TLS: true, Target: target("tcpb", tcpB)},
		{ID: "gone", TenantID: "default", Kind: KindHTTP, Hostname: "gone.example.de", Target: target("missing", "")},
	}}
	e := startEdge(t, cfg, map[string][]byte{"shop.example.de": selfSigned(t, "shop.example.de"), "git.baecker.de": selfSigned(t, "git.baecker.de")})
	srv := e.client("127.0.0.1", false, nil)

	// HTTP → HTTPS with the port of Edge.
	code, _, h := get(t, srv, "http://shop.example.de/x?y=1")
	if code != http.StatusPermanentRedirect || h.Get("Location") != "https://shop.example.de:"+strconv.Itoa(e.tlsPort)+"/x?y=1" {
		t.Fatalf("redirect: %d %s", code, h.Get("Location"))
	}
	// HTTPS with SNI, HSTS, path route with strip prefix.
	tc := e.client("127.0.0.1", true, nil)
	code, body, h := get(t, tc, "https://shop.example.de/api/orders")
	if code != 200 || body != "api /orders shop.example.de https" || h.Get("Strict-Transport-Security") != "max-age=15552000" {
		t.Fatalf("api: %d %q %v", code, body, h)
	}
	if code, body, _ = get(t, tc, "https://shop.example.de/apix"); body != "web /apix shop.example.de https" {
		t.Fatalf("apix: %d %q", code, body)
	}
	// The certificate is the one of the hostname; an unknown SNI gets none.
	conn, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(e.tlsPort), &tls.Config{ServerName: "shop.example.de", InsecureSkipVerify: true}) //nolint:gosec // test
	if err != nil || conn.ConnectionState().PeerCertificates[0].Subject.CommonName != "shop.example.de" {
		t.Fatalf("sni: %v", err)
	}
	_ = conn.Close()
	if c, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(e.tlsPort), &tls.Config{ServerName: "unknown.example.de", InsecureSkipVerify: true}); err == nil { //nolint:gosec // test
		_ = c.Close()
		t.Fatal("handshake for an unknown name")
	}
	// Plain route: body limit, IP allow, rate limit.
	req, _ := http.NewRequest(http.MethodPost, "http://plain.example.de/", strings.NewReader("0123456789abcdef"))
	res, err := srv.Do(req)
	if err != nil || res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("body limit: %v %v", res, err)
	}
	_ = res.Body.Close()
	if code, _, _ := get(t, srv, "http://intern.example.de/"); code != http.StatusForbidden {
		t.Fatalf("ip allow: %d", code)
	}
	limited := false
	for range 6 {
		if code, _, _ := get(t, srv, "http://plain.example.de/"); code == http.StatusTooManyRequests {
			limited = true
		}
	}
	if !limited {
		t.Fatal("rate limit not applied")
	}
	// Static assets do not count and still load while the client is limited;
	// pages and other methods stay limited.
	for _, p := range []string{"/_app/immutable/chunks/a.js", "/assets/app.css", "/fonts/x.woff2", "/favicon.ico", "/manifest.webmanifest"} {
		for range 5 {
			if code, _, _ := get(t, srv, "http://plain.example.de"+p); code != 200 {
				t.Fatalf("static %s: %d", p, code)
			}
		}
	}
	if code, _, _ := get(t, srv, "http://plain.example.de/index.html"); code != http.StatusTooManyRequests {
		t.Fatalf("html page not limited: %d", code)
	}
	req, _ = http.NewRequest(http.MethodPost, "http://plain.example.de/_app/immutable/chunks/a.js", nil)
	if res, err = srv.Do(req); err != nil || res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("post not limited: %v %v", res, err)
	}
	_ = res.Body.Close()
	// The web interface in-process; a missing backend is a 502 with note offline.
	if code, body, _ := get(t, srv, "http://con10er.example.de/"); code != 200 || body != "CON10ER UI" {
		t.Fatalf("ui: %d %q", code, body)
	}
	// Visitors read nothing about hosts.
	if code, body, _ := get(t, srv, "http://gone.example.de/"); code != http.StatusBadGateway || strings.Contains(body, "Host") {
		t.Fatalf("offline: %d %q", code, body)
	}
	// Tenant isolation: kw's route only on kw's address.
	if code, body, _ := get(t, e.client("127.0.0.2", false, nil), "http://akten.kanzlei.de/"); code != 200 || !strings.HasPrefix(body, "akten") {
		t.Fatalf("kw on its ip: %d %q", code, body)
	}
	for _, local := range []string{"127.0.0.1", "127.0.0.3"} {
		if code, _, _ := get(t, e.client(local, false, nil), "http://akten.kanzlei.de/"); code != http.StatusNotFound {
			t.Fatalf("kw route on %s: %d", local, code)
		}
	}
	if code, _, _ := get(t, e.client("127.0.0.2", false, nil), "http://shop.example.de/"); code != http.StatusNotFound {
		t.Fatalf("server route on a tenant ip: %d", code)
	}
	// TCP: the same port per address, plain for kw and TLS-terminated for bl.
	c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.2", strconv.Itoa(tcpPort)))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = c.Write([]byte("hallo\n"))
	line, _ := bufio.NewReader(c).ReadString('\n')
	_ = c.Close()
	if line != "A:hallo\n" {
		t.Fatalf("tcp kw: %q", line)
	}
	tlsc, err := tls.Dial("tcp", net.JoinHostPort("127.0.0.3", strconv.Itoa(tcpPort)), &tls.Config{ServerName: "git.baecker.de", InsecureSkipVerify: true}) //nolint:gosec // test
	if err != nil {
		t.Fatal(err)
	}
	_, _ = tlsc.Write([]byte("moin\n"))
	line, _ = bufio.NewReader(tlsc).ReadString('\n')
	_ = tlsc.Close()
	if line != "B:moin\n" {
		t.Fatalf("tcp bl: %q", line)
	}
	if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(tcpPort)), time.Second); err == nil {
		_ = c.Close()
		t.Fatal("tcp port of tenants open on the server address")
	}
	// The access log saw the refusals.
	notes := map[string]bool{}
	for {
		select {
		case a := <-e.logs:
			notes[a.Note] = true
			continue
		case <-time.After(200 * time.Millisecond):
		}
		break
	}
	for _, n := range []string{"ip_denied", "rate_limited", "offline", "no_route"} {
		if !notes[n] {
			t.Errorf("access log without note %s: %v", n, notes)
		}
	}
	// Stop closes every listener.
	e.s.Stop()
	if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(e.httpPort)), time.Second); err == nil {
		_ = c.Close()
		t.Fatal("still listening after Stop")
	}
}

func TestEdgeRouteLogin(t *testing.T) {
	web := backend(t, "web")
	cfg := Config{Routes: []Route{
		{ID: "users", TenantID: "default", Kind: KindHTTP, Hostname: "scan.example.de", Login: Login{Method: LoginUsers},
			Target: target("web", web.Listener.Addr().String())},
		{ID: "sso", TenantID: "default", Kind: KindHTTP, Hostname: "akten.example.de", Login: Login{Method: LoginCON10ER},
			Target: target("web", web.Listener.Addr().String())},
	}}
	e := startEdge(t, cfg, nil)
	jar, _ := cookiejar.New(nil)
	c := e.client("127.0.0.1", false, jar)

	// Route users: browsers go to the login page, scripts get 401 and Basic Auth.
	code, _, h := get(t, c, "http://scan.example.de/docs?a=1", "Accept", "text/html")
	if code != http.StatusSeeOther || h.Get("Location") != "/.con10er-edge/login?rd="+url.QueryEscape("/docs?a=1") {
		t.Fatalf("login redirect: %d %s", code, h.Get("Location"))
	}
	if code, body, _ := get(t, c, "http://scan.example.de/.con10er-edge/login?rd=/docs"); code != 200 || !strings.Contains(body, "Routen-Benutzer") {
		t.Fatalf("login page: %d", code)
	}
	code, _, h = get(t, c, "http://scan.example.de/docs")
	if code != http.StatusUnauthorized || !strings.HasPrefix(h.Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("basic challenge: %d %v", code, h)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://scan.example.de/docs", nil)
	req.SetBasicAuth("scanner", "richtig-langes-passwort")
	res, err := c.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("basic auth: %v %v", res, err)
	}
	_ = res.Body.Close()
	form := url.Values{"username": {"scanner"}, "password": {"falsch"}, "rd": {"/docs"}}
	res, err = c.PostForm("http://scan.example.de/.con10er-edge/login", form)
	if err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password: %v %v", res, err)
	}
	_ = res.Body.Close()
	form.Set("password", "richtig-langes-passwort")
	res, err = c.PostForm("http://scan.example.de/.con10er-edge/login", form)
	if err != nil || res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/docs" {
		t.Fatalf("login: %v %v", res, err)
	}
	_ = res.Body.Close()
	if code, body, _ := get(t, c, "http://scan.example.de/docs"); code != 200 || !strings.HasPrefix(body, "web /docs") {
		t.Fatalf("after login: %d %q", code, body)
	}
	// The cookie is per domain: it does not open the other route.
	code, _, h = get(t, c, "http://akten.example.de/", "Accept", "text/html")
	if code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), "https://con10er.example/edge/sso?route=sso&rd=") {
		t.Fatalf("sso redirect: %d %s", code, h.Get("Location"))
	}
	// A grant of CON10ER for another host is refused; the right one signs in.
	bad := e.s.IssueGrant("scan.example.de", "u1", "/")
	if code, _, _ := get(t, c, "http://akten.example.de/.con10er-edge/sso?code="+bad); code != http.StatusBadRequest {
		t.Fatalf("grant for another host: %d", code)
	}
	good := e.s.IssueGrant("akten.example.de", "u1", "/akte/7")
	code, _, h = get(t, c, "http://akten.example.de/.con10er-edge/sso?code="+good)
	if code != http.StatusSeeOther || h.Get("Location") != "/akte/7" {
		t.Fatalf("sso: %d %s", code, h.Get("Location"))
	}
	if code, _, _ := get(t, c, "http://akten.example.de/.con10er-edge/sso?code="+good); code != http.StatusBadRequest {
		t.Fatalf("grant used twice: %d", code)
	}
	if code, body, _ := get(t, c, "http://akten.example.de/akte/7"); code != 200 || !strings.HasPrefix(body, "web /akte/7") {
		t.Fatalf("after sso: %d %q", code, body)
	}
	// A forged cookie does not pass.
	jar2, _ := cookiejar.New(nil)
	u, _ := url.Parse("http://akten.example.de/")
	jar2.SetCookies(u, []*http.Cookie{{Name: CookieName, Value: e.s.login.sign(session{User: "x", Method: LoginCON10ER, Host: "akten.example.de",
		Expires: time.Now().Add(time.Hour).Unix()}) + "x"}})
	if code, _, _ := get(t, e.client("127.0.0.1", false, jar2), "http://akten.example.de/"); code != http.StatusUnauthorized {
		t.Fatalf("forged cookie: %d", code)
	}
}

func TestHTTP01Challenge(t *testing.T) {
	h := NewHTTP01()
	_ = h.Present(context.Background(), "a.example", "tok", "tok.key")
	rec := httptest.NewRecorder()
	if !h.Serve(rec, httptest.NewRequest(http.MethodGet, "/.well-known/acme-challenge/tok", nil)) || rec.Body.String() != "tok.key" {
		t.Fatalf("challenge: %q", rec.Body.String())
	}
	_ = h.CleanUp(context.Background(), "a.example", "tok", "")
	if h.Serve(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/.well-known/acme-challenge/tok", nil)) {
		t.Fatal("served after clean up")
	}
}

// Routes of one hostname to different services on the same host must not
// share kept-alive backend connections (the pool is keyed per target).
func TestEdgePathRoutesKeepTheirTarget(t *testing.T) {
	web, api := backend(t, "web"), backend(t, "api")
	env := "c5904bc5-7c1e-4a1d-9e0f-1234567890ab"
	tgt := func(service, addr string) Target {
		return Target{Kind: TargetLocal, EnvID: env, Project: "shop", Service: service, Network: addr, Port: 80}
	}
	cfg := Config{Routes: []Route{
		{ID: "web", TenantID: "default", Kind: KindHTTP, Hostname: "shop.example.de", Target: tgt("web", web.Listener.Addr().String())},
		{ID: "api", TenantID: "default", Kind: KindHTTP, Hostname: "shop.example.de", PathPrefix: "/api", Target: tgt("api", api.Listener.Addr().String())},
	}}
	e := startEdge(t, cfg, nil)
	c := e.client("127.0.0.1", false, nil)
	for i := 0; i < 3; i++ {
		if _, body, _ := get(t, c, "http://shop.example.de/x"); !strings.HasPrefix(body, "web /x") {
			t.Fatalf("round %d web: %q", i, body)
		}
		if _, body, _ := get(t, c, "http://shop.example.de/api/x"); !strings.HasPrefix(body, "api /api/x") {
			t.Fatalf("round %d api: %q", i, body)
		}
	}
	if targetKey(tgt("web", "a")) == targetKey(tgt("api", "a")) || len(targetKey(tgt("web", "a"))) > 63 {
		t.Fatal("target keys must differ per service and fit a DNS label")
	}
}

func TestEdgeAliases(t *testing.T) {
	web, api := backend(t, "web"), backend(t, "api")
	cfg := Config{Routes: []Route{
		{ID: "main", TenantID: "default", Kind: KindHTTP, Hostname: "con10er.com", Aliases: []string{"www.con10er.com", "con10er.de"},
			RedirectAliases: true, Target: target("web", web.Listener.Addr().String())},
		{ID: "same", TenantID: "default", Kind: KindHTTP, Hostname: "shop.example.de", Aliases: []string{"laden.example.de"},
			Target: target("web", web.Listener.Addr().String())},
		{ID: "same-api", TenantID: "default", Kind: KindHTTP, Hostname: "shop.example.de", PathPrefix: "/api",
			Target: target("api", api.Listener.Addr().String())},
		{ID: "taken", TenantID: "default", Kind: KindHTTP, Hostname: "other.example.de", Aliases: []string{"shop.example.de"},
			Target: target("web", web.Listener.Addr().String())},
	}}
	tb := Compile(cfg, nil)
	if tb.Problems["taken"] == "" || tb.Problems["main"] != "" {
		t.Fatalf("problems: %v", tb.Problems)
	}
	e := startEdge(t, cfg, nil)
	c := e.client("127.0.0.1", false, nil)
	code, _, h := get(t, c, "http://www.con10er.com/preise?x=1")
	if code != http.StatusMovedPermanently || h.Get("Location") != "http://con10er.com:"+strconv.Itoa(e.httpPort)+"/preise?x=1" {
		t.Fatalf("alias redirect: %d %s", code, h.Get("Location"))
	}
	if code, _, h := get(t, c, "http://con10er.de/"); code != http.StatusMovedPermanently ||
		h.Get("Location") != "http://con10er.com:"+strconv.Itoa(e.httpPort)+"/" {
		t.Fatalf("second alias: %d %s", code, h.Get("Location"))
	}
	// Without redirect the alias answers like the main hostname, path routes included.
	if code, body, _ := get(t, c, "http://laden.example.de/x"); code != 200 || body != "web /x laden.example.de http" {
		t.Fatalf("alias: %d %q", code, body)
	}
	if code, body, _ := get(t, c, "http://laden.example.de/api/y"); code != 200 || !strings.HasPrefix(body, "api /api/y") {
		t.Fatalf("alias path: %d %q", code, body)
	}
}

// A stack that CON10ER is moving is back in a moment.
func TestEdgeUpkeep(t *testing.T) {
	web := backend(t, "web")
	e := startEdge(t, Config{Routes: []Route{{ID: "r", TenantID: "default", Kind: KindHTTP, Hostname: "shop.example.de", Upkeep: true,
		Login: Login{Method: LoginUsers}, Target: target("web", web.Listener.Addr().String())}}}, nil)
	code, body, h := get(t, e.client("127.0.0.1", false, nil), "http://shop.example.de/x")
	if code != http.StatusServiceUnavailable || !strings.Contains(body, "Wartung läuft") || !strings.Contains(body, "leich wieder da") || h.Get("Retry-After") == "" {
		t.Errorf("%d %q %v", code, body, h)
	}
}

// Off answers with a neutral page: nothing reaches the target.
func TestEdgeOff(t *testing.T) {
	web := backend(t, "web")
	e := startEdge(t, Config{Routes: []Route{
		{ID: "off", TenantID: "default", Kind: KindHTTP, Hostname: "shop.example.de", Aliases: []string{"laden.example.de"}, Off: true,
			Login: Login{Method: LoginUsers}, Target: target("web", web.Listener.Addr().String())},
		{ID: "on", TenantID: "default", Kind: KindHTTP, Hostname: "other.example.de", Target: target("web", web.Listener.Addr().String())},
	}}, nil)
	c := e.client("127.0.0.1", false, nil)
	for _, u := range []string{"http://shop.example.de/x", "http://laden.example.de/"} {
		code, body, _ := get(t, c, u)
		if code != http.StatusServiceUnavailable || !strings.Contains(body, "im Moment nicht verfügbar") {
			t.Errorf("%s: %d %q", u, code, body)
		}
		for _, no := range []string{"gekündigt", "gesperrt", "Zahlung", "Abo"} {
			if strings.Contains(body, no) {
				t.Errorf("%s says why: %q", u, body)
			}
		}
	}
	if code, body, _ := get(t, c, "http://other.example.de/x"); code != 200 || !strings.HasPrefix(body, "web /x") {
		t.Errorf("the other route: %d %q", code, body)
	}
}
