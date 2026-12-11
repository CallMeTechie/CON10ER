package runtimes

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDetectFromVersion(t *testing.T) {
	rt, v := DetectFromVersion("linux/amd64/ubuntu-24.04", "4.9.3", []Component{{Name: "Podman Engine", Version: "4.9.3"}, {Name: "Conmon"}})
	if rt != Podman || v != "4.9.3" {
		t.Fatalf("podman: %s %s", rt, v)
	}
	rt, v = DetectFromVersion("Docker Engine - Community", "27.4.1", []Component{{Name: "Engine", Version: "27.4.1"}, {Name: "containerd"}})
	if rt != Docker || v != "27.4.1" {
		t.Fatalf("docker: %s %s", rt, v)
	}
	if rt, _ := DetectFromVersion("Podman", "5.3.0", nil); rt != Podman {
		t.Fatalf("podman platform: %s", rt)
	}
}

func TestCapabilities(t *testing.T) {
	tcp := Capabilities(Docker, TCPTLS)
	for _, f := range []Feature{FeatureContainers, FeatureStacks, FeatureFiles, FeatureBackups, FeatureScans} {
		if !Has(tcp, f) {
			t.Errorf("tcp lacks %s", f)
		}
	}
	if Has(tcp, FeatureHostStats) || Has(tcp, FeatureHostShell) {
		t.Errorf("tcp must not offer host stats or shell: %v", tcp)
	}
	local := Capabilities(Docker, Socket)
	if !Has(local, FeatureHostStats) || Has(local, FeatureHostShell) {
		t.Errorf("socket: %v", local)
	}
	agent := Capabilities(Podman, Agent)
	if !Has(agent, FeatureHostShell) || !Has(agent, FeatureStacks) {
		t.Errorf("podman agent: %v", agent)
	}
	if k := Capabilities(Kubernetes, Kubeconfig); slices.Contains(k, FeatureContainers) {
		t.Errorf("kubernetes: %v", k)
	}
	if !Docker.Implemented() || !Podman.Implemented() || !Swarm.Implemented() || !Kubernetes.Implemented() {
		t.Error("implemented runtimes")
	}
	sw := Capabilities(Swarm, Agent)
	if !Has(sw, FeatureSwarm) || Has(sw, FeatureStacks) || Has(sw, FeatureBackups) || Has(sw, FeatureScans) {
		t.Errorf("swarm: %v", sw)
	}
	if Has(Capabilities(Docker, Agent), FeatureSwarm) {
		t.Error("docker must not offer swarm pages")
	}
}

func TestOlderThan(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{{"4.0.3", "4.1.0", true}, {"4.9.3", "4.1.0", false}, {"v5.3", "4.1.0", false}, {"3.4.4", "4.1.0", true}, {"dev", "4.1.0", false}}
	for _, c := range cases {
		if got := OlderThan(c.a, c.b); got != c.want {
			t.Errorf("OlderThan(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

func TestTCPAddressAndSocket(t *testing.T) {
	for in, want := range map[string]string{"docker.example.de": "docker.example.de:2376", "10.0.0.5": "10.0.0.5:2376", "::1": "[::1]:2376"} {
		got, err := TCPAddress(in, 0)
		if err != nil || got != want {
			t.Errorf("TCPAddress(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "tcp://x", "x:2376", "a b", "-x"} {
		if _, err := TCPAddress(bad, 2376); err == nil {
			t.Errorf("TCPAddress(%q) accepted", bad)
		}
	}
	if _, err := TCPAddress("x", 70000); err == nil {
		t.Error("port accepted")
	}
	if p, err := SocketPath("/run/podman/podman.sock"); err != nil || p != "unix:///run/podman/podman.sock" {
		t.Errorf("socket: %q %v", p, err)
	}
	for _, bad := range []string{"run/podman.sock", "unix://x", "/a/../b"} {
		if _, err := SocketPath(bad); err == nil {
			t.Errorf("SocketPath(%q) accepted", bad)
		}
	}
	if got := PodmanSockets("/run/user/1000/"); len(got) != 2 || got[1] != "/run/user/1000/podman/podman.sock" {
		t.Errorf("podman sockets: %v", got)
	}
}

func TestTLSBundle(t *testing.T) {
	caPEM, certPEM, keyPEM := testCertificates(t)
	b := TLSBundle{CA: caPEM, Cert: certPEM, Key: keyPEM}
	if _, err := b.Config("example"); err != nil {
		t.Fatal(err)
	}
	ci, err := b.ClientCert()
	if err != nil || ci.Subject != "client" || !strings.HasPrefix(ci.Fingerprint, "SHA256:") || ci.NotAfter.Before(time.Now()) {
		t.Fatalf("client cert: %+v %v", ci, err)
	}
	_, _, otherKey := testCertificates(t)
	for name, bad := range map[string]TLSBundle{
		"missing": {CA: caPEM, Cert: certPEM},
		"ca":      {CA: "nope", Cert: certPEM, Key: keyPEM},
		"pair":    {CA: caPEM, Cert: certPEM, Key: otherKey},
	} {
		if _, err := bad.Config("x"); !errors.Is(err, ErrTLSMaterial) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// testCertificates returns a CA and a client certificate with key (PEM) for tests.
func testCertificates(t testing.TB) (ca, cert, key string) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test-ca"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true}
	caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "client"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, caTpl, &k.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalECPrivateKey(k)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})),
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}))
}
