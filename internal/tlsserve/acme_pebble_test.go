package tlsserve

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestACMEWithPebble obtains, serves and renews a certificate from a local
// Pebble ACME server with a real HTTP-01 validation. It runs only when
// scripts/test-acme-pebble.sh sets the environment:
//
//	CON10ER_TEST_PEBBLE_DIRECTORY  directory URL, e.g. https://127.0.0.1:14000/dir
//	CON10ER_TEST_PEBBLE_CA         PEM of Pebble's HTTPS certificate (minica)
//	CON10ER_TEST_PEBBLE_ROOTS      URL of the issuing root (management interface)
//	CON10ER_TEST_PEBBLE_HTTP_PORT  port Pebble validates HTTP-01 on
func TestACMEWithPebble(t *testing.T) {
	dir := os.Getenv("CON10ER_TEST_PEBBLE_DIRECTORY")
	if dir == "" {
		t.Skip("CON10ER_TEST_PEBBLE_DIRECTORY not set (see scripts/test-acme-pebble.sh)")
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

	ctx := context.Background()
	m, db, listen := newManager(t)
	m.o.ACMEClient = acmeHTTP
	httpsPort := freePort(t)
	domain := "con10er.pebble.test"
	s := Settings{Mode: ModeACME, HTTPSPort: httpsPort, HTTPPort: httpPort, Redirect: true, ACMEDomains: []string{domain},
		ACMEEmail: "admin@example.de", ACMEDirectory: DirectoryCustom, ACMEDirectoryURL: dir}
	if err := m.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	// The ACME loop issues the certificate in the background.
	var st Status
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		st = m.Status(ctx)
		if st.Certificate != nil {
			break
		}
		if st.Error != "" {
			t.Fatalf("issuing failed: %s", st.Error)
		}
		time.Sleep(500 * time.Millisecond)
	}
	if st.Certificate == nil {
		t.Fatal("no certificate from Pebble")
	}
	if !strings.Contains(strings.ToLower(st.Certificate.Issuer), "pebble") || st.Certificate.SANs[0] != domain {
		t.Fatalf("certificate %+v", st.Certificate)
	}
	first := st.Certificate.Serial

	// The HTTPS listener serves it (Pebble's issuing root is random per run).
	roots := x509.NewCertPool()
	resp, err := acmeHTTP.Get(os.Getenv("CON10ER_TEST_PEBBLE_ROOTS"))
	if err != nil {
		t.Fatal(err)
	}
	rootPEM, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !roots.AppendCertsFromPEM(rootPEM) {
		t.Fatalf("no Pebble root: %q", rootPEM)
	}
	conn, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(httpsPort), &tls.Config{ServerName: domain, InsecureSkipVerify: true}) //nolint:gosec // chain checked below
	if err != nil {
		t.Fatal(err)
	}
	served := conn.ConnectionState().PeerCertificates
	_ = conn.Close()
	if served[0].SerialNumber.Text(16) != first {
		t.Fatal("served certificate is not the issued one")
	}
	inter := x509.NewCertPool()
	for _, c := range served[1:] {
		inter.AddCert(c)
	}
	if _, err := served[0].Verify(x509.VerifyOptions{DNSName: domain, Roots: roots, Intermediates: inter}); err != nil {
		t.Fatalf("served chain does not lead to Pebble's root: %v", err)
	}

	// Plain HTTP redirects, the challenge path does not.
	res, _ := get(t, noRedirect, "http://"+listen+"/")
	if res.StatusCode != http.StatusPermanentRedirect {
		t.Fatalf("redirect: %d", res.StatusCode)
	}

	// "Jetzt erneuern" gets a new certificate.
	if err := m.Renew(ctx); err != nil {
		t.Fatal(err)
	}
	st = m.Status(ctx)
	if st.Certificate == nil || st.Certificate.Serial == first {
		t.Fatalf("not renewed: %+v", st.Certificate)
	}
	events, _ := db.ListTLSEvents(ctx, 10)
	var kinds []string
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}
	if !strings.Contains(strings.Join(kinds, ","), "renewed") || !strings.Contains(strings.Join(kinds, ","), "issued") {
		t.Fatalf("history: %v", kinds)
	}
}
