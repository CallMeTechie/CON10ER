package tlsserve

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/config"
	"github.com/callmetechie/con10er/internal/secrets"
	"github.com/callmetechie/con10er/internal/store"
)

func TestValidate(t *testing.T) {
	ok := []Settings{
		Defaults(),
		{Mode: ModeACME, HTTPSPort: 8443, HTTPPort: 80, ACMEDomains: []string{"con10er.example.de"}, ACMEEmail: "admin@example.de", ACMEDirectory: DirectoryStaging},
		{Mode: ModeCustom, HTTPSPort: 443, HTTPPort: 0, CertSource: SourceFiles, CertFile: "/etc/c.pem", KeyFile: "/etc/k.pem"},
	}
	for i, s := range ok {
		s.Normalize()
		if err := s.Validate(); err != nil {
			t.Errorf("%d: %v", i, err)
		}
	}
	bad := []Settings{
		{Mode: "tls"},
		{Mode: ModeACME, HTTPSPort: 8443, HTTPPort: 80},
		{Mode: ModeACME, HTTPSPort: 8443, HTTPPort: 80, ACMEDomains: []string{"*.example.de"}},
		{Mode: ModeACME, HTTPSPort: 8443, HTTPPort: 0, ACMEDomains: []string{"a.example.de"}},
		{Mode: ModeACME, HTTPSPort: 8443, HTTPPort: 80, ACMEDomains: []string{"a.example.de"}, ACMEDirectory: DirectoryCustom, ACMEDirectoryURL: "http://x"},
		{Mode: ModeACME, HTTPSPort: 8443, HTTPPort: 80, ACMEDomains: []string{"a.example.de"}, ACMEEmail: "nope"},
		{Mode: ModeCustom, HTTPSPort: 8443, HTTPPort: 8443, CertSource: SourceUpload},
		{Mode: ModeCustom, HTTPSPort: 8443, CertSource: SourceFiles, CertFile: "relative.pem", KeyFile: "/k"},
	}
	for i, s := range bad {
		s.Normalize()
		if err := s.Validate(); err == nil {
			t.Errorf("%d accepted: %+v", i, s)
		}
	}
}

func selfSigned(t *testing.T, name string) (certPEM, keyPEM []byte) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(42), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kd, _ := x509.MarshalECPrivateKey(key)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd})
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}

func newManager(t *testing.T) (*Manager, *store.DB, string) {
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
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proto := "http"
		if r.TLS != nil {
			proto = "https"
		}
		_, _ = io.WriteString(w, "app "+proto+" "+r.URL.Path)
	})
	listen := "127.0.0.1:" + strconv.Itoa(freePort(t))
	m := New(Options{Handler: app, Listen: listen, DB: db, Box: box, Log: log})
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Shutdown(context.Background()) })
	return m, db, listen
}

var noRedirect = &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type result struct {
	StatusCode int
	Header     http.Header
}

func get(t *testing.T, c *http.Client, url string, hdr ...string) (result, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return result{StatusCode: resp.StatusCode, Header: resp.Header}, string(b)
}

func TestOffKeepsPlainListener(t *testing.T) {
	m, _, listen := newManager(t)
	if _, body := get(t, noRedirect, "http://"+listen+"/dashboard"); body != "app http /dashboard" {
		t.Fatalf("body %q", body)
	}
	st := m.Status(context.Background())
	if st.Active || st.Settings.Mode != ModeOff || len(st.Listeners) != 1 {
		t.Fatalf("status %+v", st)
	}
}

func TestCustomUploadRedirectHSTSAndRestart(t *testing.T) {
	ctx := context.Background()
	m, db, listen := newManager(t)
	certPEM, keyPEM := selfSigned(t, "con10er.test")
	chain, err := ParseKeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseKeyPair(certPEM, []byte("junk")); err == nil {
		t.Fatal("junk key accepted")
	}
	httpsPort, httpPort := freePort(t), freePort(t)
	s := Settings{Mode: ModeCustom, HTTPSPort: httpsPort, HTTPPort: httpPort, Redirect: true, HSTS: true, CertSource: SourceUpload,
		CertPEM: chain, KeySealed: m.SealKey(keyPEM)}
	if err := m.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	raw, _ := db.GetSetting(ctx, SettingsKey)
	if strings.Contains(raw, "PRIVATE KEY") {
		t.Fatal("private key stored in plain text")
	}

	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	tlsClient := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "con10er.test"}}}
	resp, body := get(t, tlsClient, "https://127.0.0.1:"+strconv.Itoa(httpsPort)+"/x")
	if body != "app https /x" || resp.Header.Get("Strict-Transport-Security") == "" {
		t.Fatalf("https: %q %v", body, resp.Header)
	}
	// TLS 1.1 is refused.
	old := &tls.Config{RootCAs: pool, ServerName: "con10er.test", MaxVersion: tls.VersionTLS11}
	if c, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(httpsPort), old); err == nil {
		_ = c.Close()
		t.Fatal("TLS 1.1 accepted")
	}

	// Plain listeners redirect with 308, except health, agents and ACME.
	for _, base := range []string{"http://" + listen, "http://127.0.0.1:" + strconv.Itoa(httpPort)} {
		resp, _ := get(t, noRedirect, base+"/stacks?x=1")
		want := "https://127.0.0.1:" + strconv.Itoa(httpsPort) + "/stacks?x=1"
		if resp.StatusCode != http.StatusPermanentRedirect || resp.Header.Get("Location") != want {
			t.Fatalf("%s: %d %q", base, resp.StatusCode, resp.Header.Get("Location"))
		}
		for _, p := range []string{"/healthz", "/agent/v1/connect"} {
			if _, body := get(t, noRedirect, base+p); body != "app http "+p {
				t.Fatalf("%s%s redirected: %q", base, p, body)
			}
		}
		// Behind a TLS-terminating proxy: no redirect loop.
		if _, body := get(t, noRedirect, base+"/x", "X-Forwarded-Proto", "https"); body != "app http /x" {
			t.Fatalf("forwarded https redirected: %q", body)
		}
	}
	st := m.Status(ctx)
	if !st.Active || st.Certificate == nil || st.Certificate.Issuer != "con10er.test" || st.Certificate.KeyType != "ECDSA P-256" ||
		len(st.Certificate.SANs) != 2 || !strings.Contains(string(m.ChainPEM()), "BEGIN CERTIFICATE") {
		t.Fatalf("status %+v %+v", st, st.Certificate)
	}

	// A port that is taken: the change fails and the old listeners stay.
	busy, _ := net.Listen("tcp", "127.0.0.1:0")
	defer func() { _ = busy.Close() }()
	s2 := s
	s2.HTTPSPort = busy.Addr().(*net.TCPAddr).Port
	if err := m.SaveSettings(ctx, s2); err == nil {
		t.Fatal("taken port accepted")
	}
	if _, body := get(t, tlsClient, "https://127.0.0.1:"+strconv.Itoa(httpsPort)+"/still"); body != "app https /still" {
		t.Fatalf("old listener gone: %q", body)
	}

	// Switching off closes the HTTPS listener in-process; the plain one keeps serving.
	off := s
	off.Mode = ModeOff
	if err := m.SaveSettings(ctx, off); err != nil {
		t.Fatal(err)
	}
	if _, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(httpsPort), &tls.Config{RootCAs: pool, ServerName: "con10er.test"}); err == nil {
		t.Fatal("HTTPS still listening")
	}
	if _, body := get(t, noRedirect, "http://"+listen+"/after"); body != "app http /after" {
		t.Fatalf("plain listener: %q", body)
	}
	events, _ := db.ListTLSEvents(ctx, 10)
	if len(events) < 2 {
		t.Fatalf("events %+v", events)
	}
}

func TestCustomFilesReload(t *testing.T) {
	ctx := context.Background()
	m, _, _ := newManager(t)
	dir := t.TempDir()
	c1, k1 := selfSigned(t, "one.test")
	cf, kf := filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem")
	_ = os.WriteFile(cf, c1, 0o600)
	_ = os.WriteFile(kf, k1, 0o600)
	port := freePort(t)
	if err := m.SaveSettings(ctx, Settings{Mode: ModeCustom, HTTPSPort: port, CertSource: SourceFiles, CertFile: cf, KeyFile: kf}); err != nil {
		t.Fatal(err)
	}
	serverName := func() string {
		c, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port), &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // test reads the served name
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		return c.ConnectionState().PeerCertificates[0].Subject.CommonName
	}
	if n := serverName(); n != "one.test" {
		t.Fatalf("served %s", n)
	}
	c2, k2 := selfSigned(t, "two.test")
	_ = os.WriteFile(cf, c2, 0o600)
	_ = os.WriteFile(kf, k2, 0o600)
	later := time.Now().Add(time.Minute)
	_ = os.Chtimes(cf, later, later)
	m.mu.Lock()
	m.custom.checked = time.Time{}
	m.mu.Unlock()
	if n := serverName(); n != "two.test" {
		t.Fatalf("not reloaded: %s", n)
	}
}

func TestEnvSettingsAreFixed(t *testing.T) {
	m := New(Options{Env: &Settings{Mode: ModeOff}})
	if !m.ManagedByEnv() {
		t.Fatal("not managed")
	}
	if err := m.SaveSettings(context.Background(), Defaults()); err == nil {
		t.Fatal("env settings changed")
	}
}

func TestProbe(t *testing.T) {
	m := New(Options{Handler: http.NotFoundHandler()})
	srv := httptest.NewServer(m.plainHandler())
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	// Point "port 80" of the domain at the test server.
	m.o.ProbeClient = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, host)
	}}}
	if err := m.CheckPort80(context.Background(), []string{"con10er.example.de"}); err != nil {
		t.Fatalf("probe failed: %v", err)
	}
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	ohost := strings.TrimPrefix(other.URL, "http://")
	m.o.ProbeClient = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, ohost)
	}}}
	if err := m.CheckPort80(context.Background(), []string{"con10er.example.de"}); err == nil || !strings.Contains(err.Error(), "nicht dieser Server") {
		t.Fatalf("other server accepted: %v", err)
	}
}

// TestDefaultPorts: CON10ER_TLS_PORT/_HTTP_PORT without CON10ER_TLS_MODE
// become the defaults of the interface (install.sh --edge: 443 and 80).
func TestDefaultPorts(t *testing.T) {
	m := New(Options{DefaultHTTPSPort: 443, DefaultHTTPPort: 80})
	s, err := m.LoadSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.HTTPSPort != 443 || s.HTTPPort != 80 || s.Mode != ModeOff {
		t.Fatalf("defaults %+v", s)
	}
	if s, _ := New(Options{}).LoadSettings(context.Background()); s.HTTPSPort != 8443 {
		t.Fatalf("plain defaults %+v", s)
	}
}
