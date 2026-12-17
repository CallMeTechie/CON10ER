package edge

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme"
)

// ACME directories.
const (
	LetsEncrypt        = "https://acme-v02.api.letsencrypt.org/directory"
	LetsEncryptStaging = "https://acme-staging-v02.api.letsencrypt.org/directory"
)

// RenewBefore says when certificates are renewed: when they have less than this left.
const RenewBefore = 30 * 24 * time.Hour

// Certificate states.
const (
	CertPending = "pending"
	CertValid   = "valid"
	CertError   = "error"
)

// CertStore keeps account keys and certificates (the server encrypts them
// in its database).
type CertStore interface {
	Get(ctx context.Context, key string) ([]byte, error)
	Put(ctx context.Context, key string, data []byte) error
}

// Solver answers ACME challenges of one type. HTTP-01 is built in; DNS-01
// for wildcard certificates (M36) plugs in as another Solver.
type Solver interface {
	// Type is the ACME challenge type, e.g. http-01 or dns-01.
	Type() string
	// Present makes the challenge answerable; CleanUp removes it.
	Present(ctx context.Context, domain, token, keyAuth string) error
	CleanUp(ctx context.Context, domain, token, keyAuth string) error
}

// HTTP01 answers HTTP-01 challenges on the HTTP listeners of Edge.
type HTTP01 struct {
	mu     sync.Mutex
	tokens map[string]string // token → key authorization
}

// NewHTTP01 returns an empty HTTP-01 solver.
func NewHTTP01() *HTTP01 { return &HTTP01{tokens: map[string]string{}} }

// Type implements Solver.
func (h *HTTP01) Type() string { return "http-01" }

// Present implements Solver.
func (h *HTTP01) Present(_ context.Context, _, token, keyAuth string) error {
	h.mu.Lock()
	h.tokens[token] = keyAuth
	h.mu.Unlock()
	return nil
}

// CleanUp implements Solver.
func (h *HTTP01) CleanUp(_ context.Context, _, token, _ string) error {
	h.mu.Lock()
	delete(h.tokens, token)
	h.mu.Unlock()
	return nil
}

const challengePrefix = "/.well-known/acme-challenge/"

// Serve answers a challenge request; it reports whether path was one.
func (h *HTTP01) Serve(w http.ResponseWriter, r *http.Request) bool {
	token, ok := strings.CutPrefix(r.URL.Path, challengePrefix)
	if !ok {
		return false
	}
	h.mu.Lock()
	v, found := h.tokens[token]
	h.mu.Unlock()
	if !found {
		return false
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte(v))
	return true
}

// ACMEConfig selects the ACME server and account.
type ACMEConfig struct {
	DirectoryURL string
	Email        string
	// HTTPClient talks to the ACME server (extra roots for Pebble).
	HTTPClient *http.Client
}

// CertStatus is the state of the certificate of one hostname.
type CertStatus struct {
	Name        string
	Status      string
	Issuer      string
	NotAfter    *time.Time
	Error       string
	LastAttempt *time.Time
}

// CertManager obtains and renews one certificate per hostname.
type CertManager struct {
	store   CertStore
	log     *slog.Logger
	now     func() time.Time
	solvers []Solver

	mu       sync.Mutex
	cfg      ACMEConfig
	certs    map[string]*tls.Certificate
	status   map[string]CertStatus
	want     map[string]bool
	backoff  map[string]time.Time
	failures map[string]int
	kick     chan struct{}
	// OnStatus is called after a state changed (outside the lock).
	OnStatus func(CertStatus)
}

// NewCertManager returns a manager with the given solvers (the first one
// whose type the CA offers is used).
func NewCertManager(store CertStore, log *slog.Logger, solvers ...Solver) *CertManager {
	if log == nil {
		log = slog.Default()
	}
	return &CertManager{store: store, log: log, now: time.Now, solvers: solvers, certs: map[string]*tls.Certificate{},
		status: map[string]CertStatus{}, want: map[string]bool{}, backoff: map[string]time.Time{}, failures: map[string]int{},
		kick: make(chan struct{}, 1)}
}

// Configure sets the ACME server; a new directory loads its certificates
// (switching between staging and production fetches new ones).
func (m *CertManager) Configure(ctx context.Context, cfg ACMEConfig) {
	if cfg.DirectoryURL == "" {
		cfg.DirectoryURL = LetsEncrypt
	}
	m.mu.Lock()
	changed := m.cfg.DirectoryURL != cfg.DirectoryURL || m.cfg.Email != cfg.Email
	m.cfg = cfg
	if changed {
		m.certs, m.status, m.backoff, m.failures = map[string]*tls.Certificate{}, map[string]CertStatus{}, map[string]time.Time{}, map[string]int{}
	}
	hosts := make([]string, 0, len(m.want))
	for h := range m.want {
		hosts = append(hosts, h)
	}
	m.mu.Unlock()
	if changed {
		m.SetHosts(ctx, hosts)
	}
}

func (m *CertManager) prefix() string {
	sum := sha256.Sum256([]byte(m.cfg.DirectoryURL))
	return "edge/" + hex.EncodeToString(sum[:6]) + "/"
}

// SetHosts sets the hostnames that need a certificate; stored certificates
// are loaded, the others obtained by Run.
func (m *CertManager) SetHosts(ctx context.Context, hosts []string) {
	m.mu.Lock()
	m.want = map[string]bool{}
	var load []string
	for _, h := range hosts {
		m.want[h] = true
		if m.certs[h] == nil {
			load = append(load, h)
		}
	}
	for h := range m.status {
		if !m.want[h] {
			delete(m.status, h)
			delete(m.certs, h)
		}
	}
	prefix := m.prefix()
	m.mu.Unlock()
	for _, h := range load {
		data, err := m.store.Get(ctx, prefix+"cert/"+h)
		if err != nil {
			m.setStatus(CertStatus{Name: h, Status: CertPending})
			continue
		}
		c, err := tls.X509KeyPair(data, data)
		if err != nil || c.Leaf == nil {
			m.setStatus(CertStatus{Name: h, Status: CertPending})
			continue
		}
		m.mu.Lock()
		m.certs[h] = &c
		m.mu.Unlock()
		m.setStatus(statusOf(h, &c, nil))
	}
	m.Kick()
}

func statusOf(name string, c *tls.Certificate, attempt *time.Time) CertStatus {
	st := CertStatus{Name: name, Status: CertValid, LastAttempt: attempt}
	if c != nil && c.Leaf != nil {
		na := c.Leaf.NotAfter
		st.NotAfter = &na
		st.Issuer = c.Leaf.Issuer.CommonName
		if len(c.Leaf.Issuer.Organization) > 0 {
			st.Issuer = c.Leaf.Issuer.Organization[0]
		}
	}
	return st
}

func (m *CertManager) setStatus(st CertStatus) {
	m.mu.Lock()
	if !m.want[st.Name] {
		m.mu.Unlock()
		return
	}
	m.status[st.Name] = st
	fn := m.OnStatus
	m.mu.Unlock()
	if fn != nil {
		fn(st)
	}
}

// Get returns the certificate of a hostname (nil when there is none yet).
func (m *CertManager) Get(host string) *tls.Certificate {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.certs[strings.ToLower(host)]
}

// Status returns the states of all wanted hostnames.
func (m *CertManager) Status() []CertStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]CertStatus, 0, len(m.status))
	for _, s := range m.status {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b CertStatus) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Retry clears the waiting time of a hostname and runs the loop.
func (m *CertManager) Retry(host string) {
	m.mu.Lock()
	delete(m.backoff, host)
	delete(m.failures, host)
	m.mu.Unlock()
	m.Kick()
}

// Kick runs the issue loop now.
func (m *CertManager) Kick() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// Run obtains and renews certificates until ctx ends.
func (m *CertManager) Run(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		m.round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-m.kick:
		case <-t.C:
		}
	}
}

// due returns the hostnames that need a (new) certificate now.
func (m *CertManager) due() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	var out []string
	for h := range m.want {
		if until, ok := m.backoff[h]; ok && now.Before(until) {
			continue
		}
		c := m.certs[h]
		if c == nil || c.Leaf == nil || c.Leaf.NotAfter.Sub(now) < RenewBefore {
			out = append(out, h)
		}
	}
	slices.Sort(out)
	return out
}

func (m *CertManager) round(ctx context.Context) {
	for _, h := range m.due() {
		if ctx.Err() != nil {
			return
		}
		m.obtain(ctx, h)
	}
}

func (m *CertManager) obtain(ctx context.Context, host string) {
	now := m.now()
	m.mu.Lock()
	old := m.certs[host]
	m.mu.Unlock()
	c, err := m.issue(ctx, host)
	if err != nil {
		m.mu.Lock()
		m.failures[host]++
		wait := min(time.Duration(1<<min(m.failures[host]-1, 6))*10*time.Minute, 12*time.Hour)
		m.backoff[host] = now.Add(wait)
		m.mu.Unlock()
		st := statusOf(host, old, &now)
		st.Status, st.Error = CertError, FriendlyACMEError(err)
		if old != nil && old.Leaf != nil && old.Leaf.NotAfter.After(now) {
			st.Status = CertValid // the old certificate still serves; the error is shown
		}
		m.setStatus(st)
		m.log.Warn("edge certificate", "host", host, "error", err)
		return
	}
	m.mu.Lock()
	m.certs[host] = c
	delete(m.backoff, host)
	delete(m.failures, host)
	m.mu.Unlock()
	m.setStatus(statusOf(host, c, &now))
	m.log.Info("edge certificate obtained", "host", host)
}

func (m *CertManager) client(ctx context.Context) (*acme.Client, error) {
	m.mu.Lock()
	cfg, prefix := m.cfg, m.prefix()
	m.mu.Unlock()
	var key crypto.Signer
	if data, err := m.store.Get(ctx, prefix+"account"); err == nil {
		if b, _ := pem.Decode(data); b != nil {
			if k, err := x509.ParseECPrivateKey(b.Bytes); err == nil {
				key = k
			}
		}
	}
	if key == nil {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		der, err := x509.MarshalECPrivateKey(k)
		if err != nil {
			return nil, err
		}
		if err := m.store.Put(ctx, prefix+"account", pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})); err != nil {
			return nil, err
		}
		key = k
	}
	c := &acme.Client{Key: key, DirectoryURL: cfg.DirectoryURL, HTTPClient: cfg.HTTPClient, UserAgent: "con10er-edge"}
	acct := &acme.Account{}
	if cfg.Email != "" {
		acct.Contact = []string{"mailto:" + cfg.Email}
	}
	if _, err := c.Register(ctx, acct, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return nil, fmt.Errorf("ACME-Konto: %w", err)
	}
	return c, nil
}

func (m *CertManager) solver(z *acme.Authorization) (Solver, *acme.Challenge) {
	for _, s := range m.solvers {
		for _, ch := range z.Challenges {
			if ch.Type == s.Type() {
				return s, ch
			}
		}
	}
	return nil, nil
}

// issue obtains a certificate for one hostname.
func (m *CertManager) issue(ctx context.Context, host string) (*tls.Certificate, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	c, err := m.client(ctx)
	if err != nil {
		return nil, err
	}
	order, err := c.AuthorizeOrder(ctx, acme.DomainIDs(host))
	if err != nil {
		return nil, err
	}
	for _, u := range order.AuthzURLs {
		z, err := c.GetAuthorization(ctx, u)
		if err != nil {
			return nil, err
		}
		if z.Status == acme.StatusValid {
			continue
		}
		s, ch := m.solver(z)
		if s == nil {
			return nil, fmt.Errorf("die CA bietet für %s keinen passenden Nachweis an", z.Identifier.Value)
		}
		var keyAuth string
		switch ch.Type {
		case "http-01":
			keyAuth, err = c.HTTP01ChallengeResponse(ch.Token)
		case "dns-01":
			keyAuth, err = c.DNS01ChallengeRecord(ch.Token)
		default:
			err = fmt.Errorf("nachweis %s wird nicht unterstützt", ch.Type)
		}
		if err != nil {
			return nil, err
		}
		if err := s.Present(ctx, z.Identifier.Value, ch.Token, keyAuth); err != nil {
			return nil, err
		}
		_, err = c.Accept(ctx, ch)
		if err == nil {
			_, err = c.WaitAuthorization(ctx, z.URI)
		}
		_ = s.CleanUp(context.WithoutCancel(ctx), z.Identifier.Value, ch.Token, keyAuth)
		if err != nil {
			return nil, err
		}
	}
	order, err = c.WaitOrder(ctx, order.URI)
	if err != nil {
		return nil, fmt.Errorf("beim Warten auf den Auftrag: %w", err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{host}}, key)
	if err != nil {
		return nil, err
	}
	ders, _, err := c.CreateCertFromOrder(ctx, order, csr, true)
	if err != nil {
		return nil, fmt.Errorf("beim Abholen des Zertifikats: %w", err)
	}
	kder, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder})
	for _, d := range ders {
		data = append(data, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: d})...)
	}
	cert, err := tls.X509KeyPair(data, data)
	if err != nil {
		return nil, err
	}
	if cert.Leaf == nil || !slices.Contains(cert.Leaf.DNSNames, host) {
		return nil, errors.New("die CA lieferte ein unpassendes Zertifikat")
	}
	m.mu.Lock()
	prefix := m.prefix()
	m.mu.Unlock()
	if err := m.store.Put(context.WithoutCancel(ctx), prefix+"cert/"+host, data); err != nil {
		return nil, err
	}
	return &cert, nil
}

// FriendlyACMEError shortens ACME errors to what helps.
func FriendlyACMEError(err error) string {
	s := err.Error()
	var ae *acme.Error
	if errors.As(err, &ae) && ae.Detail != "" {
		s = ae.Detail
	}
	var oe *acme.OrderError
	if errors.As(err, &oe) {
		s = "Auftrag " + oe.Status
	}
	low := strings.ToLower(s)
	switch {
	case strings.Contains(low, "connection refused"), strings.Contains(low, "timeout during connect"),
		strings.Contains(low, "fetching http"), strings.Contains(low, "connection reset"):
		return "Port 80 nicht erreichbar (" + cut(s, 160) + ")"
	case strings.Contains(low, "nxdomain"), strings.Contains(low, "no valid a records"), strings.Contains(low, "dns problem"):
		return "DNS zeigt nicht auf diesen Server (" + cut(s, 160) + ")"
	case strings.Contains(low, "ratelimit"), strings.Contains(low, "rate limit"):
		return "Ratenlimit der CA erreicht (" + cut(s, 160) + ")"
	}
	return cut(s, 200)
}

func cut(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
