package tlsserve

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/callmetechie/con10er/internal/secrets"
	"github.com/callmetechie/con10er/internal/store"
)

// SettingsKey is the settings row holding the TLS settings.
const SettingsKey = "tls.settings"

// RenewBefore is how long before expiry ACME certificates are renewed.
const RenewBefore = 30 * 24 * time.Hour

const keyAAD = "tls/uploaded-key"

// Options configures a Manager.
type Options struct {
	// Handler is the application.
	Handler http.Handler
	// Listen is the plain listener (CON10ER_LISTEN); its host is used for
	// the HTTPS and HTTP ports, too.
	Listen string
	// Env are settings given by environment variables; they win over the
	// database and cannot be changed in the UI.
	Env *Settings
	DB  *store.DB
	Box *secrets.Box
	Log *slog.Logger
	// DefaultHTTPSPort and DefaultHTTPPort replace the defaults (8443, 80)
	// of settings that are not stored yet (0: keep the default).
	DefaultHTTPSPort int
	DefaultHTTPPort  int
	// ACMEClient is used to talk to the ACME server (extra roots for a
	// private CA or Pebble); nil: default client.
	ACMEClient *http.Client
	// ProbeClient checks the reachability of port 80 (nil: default).
	ProbeClient *http.Client
	// Now for tests.
	Now func() time.Time
}

// Listener describes one running (or failed) listener.
type Listener struct {
	Addr  string `json:"addr"`
	Kind  string `json:"kind"` // plain, https, http
	Error string `json:"error,omitempty"`
	// Shared: CON10ER Edge listens on this port and hands the requests of
	// hostnames without a route to the server (Share).
	Shared bool `json:"shared,omitempty"`
}

// Manager owns the HTTP servers.
type Manager struct {
	o Options

	mu       sync.Mutex
	base     *http.Server
	extra    []*http.Server
	cur      Settings
	listen   []Listener
	acmeMgr  *acmeIssuer
	custom   *certSource
	lastErr  string
	issuing  bool
	probes   map[string]time.Time
	stopLoop context.CancelFunc
	cert     *tls.Certificate // last certificate served or obtained
	// shareHTTP and shareHTTPS are the ports CON10ER Edge listens on (0:
	// none); the manager does not bind them itself (Share).
	shareHTTP, shareHTTPS int
	tlsCfg                *tls.Config
}

// New returns a manager; call Start.
func New(o Options) *Manager {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Manager{o: o, probes: map[string]time.Time{}}
}

// ManagedByEnv reports whether environment variables fix the settings.
func (m *Manager) ManagedByEnv() bool { return m.o.Env != nil }

// LoadSettings returns the effective settings.
func (m *Manager) LoadSettings(ctx context.Context) (Settings, error) {
	if m.o.Env != nil {
		s := *m.o.Env
		s.Normalize()
		return s, nil
	}
	s := m.defaults()
	if m.o.DB == nil {
		return s, nil
	}
	raw, err := m.o.DB.GetSetting(ctx, SettingsKey)
	if errors.Is(err, store.ErrNotFound) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return m.defaults(), fmt.Errorf("TLS-Einstellungen unlesbar: %w", err)
	}
	s.Normalize()
	return s, nil
}

// defaults are the settings before anything is stored.
func (m *Manager) defaults() Settings {
	s := Defaults()
	if m.o.DefaultHTTPSPort > 0 {
		s.HTTPSPort = m.o.DefaultHTTPSPort
	}
	if m.o.DefaultHTTPPort > 0 {
		s.HTTPPort = m.o.DefaultHTTPPort
	}
	return s
}

// SaveSettings validates, stores and applies settings.
func (m *Manager) SaveSettings(ctx context.Context, s Settings) error {
	if m.o.Env != nil {
		return errors.New("die TLS-Einstellungen sind über Umgebungsvariablen festgelegt")
	}
	s.Normalize()
	if err := s.Validate(); err != nil {
		return err
	}
	if err := m.checkPorts(s); err != nil {
		return err
	}
	prev, _ := m.LoadSettings(ctx)
	if err := m.apply(ctx, s); err != nil {
		// Keep serving with the previous settings.
		if rerr := m.apply(ctx, prev); rerr != nil {
			m.o.Log.Error("restoring previous TLS listeners failed", "error", rerr)
		}
		return err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if m.o.DB != nil {
		if err := m.o.DB.SetSetting(ctx, SettingsKey, string(raw)); err != nil {
			return err
		}
		if prev.Mode != s.Mode || (s.Mode == ModeACME && strings.Join(prev.ACMEDomains, ",") != strings.Join(s.ACMEDomains, ",")) {
			m.event(ctx, store.TLSEventConfigured, configuredMessage(s))
		}
	}
	return nil
}

func configuredMessage(s Settings) string {
	switch s.Mode {
	case ModeACME:
		return "ACME eingerichtet"
	case ModeCustom:
		return "Eigenes Zertifikat eingerichtet"
	}
	return "HTTPS im Server ausgeschaltet"
}

// SealKey encrypts an uploaded private key for storage.
func (m *Manager) SealKey(keyPEM []byte) string {
	return base64.StdEncoding.EncodeToString(m.o.Box.Seal(keyPEM, keyAAD))
}

func (m *Manager) openKey(sealed string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return nil, err
	}
	return m.o.Box.Open(raw, keyAAD)
}

func (m *Manager) event(ctx context.Context, kind, msg string) {
	if m.o.DB == nil {
		return
	}
	if err := m.o.DB.AddTLSEvent(context.WithoutCancel(ctx), store.TLSEvent{At: m.o.Now(), Kind: kind, Message: msg}); err != nil {
		m.o.Log.Warn("writing TLS event failed", "error", err)
	}
}

func (m *Manager) host() string {
	h, _, err := net.SplitHostPort(m.o.Listen)
	if err != nil {
		return ""
	}
	return h
}

func (m *Manager) basePort() int {
	_, p, err := net.SplitHostPort(m.o.Listen)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

func (m *Manager) checkPorts(s Settings) error {
	if s.Mode == ModeOff {
		return nil
	}
	if s.HTTPSPort == m.basePort() {
		return fmt.Errorf("der Port %d ist schon der HTTP-Port von CON10ER_LISTEN", s.HTTPSPort)
	}
	return nil
}

// Start opens the plain listener and applies the stored settings. A
// failing HTTPS setup is logged and shown in the status; the plain listener
// keeps running.
func (m *Manager) Start(ctx context.Context) error {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", m.o.Listen)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.base = m.newServer(m.plainHandler())
	srv := m.base
	m.mu.Unlock()
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.o.Log.Error("listener failed", "addr", m.o.Listen, "error", err)
		}
	}()
	m.o.Log.Info("listening", "addr", m.o.Listen)
	s, err := m.LoadSettings(ctx)
	if err != nil {
		m.o.Log.Error("TLS settings", "error", err)
	}
	if err := s.Validate(); err != nil {
		m.setErr("Einstellungen ungültig: " + err.Error())
		m.o.Log.Error("TLS settings invalid, HTTPS stays off", "error", err)
		return nil
	}
	if err := m.apply(ctx, s); err != nil {
		m.o.Log.Error("starting HTTPS failed", "error", err)
	}
	return nil
}

func (m *Manager) setErr(s string) {
	m.mu.Lock()
	m.lastErr = s
	m.mu.Unlock()
}

func (m *Manager) newServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: log streams and terminals are long-lived responses.
		ErrorLog: slog.NewLogLogger(m.o.Log.Handler(), slog.LevelDebug),
	}
}

// apply replaces the HTTPS/HTTP listeners with ones for s.
func (m *Manager) apply(ctx context.Context, s Settings) error {
	m.mu.Lock()
	old := m.extra
	m.extra = nil
	if m.stopLoop != nil {
		m.stopLoop()
		m.stopLoop = nil
	}
	m.mu.Unlock()
	shutdownAll(old)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.cur = s
	m.acmeMgr, m.custom, m.lastErr, m.tlsCfg = nil, nil, "", nil
	m.listen = []Listener{{Addr: m.o.Listen, Kind: "plain"}}
	if s.Mode == ModeOff {
		return nil
	}
	tlsCfg := secureConfig()
	switch s.Mode {
	case ModeCustom:
		src, err := m.newCertSource(s)
		if err != nil {
			m.lastErr = err.Error()
			return err
		}
		m.custom = src
		tlsCfg.GetCertificate = src.get
	case ModeACME:
		m.acmeMgr = m.newACME(ctx, s)
		iss := m.acmeMgr
		tlsCfg.GetCertificate = func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			if c := iss.current(); c != nil {
				return c, nil
			}
			return nil, errors.New("noch kein Zertifikat von der ACME-CA")
		}
	}

	var started []*http.Server
	fail := func(err error) error {
		shutdownAll(started)
		m.lastErr = err.Error()
		return err
	}
	httpsAddr := net.JoinHostPort(m.host(), strconv.Itoa(s.HTTPSPort))
	m.tlsCfg = tlsCfg
	if s.HTTPSPort == m.shareHTTPS {
		m.listen = append(m.listen, Listener{Addr: httpsAddr, Kind: "https", Shared: true})
	} else {
		ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", httpsAddr)
		if err != nil {
			return fail(fmt.Errorf("HTTPS-Port %d lässt sich nicht öffnen: %w", s.HTTPSPort, err))
		}
		tsrv := m.newServer(m.tlsHandler(s))
		tsrv.TLSConfig = tlsCfg
		started = append(started, tsrv)
		go func() {
			if err := tsrv.Serve(tls.NewListener(ln, tlsCfg)); err != nil && !errors.Is(err, http.ErrServerClosed) {
				m.o.Log.Error("HTTPS listener failed", "addr", httpsAddr, "error", err)
			}
		}()
		m.listen = append(m.listen, Listener{Addr: httpsAddr, Kind: "https"})
		m.o.Log.Info("listening (HTTPS)", "addr", httpsAddr, "mode", s.Mode)
	}

	if s.HTTPPort != 0 && s.HTTPPort == m.shareHTTP {
		m.listen = append(m.listen, Listener{Addr: net.JoinHostPort(m.host(), strconv.Itoa(s.HTTPPort)), Kind: "http", Shared: true})
	} else if s.HTTPPort != 0 && s.HTTPPort != m.basePort() {
		httpAddr := net.JoinHostPort(m.host(), strconv.Itoa(s.HTTPPort))
		hl, err := (&net.ListenConfig{}).Listen(ctx, "tcp", httpAddr)
		if err != nil {
			if s.Mode == ModeACME {
				return fail(fmt.Errorf("HTTP-Port %d lässt sich nicht öffnen (für ACME nötig): %w", s.HTTPPort, err))
			}
			m.listen = append(m.listen, Listener{Addr: httpAddr, Kind: "http", Error: err.Error()})
			m.o.Log.Warn("HTTP redirect listener could not be opened", "addr", httpAddr, "error", err)
		} else {
			hsrv := m.newServer(m.plainHandler())
			started = append(started, hsrv)
			go func() {
				if err := hsrv.Serve(hl); err != nil && !errors.Is(err, http.ErrServerClosed) {
					m.o.Log.Error("HTTP listener failed", "addr", httpAddr, "error", err)
				}
			}()
			m.listen = append(m.listen, Listener{Addr: httpAddr, Kind: "http"})
			m.o.Log.Info("listening (HTTP redirect/ACME)", "addr", httpAddr)
		}
	}
	m.extra = started
	if s.Mode == ModeACME {
		lctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		m.stopLoop = cancel
		go m.acmeLoop(lctx)
	}
	return nil
}

func shutdownAll(srvs []*http.Server) {
	if len(srvs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, s := range srvs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Shutdown(ctx); err != nil {
				_ = s.Close()
			}
		}()
	}
	wg.Wait()
}

// Shutdown stops every listener.
func (m *Manager) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	srvs := append([]*http.Server{m.base}, m.extra...)
	m.extra = nil
	if m.stopLoop != nil {
		m.stopLoop()
	}
	m.mu.Unlock()
	var errs []error
	for _, s := range srvs {
		if s == nil {
			continue
		}
		if err := s.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// secureConfig returns the TLS defaults: TLS 1.2 or newer, only AEAD
// cipher suites with forward secrecy for TLS 1.2.
func secureConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		CipherSuites: []uint16{
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
		},
		NextProtos: []string{"h2", "http/1.1"},
	}
}

// exempt paths are served on plain listeners even when redirecting:
// health checks, the agent tunnel (agents may still use http://) and ACME.
func exempt(path string) bool {
	return path == "/healthz" || path == "/readyz" || strings.HasPrefix(path, "/agent/") ||
		strings.HasPrefix(path, "/.well-known/acme-challenge/")
}

const probePrefix = "/.well-known/acme-challenge/con10er-probe-"

// plainHandler serves the plain listeners: probes, ACME challenges, the
// redirect to HTTPS and otherwise the application.
func (m *Manager) plainHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, probePrefix) {
			m.serveProbe(w, r)
			return
		}
		m.mu.Lock()
		s, mgr := m.cur, m.acmeMgr
		m.mu.Unlock()
		if mgr != nil && strings.HasPrefix(r.URL.Path, "/.well-known/acme-challenge/") {
			mgr.serveChallenge(w, r)
			return
		}
		if s.Mode != ModeOff && s.Redirect && !exempt(r.URL.Path) && !forwardedHTTPS(r) {
			host := r.Host
			if h, _, err := net.SplitHostPort(host); err == nil {
				host = h
			}
			if host == "" {
				host = "localhost"
			}
			if strings.Contains(host, ":") {
				host = "[" + host + "]"
			}
			target := "https://" + host
			if s.HTTPSPort != 443 {
				target += ":" + strconv.Itoa(s.HTTPSPort)
			}
			// Same host as requested, only scheme and port change.
			http.Redirect(w, r, target+r.URL.RequestURI(), http.StatusPermanentRedirect) //nolint:gosec // see above
			return
		}
		m.o.Handler.ServeHTTP(w, r)
	})
}

// forwardedHTTPS reports whether a reverse proxy already terminated TLS.
// The header alone does not grant anything; it only avoids redirect loops
// behind proxies.
func forwardedHTTPS(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (m *Manager) tlsHandler(s Settings) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.HSTS {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		m.o.Handler.ServeHTTP(w, r)
	})
}

func (m *Manager) serveProbe(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.URL.Path, probePrefix)
	m.mu.Lock()
	_, ok := m.probes[token]
	m.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte(token)) //nolint:gosec // a token this server generated (checked above), sent as text/plain
}

// ---- custom certificates ----

type certSource struct {
	mu       sync.Mutex
	files    bool
	certFile string
	keyFile  string
	mod      time.Time
	checked  time.Time
	cert     *tls.Certificate
}

func (m *Manager) newCertSource(s Settings) (*certSource, error) {
	src := &certSource{}
	if s.CertSource == SourceFiles {
		src.files, src.certFile, src.keyFile = true, s.CertFile, s.KeyFile
		if err := src.reload(true); err != nil {
			return nil, err
		}
		m.cert = src.cert
		return src, nil
	}
	key, err := m.openKey(s.KeySealed)
	if err != nil {
		return nil, fmt.Errorf("gespeicherter Schlüssel nicht lesbar: %w", err)
	}
	pair, err := tls.X509KeyPair([]byte(s.CertPEM), key)
	if err != nil {
		return nil, fmt.Errorf("gespeichertes Zertifikat ungültig: %w", err)
	}
	src.cert = &pair
	m.cert = &pair
	return src, nil
}

// reload re-reads the files when they changed (checked at most every 10 s).
func (c *certSource) reload(force bool) error {
	if !force && time.Since(c.checked) < 10*time.Second {
		return nil
	}
	c.checked = time.Now()
	fi, err := os.Stat(c.certFile)
	if err != nil {
		return fmt.Errorf("die Zertifikatsdatei: %w", err)
	}
	ki, err := os.Stat(c.keyFile)
	if err != nil {
		return fmt.Errorf("die Schlüsseldatei: %w", err)
	}
	mod := fi.ModTime()
	if ki.ModTime().After(mod) {
		mod = ki.ModTime()
	}
	if !force && mod.Equal(c.mod) && c.cert != nil {
		return nil
	}
	pair, err := tls.LoadX509KeyPair(c.certFile, c.keyFile)
	if err != nil {
		return fmt.Errorf("das Zertifikat oder der Schlüssel ist ungültig: %w", err)
	}
	c.cert, c.mod = &pair, mod
	return nil
}

func (c *certSource) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.files {
		if err := c.reload(false); err != nil && c.cert == nil {
			return nil, err
		}
	}
	return c.cert, nil
}

func leafOf(c *tls.Certificate) *x509.Certificate {
	if c == nil {
		return nil
	}
	if c.Leaf != nil {
		return c.Leaf
	}
	if len(c.Certificate) == 0 {
		return nil
	}
	l, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return nil
	}
	return l
}

// ---- status ----

// CertInfo describes the served certificate.
type CertInfo struct {
	Issuer    string    `json:"issuer"`
	Subject   string    `json:"subject"`
	NotBefore time.Time `json:"notBefore"`
	NotAfter  time.Time `json:"notAfter"`
	SANs      []string  `json:"sans"`
	KeyType   string    `json:"keyType"`
	SHA256    string    `json:"sha256"`
	Serial    string    `json:"serial"`
}

// Status is the current state.
type Status struct {
	Settings     Settings
	ManagedByEnv bool
	Active       bool
	Listeners    []Listener
	Certificate  *CertInfo
	Error        string
	Issuing      bool
}

// Status returns the current state. In ACME mode it loads a cached
// certificate if none was served yet.
func (m *Manager) Status(_ context.Context) Status {
	m.mu.Lock()
	st := Status{Settings: m.cur, ManagedByEnv: m.o.Env != nil, Listeners: append([]Listener(nil), m.listen...),
		Error: m.lastErr, Issuing: m.issuing}
	c := m.cert
	if m.acmeMgr != nil {
		c = m.acmeMgr.current()
	}
	for _, l := range m.listen {
		if l.Kind == "https" && l.Error == "" {
			st.Active = true
		}
	}
	m.mu.Unlock()
	if leaf := leafOf(c); leaf != nil && st.Settings.Mode != ModeOff {
		st.Certificate = certInfo(leaf)
	}
	return st
}

func certInfo(l *x509.Certificate) *CertInfo {
	issuer := l.Issuer.CommonName
	if len(l.Issuer.Organization) > 0 {
		issuer = l.Issuer.Organization[0]
		if l.Issuer.CommonName != "" && l.Issuer.CommonName != issuer {
			issuer += " · " + l.Issuer.CommonName
		}
	}
	sans := append([]string{}, l.DNSNames...)
	for _, ip := range l.IPAddresses {
		sans = append(sans, ip.String())
	}
	sum := sha256.Sum256(l.Raw)
	hexs := strings.ToUpper(hex.EncodeToString(sum[:]))
	var parts []string
	for i := 0; i < len(hexs); i += 2 {
		parts = append(parts, hexs[i:i+2])
	}
	return &CertInfo{Issuer: issuer, Subject: l.Subject.CommonName, NotBefore: l.NotBefore.UTC(), NotAfter: l.NotAfter.UTC(),
		SANs: sans, KeyType: keyType(l), SHA256: strings.Join(parts, ":"), Serial: l.SerialNumber.Text(16)}
}

func keyType(l *x509.Certificate) string {
	switch k := l.PublicKey.(type) {
	case *ecdsa.PublicKey:
		return "ECDSA " + k.Curve.Params().Name
	case *rsa.PublicKey:
		return fmt.Sprintf("RSA %d", k.N.BitLen())
	case ed25519.PublicKey:
		return "Ed25519"
	}
	return l.PublicKeyAlgorithm.String()
}

// ChainPEM returns the served certificate chain (without key).
func (m *Manager) ChainPEM() []byte {
	m.mu.Lock()
	c := m.cert
	if m.acmeMgr != nil {
		c = m.acmeMgr.current()
	}
	m.mu.Unlock()
	if c == nil {
		return nil
	}
	var b strings.Builder
	for _, der := range c.Certificate {
		_ = pem.Encode(&b, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	return []byte(b.String())
}

// CheckPort80 asks every ACME domain over plain HTTP (port 80, as the CA
// does) for a random probe token that only this server answers.
func (m *Manager) CheckPort80(ctx context.Context, domains []string) error {
	if len(domains) == 0 {
		return errors.New("keine Domain angegeben")
	}
	buf := make([]byte, 12)
	_, _ = rand.Read(buf)
	token := hex.EncodeToString(buf)
	m.mu.Lock()
	m.probes[token] = m.o.Now()
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.probes, token)
		m.mu.Unlock()
	}()
	client := m.o.ProbeClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}
	}
	var errs []error
	for _, d := range domains {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+d+probePrefix+token, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: Port 80 nicht erreichbar (%w)", d, unwrapNet(err)))
			continue
		}
		buf := make([]byte, 64)
		n, _ := resp.Body.Read(buf)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(buf[:n]) != token {
			errs = append(errs, fmt.Errorf("%s: Port 80 antwortet, aber nicht dieser Server (HTTP %d)", d, resp.StatusCode))
		}
	}
	return errors.Join(errs...)
}

func unwrapNet(err error) error {
	var oe *net.OpError
	if errors.As(err, &oe) {
		return oe
	}
	return err
}

// Share tells the manager on which ports CON10ER Edge listens (0, 0:
// none). The manager then does not bind its HTTP or HTTPS port when it is
// the same; Edge hands requests for hostnames without a route to
// SharedHandler and SharedTLS instead. A change applies the settings again.
func (m *Manager) Share(httpPort, httpsPort int) {
	m.mu.Lock()
	changed := m.shareHTTP != httpPort || m.shareHTTPS != httpsPort
	m.shareHTTP, m.shareHTTPS = httpPort, httpsPort
	s := m.cur
	m.mu.Unlock()
	if !changed || s.Mode == "" || s.Mode == ModeOff {
		return
	}
	if err := m.apply(context.Background(), s); err != nil {
		m.o.Log.Error("applying TLS settings after a port change of CON10ER Edge", "error", err)
	}
}

// Sharing reports whether the HTTP and HTTPS port of the server's own TLS
// are currently served by CON10ER Edge.
func (m *Manager) Sharing() (httpShared, httpsShared bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cur.Mode == "" || m.cur.Mode == ModeOff {
		return false, false
	}
	return m.cur.HTTPPort != 0 && m.cur.HTTPPort == m.shareHTTP, m.cur.HTTPSPort == m.shareHTTPS
}

// SharedHandler serves plain HTTP requests that CON10ER Edge hands over on
// a shared port (redirect to HTTPS, ACME challenges, the application).
func (m *Manager) SharedHandler() http.Handler { return m.plainHandler() }

// SharedTLS returns the certificate and handler for HTTPS requests that
// CON10ER Edge hands over on a shared port (nil while HTTPS is off).
func (m *Manager) SharedTLS(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	m.mu.Lock()
	cfg := m.tlsCfg
	m.mu.Unlock()
	if cfg == nil || cfg.GetCertificate == nil {
		return nil, errors.New("HTTPS von CON10ER ist aus")
	}
	return cfg.GetCertificate(hello)
}

// SharedTLSHandler serves HTTPS requests handed over on a shared port.
func (m *Manager) SharedTLSHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		s := m.cur
		m.mu.Unlock()
		m.tlsHandler(s).ServeHTTP(w, r)
	})
}

// SetHandler sets the application handler; call it before Start.
func (m *Manager) SetHandler(h http.Handler) { m.o.Handler = h }
