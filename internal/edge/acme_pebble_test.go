package edge

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestEdgeACMEWithPebble obtains a certificate per hostname from a local
// Pebble ACME server with a real HTTP-01 validation on the HTTP listener of
// Edge, serves it on HTTPS and renews it when less than 30 days are left.
// It runs only when scripts/test-edge-pebble.sh sets the environment
// (same variables as the test of the server's own TLS):
//
//	CON10ER_TEST_PEBBLE_DIRECTORY  directory URL
//	CON10ER_TEST_PEBBLE_CA         PEM of Pebble's HTTPS certificate
//	CON10ER_TEST_PEBBLE_ROOTS      URL of the issuing root
//	CON10ER_TEST_PEBBLE_HTTP_PORT  port Pebble validates HTTP-01 on
func TestEdgeACMEWithPebble(t *testing.T) {
	dir := os.Getenv("CON10ER_TEST_PEBBLE_DIRECTORY")
	if dir == "" {
		t.Skip("CON10ER_TEST_PEBBLE_DIRECTORY not set (see scripts/test-edge-pebble.sh)")
	}
	httpPort, err := strconv.Atoi(os.Getenv("CON10ER_TEST_PEBBLE_HTTP_PORT"))
	if err != nil {
		t.Fatal("CON10ER_TEST_PEBBLE_HTTP_PORT:", err)
	}
	caPEM, err := os.ReadFile(os.Getenv("CON10ER_TEST_PEBBLE_CA"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	acmeHTTP := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}

	web := backend(t, "web")
	store := &memStore{m: map[string][]byte{}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	http01 := NewHTTP01()
	cm := NewCertManager(store, log, http01)
	statuses := make(chan CertStatus, 20)
	cm.OnStatus = func(s CertStatus) { statuses <- s }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cm.Configure(ctx, ACMEConfig{DirectoryURL: dir, Email: "admin@example.de", HTTPClient: acmeHTTP})
	go cm.Run(ctx)

	tlsPort := freePort(t, "127.0.0.1")
	s := New(Options{HTTPAddr: "127.0.0.1:" + strconv.Itoa(httpPort), HTTPSAddr: "127.0.0.1:" + strconv.Itoa(tlsPort),
		Dialer: fakeDialer{map[string]string{"web": web.Listener.Addr().String()}}, Certs: cm, HTTP01: http01, Log: log})
	host := "shop.pebble.test"
	st := s.Apply(ctx, Config{Routes: []Route{{ID: "r1", TenantID: "default", Kind: KindHTTP, Hostname: host, TLS: true, RedirectHTTPS: true,
		Target: Target{Kind: TargetLocal, Service: "web", Port: 1}}}})
	defer s.Stop()
	for _, l := range st.Listeners {
		if l.Error != "" {
			t.Fatalf("listener %s: %s", l.Addr, l.Error)
		}
	}
	waitValid := func(not string) *x509.Certificate {
		deadline := time.After(90 * time.Second)
		for {
			select {
			case st := <-statuses:
				if st.Status == CertError {
					t.Fatalf("issuing failed: %s", st.Error)
				}
				if c := cm.Get(host); st.Status == CertValid && c != nil && c.Leaf.SerialNumber.Text(16) != not {
					return c.Leaf
				}
			case <-deadline:
				t.Fatal("no certificate from Pebble")
			}
		}
	}
	first := waitValid("")
	if !strings.Contains(strings.ToLower(first.Issuer.CommonName), "pebble") || first.DNSNames[0] != host {
		t.Fatalf("certificate %v %v", first.Issuer, first.DNSNames)
	}
	// Stored (encrypted by the server; here in memory) for the next start.
	if _, err := store.Get(ctx, cm.prefix()+"cert/"+host); err != nil {
		t.Fatal("certificate not stored")
	}

	// HTTPS with SNI serves it and the chain leads to Pebble's root.
	roots := x509.NewCertPool()
	resp, err := acmeHTTP.Get(os.Getenv("CON10ER_TEST_PEBBLE_ROOTS"))
	if err != nil {
		t.Fatal(err)
	}
	rootPEM, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	roots.AppendCertsFromPEM(rootPEM)
	cl := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", "127.0.0.1:"+strconv.Itoa(tlsPort))
		},
		TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: host}}}
	res, err := cl.Get("https://" + host + "/hallo")
	if err != nil {
		t.Fatalf("HTTPS with the Pebble chain: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if !strings.HasPrefix(string(body), "web /hallo") {
		t.Fatalf("body %q", body)
	}

	// Less than 30 days left: the loop renews.
	cm.mu.Lock()
	cm.now = func() time.Time { return first.NotAfter.Add(-29 * 24 * time.Hour) }
	cm.mu.Unlock()
	cm.Kick()
	second := waitValid(first.SerialNumber.Text(16))
	if second.SerialNumber.Cmp(first.SerialNumber) == 0 {
		t.Fatal("not renewed")
	}
}
