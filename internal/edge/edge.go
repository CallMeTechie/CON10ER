package edge

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ErrOffline is wrapped by dialers when the host of a target cannot be
// reached (agent not connected).
var ErrOffline = errors.New("host not reachable")

// Dialer connects to the target of a route.
type Dialer interface {
	DialTarget(ctx context.Context, t Target) (net.Conn, error)
}

// Access is one entry of the access log.
type Access struct {
	At       time.Time
	RouteID  string
	TenantID string
	Host     string
	Method   string
	Path     string
	Status   int
	Duration time.Duration
	Bytes    int64
	ClientIP string
	LocalIP  string
	// Note says why Edge answered itself: auth, ip_denied, rate_limited,
	// offline, no_route.
	Note string
}

// Options configures the Edge server.
type Options struct {
	// HTTPAddr and HTTPSAddr are the ports of Edge (":80", ":443" or
	// host:port to bind one server address only).
	HTTPAddr  string
	HTTPSAddr string
	// ServerAddrs returns the addresses of the server to bind when tenants
	// have own addresses (a wildcard listener would take theirs, too). Nil
	// or empty: the wildcard address. Tenant addresses are left out.
	ServerAddrs func() []netip.Addr
	Dialer      Dialer
	// UI serves routes to the web interface of CON10ER (in-process).
	UI   http.Handler
	Auth Authenticator
	// Certs and HTTP01 obtain the certificates (nil: no TLS).
	Certs  *CertManager
	HTTP01 *HTTP01
	// CookieKey signs route sessions (random when empty).
	CookieKey []byte
	// ProbeID is answered on /.con10er-edge/probe so that checks know they
	// reached this Edge.
	ProbeID string
	// Fallback serves plain HTTP for hostnames without a route that are a
	// name of CON10ER itself (SetNames), e.g. the redirect and ACME challenge
	// of the server's own TLS when it shares the port. Every other hostname,
	// and all of them without a Fallback, get the neutral page.
	Fallback http.Handler
	// FallbackTLS and FallbackHTTPS serve HTTPS for hostnames without a
	// route (the server's own certificate when it shares the port). They
	// return nil / are skipped when not sharing.
	FallbackTLS   func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	FallbackHTTPS http.Handler
	// AccessLog receives the access log (nil: none).
	AccessLog func(Access)
	Log       *slog.Logger
	// ReservedPorts cannot be TCP entry ports (the server's own ports).
	ReservedPorts []int
}

// ListenerState is one listener of Edge.
type ListenerState struct {
	Addr  string `json:"addr"`
	Kind  string `json:"kind"` // http, https, tcp
	Group string `json:"group"`
	Error string `json:"error,omitempty"`
}

// Status is what Edge currently serves.
type Status struct {
	Running   bool
	Routes    int
	Listeners []ListenerState
	Problems  map[string]string
}

type lkey struct {
	addr string
	kind string
}

type listener struct {
	ln    net.Listener
	srv   *http.Server
	group string
	port  int
	err   string
}

// Server is a running Edge.
type Server struct {
	o     Options
	log   *slog.Logger
	table atomic.Pointer[Table]
	cfg   atomic.Pointer[Config]
	names atomic.Pointer[Names]
	// shared are the addresses many visitors share, see shared.go.
	shared sharedAddrs
	login  *login
	limit  *limiter
	tr     *http.Transport
	httpP  int
	tlsP   int

	mu        sync.Mutex
	listeners map[lkey]*listener
	running   bool
}

// New returns a stopped Edge; Apply starts it.
func New(o Options) *Server {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.HTTPAddr == "" {
		o.HTTPAddr = ":80"
	}
	if o.HTTPSAddr == "" {
		o.HTTPSAddr = ":443"
	}
	s := &Server{o: o, log: o.Log, login: newLogin(o.CookieKey, o.Auth), limit: newLimiter(), listeners: map[lkey]*listener{}}
	s.httpP, s.tlsP = portOf(o.HTTPAddr), portOf(o.HTTPSAddr)
	s.table.Store(Compile(Config{}, nil))
	s.cfg.Store(&Config{})
	s.tr = &http.Transport{
		DialContext:           s.dialForRequest,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 5 * time.Minute,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // backend HTTPS: certificate not checked (route option)
		ForceAttemptHTTP2:     false,
	}
	return s
}

func portOf(addr string) int {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

func hostOf(addr string) string {
	h, _, _ := net.SplitHostPort(addr)
	return h
}

// Ports returns the HTTP and HTTPS ports.
func (s *Server) Ports() (httpPort, httpsPort int) { return s.httpP, s.tlsP }

// Table returns the routing table in use.
func (s *Server) Table() *Table { return s.table.Load() }

// IssueGrant creates the one-time code that ends a sign-in through
// CON10ER: the browser brings it to /.con10er-edge/sso on host.
func (s *Server) IssueGrant(host, user, returnPath string) string {
	return s.login.issueGrant(strings.ToLower(host), user, returnPath)
}

// SSOPath is the path on the route's hostname that redeems a grant.
const SSOPath = pathSSO

// Apply compiles cfg and brings the listeners in line.
func (s *Server) Apply(ctx context.Context, cfg Config) Status {
	reserved := append([]int{s.httpP, s.tlsP}, s.o.ReservedPorts...)
	t := Compile(cfg, reserved)
	s.cfg.Store(&cfg)
	s.table.Store(t)
	if s.o.Certs != nil {
		s.o.Certs.SetHosts(ctx, t.Hosts)
	}
	s.mu.Lock()
	s.running = true
	s.mu.Unlock()
	s.syncListeners(t)
	return s.Status()
}

// desired returns the listeners the table needs.
func (s *Server) desired(t *Table) map[lkey]*listener {
	out := map[lkey]*listener{}
	tenants := t.TenantAddrs()
	var tenantAddrs []netip.Addr
	for _, as := range tenants {
		tenantAddrs = append(tenantAddrs, as...)
	}
	serverAddrs := func(base string) []string {
		if h := hostOf(base); h != "" {
			return []string{h}
		}
		if len(tenantAddrs) == 0 || s.o.ServerAddrs == nil {
			return []string{""}
		}
		var hs []string
		for _, a := range s.o.ServerAddrs() {
			if !slices.Contains(tenantAddrs, a.Unmap()) {
				hs = append(hs, a.Unmap().String())
			}
		}
		if len(hs) == 0 {
			return []string{""}
		}
		return hs
	}
	add := func(group, host string, port int, kind string) {
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		out[lkey{addr, kind}] = &listener{group: group, port: port}
	}
	for _, kind := range []string{"http", "https"} {
		base, port := s.o.HTTPAddr, s.httpP
		if kind == "https" {
			base, port = s.o.HTTPSAddr, s.tlsP
			if s.o.Certs == nil {
				continue
			}
		}
		for _, h := range serverAddrs(base) {
			add(ServerGroup, h, port, kind)
		}
		for g, as := range tenants {
			for _, a := range as {
				add(g, a.String(), port, kind)
			}
		}
	}
	for g, ports := range t.TCPPorts() {
		for _, p := range ports {
			if g == ServerGroup {
				for _, h := range serverAddrs(s.o.HTTPAddr) {
					add(g, h, p, "tcp")
				}
				continue
			}
			for _, a := range tenants[g] {
				add(g, a.String(), p, "tcp")
			}
		}
	}
	return out
}

func (s *Server) syncListeners(t *Table) {
	want := s.desired(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, l := range s.listeners {
		if _, ok := want[k]; ok && l.err == "" {
			continue
		}
		s.closeListener(l)
		delete(s.listeners, k)
	}
	for k, l := range want {
		if _, ok := s.listeners[k]; ok {
			continue
		}
		s.listeners[k] = l
		ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", k.addr)
		if err != nil {
			l.err = explainListen(err)
			s.log.Warn("edge listener", "addr", k.addr, "kind", k.kind, "error", err)
			continue
		}
		l.ln = ln
		switch k.kind {
		case "http":
			l.srv = s.newHTTPServer(http.HandlerFunc(s.serveHTTP))
			go func() { _ = l.srv.Serve(ln) }()
		case "https":
			l.srv = s.newHTTPServer(http.HandlerFunc(s.serveHTTPS))
			tc := &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: s.getCertificate, NextProtos: []string{"h2", "http/1.1"}}
			l.srv.TLSConfig = tc
			go func() { _ = l.srv.Serve(tls.NewListener(ln, tc)) }()
		case "tcp":
			go s.acceptTCP(ln, l.port)
		}
		s.log.Info("edge listening", "addr", k.addr, "kind", k.kind)
	}
}

func explainListen(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "address already in use"):
		return "Port belegt (läuft schon ein anderer Webserver oder Proxy?)"
	case strings.Contains(msg, "permission denied"):
		return "Keine Berechtigung für Ports unter 1024 (Capability NET_BIND_SERVICE fehlt)"
	case strings.Contains(msg, "cannot assign requested address"):
		return "Die Adresse liegt an keinem Interface des Servers"
	case strings.Contains(msg, "address family not supported"):
		return "IPv6 ist auf dem Server nicht verfügbar"
	}
	return msg
}

func (s *Server) newHTTPServer(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 120 * time.Second,
		ErrorLog: slog.NewLogLogger(s.log.Handler(), slog.LevelDebug)}
}

func (s *Server) closeListener(l *listener) {
	if l.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = l.srv.Shutdown(ctx)
		cancel()
	}
	if l.ln != nil {
		_ = l.ln.Close()
	}
}

// Stop closes all listeners.
func (s *Server) Stop() {
	s.mu.Lock()
	for k, l := range s.listeners {
		s.closeListener(l)
		delete(s.listeners, k)
	}
	s.running = false
	s.mu.Unlock()
	s.table.Store(Compile(Config{}, nil))
	s.tr.CloseIdleConnections()
}

// Status reports what Edge serves.
func (s *Server) Status() Status {
	t := s.table.Load()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{Running: s.running, Routes: t.Count(), Problems: t.Problems}
	for k, l := range s.listeners {
		st.Listeners = append(st.Listeners, ListenerState{Addr: k.addr, Kind: k.kind, Group: l.group, Error: l.err})
	}
	sort.Slice(st.Listeners, func(i, j int) bool {
		if st.Listeners[i].Kind != st.Listeners[j].Kind {
			return st.Listeners[i].Kind < st.Listeners[j].Kind
		}
		return st.Listeners[i].Addr < st.Listeners[j].Addr
	})
	return st
}

// ---- HTTP ----

func localAddr(r *http.Request) netip.Addr {
	if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		if ap, err := netip.ParseAddrPort(a.String()); err == nil {
			return ap.Addr().Unmap()
		}
	}
	return netip.Addr{}
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func hostOnly(h string) string {
	if x, _, err := net.SplitHostPort(h); err == nil {
		h = x
	}
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

// recorder captures status and size for the access log.
type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *recorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request)  { s.serve(w, r, false) }
func (s *Server) serveHTTPS(w http.ResponseWriter, r *http.Request) { s.serve(w, r, true) }

type ctxKey int

const (
	ctxTarget ctxKey = iota
	ctxNote
)

func (s *Server) serve(w http.ResponseWriter, r *http.Request, secure bool) {
	start := time.Now()
	if !secure && s.o.HTTP01 != nil && s.o.HTTP01.Serve(w, r) {
		return
	}
	if r.URL.Path == pathProbe {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"edge": "con10er", "id": s.o.ProbeID})
		return
	}
	if s.shared.is(clientIP(r)) && r.UserAgent() != uptimeAgent && !strings.HasPrefix(r.URL.Path, "/.well-known/acme-challenge/") {
		s.shared.seen()
	}
	t := s.table.Load()
	local := localAddr(r)
	host := hostOnly(r.Host)
	rec := &recorder{ResponseWriter: w}
	note := ""
	rt := t.HTTP(local, host, r.URL.Path)
	defer func() {
		if s.o.AccessLog == nil || rt == nil && note == "" {
			return
		}
		a := Access{At: start, Host: host, Method: r.Method, Path: r.URL.Path, Status: rec.status, Duration: time.Since(start),
			Bytes: rec.bytes, ClientIP: clientIP(r), LocalIP: local.String(), Note: note}
		if rt != nil {
			a.RouteID, a.TenantID = rt.ID, rt.TenantID
		}
		if n, ok := r.Context().Value(ctxNote).(*string); ok && *n != "" {
			a.Note = *n
		}
		s.o.AccessLog(a)
	}()
	if rt == nil {
		if !t.HasHost(local, host) {
			if s.serveUnknown(w, r, host, secure) {
				return
			}
			note = "no_route"
			NothingHere(rec, r)
			return
		}
		note = "no_route"
		writePage(rec, http.StatusNotFound, "Keine Route", "Für "+host+" gibt es hier keine Route.")
		return
	}
	cfg := s.cfg.Load()
	if !secure && rt.TLS && rt.RedirectHTTPS && rt.RedirectTo == "" && !strings.HasPrefix(r.URL.Path, pathPrefix) {
		target := "https://" + bracket(host)
		if s.tlsP != 443 {
			target += ":" + strconv.Itoa(s.tlsP)
		}
		// Same host as requested (it has a route), only scheme and port change.
		http.Redirect(rec, r, target+r.URL.RequestURI(), http.StatusPermanentRedirect) //nolint:gosec // see above
		return
	}
	if rt.RedirectTo != "" && !strings.HasPrefix(r.URL.Path, pathPrefix) {
		// Alias of a route that sends visitors to its main hostname.
		target := "http://" + bracket(rt.RedirectTo)
		if rt.TLS {
			target = "https://" + bracket(rt.RedirectTo)
			if s.tlsP != 443 {
				target += ":" + strconv.Itoa(s.tlsP)
			}
		} else if s.httpP != 80 {
			target += ":" + strconv.Itoa(s.httpP)
		}
		note = "alias_redirect"
		http.Redirect(rec, r, target+r.URL.RequestURI(), http.StatusMovedPermanently) //nolint:gosec // fixed hostname of the route
		return
	}
	if secure && rt.HSTS {
		age := cfg.HSTSMaxAge
		if age <= 0 {
			age = 15552000
		}
		rec.Header().Set("Strict-Transport-Security", "max-age="+strconv.Itoa(age))
	}
	ip := clientIP(r)
	if len(rt.IPAllow) > 0 && !allowedIP(ip, rt.IPAllow) {
		note = "ip_denied"
		writePage(rec, http.StatusForbidden, "Kein Zugriff", "Deine Adresse ist für diese Route nicht freigegeben.")
		return
	}
	if rt.RateLimit > 0 && !staticAsset(r) && !s.allowRate(rt, r, ip) {
		note = "rate_limited"
		rec.Header().Set("Retry-After", "60")
		writePage(rec, http.StatusTooManyRequests, "Zu viele Anfragen", "Bitte warte einen Moment.")
		return
	}
	if rt.Off {
		note = "off"
		writePage(rec, http.StatusServiceUnavailable, "Gerade nicht verfügbar", "Diese Seite ist im Moment nicht verfügbar. Bitte versuche es später noch einmal.")
		return
	}
	if rt.Upkeep {
		note = "upkeep"
		rec.Header().Set("Retry-After", "60")
		writePage(rec, http.StatusServiceUnavailable, "Wartung läuft", "Gleich wieder da. Bitte lade die Seite in ein paar Minuten neu.")
		return
	}
	lookup := func(p string) *Route { return t.HTTP(local, host, p) }
	if strings.HasPrefix(r.URL.Path, pathPrefix) && s.login.serveLogin(rec, r, lookup, cfg.SessionHours) {
		return
	}
	if _, ok := s.login.check(rec, r, rt); !ok {
		note = "auth"
		return
	}
	if rt.MaxBodyBytes > 0 {
		if r.ContentLength > rt.MaxBodyBytes {
			writePage(rec, http.StatusRequestEntityTooLarge, "Zu groß", "Die Anfrage ist größer als für diese Route erlaubt.")
			return
		}
		r.Body = http.MaxBytesReader(rec, r.Body, rt.MaxBodyBytes)
	}
	out := r
	if rt.StripPrefix && rt.PathPrefix != "" {
		out = r.Clone(r.Context())
		out.URL.Path = StripPath(rt.PathPrefix, r.URL.Path)
		out.URL.RawPath = ""
	}
	if rt.Target.Kind == TargetUI {
		if s.o.UI == nil {
			writePage(rec, http.StatusBadGateway, "Nicht erreichbar", "Die Oberfläche ist nicht verfügbar.")
			return
		}
		s.o.UI.ServeHTTP(rec, out)
		return
	}
	var n string
	ctx := context.WithValue(context.WithValue(out.Context(), ctxTarget, rt.Target), ctxNote, &n)
	s.proxy(rt).ServeHTTP(rec, out.WithContext(ctx))
	note = n
}

func bracket(h string) string {
	if strings.Contains(h, ":") {
		return "[" + h + "]"
	}
	return h
}

func allowedIP(ip string, allow []netip.Prefix) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, p := range allow {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func writePage(w http.ResponseWriter, status int, title, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="de"><head><meta charset="utf-8"><title>%s</title>`+
		`<style>body{font:14px system-ui,sans-serif;color:#101828;background:#F4F6FA;display:flex;min-height:100vh;align-items:center;justify-content:center;margin:0}`+
		`main{background:#fff;border:1px solid #E4E8F0;border-radius:12px;padding:24px;max-width:420px}h1{margin:0 0 8px;font-size:18px}p{margin:0;color:#4B5568}</style></head>`+
		`<body><main><h1>%d · %s</h1><p>%s</p></main></body></html>`, html.EscapeString(title), status, html.EscapeString(title), html.EscapeString(msg))
}

// targetKey names the connection pool of a target: a hash over every field
// that picks the backend, so two routes to different services on the same
// host never share a kept-alive connection. 32 hex digits fit in one DNS label.
func targetKey(t Target) string {
	sum := sha256.Sum256([]byte(t.Kind + "|" + t.EnvID + "|" + t.Platform + "|" + t.Project + "|" + t.Service + "|" + t.Network + "|" +
		strconv.Itoa(t.Port) + "|" + strconv.FormatBool(t.BackendHTTPS)))
	return hex.EncodeToString(sum[:16])
}

func (s *Server) proxy(rt *Route) http.Handler {
	t := rt.Target
	scheme := "http"
	if t.BackendHTTPS {
		scheme = "https"
	}
	return &httputil.ReverseProxy{
		Transport: s.tr,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = scheme
			// The connection pool is keyed by host: one key per target.
			pr.Out.URL.Host = targetKey(t) + ".target.invalid:" + strconv.Itoa(t.Port)
			pr.Out.Host = pr.In.Host
			pr.SetXForwarded()
		},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if n, ok := r.Context().Value(ctxNote).(*string); ok && errors.Is(err, ErrOffline) {
				*n = "offline"
			}
			s.log.Debug("edge upstream", "route", rt.ID, "target", t.String(), "error", err)
			msg := "Der Dienst antwortet nicht."
			if errors.Is(err, ErrOffline) {
				// Visitors read this: nothing about hosts, the access log says "offline".
				msg = "Der Dienst ist gerade nicht verbunden. Bitte versuche es später noch einmal."
			}
			writePage(w, http.StatusBadGateway, "Dienst nicht erreichbar", msg)
		},
	}
}

func (s *Server) dialForRequest(ctx context.Context, _, _ string) (net.Conn, error) {
	t, ok := ctx.Value(ctxTarget).(Target)
	if !ok {
		return nil, errors.New("no target")
	}
	if s.o.Dialer == nil {
		return nil, errors.New("no dialer")
	}
	return s.o.Dialer.DialTarget(ctx, t)
}

func (s *Server) getCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	name := strings.ToLower(strings.TrimSuffix(hello.ServerName, "."))
	t := s.table.Load()
	var local netip.Addr
	if hello.Conn != nil {
		if ap, err := netip.ParseAddrPort(hello.Conn.LocalAddr().String()); err == nil {
			local = ap.Addr().Unmap()
		}
	}
	if name != "" && t.HasHost(local, name) && s.o.Certs != nil {
		if c := s.o.Certs.Get(name); c != nil {
			return c, nil
		}
		// A name whose certificate the server's own HTTPS obtains
		// (CertManager.SetExternal) is answered with that one.
		if s.o.FallbackTLS != nil && s.o.Certs.External(name) {
			if c, err := s.o.FallbackTLS(hello); err == nil && c != nil {
				return c, nil
			}
		}
		return nil, fmt.Errorf("noch kein Zertifikat für %s", name)
	}
	return s.unknownCertificate(hello, name)
}

// ---- TCP ----

func (s *Server) acceptTCP(ln net.Listener, port int) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go s.serveTCP(c, port)
	}
}

func (s *Server) serveTCP(c net.Conn, port int) {
	start := time.Now()
	defer func() { _ = c.Close() }()
	local := netip.Addr{}
	if ap, err := netip.ParseAddrPort(c.LocalAddr().String()); err == nil {
		local = ap.Addr().Unmap()
	}
	client := ""
	if ap, err := netip.ParseAddrPort(c.RemoteAddr().String()); err == nil {
		client = ap.Addr().Unmap().String()
	}
	rt := s.table.Load().TCP(local, port)
	if rt == nil {
		return
	}
	acc := Access{At: start, RouteID: rt.ID, TenantID: rt.TenantID, Host: rt.Hostname, Method: "TCP", Path: ":" + strconv.Itoa(port),
		ClientIP: client, LocalIP: local.String(), Status: 200}
	var counted countConn
	defer func() {
		acc.Duration, acc.Bytes = time.Since(start), counted.n.Load()
		if s.o.AccessLog != nil {
			s.o.AccessLog(acc)
		}
	}()
	if len(rt.IPAllow) > 0 && !allowedIP(client, rt.IPAllow) {
		acc.Status, acc.Note = 403, "ip_denied"
		return
	}
	if rt.RateLimit > 0 && !s.limit.allow(rt.ID+"|"+client, rt.RateLimit) {
		acc.Status, acc.Note = 429, "rate_limited"
		return
	}
	if rt.Off || rt.Upkeep {
		acc.Status, acc.Note = 503, "off"
		return
	}
	in := c
	if rt.TLS {
		tc := tls.Server(c, &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			if s.o.Certs == nil {
				return nil, errors.New("keine Zertifikate")
			}
			if cert := s.o.Certs.Get(rt.Hostname); cert != nil {
				return cert, nil
			}
			return nil, fmt.Errorf("noch kein Zertifikat für %s", rt.Hostname)
		}})
		hctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := tc.HandshakeContext(hctx)
		cancel()
		if err != nil {
			acc.Status, acc.Note = 495, "tls"
			return
		}
		in = tc
	}
	dctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	out, err := s.o.Dialer.DialTarget(dctx, rt.Target)
	cancel()
	if err != nil {
		acc.Status = 502
		if errors.Is(err, ErrOffline) {
			acc.Note = "offline"
		}
		s.log.Debug("edge tcp upstream", "route", rt.ID, "error", err)
		return
	}
	defer func() { _ = out.Close() }()
	counted.Conn = in
	pipe(&counted, out)
}

type countConn struct {
	net.Conn
	n atomic.Int64
}

func (c *countConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.n.Add(int64(n))
	return n, err
}

func (c *countConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.n.Add(int64(n))
	return n, err
}

type closeWriter interface{ CloseWrite() error }

func closeWrite(c net.Conn) {
	if cc, ok := c.(*countConn); ok {
		c = cc.Conn
	}
	if cw, ok := c.(closeWriter); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = c.Close()
}

// pipe copies between the client a and the target b: the end of the
// client's data half-closes the target; the end of the target's answer
// ends the connection.
func pipe(a, b net.Conn) {
	go func() {
		_, _ = io.Copy(b, a)
		closeWrite(b)
	}()
	_, _ = io.Copy(a, b)
	_ = a.Close()
	_ = b.Close()
}

// ReturnURL builds the URL the browser comes back to after the sign-in
// through CON10ER on host (only the path part is kept).
func ReturnURL(rd string) (host, path string, err error) {
	u, err := url.Parse(rd)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", "", errors.New("invalid return URL")
	}
	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}
	if u.RawQuery != "" {
		p += "?" + u.RawQuery
	}
	return hostOnly(u.Host), p, nil
}
