// Package agent implements con10er-agent: enrollment, the outbound tunnel to
// the server, and the services offered over it.
package agent

import (
	"bytes"
	"context"
	"crypto"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/callmetechie/con10er/internal/edgeproxy"
	"github.com/callmetechie/con10er/internal/hoststats"
	"github.com/callmetechie/con10er/internal/monitoring"
	"github.com/callmetechie/con10er/internal/pki"
	"github.com/callmetechie/con10er/internal/tunnel"
	"github.com/callmetechie/con10er/internal/version"
)

// Files in the agent's data directory.
const (
	KeyFile  = "agent.key"
	CertFile = "agent.crt"
	CAFile   = "ca.crt"
	ConfFile = "agent.json"
)

// Paths served to the server over the tunnel.
const (
	InfoPath  = "/_agent/info"
	StatsPath = "/_agent/stats"
	RenewPath = "/_server/renew"
	// ProbePath runs an uptime check from the agent's host (M32: second
	// probe). The same protection against internal targets applies.
	ProbePath = "/_agent/probe"
)

// EnrollRequest is sent to tunnel.EnrollPath.
type EnrollRequest struct {
	Token string `json:"token"`
	CSR   string `json:"csr"`
}

// EnrollResponse is the answer of the server.
type EnrollResponse struct {
	EnvironmentID string `json:"environmentId"`
	Certificate   string `json:"certificate"`
	CACertificate string `json:"caCertificate"`
}

// RenewRequest travels over the tunnel (agent → server stream).
type RenewRequest struct {
	CSR string `json:"csr"`
}

// RenewResponse carries the new certificate.
type RenewResponse struct {
	Certificate string `json:"certificate"`
}

// Info is returned by InfoPath.
type Info struct {
	AgentVersion string `json:"agentVersion"`
	Hostname     string `json:"hostname"`
	OS           string `json:"os"`
	HostShell    bool   `json:"hostShell"`
	// Runtime is the engine behind the agent's socket (docker or podman) and
	// EngineVersion its version; empty while the engine is not reachable.
	Runtime       string `json:"runtime,omitempty"`
	EngineVersion string `json:"engineVersion,omitempty"`
	// Capabilities are the optional streams the agent serves, e.g. the
	// proxy stream of CON10ER Edge (edgeproxy.Capability).
	Capabilities []string `json:"capabilities,omitempty"`
}

// Capabilities of this agent.
func Capabilities() []string { return []string{edgeproxy.Capability, edgeproxy.SwarmCapability} }

// HasCapability reports whether the agent announced c.
func (i Info) HasCapability(c string) bool { return slices.Contains(i.Capabilities, c) }

type savedConf struct {
	ServerURL     string `json:"serverUrl"`
	EnvironmentID string `json:"environmentId"`
}

// Config configures the agent.
type Config struct {
	ServerURL  string
	DataDir    string
	DockerHost string
	ProcDir    string
	DiskPath   string
	HostShell  bool
	// HostShellImage is the helper image of the host terminal (default alpine:3.22).
	HostShellImage string
	// HostShellUser is the host account the terminal logs in as (default root).
	HostShellUser string
	// HostShellCommand replaces the nsenter command (tests only).
	HostShellCommand []string
	// DenyPrivileged rejects containers that could take over the host.
	DenyPrivileged bool
	Logger         *slog.Logger
	HTTPClient     *http.Client // for enrollment and the WebSocket; nil = default
	ReconnectBase  time.Duration
}

// Enroll exchanges a one-time token for a client certificate. If
// caFingerprint is set, the CA returned by the server must match it.
func Enroll(ctx context.Context, cfg Config, token, caFingerprint string) (string, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return "", err
	}
	keyPEM, csrPEM, err := pki.NewAgentKey()
	if err != nil {
		return "", err
	}
	body, _ := json.Marshal(EnrollRequest{Token: token, CSR: string(csrPEM)})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cfg.ServerURL, "/")+tunnel.EnrollPath, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := cfg.HTTPClient
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("enrollment rejected (%d): %s", res.StatusCode, strings.TrimSpace(string(raw)))
	}
	var er EnrollResponse
	if err := json.Unmarshal(raw, &er); err != nil {
		return "", fmt.Errorf("enrollment response: %w", err)
	}
	caCert, err := parseCert([]byte(er.CACertificate))
	if err != nil {
		return "", fmt.Errorf("CA certificate: %w", err)
	}
	if caFingerprint != "" && !strings.EqualFold(normFP(caFingerprint), normFP(pki.Fingerprint(caCert))) {
		return "", errors.New("CA fingerprint does not match: refusing to trust this server")
	}
	if _, err := tls.X509KeyPair([]byte(er.Certificate), keyPEM); err != nil {
		return "", fmt.Errorf("issued certificate does not match key: %w", err)
	}
	files := map[string][]byte{KeyFile: keyPEM, CertFile: []byte(er.Certificate), CAFile: []byte(er.CACertificate)}
	conf, _ := json.Marshal(savedConf{ServerURL: cfg.ServerURL, EnvironmentID: er.EnvironmentID})
	files[ConfFile] = conf
	for name, data := range files {
		if err := writeFileAtomic(filepath.Join(cfg.DataDir, name), data); err != nil {
			return "", err
		}
	}
	return er.EnvironmentID, nil
}

func normFP(s string) string {
	return strings.ReplaceAll(strings.TrimPrefix(strings.ToLower(s), "sha256:"), ":", "")
}

// Enrolled reports whether the data directory holds credentials.
func Enrolled(dataDir string) bool {
	_, err := os.Stat(filepath.Join(dataDir, CertFile))
	return err == nil
}

// SavedServerURL returns the server URL stored at enrollment.
func SavedServerURL(dataDir string) string {
	raw, err := os.ReadFile(filepath.Join(dataDir, ConfFile)) //nolint:gosec // agent data dir
	if err != nil {
		return ""
	}
	var c savedConf
	_ = json.Unmarshal(raw, &c)
	return c.ServerURL
}

func parseCert(p []byte) (*x509.Certificate, error) {
	b, _ := pem.Decode(p)
	if b == nil {
		return nil, errors.New("no PEM data")
	}
	return x509.ParseCertificate(b.Bytes)
}

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Agent is a running agent.
type Agent struct {
	cfg     Config
	log     *slog.Logger
	sampler *hoststats.Sampler
	docker  http.Handler
	engine  *engineInfo
	// joined are the overlay networks the agent's container joined for
	// the proxy stream to swarm services (M31).
	joinMu sync.Mutex
	joined map[string]bool
}

// New prepares an agent; credentials must exist in cfg.DataDir.
func New(cfg Config) (*Agent, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.ProcDir == "" {
		cfg.ProcDir = "/proc"
	}
	if cfg.DiskPath == "" {
		cfg.DiskPath = "/"
	}
	if cfg.ReconnectBase <= 0 {
		cfg.ReconnectBase = time.Second
	}
	if cfg.HostShellImage == "" {
		cfg.HostShellImage = DefaultHostShellImage
	}
	if cfg.HostShellUser == "" {
		cfg.HostShellUser = DefaultHostShellUser
	}
	if !ValidShellUser(cfg.HostShellUser) {
		return nil, fmt.Errorf("invalid host shell user %q", cfg.HostShellUser)
	}
	dp, err := dockerProxy(cfg.DockerHost, cfg.DenyPrivileged)
	if err != nil {
		return nil, err
	}
	return &Agent{cfg: cfg, log: cfg.Logger, sampler: hoststats.NewSampler(cfg.ProcDir, cfg.DiskPath), docker: dp,
		engine: &engineInfo{host: cfg.DockerHost}}, nil
}

func (a *Agent) loadCreds() (tls.Certificate, *x509.CertPool, error) {
	cert, err := tls.LoadX509KeyPair(filepath.Join(a.cfg.DataDir, CertFile), filepath.Join(a.cfg.DataDir, KeyFile))
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	caPEM, err := os.ReadFile(filepath.Join(a.cfg.DataDir, CAFile))
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return tls.Certificate{}, nil, errors.New("invalid CA file")
	}
	if cert.Leaf == nil && len(cert.Certificate) > 0 {
		cert.Leaf, _ = x509.ParseCertificate(cert.Certificate[0])
	}
	return cert, pool, nil
}

// Run keeps the tunnel up until ctx ends, reconnecting with backoff.
func (a *Agent) Run(ctx context.Context) error {
	go a.sampler.Run(ctx, 5*time.Second)
	backoff := a.cfg.ReconnectBase
	for {
		start := time.Now()
		err := a.session(ctx)
		if ctx.Err() != nil {
			return nil //nolint:nilerr // shutdown
		}
		if time.Since(start) > time.Minute {
			backoff = a.cfg.ReconnectBase
		}
		a.log.Warn("tunnel closed, reconnecting", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
	}
}

func (a *Agent) session(ctx context.Context) error {
	cert, pool, err := a.loadCreds()
	if err != nil {
		return fmt.Errorf("credentials: %w", err)
	}
	dctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	sess, err := tunnel.Dial(dctx, a.cfg.ServerURL, cert, pool, version.Version, a.cfg.HTTPClient)
	cancel()
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	a.log.Info("connected to server", "server", a.cfg.ServerURL)

	sctx, scancel := context.WithCancel(ctx)
	defer scancel()
	renewed := make(chan struct{}, 1)
	go a.renewLoop(sctx, sess, cert, renewed)

	srv := &http.Server{Handler: a.handler(), ReadHeaderTimeout: 30 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(sess) }()
	select {
	case <-ctx.Done():
	case <-renewed: // reconnect with the new certificate
		a.log.Info("certificate renewed, reconnecting")
	case err = <-errc:
	case <-sess.CloseChan():
		err = errors.New("session closed")
	}
	_ = srv.Close()
	return err
}

func (a *Agent) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+InfoPath, func(w http.ResponseWriter, r *http.Request) {
		host, _ := os.Hostname()
		if b, err := os.ReadFile("/etc/hostname"); err == nil && len(bytes.TrimSpace(b)) > 0 && os.Getenv("CON10ER_AGENT_HOSTNAME") == "" {
			host = strings.TrimSpace(string(b))
		}
		if h := os.Getenv("CON10ER_AGENT_HOSTNAME"); h != "" {
			host = h
		}
		rt, ver := a.engine.get(r.Context())
		writeJSON(w, Info{AgentVersion: version.Version, Hostname: host, OS: osName(a.cfg.ProcDir), HostShell: a.cfg.HostShell,
			Runtime: string(rt), EngineVersion: ver, Capabilities: Capabilities()})
	})
	mux.HandleFunc("GET "+StatsPath, func(w http.ResponseWriter, _ *http.Request) {
		st, ok := a.sampler.Latest()
		if !ok {
			if err := a.sampler.Sample(); err != nil {
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
				return
			}
			st, _ = a.sampler.Latest()
		}
		writeJSON(w, st)
	})
	mux.HandleFunc("POST "+ProbePath, func(w http.ResponseWriter, r *http.Request) {
		var req monitoring.ProbeRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		writeJSON(w, monitoring.Prober{}.Probe(r.Context(), req))
	})
	mux.HandleFunc("GET "+HostShellPath, a.serveHostShell)
	mux.HandleFunc("POST "+UpdatePath, a.serveUpdate)
	mux.HandleFunc("GET "+edgeproxy.Path, a.serveEdgeProxy)
	mux.Handle("/", a.docker)
	return mux
}

func osName(procDir string) string {
	b, err := os.ReadFile(filepath.Join(procDir, "sys/kernel/ostype")) //nolint:gosec // proc path
	if err != nil {
		return "linux"
	}
	return strings.ToLower(strings.TrimSpace(string(b)))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (a *Agent) renewLoop(ctx context.Context, sess *yamux.Session, cert tls.Certificate, renewed chan<- struct{}) {
	check := func() bool {
		if cert.Leaf == nil || time.Until(cert.Leaf.NotAfter) > pki.RenewBefore {
			return false
		}
		if err := a.renew(ctx, sess); err != nil {
			a.log.Warn("certificate renewal failed", "err", err)
			return false
		}
		return true
	}
	if check() {
		renewed <- struct{}{}
		return
	}
	t := time.NewTicker(6 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if check() {
				renewed <- struct{}{}
				return
			}
		}
	}
}

func (a *Agent) renew(ctx context.Context, sess *yamux.Session) error {
	keyPEM, err := os.ReadFile(filepath.Join(a.cfg.DataDir, KeyFile))
	if err != nil {
		return err
	}
	b, _ := pem.Decode(keyPEM)
	if b == nil {
		return errors.New("invalid key file")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		return err
	}
	key, ok := parsed.(crypto.Signer)
	if !ok {
		return errors.New("unsupported key type")
	}
	csr, err := pki.CSRForKey(key)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(RenewRequest{CSR: string(csr)})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+tunnel.AgentHost+RenewPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	res, err := tunnel.HTTPClient(sess).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("server answered %d: %s", res.StatusCode, strings.TrimSpace(string(raw)))
	}
	var rr RenewResponse
	if err := json.Unmarshal(raw, &rr); err != nil {
		return err
	}
	if _, err := tls.X509KeyPair([]byte(rr.Certificate), keyPEM); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(a.cfg.DataDir, CertFile), []byte(rr.Certificate))
}
