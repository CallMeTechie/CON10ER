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
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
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

// RenewBefore says when certificates are renewed: when they have less than
// this left (at most a third of their lifetime, so that short-lived
// certificates are not renewed over and over).
const RenewBefore = 30 * 24 * time.Hour

// renewAt is when a certificate is due for renewal.
func renewAt(leaf *x509.Certificate) time.Time {
	before := RenewBefore
	if life := leaf.NotAfter.Sub(leaf.NotBefore); life > 0 && life/3 < before {
		before = life / 3
	}
	return leaf.NotAfter.Add(-before)
}

// RateLimitWait is how long the manager waits after a rate limit of the CA
// that names no time of its own.
const RateLimitWait = 3 * time.Hour

// Reasons of an issuance (log line and metrics).
const (
	ReasonFirst   = "first"   // no certificate stored for the name
	ReasonRenew   = "renew"   // the stored one is in its renewal window
	ReasonExpired = "expired" // the stored one has expired
	ReasonNames   = "names"   // the stored one does not cover the name
	ReasonRetry   = "retry"   // someone asked for a new attempt
)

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

// Waiter is implemented by solvers whose record needs time to become
// visible (e.g. a DNS server updated by RFC 2136): Wait returns once the
// CA can see the challenge.
type Waiter interface {
	Wait(ctx context.Context, domain, keyAuth string) error
}

// Preparer is implemented by solvers that can tell before an order whether
// the challenge can work at all (e.g. the CNAME of a delegation is in
// place). An error of Ready is shown as "not ready yet": the certificate
// stays pending and the manager asks again after NotReadyWait, without a
// failed validation at the CA and without counting as failure.
type Preparer interface {
	Ready(ctx context.Context, domain string) error
}

// NotReadyWait is how long the manager waits after Ready failed.
const NotReadyWait = 2 * time.Minute

// CoverMargin is how long a wildcard certificate must still be valid to
// stand in for the hostnames below it; with less left they get their own
// certificates again (e.g. when renewing fails or the licence ended).
const CoverMargin = 7 * 24 * time.Hour

// Wildcard is a certificate for *.Domain and Domain, obtained with DNS-01
// (M36). Routes directly below Domain (and Domain itself) use it instead of
// a certificate of their own.
type Wildcard struct {
	// Domain without "*.", e.g. example.de.
	Domain string
	// Solver answers the dns-01 challenges.
	Solver Solver
	// NoRenew keeps a stored certificate in use until it expires but never
	// obtains or renews one (the edition no longer includes wildcards).
	NoRenew bool
}

// WildcardName is the name a wildcard certificate is known by ("*.example.de").
func WildcardName(domain string) string {
	return "*." + strings.ToLower(strings.TrimSuffix(domain, "."))
}

// Covers reports whether a certificate for *.domain (with apex) is valid for host.
func Covers(domain, host string) bool {
	domain, host = strings.ToLower(strings.TrimSuffix(domain, ".")), strings.ToLower(strings.TrimSuffix(host, "."))
	if host == domain {
		return true
	}
	_, parent, ok := strings.Cut(host, ".")
	return ok && parent == domain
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
	Name   string
	Status string
	Issuer string
	// NotAfter is the end of the certificate that is served (nil without one).
	NotAfter *time.Time
	// Error is the last failure (friendly text); with Status valid it is a
	// renewal that failed while the stored certificate is still served.
	Error       string
	LastAttempt *time.Time
	// NextAttempt is when the manager tries again after a failure.
	NextAttempt *time.Time
	// RateLimited says that the CA refused because of a rate limit.
	RateLimited bool
	// Detail is the raw error of the CA (for a details view).
	Detail string
}

// CertCounters count the orders of one name since the start.
type CertCounters struct {
	Issued int
	Failed int
}

// backoffState is persisted per name so that a restart does not ask the CA
// again before the time it named (rate limits).
type backoffState struct {
	Until       time.Time `json:"until"`
	Failures    int       `json:"failures"`
	Error       string    `json:"error,omitempty"`
	Detail      string    `json:"detail,omitempty"`
	RateLimited bool      `json:"rateLimited,omitempty"`
	At          time.Time `json:"at"`
}

// CertManager obtains and renews one certificate per hostname.
type CertManager struct {
	store   CertStore
	log     *slog.Logger
	now     func() time.Time
	solvers []Solver

	// issueFn obtains a certificate (m.issue; tests replace it).
	issueFn func(ctx context.Context, host string) (*tls.Certificate, error)

	mu       sync.Mutex
	cfg      ACMEConfig
	certs    map[string]*tls.Certificate
	status   map[string]CertStatus
	want     map[string]bool
	hosts    []string            // hostnames of the routes (SetHosts)
	external map[string]bool     // names another component obtains (SetExternal)
	wild     map[string]Wildcard // by WildcardName (SetWildcards)
	backoff  map[string]time.Time
	failures map[string]int
	loaded   map[string]bool // names whose stored state was read
	retry    map[string]bool // names a person asked to try again
	counters map[string]CertCounters
	kick     chan struct{}
	// OnStatus is called after a state changed (outside the lock).
	OnStatus func(CertStatus)
	// OnRemove is called when a name no longer needs a certificate (its
	// route was removed or a wildcard covers it now).
	OnRemove func(name string)
}

// NewCertManager returns a manager with the given solvers (the first one
// whose type the CA offers is used).
func NewCertManager(store CertStore, log *slog.Logger, solvers ...Solver) *CertManager {
	if log == nil {
		log = slog.Default()
	}
	m := &CertManager{store: store, log: log, now: time.Now, solvers: solvers, certs: map[string]*tls.Certificate{},
		status: map[string]CertStatus{}, want: map[string]bool{}, wild: map[string]Wildcard{}, backoff: map[string]time.Time{},
		failures: map[string]int{}, loaded: map[string]bool{}, retry: map[string]bool{}, counters: map[string]CertCounters{},
		external: map[string]bool{}, kick: make(chan struct{}, 1)}
	m.issueFn = m.issue
	return m
}

// Configure sets the ACME server; a new directory loads its certificates
// (switching between staging and production fetches new ones).
func (m *CertManager) Configure(ctx context.Context, cfg ACMEConfig) {
	if cfg.DirectoryURL == "" {
		cfg.DirectoryURL = LetsEncrypt
	}
	m.mu.Lock()
	// Only another CA means other certificates; a new e-mail address keeps
	// the certificates in use (dropping them would break TLS until reloaded).
	changed := m.cfg.DirectoryURL != cfg.DirectoryURL
	m.cfg = cfg
	if changed {
		m.certs, m.status, m.backoff, m.failures = map[string]*tls.Certificate{}, map[string]CertStatus{}, map[string]time.Time{}, map[string]int{}
		m.loaded = map[string]bool{}
	}
	m.mu.Unlock()
	if changed {
		m.apply(ctx)
	}
}

func (m *CertManager) prefix() string {
	sum := sha256.Sum256([]byte(m.cfg.DirectoryURL))
	return "edge/" + hex.EncodeToString(sum[:6]) + "/"
}

// SetHosts sets the hostnames that need a certificate; stored certificates
// are loaded, the others obtained by Run. Hostnames covered by a valid
// wildcard certificate use that one instead.
func (m *CertManager) SetHosts(ctx context.Context, hosts []string) {
	m.mu.Lock()
	m.hosts = slices.Clone(hosts)
	m.mu.Unlock()
	m.apply(ctx)
}

// SetExternal names hostnames whose certificate another component obtains
// (the server's own HTTPS on the shared ports): Edge neither orders nor
// renews one for them, so a name never has two owners.
func (m *CertManager) SetExternal(ctx context.Context, names []string) {
	ext := map[string]bool{}
	for _, n := range names {
		ext[strings.ToLower(strings.TrimSuffix(n, "."))] = true
	}
	m.mu.Lock()
	same := maps.Equal(ext, m.external)
	m.external = ext
	m.mu.Unlock()
	if !same {
		m.apply(ctx)
	}
}

// External reports whether another component obtains the certificate of name.
func (m *CertManager) External(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.external[strings.ToLower(name)]
}

// SetWildcards sets the wildcard certificates (DNS-01, M36).
func (m *CertManager) SetWildcards(ctx context.Context, list []Wildcard) {
	m.mu.Lock()
	m.wild = map[string]Wildcard{}
	for _, w := range list {
		w.Domain = strings.ToLower(strings.TrimSuffix(w.Domain, "."))
		m.wild[WildcardName(w.Domain)] = w
	}
	m.mu.Unlock()
	m.apply(ctx)
}

// coveringLocked returns the wildcard certificate that stands in for host.
func (m *CertManager) coveringLocked(host string) *tls.Certificate {
	now := m.now()
	for name, w := range m.wild {
		if !Covers(w.Domain, host) {
			continue
		}
		if c := m.certs[name]; c != nil && c.Leaf != nil && c.Leaf.NotAfter.Sub(now) > CoverMargin {
			return c
		}
	}
	return nil
}

// apply computes the wanted names, forgets the others and loads stored
// certificates of new ones. A name is published as wanted only after its
// stored certificate (and waiting time) was read: the issue loop must never
// see a wanted name whose stored certificate is still being loaded.
func (m *CertManager) apply(ctx context.Context) {
	// Stored wildcard certificates first: they decide which hostnames
	// need no certificate of their own.
	m.mu.Lock()
	var load []string
	for name := range m.wild {
		if !m.loaded[name] {
			load = append(load, name)
		}
	}
	m.mu.Unlock()
	loaded := m.loadState(ctx, load)

	m.mu.Lock()
	want := map[string]bool{}
	for name := range m.wild {
		want[name] = true
	}
	for _, h := range m.hosts {
		if h = strings.ToLower(h); !m.external[h] && m.coveringLocked(h) == nil {
			want[h] = true
		}
	}
	load = load[:0]
	for name := range want {
		if !m.loaded[name] && m.wild[name].Domain == "" {
			load = append(load, name)
		}
	}
	m.mu.Unlock()
	loaded = append(loaded, m.loadState(ctx, load)...)

	m.mu.Lock()
	var removed []string
	for name := range m.want {
		if !want[name] {
			removed = append(removed, name)
		}
	}
	m.want = want
	for name := range m.certs {
		if !want[name] {
			delete(m.certs, name)
		}
	}
	for name := range m.status {
		if !want[name] {
			delete(m.status, name)
		}
	}
	for name := range m.loaded {
		if !want[name] {
			delete(m.loaded, name)
		}
	}
	for name := range m.backoff {
		if !want[name] {
			delete(m.backoff, name)
			delete(m.failures, name)
		}
	}
	fn := m.OnRemove
	m.mu.Unlock()

	slices.Sort(loaded)
	for _, name := range loaded {
		m.setStatus(m.currentStatus(name, nil))
	}
	m.mu.Lock()
	var pending []string
	for name := range want {
		if _, ok := m.status[name]; !ok && m.certs[name] == nil {
			pending = append(pending, name)
		}
	}
	m.mu.Unlock()
	slices.Sort(pending)
	for _, name := range pending {
		m.setStatus(m.currentStatus(name, nil))
	}
	if fn != nil {
		slices.Sort(removed)
		for _, name := range removed {
			fn(name)
		}
	}
	m.Kick()
}

func (m *CertManager) certKey(prefix, name string) string    { return prefix + "cert/" + name }
func (m *CertManager) backoffKey(prefix, name string) string { return prefix + "backoff/" + name }

// loadState reads the stored certificates and waiting times of names that
// were not read yet; the names read now are returned.
func (m *CertManager) loadState(ctx context.Context, names []string) []string {
	m.mu.Lock()
	prefix := m.prefix()
	m.mu.Unlock()
	var out []string
	for _, h := range names {
		var cert *tls.Certificate
		if data, err := m.store.Get(ctx, m.certKey(prefix, h)); err == nil {
			if c, err := tls.X509KeyPair(data, data); err == nil && c.Leaf != nil {
				cert = &c
			} else {
				m.log.Warn("edge certificate: stored certificate unreadable", "host", h)
			}
		}
		var bo backoffState
		if data, err := m.store.Get(ctx, m.backoffKey(prefix, h)); err == nil {
			_ = json.Unmarshal(data, &bo)
		}
		m.mu.Lock()
		if m.prefix() == prefix && !m.loaded[h] {
			m.loaded[h] = true
			out = append(out, h)
			if cert != nil && m.certs[h] == nil {
				m.certs[h] = cert
			}
			if bo.Until.After(m.now()) {
				m.backoff[h] = bo.Until
				m.failures[h] = bo.Failures
				st := m.status[h]
				if st.Name == "" {
					at := bo.At
					m.status[h] = CertStatus{Name: h, Status: CertPending, Error: bo.Error, Detail: bo.Detail, RateLimited: bo.RateLimited,
						LastAttempt: &at}
				}
			}
		}
		m.mu.Unlock()
	}
	return out
}

// currentStatus is the state of name from the certificate in use and the
// waiting time; attempt is the time of an attempt that just ended.
func (m *CertManager) currentStatus(name string, attempt *time.Time) CertStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.certs[name]
	prev := m.status[name]
	st := statusOf(name, c, attempt)
	if attempt == nil {
		st.LastAttempt = prev.LastAttempt
	}
	now := m.now()
	if until, ok := m.backoff[name]; ok && until.After(now) {
		u := until
		st.NextAttempt = &u
		st.Error, st.Detail, st.RateLimited = prev.Error, prev.Detail, prev.RateLimited
	}
	if c == nil || c.Leaf == nil {
		st.Status = CertPending
		if st.Error != "" && st.NextAttempt != nil {
			st.Status = CertError
		}
	} else if !now.Before(c.Leaf.NotAfter) {
		st.Status = CertError
		if st.Error == "" {
			st.Error = "Zertifikat abgelaufen"
		}
	}
	return st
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

// Get returns the certificate of a hostname: its own or a wildcard
// certificate that covers it (nil when there is none yet).
func (m *CertManager) Get(host string) *tls.Certificate {
	host = strings.ToLower(host)
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.certs[host]; c != nil {
		return c
	}
	now := m.now()
	for name, w := range m.wild {
		if c := m.certs[name]; c != nil && c.Leaf != nil && now.Before(c.Leaf.NotAfter) && Covers(w.Domain, host) {
			return c
		}
	}
	return nil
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
//
// A rate limit of the CA is not cleared: asking again before the time it
// named only fails again (and may extend the limit). RateLimitedUntil says
// until when.
func (m *CertManager) Retry(host string) {
	host = strings.ToLower(host)
	if _, limited := m.RateLimitedUntil(host); limited {
		return
	}
	m.mu.Lock()
	delete(m.backoff, host)
	delete(m.failures, host)
	m.retry[host] = true
	m.mu.Unlock()
	m.Kick()
}

// RateLimitedUntil returns when the rate limit of the CA for host ends.
func (m *CertManager) RateLimitedUntil(host string) (time.Time, bool) {
	host = strings.ToLower(host)
	m.mu.Lock()
	defer m.mu.Unlock()
	until, ok := m.backoff[host]
	if !ok || !m.status[host].RateLimited || !m.now().Before(until) {
		return time.Time{}, false
	}
	return until, true
}

// Counters returns the orders per name since the start.
func (m *CertManager) Counters() map[string]CertCounters {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.counters)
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

// dueReasonLocked says why name needs a (new) certificate now ("" if not).
// It must be called with m.mu held.
func (m *CertManager) dueReasonLocked(h string, now time.Time) string {
	if !m.want[h] || !m.loaded[h] {
		return "" // not wanted, or its stored state is not read yet
	}
	if until, ok := m.backoff[h]; ok && now.Before(until) {
		return ""
	}
	if w, ok := m.wild[h]; ok && w.NoRenew {
		return ""
	}
	c := m.certs[h]
	switch {
	case c == nil || c.Leaf == nil:
		return ReasonFirst
	case !now.Before(c.Leaf.NotAfter):
		return ReasonExpired
	case !now.Before(renewAt(c.Leaf)):
		return ReasonRenew
	case !coversName(c.Leaf, h):
		return ReasonNames
	}
	return ""
}

// coversName reports whether leaf is valid for name (a wildcard name needs
// itself and its apex).
func coversName(leaf *x509.Certificate, name string) bool {
	if d, ok := strings.CutPrefix(name, "*."); ok {
		return slices.Contains(leaf.DNSNames, name) && slices.Contains(leaf.DNSNames, d)
	}
	return leaf.VerifyHostname(name) == nil
}

// due returns the hostnames that need a (new) certificate now.
func (m *CertManager) due() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	var out []string
	for h := range m.want {
		if m.dueReasonLocked(h, now) != "" {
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
	// Decide again under the lock right before ordering: the name may have
	// been removed, or its stored certificate loaded, since due().
	m.mu.Lock()
	reason := m.dueReasonLocked(host, now)
	if reason != "" && m.retry[host] {
		reason = ReasonRetry
	}
	delete(m.retry, host)
	old := m.certs[host]
	m.mu.Unlock()
	if reason == "" {
		return
	}
	attrs := []any{"host", host, "reason", reason}
	if old != nil && old.Leaf != nil {
		attrs = append(attrs, "notAfter", old.Leaf.NotAfter.UTC().Format(time.RFC3339))
	}
	m.log.Info("edge certificate: ordering", attrs...)
	c, err := m.issueFn(ctx, host)
	var nr *NotReadyError
	if errors.As(err, &nr) {
		m.mu.Lock()
		m.backoff[host] = now.Add(NotReadyWait)
		m.mu.Unlock()
		st := statusOf(host, old, &now)
		st.Status, st.Error = CertPending, nr.Msg
		if old != nil && old.Leaf != nil && old.Leaf.NotAfter.After(now) {
			st.Status = CertValid
		}
		m.setStatus(st)
		return
	}
	if err != nil {
		m.failed(ctx, host, old, now, err)
		return
	}
	m.mu.Lock()
	m.certs[host] = c
	delete(m.backoff, host)
	delete(m.failures, host)
	cn := m.counters[host]
	cn.Issued++
	m.counters[host] = cn
	_, isWild := m.wild[host]
	prefix := m.prefix()
	m.mu.Unlock()
	if m.store != nil {
		_ = m.store.Put(context.WithoutCancel(ctx), m.backoffKey(prefix, host), []byte("{}"))
	}
	m.setStatus(statusOf(host, c, &now))
	m.log.Info("edge certificate issued", "host", host, "reason", reason, "notAfter", c.Leaf.NotAfter.UTC().Format(time.RFC3339),
		"serial", c.Leaf.SerialNumber.Text(16))
	if isWild {
		m.apply(ctx) // the hostnames below use it from now on
	}
}

// failed records a failed order: the waiting time (persisted, so that a
// restart does not ask again too early) and the state. A certificate that
// is still valid stays in use.
func (m *CertManager) failed(ctx context.Context, host string, old *tls.Certificate, now time.Time, err error) {
	until, limited := RetryAfter(err, now)
	m.mu.Lock()
	m.failures[host]++
	if !limited {
		wait := min(time.Duration(1<<min(m.failures[host]-1, 6))*10*time.Minute, 12*time.Hour)
		until = now.Add(wait)
	}
	m.backoff[host] = until
	cn := m.counters[host]
	cn.Failed++
	m.counters[host] = cn
	bo := backoffState{Until: until, Failures: m.failures[host], Error: FriendlyACMEError(err), Detail: cut(err.Error(), 1000),
		RateLimited: limited, At: now}
	prefix := m.prefix()
	m.mu.Unlock()
	if data, jerr := json.Marshal(bo); jerr == nil && m.store != nil {
		if perr := m.store.Put(context.WithoutCancel(ctx), m.backoffKey(prefix, host), data); perr != nil {
			m.log.Warn("edge certificate: storing the waiting time failed", "host", host, "error", perr)
		}
	}
	st := statusOf(host, old, &now)
	st.Status, st.Error, st.Detail, st.RateLimited = CertError, bo.Error, bo.Detail, limited
	u := until
	st.NextAttempt = &u
	valid := old != nil && old.Leaf != nil && old.Leaf.NotAfter.After(now)
	if valid {
		st.Status = CertValid // the old certificate still serves; the error is shown
	}
	m.setStatus(st)
	m.log.Warn("edge certificate: order failed", "host", host, "rateLimited", limited, "nextAttempt", until.UTC().Format(time.RFC3339),
		"keepsValidCertificate", valid, "error", err)
}

var retryAfterText = regexp.MustCompile(`(?i)retry after (\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}:\d{2})(?:\.\d+)?\s*(UTC|Z)?`)

// RetryAfter says whether err is a rate limit of the CA and until when it
// holds: the Retry-After header, else the time in the text of Let's Encrypt
// ("retry after 2026-12-19 05:25:00 UTC"), else RateLimitWait.
func RetryAfter(err error, now time.Time) (time.Time, bool) {
	var ae *acme.Error
	if !errors.As(err, &ae) {
		return time.Time{}, false
	}
	if ae.StatusCode != http.StatusTooManyRequests && !strings.HasSuffix(ae.ProblemType, ":rateLimited") {
		return time.Time{}, false
	}
	if ae.Header != nil {
		if v := strings.TrimSpace(ae.Header.Get("Retry-After")); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return now.Add(time.Duration(n) * time.Second), true
			}
			if t, err := http.ParseTime(v); err == nil && t.After(now) {
				return t, true
			}
		}
	}
	if mm := retryAfterText.FindStringSubmatch(ae.Detail); mm != nil {
		if t, err := time.Parse("2006-01-02 15:04:05", strings.Replace(mm[1], "T", " ", 1)); err == nil && t.After(now) {
			return t, true
		}
	}
	return now.Add(RateLimitWait), true
}

// acmeBackoff is the retry policy of the ACME client: a rate limit (429) is
// not retried within the order (the manager waits until the time the CA
// names, across restarts); other temporary errors a few times.
func acmeBackoff(n int, _ *http.Request, res *http.Response) time.Duration {
	if res != nil && res.StatusCode == http.StatusTooManyRequests || n > 6 {
		return 0
	}
	return min(time.Duration(1<<n)*time.Second, 10*time.Second)
}

// NotReadyError says that a challenge cannot work yet (Preparer.Ready).
type NotReadyError struct{ Msg string }

func (e *NotReadyError) Error() string { return e.Msg }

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
	c := &acme.Client{Key: key, DirectoryURL: cfg.DirectoryURL, HTTPClient: cfg.HTTPClient, UserAgent: "con10er-edge",
		RetryBackoff: acmeBackoff}
	acct := &acme.Account{}
	if cfg.Email != "" {
		acct.Contact = []string{"mailto:" + cfg.Email}
	}
	if _, err := c.Register(ctx, acct, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return nil, fmt.Errorf("ACME-Konto: %w", err)
	}
	return c, nil
}

func pickSolver(solvers []Solver, z *acme.Authorization) (Solver, *acme.Challenge) {
	for _, s := range solvers {
		for _, ch := range z.Challenges {
			if ch.Type == s.Type() {
				return s, ch
			}
		}
	}
	return nil, nil
}

// authorize proves the names of an order. All proofs are in place before
// the first one is offered: a wildcard and its domain share one TXT name,
// and the CA may answer the second question from its cache of the first.
func authorize(ctx context.Context, c *acme.Client, urls []string, solvers []Solver) error {
	type proof struct {
		solver  Solver
		z       *acme.Authorization
		ch      *acme.Challenge
		keyAuth string
	}
	var proofs []proof
	defer func() {
		for _, p := range proofs {
			_ = p.solver.CleanUp(context.WithoutCancel(ctx), p.z.Identifier.Value, p.ch.Token, p.keyAuth)
		}
	}()
	for _, u := range urls {
		z, err := c.GetAuthorization(ctx, u)
		if err != nil {
			return err
		}
		if z.Status == acme.StatusValid {
			continue
		}
		s, ch := pickSolver(solvers, z)
		if s == nil {
			return fmt.Errorf("die CA bietet für %s keinen passenden Nachweis an", z.Identifier.Value)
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
			return err
		}
		// Also after a failure: the record may have been written half way.
		proofs = append(proofs, proof{s, z, ch, keyAuth})
		if err := s.Present(ctx, z.Identifier.Value, ch.Token, keyAuth); err != nil {
			return err
		}
	}
	for _, p := range proofs {
		if wt, ok := p.solver.(Waiter); ok {
			if err := wt.Wait(ctx, p.z.Identifier.Value, p.keyAuth); err != nil {
				return err
			}
		}
	}
	for _, p := range proofs {
		if _, err := c.Accept(ctx, p.ch); err != nil {
			return err
		}
		if _, err := c.WaitAuthorization(ctx, p.z.URI); err != nil {
			return err
		}
	}
	return nil
}

// issue obtains a certificate for one hostname or wildcard.
func (m *CertManager) issue(ctx context.Context, host string) (*tls.Certificate, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	names := []string{host}
	m.mu.Lock()
	w, isWild := m.wild[host]
	m.mu.Unlock()
	solvers := m.solvers
	if isWild {
		names = []string{host, w.Domain}
		solvers = []Solver{w.Solver}
		if p, ok := w.Solver.(Preparer); ok {
			if err := p.Ready(ctx, w.Domain); err != nil {
				return nil, &NotReadyError{Msg: err.Error()}
			}
		}
	}
	c, err := m.client(ctx)
	if err != nil {
		return nil, err
	}
	order, err := c.AuthorizeOrder(ctx, acme.DomainIDs(names...))
	if err != nil {
		return nil, err
	}
	if err := authorize(ctx, c, order.AuthzURLs, solvers); err != nil {
		return nil, err
	}
	order, err = c.WaitOrder(ctx, order.URI)
	if err != nil {
		return nil, fmt.Errorf("beim Warten auf den Auftrag: %w", err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: names}, key)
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
	for _, n := range names {
		if cert.Leaf == nil || !slices.Contains(cert.Leaf.DNSNames, n) {
			return nil, errors.New("die CA lieferte ein unpassendes Zertifikat")
		}
	}
	m.mu.Lock()
	prefix := m.prefix()
	m.mu.Unlock()
	if err := m.store.Put(context.WithoutCancel(ctx), m.certKey(prefix, host), data); err != nil {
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
	case strings.Contains(low, "txt record"), strings.Contains(low, "_acme-challenge"):
		return "TXT-Eintrag _acme-challenge nicht gefunden oder falsch (" + cut(s, 160) + ")"
	case strings.Contains(low, "connection refused"), strings.Contains(low, "timeout during connect"),
		strings.Contains(low, "fetching http"), strings.Contains(low, "connection reset"):
		return "Port 80 nicht erreichbar (" + cut(s, 160) + ")"
	case strings.Contains(low, "nxdomain"), strings.Contains(low, "no valid a records"), strings.Contains(low, "dns problem"):
		return "DNS zeigt nicht auf diesen Server (" + cut(s, 160) + ")"
	case strings.Contains(low, "ratelimit"), strings.Contains(low, "rate limit"), strings.Contains(low, "too many"):
		ca := "der Zertifizierungsstelle"
		if strings.Contains(low, "letsencrypt") || strings.Contains(strings.ToLower(err.Error()), "letsencrypt") {
			ca = "von Let’s Encrypt"
		}
		return "Limit " + ca + " erreicht"
	}
	return cut(s, 200)
}

func cut(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
