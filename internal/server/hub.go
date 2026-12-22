package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
	"golang.org/x/time/rate"

	"github.com/callmetechie/con10er/internal/agent"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/hoststats"
	"github.com/callmetechie/con10er/internal/monitoring"
	"github.com/callmetechie/con10er/internal/pki"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/tunnel"
)

// ErrAgentOffline is returned when an agent has no open tunnel.
var ErrAgentOffline = errors.New("agent is not connected")

// Hub keeps the tunnels of all connected agents.
type Hub struct {
	db       *store.DB
	ca       *pki.CA
	registry *docker.Registry
	log      *slog.Logger
	now      func() time.Time

	certMu     sync.Mutex
	serverCert tls.Certificate

	sockMu sync.Mutex
	socks  map[string]net.Listener

	mu       sync.RWMutex
	sessions map[string]*tunnel.ServerSession
	info     map[string]agent.Info

	onEvent func(envID, name string, connected bool)
	// enrollCheck may turn an enrollment away (plan limits of CON10ER Cloud).
	// done is called when the enrollment is over.
	enrollCheck func(ctx context.Context, e store.Environment) (done func(), err error)

	// enrollFailures throttles enrollments with unknown tokens per address
	// (behind a proxy that is not trusted all agents share one).
	enrollFailures addrLimiter
	// enrollAudit bounds what failed enrollments of all addresses write.
	enrollAudit *rate.Limiter
	// renewals bounds how often a host renews its certificate.
	renewals addrLimiter
}

// Enrollment attempts with invalid tokens: 20 at once, then one every 10 s.
const (
	enrollFailureBurst = 20
	enrollFailureEvery = 10 * time.Second
)

// SetEventHandler sets a function called when an agent connects, or
// disconnects without being replaced by a newer connection. Set it before
// serving connections.
func (h *Hub) SetEventHandler(f func(envID, name string, connected bool)) {
	h.mu.Lock()
	h.onEvent = f
	h.mu.Unlock()
}

// SetEnrollCheck sets the check asked before an agent registers.
func (h *Hub) SetEnrollCheck(f func(ctx context.Context, e store.Environment) (done func(), err error)) {
	h.mu.Lock()
	h.enrollCheck = f
	h.mu.Unlock()
}

// NewHub creates a hub.
func NewHub(db *store.DB, ca *pki.CA, reg *docker.Registry, log *slog.Logger) *Hub {
	return &Hub{db: db, ca: ca, registry: reg, log: log, now: time.Now,
		sessions: map[string]*tunnel.ServerSession{}, info: map[string]agent.Info{},
		enrollFailures: addrLimiter{every: enrollFailureEvery, burst: enrollFailureBurst},
		enrollAudit:    rate.NewLimiter(rate.Every(enrollFailureEvery), 5*enrollFailureBurst),
		renewals:       addrLimiter{every: renewEvery, burst: renewBurst}}
}

func (h *Hub) certificate() (tls.Certificate, error) {
	h.certMu.Lock()
	defer h.certMu.Unlock()
	if h.serverCert.Leaf != nil && time.Until(h.serverCert.Leaf.NotAfter) > 7*24*time.Hour {
		return h.serverCert, nil
	}
	c, err := h.ca.ServerCertificate()
	if err != nil {
		return tls.Certificate{}, err
	}
	h.serverCert = c
	return c, nil
}

// RegisterAgents creates Docker clients for all agent environments.
func (h *Hub) RegisterAgents(ctx context.Context) error {
	envs, err := h.db.ListEnvironments(ctx)
	if err != nil {
		return err
	}
	for _, e := range envs {
		if e.Kind == store.EnvironmentAgent {
			if err := h.Register(e.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// Register creates the Docker client of one agent environment.
func (h *Hub) Register(envID string) error {
	return h.registry.AddRemote(envID, func(ctx context.Context) (net.Conn, error) { return h.Dial(ctx, envID) })
}

// Dial opens a stream to an agent.
func (h *Hub) Dial(ctx context.Context, envID string) (net.Conn, error) {
	h.mu.RLock()
	s := h.sessions[envID]
	h.mu.RUnlock()
	if s == nil || s.IsClosed() {
		return nil, ErrAgentOffline
	}
	return tunnel.StreamDialer(s.Session)(ctx, "", "")
}

// Online reports whether an agent is connected.
func (h *Hub) Online(envID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	s := h.sessions[envID]
	return s != nil && !s.IsClosed()
}

// Info returns what the agent reported at connect.
func (h *Hub) Info(envID string) (agent.Info, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	i, ok := h.info[envID]
	return i, ok
}

// Disconnect closes the tunnel of an environment.
func (h *Hub) Disconnect(envID string) {
	h.mu.Lock()
	s := h.sessions[envID]
	delete(h.sessions, envID)
	delete(h.info, envID)
	h.mu.Unlock()
	if s != nil {
		_ = s.Close()
	}
}

// HostStats asks the agent for its host statistics.
func (h *Hub) HostStats(ctx context.Context, envID string) (hoststats.Stats, error) {
	var st hoststats.Stats
	err := h.agentGet(ctx, envID, agent.StatsPath, &st)
	return st, err
}

// Probe runs an uptime check on the agent's host (second probe, M32).
func (h *Hub) Probe(ctx context.Context, envID string, req monitoring.ProbeRequest) (monitoring.ProbeResult, error) {
	var res monitoring.ProbeResult
	h.mu.RLock()
	s := h.sessions[envID]
	h.mu.RUnlock()
	if s == nil || s.IsClosed() {
		return res, ErrAgentOffline
	}
	timeout := time.Duration(req.TimeoutMs)*time.Millisecond + 5*time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body, _ := json.Marshal(req)
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+tunnel.AgentHost+agent.ProbePath, bytes.NewReader(body))
	if err != nil {
		return res, err
	}
	r.Header.Set("Content-Type", "application/json")
	resp, err := tunnel.HTTPClient(s.Session).Do(r)
	if err != nil {
		return res, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		// Agents before 0.4.0 pass the path on to Docker, which answers 404.
		return res, errors.New("agent answered " + resp.Status + " (agent update needed?)")
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&res)
	return res, err
}

func (h *Hub) agentGet(ctx context.Context, envID, path string, v any) error {
	h.mu.RLock()
	s := h.sessions[envID]
	h.mu.RUnlock()
	if s == nil || s.IsClosed() {
		return ErrAgentOffline
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+tunnel.AgentHost+path, nil)
	if err != nil {
		return err
	}
	res, err := tunnel.HTTPClient(s.Session).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return errors.New("agent answered " + res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(v)
}

// HandleConnect is the WebSocket endpoint agents dial.
func (h *Hub) HandleConnect(w http.ResponseWriter, r *http.Request) {
	cert, err := h.certificate()
	if err != nil {
		h.log.Error("server certificate", "err", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	sess, err := tunnel.Accept(w, r, h.ca, cert)
	if err != nil {
		h.log.Warn("agent connection rejected", "remote", r.RemoteAddr, "err", err)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	env, err := h.db.GetEnvironment(ctx, sess.EnvironmentID)
	if err != nil || env.Kind != store.EnvironmentAgent || env.AgentCertSerial != pki.SerialString(sess.Cert) {
		h.log.Warn("agent certificate is not current", "env", sess.EnvironmentID, "err", err)
		_ = sess.Close()
		return
	}
	h.mu.Lock()
	old := h.sessions[env.ID]
	if old != nil {
		_ = old.Close()
	}
	h.sessions[env.ID] = sess
	onEvent := h.onEvent
	h.mu.Unlock()

	var info agent.Info
	if err := h.agentGet(ctx, env.ID, agent.InfoPath, &info); err != nil {
		h.log.Warn("agent info", "env", env.ID, "err", err)
	}
	if info.AgentVersion == "" {
		info.AgentVersion = sess.AgentVersion
	}
	h.mu.Lock()
	h.info[env.ID] = info
	h.mu.Unlock()
	if err := h.db.TouchAgent(ctx, env.ID, h.now(), info.AgentVersion, info.Hostname); err != nil {
		h.log.Warn("touch agent", "err", err)
	}
	_ = AuditSystem(ctx, h.db, "agent.connect", "environment", env.ID, env.Name, map[string]any{
		"remote": sess.RemoteAddr, "version": info.AgentVersion, "hostname": info.Hostname,
	})
	h.log.Info("agent connected", "env", env.ID, "name", env.Name, "version", info.AgentVersion)
	if onEvent != nil && old == nil {
		onEvent(env.ID, env.Name, true)
	}

	go h.serveAgentStreams(ctx, env, sess)

	<-sess.CloseChan()
	h.mu.Lock()
	gone := h.sessions[env.ID] == sess
	if gone {
		delete(h.sessions, env.ID)
	}
	h.mu.Unlock()
	if onEvent != nil && gone {
		onEvent(env.ID, env.Name, false)
	}
	_ = h.db.TouchAgent(ctx, env.ID, h.now(), info.AgentVersion, info.Hostname)
	_ = AuditSystem(ctx, h.db, "agent.disconnect", "environment", env.ID, env.Name, nil)
	h.log.Info("agent disconnected", "env", env.ID)
}

// serveAgentStreams answers requests the agent sends to the server.
func (h *Hub) serveAgentStreams(ctx context.Context, env store.Environment, sess *tunnel.ServerSession) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+agent.RenewPath, h.renewHandler(ctx, env))
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 30 * time.Second}
	_ = srv.Serve(yamuxListener{sess.Session})
}

// renewHandler issues a new certificate to a connected host.
func (h *Hub) renewHandler(ctx context.Context, env store.Environment) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.renewals.get(env.ID).Allow() {
			http.Error(w, "too many renewals", http.StatusTooManyRequests)
			return
		}
		var req agent.RenewRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		certPEM, cert, err := h.ca.SignAgentCSR([]byte(req.CSR), env.ID)
		if err != nil {
			http.Error(w, "invalid CSR", http.StatusBadRequest)
			return
		}
		if err := h.db.SetAgentCertificate(ctx, env.ID, pki.SerialString(cert), cert.NotAfter); err != nil {
			http.Error(w, "store", http.StatusInternalServerError)
			return
		}
		_ = AuditSystem(ctx, h.db, "agent.certificate.renew", "environment", env.ID, env.Name,
			map[string]any{"serial": pki.SerialString(cert), "notAfter": cert.NotAfter})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(agent.RenewResponse{Certificate: string(certPEM)})
	}
}

type yamuxListener struct{ *yamux.Session }

// HandleEnroll exchanges a one-time token for an agent certificate.
func (h *Hub) HandleEnroll(w http.ResponseWriter, r *http.Request) {
	// While invalid tokens arrive faster than the limit allows, every
	// attempt is refused before the token is checked or audited.
	failures := h.enrollFailures.get(limitKey(enrollAddr(r)))
	if failures.Tokens() < 1 {
		w.Header().Set("Retry-After", "10")
		http.Error(w, `{"code":"rate_limited","message":"too many failed enrollments, try again later"}`, http.StatusTooManyRequests)
		return
	}
	var req agent.EnrollRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil || req.Token == "" {
		http.Error(w, `{"code":"bad_request","message":"token and csr required"}`, http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	env, err := h.db.ConsumeEnrollToken(ctx, HashEnrollToken(req.Token), h.now())
	if err != nil {
		failures.Allow() // counts the failure
		if h.enrollAudit.Allow() {
			h.log.Warn("enrollment with invalid token", "remote", enrollAddr(r))
			_ = AuditSystem(ctx, h.db, "agent.enroll", "environment", "", "", map[string]any{"outcome": "denied", "remote": enrollAddr(r)})
		}
		http.Error(w, `{"code":"invalid_token","message":"token unknown or expired"}`, http.StatusUnauthorized)
		return
	}
	h.mu.RLock()
	check := h.enrollCheck
	h.mu.RUnlock()
	if check != nil {
		done, err := check(ctx, env)
		if err != nil {
			// The token stays valid: after a plan change the same command works.
			if env.EnrollExpiresAt != nil {
				_ = h.db.SetEnrollToken(ctx, env.ID, HashEnrollToken(req.Token), *env.EnrollExpiresAt)
			}
			var he *httpError
			if !errors.As(err, &he) {
				h.log.Error("enrollment check failed", "error", err)
				http.Error(w, "store", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(he.Status)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": he.Code, "message": he.Message})
			return
		}
		defer done()
	}
	certPEM, cert, err := h.ca.SignAgentCSR([]byte(req.CSR), env.ID)
	if err != nil {
		http.Error(w, `{"code":"bad_request","message":"invalid csr"}`, http.StatusBadRequest)
		return
	}
	if err := h.db.SetAgentCertificate(ctx, env.ID, pki.SerialString(cert), cert.NotAfter); err != nil {
		http.Error(w, "store", http.StatusInternalServerError)
		return
	}
	h.Disconnect(env.ID) // a re-enrolled host replaces the old connection
	_ = AuditSystem(ctx, h.db, "agent.enroll", "environment", env.ID, env.Name, map[string]any{
		"remote": r.RemoteAddr, "serial": pki.SerialString(cert), "notAfter": cert.NotAfter,
	})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(agent.EnrollResponse{
		EnvironmentID: env.ID, Certificate: string(certPEM), CACertificate: string(h.ca.PEM),
	})
}

// HashEnrollToken hashes an enrollment token for storage.
func HashEnrollToken(t string) string {
	s := sha256.Sum256([]byte(t))
	return hex.EncodeToString(s[:])
}

// DockerHostFor returns a unix:// address that reaches the Docker API of an
// agent environment. The socket lives in a private directory of the server.
func (h *Hub) DockerHostFor(envID, dir string) (string, error) {
	h.sockMu.Lock()
	defer h.sockMu.Unlock()
	if h.socks == nil {
		h.socks = map[string]net.Listener{}
	}
	if l, ok := h.socks[envID]; ok {
		return "unix://" + l.Addr().String(), nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "env-"+envID+".sock")
	_ = os.Remove(path)
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "unix", path)
	if err != nil {
		return "", err
	}
	_ = os.Chmod(path, 0o600)
	h.socks[envID] = l
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go h.pipe(envID, c)
		}
	}()
	return "unix://" + path, nil
}

func (h *Hub) pipe(envID string, c net.Conn) {
	defer func() { _ = c.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	up, err := h.Dial(ctx, envID)
	cancel()
	if err != nil {
		return
	}
	defer func() { _ = up.Close() }()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, c); done <- struct{}{} }()
	go func() { _, _ = io.Copy(c, up); done <- struct{}{} }()
	<-done
}

// CloseSockets stops all socket listeners.
func (h *Hub) CloseSockets() {
	h.sockMu.Lock()
	defer h.sockMu.Unlock()
	for id, l := range h.socks {
		_ = l.Close()
		delete(h.socks, id)
	}
}

// DialHostShell opens the host terminal WebSocket of an agent.
func (h *Hub) DialHostShell(ctx context.Context, envID string, cols, rows uint) (*websocket.Conn, error) {
	h.mu.RLock()
	s := h.sessions[envID]
	h.mu.RUnlock()
	if s == nil || s.IsClosed() {
		return nil, ErrAgentOffline
	}
	u := fmt.Sprintf("ws://%s%s?cols=%d&rows=%d", tunnel.AgentHost, agent.HostShellPath, cols, rows)
	conn, _, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPClient: tunnel.HTTPClient(s.Session)}) //nolint:bodyclose // closed by the library
	return conn, err
}
