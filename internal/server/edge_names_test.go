package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/tlsserve"
)

// certFiles writes a self-signed certificate for names.
func certFiles(t *testing.T, names ...string) (cert, key string) {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, _ := x509.MarshalECPrivateKey(k)
	dir := t.TempDir()
	cert, key = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}), 0o600); err != nil {
		t.Fatal(err)
	}
	return cert, key
}

// sharedTLSEnv is a server whose own HTTPS (certificate for names) shares
// its ports with CON10ER Edge, as after install.sh --edge.
func sharedTLSEnv(t *testing.T, publicURL string, names ...string) (e *env, httpPort, tlsPort int) {
	t.Helper()
	httpPort, tlsPort = edgeFreePort(t), edgeFreePort(t)
	cert, key := certFiles(t, names...)
	var mgr *tlsserve.Manager
	e = newEnvWith(t, func(o *Options) {
		o.Gateway.Interval, o.Edge.Interval = -1, 100*time.Millisecond
		o.Edge.HTTPAddr, o.Edge.HTTPSAddr = "127.0.0.1:"+strconv.Itoa(httpPort), "127.0.0.1:"+strconv.Itoa(tlsPort)
		o.Edge.ServerIPs = []netip.Addr{netip.MustParseAddr("127.0.0.1")}
		o.PublicURL = publicURL
		mgr = tlsserve.New(tlsserve.Options{Listen: "127.0.0.1:" + strconv.Itoa(edgeFreePort(t)), Log: o.Logger, DB: o.Store, Box: o.Secrets,
			Env: &tlsserve.Settings{Mode: tlsserve.ModeCustom, CertSource: tlsserve.SourceFiles, CertFile: cert, KeyFile: key, HTTPSPort: tlsPort,
				HTTPPort: httpPort, Redirect: true}})
		o.TLS = mgr
	})
	mgr.SetHandler(e.srv.Config.Handler)
	if err := mgr.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = mgr.Shutdown(ctx)
	})
	return e, httpPort, tlsPort
}

// waitEdge waits until Edge has taken over the port: until then the
// server's own HTTPS answers there, to every name.
func waitEdge(t *testing.T, c edgeClient, scheme string) {
	t.Helper()
	waitFor(t, func() bool {
		_, body, err := c.tryGet(scheme + "://con10er.example.org/.con10er-edge/probe")
		return err == nil && strings.Contains(body, `"edge":"con10er"`)
	})
}

func edgeHandshake(port int, name string) (string, error) {
	c, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port), &tls.Config{ServerName: name, InsecureSkipVerify: true}) //nolint:gosec // test
	if err != nil {
		return "", err
	}
	defer func() { _ = c.Close() }()
	return c.ConnectionState().PeerCertificates[0].Subject.CommonName, nil
}

// TestEdgeUnknownNames: over CON10ER Edge only the names of CON10ER get its
// web interface and API; the ways in that must never close stay open.
func TestEdgeUnknownNames(t *testing.T) {
	e, httpPort, tlsPort := sharedTLSEnv(t, "https://con10er.example.org", "con10er.example.org")
	admin := e.admin()
	if code := admin.do("PUT", "/ingress", api.IngressInput{Mode: "edge"}, nil); code != 200 {
		t.Fatalf("switch: %d", code)
	}
	plain, secure := newEdgeClient(t, "127.0.0.1", httpPort, nil), newEdgeClient(t, "127.0.0.1", tlsPort, nil)
	secure.c.Transport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // test
	waitEdge(t, plain, "http")
	waitEdge(t, secure, "https")
	reaches := func(host string) bool {
		t.Helper()
		code, body, _ := secure.get("https://" + host + "/api/v1/system/info")
		if code != 200 || !strings.Contains(body, `"name":"CON10ER"`) {
			t.Logf("%s: %d %.200q", host, code, body)
			return false
		}
		return true
	}
	for _, host := range []string{"con10er.example.org", "127.0.0.1", "localhost", "nas", "con10er.lan"} {
		if !reaches(host) {
			t.Errorf("%s does not reach CON10ER", host)
		}
	}
	// Plain HTTP: the redirect only for the names of CON10ER.
	if code, _, h := plain.get("http://con10er.example.org/x"); code != http.StatusPermanentRedirect || !strings.HasPrefix(h.Get("Location"), "https://con10er.example.org") {
		t.Errorf("redirect: %d %v", code, h)
	}
	for _, p := range []string{"/", "/api/v1/system/info", "/login"} {
		code, body, h := plain.get("http://free.example.net" + p)
		if code != 404 || h.Get("Location") != "" || !strings.Contains(body, "Hier läuft nichts") || strings.Contains(body, "CON10ER") {
			t.Errorf("unknown name %s: %d %q %v", p, code, body, h)
		}
	}
	for _, p := range []string{"/healthz", "/readyz"} {
		if code, _, _ := plain.get("http://free.example.net" + p); code != 200 {
			t.Errorf("%s: %d", p, code)
		}
	}
	// The tunnel of the agents answers itself (no certificate, no upgrade).
	if _, body, _ := plain.get("http://old.example.net/agent/v1/connect"); strings.Contains(body, "Hier läuft nichts") {
		t.Errorf("agent tunnel: %q", body)
	}
	if cn, err := edgeHandshake(tlsPort, "free.example.net"); err == nil || !strings.Contains(err.Error(), "unrecognized name") {
		t.Errorf("handshake for an unknown name: %q %v", cn, err)
	}

	// An additional name works at once, and only a valid one is accepted.
	set := toAPIEdgeSettings(defaultEdgeSettings())
	set.ManagementNames = ptr([]string{"https://falsch.example.net"})
	if code := admin.do("PUT", "/ingress", api.IngressInput{Mode: "edge", Edge: &set}, nil); code != 400 {
		t.Errorf("invalid name accepted: %d", code)
	}
	set.ManagementNames = ptr([]string{" Free.example.net. ", "free.example.net"})
	var ing api.Ingress
	if code := admin.do("PUT", "/ingress", api.IngressInput{Mode: "edge", Edge: &set}, &ing); code != 200 || !slices.Equal(*ing.Edge.ManagementNames, []string{"free.example.net"}) {
		t.Fatalf("additional name: %d %s", code, asJSON(ing.Edge))
	}
	if m := ing.Status.Management; m == nil || !m.Restricted || !slices.Contains(m.Names, "con10er.example.org") || !slices.Contains(m.Names, "free.example.net") {
		t.Errorf("status: %s", asJSON(ing.Status.Management))
	}
	waitFor(t, func() bool { return reachesNow(tlsPort, "free.example.net") })
	// A client that does not know the names yet keeps them.
	set.ManagementNames = nil
	if code := admin.do("PUT", "/ingress", api.IngressInput{Mode: "edge", Edge: &set}, &ing); code != 200 || len(*ing.Edge.ManagementNames) != 1 {
		t.Errorf("names lost: %d %s", code, asJSON(ing.Edge))
	}
	// Only the operator sees them.
	viewer := e.userWithRole(admin, "viewer-names", auth.RoleViewer)
	var seen api.Ingress
	if code := viewer.do("GET", "/ingress", nil, &seen); code != 200 || seen.Edge.ManagementNames != nil && len(*seen.Edge.ManagementNames) > 0 || seen.Status.Management != nil {
		t.Errorf("viewer: %d %s", code, asJSON(seen))
	}
}

func reachesNow(port int, name string) bool {
	_, err := edgeHandshake(port, name)
	return err == nil
}

// Changing the public address locks nobody out: the old name stays.
func TestEdgeNamesAfterAddressChange(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.Gateway.Interval, o.PublicURL = -1, "https://alt.example.org" })
	ctx := store.Unscoped(context.Background())
	h := e.h
	names := func() []string {
		t.Helper()
		if err := h.keepOldPublicHost(ctx); err != nil {
			t.Fatal(err)
		}
		n, err := h.edgeNames(ctx, h.loadEdgeSettings(ctx))
		if err != nil {
			t.Fatal(err)
		}
		if !n.Restrict {
			t.Errorf("not restricted: %+v", n)
		}
		return n.Hosts
	}
	if got := names(); !slices.Equal(got, []string{"alt.example.org"}) {
		t.Fatalf("names: %v", got)
	}
	s := h.loadEdgeSettings(ctx)
	s.RateLimit = 42
	if err := h.saveEdgeSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	h.opts.PublicURL = "https://Neu.example.org:8443/"
	for range 2 {
		if got := names(); !slices.Equal(got, []string{"neu.example.org", "alt.example.org"}) {
			t.Fatalf("names after the change: %v", got)
		}
	}
	if s := h.loadEdgeSettings(ctx); s.RateLimit != 42 {
		t.Errorf("other settings changed: %+v", s)
	}
	// Removed by hand it stays away.
	s = h.loadEdgeSettings(ctx)
	s.ManagementNames = nil
	if err := h.saveEdgeSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	if got := names(); !slices.Equal(got, []string{"neu.example.org"}) {
		t.Errorf("removed name is back: %v", got)
	}
}

// Without a public name nothing is limited: first setup, access by IP
// address or a name of the home network.
func TestEdgeNamesUnknownAddress(t *testing.T) {
	for _, u := range []string{"", "http://192.168.1.10:8080", "http://localhost:8080", "http://con10er.lan:8080", "http://nas:8080", "http://[fd00::1]:8080"} {
		h := &handlers{opts: Options{PublicURL: u}}
		n, err := h.edgeNames(context.Background(), defaultEdgeSettings())
		if err != nil || n.Restrict {
			t.Errorf("%q: %+v %v", u, n, err)
		}
	}
	s := defaultEdgeSettings()
	s.ManagementNames = []string{"con10er.example.org"}
	if n, _ := (&handlers{}).edgeNames(context.Background(), s); !n.Restrict {
		t.Error("an additional name is a known address")
	}
}

// TestSharedGateways: when the gateway of the container stands for IPv6 visitors.
func TestSharedGateways(t *testing.T) {
	port := network.MustParsePort("443/tcp")
	other := network.MustParsePort("8080/tcp")
	a := netip.MustParseAddr
	both := []network.PortBinding{{HostIP: a("0.0.0.0"), HostPort: "443"}, {HostIP: a("::"), HostPort: "443"}}
	v4 := &network.EndpointSettings{Gateway: a("172.18.0.1"), IPAddress: a("172.18.0.2")}
	v4b := &network.EndpointSettings{Gateway: a("172.20.0.1"), IPAddress: a("172.20.0.2")}
	dual := &network.EndpointSettings{Gateway: a("172.19.0.1"), IPAddress: a("172.19.0.2"), IPv6Gateway: a("fd00::1"), GlobalIPv6Address: a("fd00::2")}
	for name, c := range map[string]struct {
		ports network.PortMap
		nets  map[string]*network.EndpointSettings
		want  []string
	}{
		"IPv4-only network":        {network.PortMap{port: both}, map[string]*network.EndpointSettings{"a": v4b, "b": v4}, []string{"172.18.0.1", "172.20.0.1"}},
		"with an IPv6 network":     {network.PortMap{port: both}, map[string]*network.EndpointSettings{"a": v4, "ipv6": dual}, []string{"fd00::1"}},
		"published on IPv4 only":   {network.PortMap{port: both[:1]}, map[string]*network.EndpointSettings{"a": v4}, nil},
		"only the other port":      {network.PortMap{other: both}, map[string]*network.EndpointSettings{"a": v4}, nil},
		"host network, no gateway": {network.PortMap{port: both}, map[string]*network.EndpointSettings{"host": {}}, nil},
	} {
		got := []string{}
		for _, x := range sharedGateways(&container.NetworkSettings{Ports: c.ports, Networks: c.nets}, 80, 443) {
			got = append(got, x.String())
		}
		if !slices.Equal(got, c.want) && len(got)+len(c.want) > 0 {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	if got := sharedGateways(nil, 443); got != nil {
		t.Errorf("nil: %v", got)
	}
}
