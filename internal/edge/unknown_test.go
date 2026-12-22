package edge

import (
	"crypto/tls"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// sharedEdge is an Edge that shares its ports with the HTTPS of the server:
// the fallbacks answer like the web interface, with its own certificate.
func sharedEdge(t *testing.T, certs map[string][]byte) *testEdge {
	t.Helper()
	web := backend(t, "web")
	e := startEdge(t, Config{Routes: []Route{
		{ID: "shop", TenantID: "default", Kind: KindHTTP, Hostname: "shop.example.de", TLS: true, Target: target("web", web.Listener.Addr().String())},
	}}, certs)
	pemData := selfSigned(t, "con10er.example.de")
	own, err := tls.X509KeyPair(pemData, pemData)
	if err != nil {
		t.Fatal(err)
	}
	e.s.o.Fallback = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/redirect") {
			http.Redirect(w, r, "https://"+r.Host+"/", http.StatusPermanentRedirect)
			return
		}
		_, _ = w.Write([]byte("CON10ER login"))
	})
	e.s.o.FallbackHTTPS = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("CON10ER login")) })
	e.s.o.FallbackTLS = func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return &own, nil }
	return e
}

func neutral(t *testing.T, what string, code int, body string, h http.Header) {
	t.Helper()
	if code != http.StatusNotFound || !strings.Contains(body, "Hier läuft nichts") && !strings.Contains(body, "Nothing here") {
		t.Errorf("%s: no neutral page: %d %q", what, code, body)
	}
	if strings.Contains(strings.ToLower(body), "con10er") || h.Get("Location") != "" || h.Get("Strict-Transport-Security") != "" {
		t.Errorf("%s: names the server or redirects: %q %v", what, body, h)
	}
}

func handshake(e *testEdge, name string) (string, error) {
	c, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(e.tlsPort), &tls.Config{ServerName: name, InsecureSkipVerify: true}) //nolint:gosec // test
	if err != nil {
		return "", err
	}
	defer func() { _ = c.Close() }()
	return c.ConnectionState().PeerCertificates[0].Subject.CommonName, nil
}

func TestEdgeUnknownHosts(t *testing.T) {
	e := sharedEdge(t, map[string][]byte{"shop.example.de": selfSigned(t, "shop.example.de")})
	e.s.SetNames(Names{Hosts: []string{"con10er.example.de"}, Restrict: true})
	plain, secure := e.client("127.0.0.1", false, nil), e.client("127.0.0.1", true, nil)

	// The name of the server and names that cannot be public reach it.
	for _, host := range []string{"con10er.example.de", "CON10ER.example.de.", "127.0.0.1", "[2001:db8::1]", "localhost", "nas", "con10er.fritz.box", "c.home.arpa", "c.lan", "c.local"} {
		if code, body, _ := get(t, plain, "http://"+host+"/"); code != 200 || body != "CON10ER login" {
			t.Errorf("http %s: %d %q", host, code, body)
		}
		if code, body, _ := get(t, secure, "https://"+host+"/"); code != 200 || body != "CON10ER login" {
			t.Errorf("https %s: %d %q", host, code, body)
		}
	}
	// Every other name: a neutral page without a redirect.
	for _, u := range []string{"http://free.example.de/", "http://free.example.de/redirect", "http://free.example.de/api/v1/auth/login", "http://free.example.de/hooks/git/1",
		"http://con10er.example.de.evil.test/", "http://free.example.de/.con10er-edge/login"} {
		code, body, h := get(t, plain, u)
		neutral(t, u, code, body, h)
	}
	if _, body, h := get(t, plain, "http://free.example.de/", "Accept-Language", "en-US,en;q=0.9,de;q=0.5"); !strings.Contains(body, "Nothing here") || h.Get("Vary") != "Accept-Language" {
		t.Errorf("english: %q", body)
	}
	if _, body, _ := get(t, plain, "http://free.example.de/", "Accept-Language", "fr, de-DE;q=0.9, en;q=0.8"); !strings.Contains(body, "Hier läuft nichts") {
		t.Errorf("german: %q", body)
	}
	// Machines keep the address they were given once.
	for _, p := range []string{"/healthz", "/readyz", "/agent/v1/connect", "/agent/v1/enroll", "/.well-known/acme-challenge/x"} {
		if code, body, _ := get(t, plain, "http://old.example.de"+p); code != 200 || body != "CON10ER login" {
			t.Errorf("%s: %d %q", p, code, body)
		}
	}
	// TLS: no certificate of the server for other names, but still for its
	// own ones and for clients without SNI.
	if cn, err := handshake(e, "con10er.example.de"); err != nil || cn != "con10er.example.de" {
		t.Errorf("own name: %q %v", cn, err)
	}
	if cn, err := handshake(e, "shop.example.de"); err != nil || cn != "shop.example.de" {
		t.Errorf("route: %q %v", cn, err)
	}
	cn, err := handshake(e, "free.example.de")
	if err == nil || !strings.Contains(err.Error(), "unrecognized name") {
		t.Errorf("unknown name: %q %v", cn, err)
	}
}

// A wildcard certificate (the app domain of the cloud) covers free names,
// too: they get the neutral page, never the sign-in.
func TestEdgeUnknownHostWithWildcard(t *testing.T) {
	e := sharedEdge(t, map[string][]byte{"*.apps.example.de": selfSigned(t, "*.apps.example.de")})
	e.s.SetNames(Names{Hosts: []string{"con10er.example.de"}, Restrict: true})
	e.s.o.Certs.SetWildcards(t.Context(), []Wildcard{{Domain: "apps.example.de"}})
	if cn, err := handshake(e, "free-kunde.apps.example.de"); err != nil || cn != "*.apps.example.de" {
		t.Fatalf("certificate: %q %v", cn, err)
	}
	code, body, h := get(t, e.client("127.0.0.1", true, nil), "https://free-kunde.apps.example.de/")
	neutral(t, "free app address", code, body, h)
	if code, body, _ := get(t, e.client("127.0.0.1", true, nil), "https://free-kunde.apps.example.de/hooks/git/1"); code != 200 || body != "CON10ER login" {
		t.Errorf("webhook: %d %q", code, body)
	}
}

// Without a known address (first setup) every name reaches the server.
func TestEdgeUnknownHostsBeforeSetup(t *testing.T) {
	for _, set := range []func(*Server){func(*Server) {}, func(s *Server) { s.SetNames(Names{Hosts: []string{"c.lan"}}) }} {
		e := sharedEdge(t, nil)
		set(e.s)
		if code, body, _ := get(t, e.client("127.0.0.1", false, nil), "http://any.example.de/"); code != 200 || body != "CON10ER login" {
			t.Errorf("http: %d %q", code, body)
		}
		if cn, err := handshake(e, "any.example.de"); err != nil || cn != "con10er.example.de" {
			t.Errorf("https: %q %v", cn, err)
		}
		// An error of the server's own certificate stays one.
		e.s.o.FallbackTLS = func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return nil, errors.New("none yet") }
		if _, err := handshake(e, "any.example.de"); err == nil {
			t.Error("handshake without a certificate")
		}
	}
}

func TestLocalName(t *testing.T) {
	for host, want := range map[string]bool{"": true, "localhost": true, "nas": true, "10.0.0.1": true, "::1": true, "[fd00::1]": true, "a.localhost": true,
		"x.fritz.box": true, "x.internal": true, "example.de": false, "local.example.de": false, "x.localx": false, "1.2.3.4.example.de": false, "a:b": false} {
		if LocalName(host) != want {
			t.Errorf("LocalName(%q) = %v", host, !want)
		}
	}
}
