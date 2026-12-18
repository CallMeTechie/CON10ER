package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/callmetechie/con10er/internal/supportlink"
)

const domain = "support.test"

type fixture struct {
	t   *testing.T
	r   *Relay
	srv *httptest.Server
	key ed25519.PrivateKey
}

func newFixture(t *testing.T, mod func(*Config)) *fixture {
	t.Helper()
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	cfg := Config{Domain: domain, Scheme: "http", Keys: supportlink.Keys{supportlink.KeyID(pub): pub}}
	if mod != nil {
		mod(&cfg)
	}
	r, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(r)
	t.Cleanup(func() {
		r.Close()
		srv.Close()
	})
	return &fixture{t: t, r: r, srv: srv, key: key}
}

func (f *fixture) dial(ctx context.Context, network, _ string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, network, f.srv.Listener.Addr().String())
}

func (f *fixture) client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, Transport: &http.Transport{DialContext: f.dial}}
}

func (f *fixture) token(scope, code string) string {
	jti := make([]byte, 16)
	_, _ = rand.Read(jti)
	now := time.Now()
	tok, err := supportlink.Sign(f.key, supportlink.Claims{Iss: supportlink.Issuer, Aud: domain, Sub: "marc@con10er.com", Name: "Marc Backes",
		Scope: scope, Code: code, Iat: now.Unix(), Exp: now.Add(time.Minute).Unix(), Jti: hex.EncodeToString(jti)})
	if err != nil {
		f.t.Fatal(err)
	}
	return tok
}

// fakeInstall registers a grant and serves every request with what it received.
func (f *fixture) fakeInstall(handler http.Handler) (code string, stop func()) {
	f.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	hc := &http.Client{Transport: &http.Transport{DialContext: f.dial}}
	ws, _, err := websocket.Dial(ctx, "http://"+domain+supportlink.InstallPath, &websocket.DialOptions{HTTPClient: hc, //nolint:bodyclose // websocket.Dial closes it
		HTTPHeader: http.Header{supportlink.HeaderProtocol: {"1"}}})
	if err != nil {
		f.t.Fatal(err)
	}
	ws.SetReadLimit(-1)
	nc := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	mux, err := yamux.Client(nc, YamuxConfig())
	if err != nil {
		f.t.Fatal(err)
	}
	ctrl, err := mux.Open()
	if err != nil {
		f.t.Fatal(err)
	}
	w, rd := supportlink.NewWriter(ctrl), supportlink.NewReader(ctrl)
	_ = w.Write(supportlink.Message{Type: supportlink.MsgHello, Protocol: 1, Grant: &supportlink.GrantInfo{InstallationID: "inst_1",
		Name: "bl.example", Version: "0.6.0", Mode: "read", Tenants: []string{"Standard"}, ExpiresAt: time.Now().Add(time.Hour), GrantedBy: "Jonas"}})
	m, err := rd.Read()
	if err != nil || m.Type != supportlink.MsgRegistered {
		f.t.Fatalf("register: %+v %v", m, err)
	}
	go func() {
		for {
			m, err := rd.Read()
			if err != nil {
				return
			}
			if m.Type == supportlink.MsgVendorConnect {
				_ = w.Write(supportlink.Message{Type: supportlink.MsgVendorAccept, ID: m.ID, Session: "secret-" + m.ID})
			}
		}
	}()
	go func() { _ = http.Serve(mux, handler) }()
	return m.Code, func() {
		cancel()
		_ = mux.Close()
	}
}

func echo() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "pref", Value: "1", Domain: domain, Path: "/"})
		http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "evil", Path: "/"})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"host": r.Host, "headers": r.Header})
	})
}

func (f *fixture) connect(c *http.Client, code string) *http.Response {
	f.t.Helper()
	res, err := c.PostForm("http://"+domain+supportlink.VendorConnectPath, url.Values{"token": {f.token(supportlink.ScopeConnect, code)}})
	if err != nil {
		f.t.Fatal(err)
	}
	_ = res.Body.Close()
	return res
}

func TestRelayForwardsAndScrubs(t *testing.T) {
	f := newFixture(t, nil)
	code, stop := f.fakeInstall(echo())
	defer stop()
	b := f.client()
	res := f.connect(b, code) //nolint:bodyclose // connect closes it
	host := res.Request.URL.Host
	if res.StatusCode != 200 || !strings.HasSuffix(host, "."+domain) {
		t.Fatalf("connect: %d %s", res.StatusCode, host)
	}
	req, _ := http.NewRequest("GET", "http://"+host+"/api/v1/auth/me", nil)
	req.Header.Set(supportlink.HeaderSession, "forged")
	req.Header.Set("Authorization", "Bearer stolen")
	req.Header.Set("X-C10-Anything", "x")
	res, err := b.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Host    string
		Headers http.Header
	}
	_ = json.NewDecoder(res.Body).Decode(&got)
	_ = res.Body.Close()
	h := got.Headers
	if got.Host != host || !strings.HasPrefix(h.Get(supportlink.HeaderSession), "secret-") || h.Get("Authorization") != "" ||
		h.Get("X-C10-Anything") != "" || strings.Contains(h.Get("Cookie"), CookieName) || h.Get(supportlink.HeaderVendorIP) == "" {
		t.Fatalf("forwarded: %s %v", got.Host, h)
	}
	// Cookies of the installation stay on the session host; the relay's cookie cannot be replaced.
	for _, sc := range res.Header.Values("Set-Cookie") {
		if strings.Contains(strings.ToLower(sc), "domain=") || strings.HasPrefix(sc, CookieName+"=") {
			t.Fatalf("set-cookie passed: %s", sc)
		}
	}
	// Service workers are refused.
	req, _ = http.NewRequest("GET", "http://"+host+"/sw.js", nil)
	req.Header.Set("Service-Worker", "script")
	if res, _ := b.Do(req); res.StatusCode != 403 { //nolint:bodyclose // test
		t.Fatalf("service worker: %d", res.StatusCode)
	}
	// Another browser (no cookie) and the cookie on another host get nothing.
	if code := status(f.client().Get("http://" + host + "/")); code != 401 {
		t.Fatalf("no cookie: %d", code)
	}
	ores := f.connect(f.client(), code) //nolint:bodyclose // connect closes it
	other := ores.Request.URL.Host
	if other == host {
		t.Fatal("two sessions share a host")
	}
	req, _ = http.NewRequest("GET", "http://"+other+"/", nil)
	for _, c := range b.Jar.Cookies(&url.URL{Scheme: "http", Host: host}) {
		req.AddCookie(c)
	}
	if code := status((&http.Client{Transport: &http.Transport{DialContext: f.dial}}).Do(req)); code != 401 {
		t.Fatalf("cookie on another session host: %d", code)
	}
	// The installation goes away: every session ends.
	stop()
	time.Sleep(100 * time.Millisecond)
	if code := status(b.Get("http://" + host + "/")); code != 401 {
		t.Fatalf("after the installation left: %d", code)
	}
	if s := f.r.Stats(); s.Installations != 0 || s.Sessions != 0 {
		t.Fatalf("stats: %+v", s)
	}
}

func TestRelayGrantsForShop(t *testing.T) {
	f := newFixture(t, func(c *Config) { c.SessionPool = []string{"s1." + domain} })
	code, stop := f.fakeInstall(echo())
	defer stop()
	get := func(tok, query string) (int, []GrantView) {
		req, _ := http.NewRequest("GET", "http://"+domain+supportlink.GrantsPath+query, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		res, err := f.client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		var out struct{ Grants []GrantView }
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out.Grants
	}
	if code, _ := get(f.token(supportlink.ScopeConnect, code), ""); code != 401 {
		t.Fatalf("connect token on the list: %d", code)
	}
	status, list := get(f.token(supportlink.ScopeList, ""), "")
	if status != 200 || len(list) != 1 || list[0].Code != "" || list[0].InstallationID != "inst_1" || list[0].Status != "unused" {
		t.Fatalf("list: %d %+v", status, list)
	}
	status, list = get(f.token(supportlink.ScopeList, ""), "?code="+strings.ToLower(code))
	if status != 200 || len(list) != 1 || list[0].Code != code {
		t.Fatalf("lookup: %d %+v", status, list)
	}
	tok := f.token(supportlink.ScopeList, "")
	get(tok, "")
	if status, _ := get(tok, ""); status != 401 {
		t.Fatalf("replayed list token: %d", status)
	}
	// The pool has one host: a second session waits for it.
	b := f.client()
	if res := f.connect(b, code); res.Request.URL.Host != "s1."+domain { //nolint:bodyclose // connect closes it
		t.Fatalf("pool host: %s", res.Request.URL.Host)
	}
	if res := f.connect(f.client(), code); res.StatusCode != 503 { //nolint:bodyclose // connect closes it
		t.Fatalf("pool exhausted: %d", res.StatusCode)
	}
	_, list = get(f.token(supportlink.ScopeList, ""), "")
	if len(list) != 1 || list[0].Status != "connected" || len(list[0].Connected) != 1 {
		t.Fatalf("connected: %+v", list)
	}
}

func TestRelayRefusesBadRegistrations(t *testing.T) {
	f := newFixture(t, nil)
	hc := &http.Client{Transport: &http.Transport{DialContext: f.dial}}
	if code := status(hc.Get("http://" + domain + supportlink.InstallPath)); code != http.StatusUpgradeRequired {
		t.Fatalf("without protocol: %d", code)
	}
	// Unknown hosts get nothing.
	if code := status(hc.Get("http://elsewhere.example/")); code != 404 {
		t.Fatalf("unknown host: %d", code)
	}
	if err := validGrant(supportlink.GrantInfo{InstallationID: "x", Mode: "read", Tenants: []string{"a"},
		ExpiresAt: time.Now().Add(8 * 24 * time.Hour)}, time.Now(), 7*24*time.Hour); err == nil {
		t.Fatal("8 days accepted")
	}
}

func status(res *http.Response, err error) int {
	if err != nil {
		return 0
	}
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
	return res.StatusCode
}
