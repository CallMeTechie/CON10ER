package pki

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"testing"
	"time"
)

func TestCAAndMutualTLS(t *testing.T) {
	dir := t.TempDir()
	ca, err := LoadOrCreateCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	again, err := LoadOrCreateCA(dir)
	if err != nil || again.Fingerprint() != ca.Fingerprint() {
		t.Fatalf("reload changed CA: %v", err)
	}
	keyPEM, csrPEM, err := NewAgentKey()
	if err != nil {
		t.Fatal(err)
	}
	certPEM, cert, err := ca.SignAgentCSR(csrPEM, "env-123")
	if err != nil {
		t.Fatal(err)
	}
	if id, ok := EnvironmentFromCert(cert); !ok || id != "env-123" {
		t.Fatalf("env from cert: %q", id)
	}
	if d := time.Until(cert.NotAfter); d < AgentCertValidity-2*time.Hour {
		t.Fatalf("validity too short: %v", d)
	}
	agentCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	serverCert, err := ca.ServerCertificate()
	if err != nil {
		t.Fatal(err)
	}

	a, b := net.Pipe()
	errc := make(chan error, 1)
	go func() {
		s := tls.Server(a, &tls.Config{Certificates: []tls.Certificate{serverCert}, ClientCAs: ca.Pool(),
			ClientAuth: tls.RequireAndVerifyClientCert, MinVersion: tls.VersionTLS13})
		err := s.Handshake()
		if err == nil {
			peer := s.ConnectionState().PeerCertificates[0]
			if id, _ := EnvironmentFromCert(peer); id != "env-123" {
				err = errBadPeer
			}
		}
		errc <- err
		_ = s.Close()
	}()
	c := tls.Client(b, &tls.Config{Certificates: []tls.Certificate{agentCert}, RootCAs: ca.Pool(), ServerName: ServerName, MinVersion: tls.VersionTLS13})
	if err := c.Handshake(); err != nil {
		t.Fatalf("client handshake: %v", err)
	}
	if err := <-errc; err != nil {
		t.Fatalf("server handshake: %v", err)
	}
	_ = c.Close()

	// A certificate from a foreign CA must be rejected.
	other, _ := LoadOrCreateCA(t.TempDir())
	_, foreign, _ := other.SignAgentCSR(csrPEM, "env-123")
	if _, err := foreign.Verify(x509.VerifyOptions{Roots: ca.Pool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err == nil {
		t.Fatal("foreign certificate verified")
	}
	if _, _, err := ca.SignAgentCSR(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("x")}), "e"); err == nil {
		t.Fatal("garbage CSR accepted")
	}
}

type errString string

func (e errString) Error() string { return string(e) }

const errBadPeer = errString("wrong peer")
