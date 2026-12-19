// Package relay is the CON10ER relay for remote support (cmd/con10er-relay,
// 0.6.0). It only forwards bytes: installations dial in and register a
// grant, support staff of the vendor come in with a token of the shop, and
// the relay passes the browser's requests through the installation's own
// connection. It stores nothing on disk; all state is in memory and gone
// with the connection. It logs events, never payloads or tokens.
//
// Hosts: the relay's own host (Config.Domain, e.g. support.con10er.com)
// takes the installations, the shop's form POST and the shop's list
// requests. Every vendor session gets a host of its own (a random label
// under Config.SessionDomain, or a free host of Config.SessionPool), so that
// the interface of one customer never shares an origin with another's.
// See docs/fernsupport.md.
package relay

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
	"golang.org/x/time/rate"

	"github.com/callmetechie/con10er/internal/supportlink"
)

// Config configures the relay.
type Config struct {
	// Domain is the relay's own host name (also the audience of tokens).
	Domain string
	// Scheme of the public URLs: https (default) or http (development).
	Scheme string
	// Port is appended to public URLs ("" for the default port).
	Port string
	// SessionDomain: session hosts are <random label>.<SessionDomain>
	// (needs a wildcard DNS record and certificate). Default Domain.
	SessionDomain string
	// SessionPool replaces SessionDomain with a fixed list of session hosts
	// (one route and certificate each; a host serves one session at a time).
	SessionPool []string
	// Keys are the shop's public keys.
	Keys supportlink.Keys
	// TrustedProxies may set X-Forwarded-For (e.g. CON10ER Edge).
	TrustedProxies []netip.Prefix
	// MaxInstallations bounds the registered grants (default 1000).
	MaxInstallations int
	// MaxGrant is the longest a grant may last (default 7 days).
	MaxGrant time.Duration
	Logger   *slog.Logger
	// Now replaces the clock (tests).
	Now func() time.Time
}

// CookieName is the session cookie on a session host ("__Host-" over HTTPS).
const CookieName = "c10_relay"

// Relay is the http.Handler of the relay.
type Relay struct {
	cfg Config
	log *slog.Logger

	mu       sync.Mutex
	regs     map[string]*registration // by code
	sessions map[[32]byte]*vendorSess // by SHA-256 of the cookie
	hosts    map[string]*vendorSess   // by session host
	nonces   map[string]*pendingEnter // one-time entries by nonce
	jtis     map[string]time.Time     // used token IDs until their expiry
	pool     map[string]bool          // pool hosts in use
	closed   bool

	installLimit *keyedLimiter // registrations per address
	connectLimit *keyedLimiter // connect attempts per address
	listLimit    *keyedLimiter // shop requests per address
	ipFails      *failures     // failed connects per address
}

type pendingEnter struct {
	s       *vendorSess
	cookie  string
	expires time.Time
}

// registration is one registered grant of an installation.
type registration struct {
	code   string
	info   supportlink.GrantInfo
	ip     string
	at     time.Time
	mux    *yamux.Session
	ctrl   net.Conn
	wmu    sync.Mutex
	w      *supportlink.Writer
	fails  int
	used   bool
	vendor []string // names of connected support people (for the shop)

	pmu     sync.Mutex
	pending map[string]chan supportlink.Message
}

func (g *registration) send(m supportlink.Message) error {
	g.wmu.Lock()
	defer g.wmu.Unlock()
	_ = g.ctrl.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return g.w.Write(m)
}

// vendorSess is one support person's browser session.
type vendorSess struct {
	reg     *registration
	host    string
	cookie  [32]byte
	secret  string // the installation's session secret (HeaderSession)
	email   string
	name    string
	started time.Time
	limiter *rate.Limiter
	log     *slog.Logger
	proxy   *httputil.ReverseProxy
	tr      *http.Transport

	smu     sync.Mutex
	streams map[net.Conn]bool
	ended   bool
}

// New returns a relay.
func New(cfg Config) (*Relay, error) {
	if cfg.Domain == "" {
		return nil, errors.New("relay: Domain is required")
	}
	if len(cfg.Keys) == 0 {
		return nil, errors.New("relay: at least one public key of the shop is required")
	}
	cfg.Domain = strings.ToLower(cfg.Domain)
	if cfg.Scheme == "" {
		cfg.Scheme = "https"
	}
	if cfg.SessionDomain == "" {
		cfg.SessionDomain = cfg.Domain
	}
	cfg.SessionDomain = strings.ToLower(cfg.SessionDomain)
	for i, h := range cfg.SessionPool {
		cfg.SessionPool[i] = strings.ToLower(strings.TrimSpace(h))
	}
	if cfg.MaxInstallations <= 0 {
		cfg.MaxInstallations = 1000
	}
	if cfg.MaxGrant <= 0 {
		cfg.MaxGrant = 7 * 24 * time.Hour
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Relay{cfg: cfg, log: cfg.Logger,
		regs: map[string]*registration{}, sessions: map[[32]byte]*vendorSess{}, hosts: map[string]*vendorSess{},
		nonces: map[string]*pendingEnter{}, jtis: map[string]time.Time{}, pool: map[string]bool{},
		installLimit: newKeyedLimiter(10*time.Second, 6),
		connectLimit: newKeyedLimiter(6*time.Second, 10),
		listLimit:    newKeyedLimiter(time.Second, 30),
		ipFails:      newFailures(10, 15*time.Minute),
	}, nil
}

// Run cleans up expired state until ctx ends, then closes every connection.
func (r *Relay) Run(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			r.Close()
			return
		case <-t.C:
			r.sweep()
		}
	}
}

// Close drops every registration.
func (r *Relay) Close() {
	r.mu.Lock()
	r.closed = true
	regs := make([]*registration, 0, len(r.regs))
	for _, g := range r.regs {
		regs = append(regs, g)
	}
	r.mu.Unlock()
	for _, g := range regs {
		_ = g.mux.Close()
	}
}

func (r *Relay) sweep() {
	now := r.cfg.Now()
	var expired []*registration
	r.mu.Lock()
	for jti, exp := range r.jtis {
		if now.After(exp.Add(supportlink.ClockSkew)) {
			delete(r.jtis, jti)
		}
	}
	for n, p := range r.nonces {
		if now.After(p.expires) {
			delete(r.nonces, n)
		}
	}
	for _, g := range r.regs {
		if now.After(g.info.ExpiresAt.Add(supportlink.ClockSkew)) {
			expired = append(expired, g)
		}
	}
	r.mu.Unlock()
	for _, g := range expired {
		r.log.Info("grant expired", "code", codeHint(g.code))
		_ = g.mux.Close()
	}
	r.installLimit.gc(now)
	r.connectLimit.gc(now)
	r.listLimit.gc(now)
	r.ipFails.gc(now)
}

// Stats are counters for the health endpoint.
type Stats struct {
	Installations int `json:"installations"`
	Sessions      int `json:"sessions"`
}

// Stats returns the current counters.
func (r *Relay) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return Stats{Installations: len(r.regs), Sessions: len(r.sessions)}
}

func hostOnly(h string) string {
	h = strings.ToLower(h)
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return h
}

func (r *Relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	host := hostOnly(req.Host)
	if host == r.cfg.Domain {
		r.serveControl(w, req)
		return
	}
	if r.isSessionHost(host) {
		r.serveSession(w, req, host)
		return
	}
	http.NotFound(w, req)
}

func (r *Relay) isSessionHost(host string) bool {
	if len(r.cfg.SessionPool) > 0 {
		return slices.Contains(r.cfg.SessionPool, host)
	}
	label, ok := strings.CutSuffix(host, "."+r.cfg.SessionDomain)
	return ok && len(label) == 26 && !strings.Contains(label, ".")
}

func (r *Relay) serveControl(w http.ResponseWriter, req *http.Request) {
	baseHeaders(w)
	switch {
	case req.URL.Path == "/healthz" && req.Method == http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "protocol": supportlink.ProtocolVersion})
	case req.URL.Path == supportlink.InstallPath && req.Method == http.MethodGet:
		r.handleInstall(w, req)
	case req.URL.Path == supportlink.VendorConnectPath && req.Method == http.MethodPost:
		r.handleConnect(w, req)
	case req.URL.Path == supportlink.GrantsPath && req.Method == http.MethodGet:
		r.handleGrants(w, req)
	default:
		http.NotFound(w, req)
	}
}

func baseHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "DENY")
}

// clientIP returns the address of the client, honouring X-Forwarded-For only from trusted proxies.
func (r *Relay) clientIP(req *http.Request) string {
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		host = req.RemoteAddr
	}
	if !r.trusted(host) {
		return host
	}
	parts := strings.Split(req.Header.Get("X-Forwarded-For"), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		ip := strings.TrimSpace(parts[i])
		if ip == "" {
			continue
		}
		if !r.trusted(ip) {
			if a, err := netip.ParseAddr(ip); err == nil {
				return a.String()
			}
			return host
		}
		host = ip
	}
	return host
}

func (r *Relay) trusted(ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, p := range r.cfg.TrustedProxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func (r *Relay) publicURL(host, path string) string {
	if r.cfg.Port != "" {
		host += ":" + r.cfg.Port
	}
	return r.cfg.Scheme + "://" + host + path
}

func codeHint(code string) string {
	if len(code) < 2 {
		return "?"
	}
	return "…" + code[len(code)-2:]
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
}

// ---- installations ----

func yamuxConfig() *yamux.Config {
	c := yamux.DefaultConfig()
	c.KeepAliveInterval = 20 * time.Second
	c.ConnectionWriteTimeout = 30 * time.Second
	c.LogOutput = io.Discard
	c.AcceptBacklog = 64
	return c
}

// YamuxConfig is the multiplexer configuration both ends use.
func YamuxConfig() *yamux.Config { return yamuxConfig() }

func validGrant(g supportlink.GrantInfo, now time.Time, maxGrant time.Duration) error {
	short := func(s string, n int) bool { return len(s) <= n }
	switch {
	case g.InstallationID == "" || !short(g.InstallationID, 128), !short(g.Name, 253), !short(g.Edition, 32),
		!short(g.Plan, 80), !short(g.Version, 40), !short(g.GrantedBy, 120), !short(g.Vendor, 120):
		return errors.New("grant fields invalid")
	case g.Mode != "read" && g.Mode != "write":
		return errors.New("mode must be read or write")
	case len(g.Tenants) == 0 || len(g.Tenants) > 50:
		return errors.New("tenants invalid")
	case !g.ExpiresAt.After(now), g.ExpiresAt.After(now.Add(maxGrant + time.Minute)):
		return errors.New("expiry out of range")
	}
	for _, t := range g.Tenants {
		if t == "" || len(t) > 120 {
			return errors.New("tenants invalid")
		}
	}
	return nil
}

func (r *Relay) handleInstall(w http.ResponseWriter, req *http.Request) {
	ip := r.clientIP(req)
	if !r.installLimit.allow(ip, r.cfg.Now()) {
		http.Error(w, "too many registrations", http.StatusTooManyRequests)
		return
	}
	if req.Header.Get(supportlink.HeaderProtocol) != fmt.Sprint(supportlink.ProtocolVersion) {
		http.Error(w, "unsupported protocol version", http.StatusUpgradeRequired)
		return
	}
	r.mu.Lock()
	full := len(r.regs) >= r.cfg.MaxInstallations || r.closed
	r.mu.Unlock()
	if full {
		http.Error(w, "relay is full", http.StatusServiceUnavailable)
		return
	}
	// Installations are not browsers: they send no Origin.
	ws, err := websocket.Accept(w, req, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	ws.SetReadLimit(4 << 20)
	nc := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	mux, err := yamux.Server(nc, yamuxConfig())
	if err != nil {
		_ = nc.Close()
		return
	}
	defer func() { _ = mux.Close() }()
	ctrl, err := acceptTimeout(mux, 15*time.Second)
	if err != nil {
		return
	}
	_ = ctrl.SetReadDeadline(time.Now().Add(15 * time.Second))
	rd := supportlink.NewReader(ctrl)
	hello, err := rd.Read()
	if err != nil {
		return
	}
	_ = ctrl.SetReadDeadline(time.Time{})
	g := &registration{ip: ip, at: r.cfg.Now(), mux: mux, ctrl: ctrl, w: supportlink.NewWriter(ctrl),
		pending: map[string]chan supportlink.Message{}}
	if hello.Type != supportlink.MsgHello || hello.Protocol != supportlink.ProtocolVersion || hello.Grant == nil {
		_ = g.send(supportlink.Message{Type: supportlink.MsgError, Error: "hello expected"})
		return
	}
	if err := validGrant(*hello.Grant, r.cfg.Now(), r.cfg.MaxGrant); err != nil {
		_ = g.send(supportlink.Message{Type: supportlink.MsgError, Error: err.Error()})
		return
	}
	g.info = *hello.Grant
	if err := r.register(g); err != nil {
		_ = g.send(supportlink.Message{Type: supportlink.MsgError, Error: err.Error()})
		return
	}
	defer r.unregister(g)
	r.log.Info("installation registered", "code", codeHint(g.code), "installation", g.info.InstallationID, "ip", ip,
		"mode", g.info.Mode, "expires", g.info.ExpiresAt)
	if err := g.send(supportlink.Message{Type: supportlink.MsgRegistered, Code: g.code}); err != nil {
		return
	}
	for {
		m, err := rd.Read()
		if err != nil {
			return
		}
		switch m.Type {
		case supportlink.MsgVendorAccept, supportlink.MsgVendorReject:
			g.pmu.Lock()
			ch := g.pending[m.ID]
			delete(g.pending, m.ID)
			g.pmu.Unlock()
			if ch != nil {
				ch <- m
			}
		case supportlink.MsgVendorEnd:
			r.endSessionBySecret(g, m.Session, m.Reason)
		case supportlink.MsgGrantUpdate:
			if m.Grant != nil && validGrant(*m.Grant, r.cfg.Now(), r.cfg.MaxGrant) == nil && m.Grant.InstallationID == g.info.InstallationID {
				r.mu.Lock()
				g.info = *m.Grant
				r.mu.Unlock()
			}
		}
	}
}

func acceptTimeout(mux *yamux.Session, d time.Duration) (net.Conn, error) {
	type res struct {
		c   net.Conn
		err error
	}
	ch := make(chan res, 1)
	go func() {
		c, err := mux.Accept()
		ch <- res{c, err}
	}()
	select {
	case x := <-ch:
		return x.c, x.err
	case <-time.After(d):
		_ = mux.Close()
		return nil, errors.New("no control stream")
	}
}

func (r *Relay) register(g *registration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || len(r.regs) >= r.cfg.MaxInstallations {
		return errors.New("relay is full")
	}
	for range 20 {
		code, err := supportlink.NewCode()
		if err != nil {
			return err
		}
		if r.regs[code] == nil {
			g.code = code
			r.regs[code] = g
			return nil
		}
	}
	return errors.New("no free code")
}

func (r *Relay) unregister(g *registration) {
	r.mu.Lock()
	if r.regs[g.code] == g {
		delete(r.regs, g.code)
	}
	var drop []*vendorSess
	for _, s := range r.sessions {
		if s.reg == g {
			drop = append(drop, s)
		}
	}
	for _, s := range drop {
		r.dropLocked(s)
	}
	r.mu.Unlock()
	for _, s := range drop {
		s.close()
	}
	g.pmu.Lock()
	for id, ch := range g.pending {
		close(ch)
		delete(g.pending, id)
	}
	g.pmu.Unlock()
	r.log.Info("installation gone", "code", codeHint(g.code), "installation", g.info.InstallationID)
}

func (r *Relay) dropLocked(s *vendorSess) {
	delete(r.sessions, s.cookie)
	if r.hosts[s.host] == s {
		delete(r.hosts, s.host)
		delete(r.pool, s.host)
	}
	for n, p := range r.nonces {
		if p.s == s {
			delete(r.nonces, n)
		}
	}
}

func (r *Relay) endSessionBySecret(g *registration, secret, reason string) {
	r.mu.Lock()
	var hit *vendorSess
	for _, s := range r.sessions {
		if s.reg == g && subtle.ConstantTimeCompare([]byte(s.secret), []byte(secret)) == 1 {
			hit = s
			break
		}
	}
	if hit != nil {
		r.dropLocked(hit)
	}
	r.mu.Unlock()
	if hit != nil {
		hit.close()
		r.log.Info("vendor session ended", "code", codeHint(g.code), "vendor", hit.email, "reason", reason)
	}
}

// ---- vendors ----

// errorPage is the small page the relay shows a support person.
var errorPage = template.Must(template.New("e").Parse(`<!doctype html><html lang="de"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1"><title>CON10ER Fernsupport</title></head>
<body><main><h1>CON10ER Fernsupport</h1><p>{{.De}}</p><p lang="en">{{.En}}</p></main></body></html>`))

func (r *Relay) fail(w http.ResponseWriter, status int, de, en string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	w.WriteHeader(status)
	_ = errorPage.Execute(w, map[string]string{"De": de, "En": en})
}

// useJTI remembers a token ID until its expiry; false when it was used before.
func (r *Relay) useJTI(jti string, exp time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.jtis[jti]; ok {
		return false
	}
	r.jtis[jti] = exp
	return true
}

func (r *Relay) handleConnect(w http.ResponseWriter, req *http.Request) {
	now := r.cfg.Now()
	ip := r.clientIP(req)
	if !r.connectLimit.allow(ip, now) || r.ipFails.blocked(ip, now) {
		r.fail(w, http.StatusTooManyRequests, "Zu viele Versuche. Bitte warte ein paar Minuten.", "Too many attempts. Please wait a few minutes.")
		return
	}
	req.Body = http.MaxBytesReader(w, req.Body, 16<<10)
	if err := req.ParseForm(); err != nil {
		r.fail(w, http.StatusBadRequest, "Ungültige Anfrage.", "Invalid request.")
		return
	}
	c, err := supportlink.Verify(req.PostForm.Get("token"), r.cfg.Keys, r.cfg.Domain, supportlink.ScopeConnect, now)
	if err != nil {
		r.ipFails.add(ip, now)
		r.log.Warn("vendor token refused", "ip", ip, "error", err)
		r.fail(w, http.StatusForbidden, "Die Anmeldung über den Shop ist ungültig oder abgelaufen. Starte die Verbindung im Shop neu.",
			"The sign-in through the shop is invalid or has expired. Start the connection in the shop again.")
		return
	}
	if !r.useJTI(c.Jti, time.Unix(c.Exp, 0)) {
		r.ipFails.add(ip, now)
		r.log.Warn("vendor token replayed", "ip", ip, "vendor", c.Sub)
		r.fail(w, http.StatusForbidden, "Diese Anmeldung wurde schon benutzt. Starte die Verbindung im Shop neu.",
			"This sign-in was already used. Start the connection in the shop again.")
		return
	}
	r.mu.Lock()
	g := r.regs[c.Code]
	locked := g != nil && g.fails >= 5
	r.mu.Unlock()
	if g == nil || locked {
		r.ipFails.add(ip, now)
		r.log.Warn("vendor connect: no grant", "ip", ip, "vendor", c.Sub, "code", codeHint(c.Code), "locked", locked)
		r.fail(w, http.StatusNotFound, "Zu diesem Code gibt es gerade keine Freigabe.", "There is no active grant for this code.")
		return
	}
	host, err := r.allocHost()
	if err != nil {
		r.fail(w, http.StatusServiceUnavailable, "Gerade ist kein Platz für eine weitere Sitzung frei.", "No room for another session right now.")
		return
	}
	// The assist token (0.8.0, optional) goes to the installation unchanged: it verifies it itself.
	assist := req.PostForm.Get(supportlink.FormAssist)
	if len(assist) > supportlink.MaxTokenSize {
		assist = ""
	}
	reply, err := r.ask(g, supportlink.Message{Type: supportlink.MsgVendorConnect, Token: req.PostForm.Get("token"),
		Assist: assist, Origin: r.publicURL(host, ""), IP: ip})
	if err != nil || reply.Type != supportlink.MsgVendorAccept || reply.Session == "" {
		r.releaseHost(host)
		r.mu.Lock()
		g.fails++
		r.mu.Unlock()
		msg := "die Installation hat die Verbindung abgelehnt"
		if err == nil && reply.Error != "" {
			msg = reply.Error
		}
		r.log.Warn("vendor connect refused by installation", "ip", ip, "vendor", c.Sub, "code", codeHint(c.Code), "reason", reply.Reason)
		r.fail(w, http.StatusForbidden, "Die Verbindung wurde abgelehnt: "+msg, "The connection was refused.")
		return
	}
	s := &vendorSess{reg: g, host: host, secret: reply.Session, email: c.Sub, name: c.Name, started: now,
		limiter: rate.NewLimiter(100, 600), streams: map[net.Conn]bool{}, log: r.log}
	s.setupProxy()
	cookie := randomToken(32)
	nonce := randomToken(24)
	r.mu.Lock()
	if r.regs[g.code] != g {
		r.mu.Unlock()
		r.releaseHost(host)
		r.fail(w, http.StatusGone, "Die Freigabe ist gerade beendet worden.", "The grant has just ended.")
		return
	}
	s.cookie = sha256.Sum256([]byte(cookie))
	r.sessions[s.cookie] = s
	r.hosts[host] = s
	r.nonces[nonce] = &pendingEnter{s: s, cookie: cookie, expires: now.Add(time.Minute)}
	g.used = true
	if !slices.Contains(g.vendor, c.Name) {
		g.vendor = append(g.vendor, c.Name)
	}
	r.mu.Unlock()
	r.log.Info("vendor connected", "code", codeHint(g.code), "installation", g.info.InstallationID, "vendor", c.Sub, "ip", ip)
	http.Redirect(w, req, r.publicURL(host, supportlink.EnterPath+"?n="+nonce), http.StatusSeeOther)
}

// ask sends a request to the installation and waits for its answer.
func (r *Relay) ask(g *registration, m supportlink.Message) (supportlink.Message, error) {
	m.ID = randomToken(12)
	ch := make(chan supportlink.Message, 1)
	g.pmu.Lock()
	g.pending[m.ID] = ch
	g.pmu.Unlock()
	if err := g.send(m); err != nil {
		g.pmu.Lock()
		delete(g.pending, m.ID)
		g.pmu.Unlock()
		return supportlink.Message{}, err
	}
	select {
	case reply, ok := <-ch:
		if !ok {
			return supportlink.Message{}, errors.New("installation gone")
		}
		return reply, nil
	case <-time.After(20 * time.Second):
		g.pmu.Lock()
		delete(g.pending, m.ID)
		g.pmu.Unlock()
		return supportlink.Message{}, errors.New("installation did not answer")
	}
}

func (r *Relay) allocHost() (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.cfg.SessionPool) == 0 {
		return randomToken(16) + "." + r.cfg.SessionDomain, nil
	}
	for _, h := range r.cfg.SessionPool {
		if !r.pool[h] {
			r.pool[h] = true
			return h, nil
		}
	}
	return "", errors.New("pool exhausted")
}

func (r *Relay) releaseHost(h string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.hosts[h] == nil {
		delete(r.pool, h)
	}
}

// ---- the shop ----

// GrantView is one grant as the shop sees it.
type GrantView struct {
	Code string `json:"code,omitempty"` // only when looked up by code
	supportlink.GrantInfo
	RegisteredAt time.Time `json:"registeredAt"`
	// Status: unused (nobody connected yet), connected or idle.
	Status    string   `json:"status"`
	Connected []string `json:"connected"`
}

func (r *Relay) handleGrants(w http.ResponseWriter, req *http.Request) {
	now := r.cfg.Now()
	ip := r.clientIP(req)
	if !r.listLimit.allow(ip, now) {
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	raw, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	c, err := supportlink.Verify(strings.TrimSpace(raw), r.cfg.Keys, r.cfg.Domain, supportlink.ScopeList, now)
	if !ok || err != nil || !r.useJTI(c.Jti, time.Unix(c.Exp, 0)) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="con10er-relay"`)
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}
	var want string
	if q := req.URL.Query().Get("code"); q != "" {
		if want, ok = supportlink.NormalizeCode(q); !ok {
			http.Error(w, "invalid code", http.StatusBadRequest)
			return
		}
	}
	r.mu.Lock()
	out := []GrantView{}
	for code, g := range r.regs {
		if want != "" && code != want {
			continue
		}
		v := GrantView{GrantInfo: g.info, RegisteredAt: g.at, Status: "unused", Connected: []string{}}
		if want != "" {
			v.Code = code
		}
		for _, s := range r.sessions {
			if s.reg == g {
				v.Connected = append(v.Connected, s.name)
			}
		}
		switch {
		case len(v.Connected) > 0:
			v.Status = "connected"
		case g.used:
			v.Status = "idle"
		}
		out = append(out, v)
	}
	r.mu.Unlock()
	slices.SortFunc(out, func(a, b GrantView) int { return a.ExpiresAt.Compare(b.ExpiresAt) })
	r.log.Info("shop listed grants", "vendor", c.Sub, "code", codeHint(want), "count", len(out))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"grants": out})
}
