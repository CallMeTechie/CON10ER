package runtimes

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultTLSPort is the port of the Docker daemon with TLS (dockerd --tlsverify).
const DefaultTLSPort = 2376

// TLSBundle holds the PEM material of a Docker TCP connection with mutual
// TLS: the CA that signed the daemon's certificate and the client certificate
// and key the daemon trusts. It is stored sealed (secrets.Box).
type TLSBundle struct {
	CA   string `json:"ca"`
	Cert string `json:"cert"`
	Key  string `json:"key"`
}

// CertInfo describes a certificate for the UI.
type CertInfo struct {
	Subject     string
	NotAfter    time.Time
	Fingerprint string // SHA256:aa:bb:…
}

// ErrTLSMaterial is wrapped by every validation error of a bundle.
var ErrTLSMaterial = errors.New("invalid TLS material")

func tlsErr(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrTLSMaterial, fmt.Sprintf(format, a...))
}

// Config validates the bundle and returns a client TLS configuration that
// verifies the daemon against the CA and presents the client certificate.
func (b TLSBundle) Config(serverName string) (*tls.Config, error) {
	if strings.TrimSpace(b.CA) == "" || strings.TrimSpace(b.Cert) == "" || strings.TrimSpace(b.Key) == "" {
		return nil, tlsErr("CA, Zertifikat und Schlüssel sind nötig")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(b.CA)) {
		return nil, tlsErr("das CA-Zertifikat ist kein PEM-Zertifikat")
	}
	pair, err := tls.X509KeyPair([]byte(b.Cert), []byte(b.Key))
	if err != nil {
		return nil, tlsErr("Zertifikat und Schlüssel passen nicht zusammen oder sind kein PEM (%v)", err)
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		RootCAs:      pool,
		Certificates: []tls.Certificate{pair},
		ServerName:   serverName,
	}, nil
}

// ClientCert describes the client certificate.
func (b TLSBundle) ClientCert() (CertInfo, error) { return firstCert(b.Cert) }

// CACert describes the CA certificate.
func (b TLSBundle) CACert() (CertInfo, error) { return firstCert(b.CA) }

func firstCert(p string) (CertInfo, error) {
	block, _ := pem.Decode([]byte(p))
	if block == nil || block.Type != "CERTIFICATE" {
		return CertInfo{}, tlsErr("kein PEM-Zertifikat")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return CertInfo{}, tlsErr("Zertifikat nicht lesbar (%v)", err)
	}
	sum := sha256.Sum256(c.Raw)
	h := hex.EncodeToString(sum[:])
	parts := make([]string, 0, len(sum))
	for i := 0; i < len(h); i += 2 {
		parts = append(parts, h[i:i+2])
	}
	return CertInfo{Subject: c.Subject.CommonName, NotAfter: c.NotAfter, Fingerprint: "SHA256:" + strings.Join(parts, ":")}, nil
}

var hostnameRE = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// TCPAddress validates host and port of a TCP connection and returns
// "host:port". host is a DNS name or an IP address without scheme or port.
func TCPAddress(host string, port int) (string, error) {
	host = strings.TrimSpace(host)
	if port == 0 {
		port = DefaultTLSPort
	}
	if port < 1 || port > 65535 {
		return "", errors.New("der Port muss zwischen 1 und 65535 liegen")
	}
	h := strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if _, err := netip.ParseAddr(h); err != nil && (len(host) > 253 || !hostnameRE.MatchString(host)) {
		return "", errors.New("der Host muss ein Name oder eine IP-Adresse ohne Schema und Port sein")
	}
	return net.JoinHostPort(h, strconv.Itoa(port)), nil
}

// TLSDialer returns a dial function that opens a TLS connection to addr. The
// handshake runs inside the dial, so a wrong CA or certificate fails early with
// a readable error.
func TLSDialer(addr string, cfg *tls.Config) func(ctx context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) {
		d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		raw, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		c := tls.Client(raw, cfg.Clone())
		if err := c.HandshakeContext(ctx); err != nil {
			_ = raw.Close()
			return nil, fmt.Errorf("TLS-Handshake mit %s: %w", addr, err)
		}
		return c, nil
	}
}

// SocketPath validates a Unix socket address ("unix:///path" or "/path") of a
// local engine and returns it as "unix:///path".
func SocketPath(s string) (string, error) {
	s = strings.TrimSpace(s)
	p := strings.TrimPrefix(s, "unix://")
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\x00\n\r\t ") || strings.Contains(p, "/../") || len(p) > 200 {
		return "", errors.New("der Socket muss ein absoluter Pfad sein, z. B. /run/podman/podman.sock")
	}
	return "unix://" + p, nil
}

// PodmanSockets are the usual places of the Podman API socket: rootful and,
// for the user the process runs as, rootless.
func PodmanSockets(xdgRuntimeDir string) []string {
	out := []string{"/run/podman/podman.sock"}
	if xdgRuntimeDir != "" {
		out = append(out, strings.TrimRight(xdgRuntimeDir, "/")+"/podman/podman.sock")
	}
	return out
}
