package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/callmetechie/con10er/internal/agent"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/edgeproxy"
	"github.com/callmetechie/con10er/internal/gatecontrol"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/runtimes"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/tlsserve"
)

// CON10ER Edge (M30): the entrance built into the server. This file wires
// the edge package to the database, the hosts and the agents: the choice
// of the entrance, the routing table, the dialers, the route login, the
// certificates and the access log. The REST handlers are in
// edge_handlers.go.

// Entrances of an installation.
const (
	IngressGateControl = "gatecontrol"
	IngressEdge        = "edge"
	IngressNone        = "none"
)

// Settings keys of the entrance.
const (
	settingIngress   = "ingress.mode"
	settingEdge      = "edge.settings"
	settingEdgeKey   = "edge.cookieKey"
	edgeCacheAAD     = "edge/acme-cache/"
	edgeCookieKeyAAD = "edge/cookie-key"
)

// EdgeOptions configures CON10ER Edge.
type EdgeOptions struct {
	// HTTPAddr and HTTPSAddr (CON10ER_EDGE_HTTP_ADDR/_HTTPS_ADDR).
	HTTPAddr  string
	HTTPSAddr string
	// ACMEDirectory fixes the ACME server (production, staging or a URL;
	// CON10ER_EDGE_ACME_DIRECTORY); empty: the setting.
	ACMEDirectory string
	// ACMEClient talks to the ACME server (extra roots, e.g. Pebble).
	ACMEClient *http.Client
	// ServerIPs are the server addresses to bind when tenants have own
	// addresses (CON10ER_EDGE_SERVER_IPS).
	ServerIPs []netip.Addr
	// Interval is how often Edge is synced (default 1 minute).
	Interval time.Duration
	// KubeAgentImage is the image of the Edge agent in Kubernetes clusters
	// (CON10ER_EDGE_KUBE_AGENT_IMAGE; default the agent image, M31).
	KubeAgentImage string
	// SwarmDirect lets Edge dial the tasks of a swarm on the local engine
	// although CON10ER does not run in a container (tests).
	SwarmDirect bool
	// SelfContainer is the container attached to the project networks of
	// local routes (tests; default: the own container, when CON10ER runs in one).
	SelfContainer string
	// ReadyTimeout bounds how long /readyz waits for the first round of
	// Edge (default 60 seconds).
	ReadyTimeout time.Duration
}

// edgeSettings is stored as JSON under edge.settings.
type edgeSettings struct {
	HSTSMaxAge    int    `json:"hstsMaxAge"`
	ACMEEmail     string `json:"acmeEmail"`
	ACMEStaging   bool   `json:"acmeStaging"`
	RateLimit     int    `json:"rateLimit"`
	AccessLog     bool   `json:"accessLog"`
	AccessLogDays int    `json:"accessLogDays"`
	SessionHours  int    `json:"sessionHours"`
	// ManagementNames are additional hostnames the web interface and the
	// API answer to over Edge, see edge_names.go.
	ManagementNames []string `json:"managementNames,omitempty"`
}

func defaultEdgeSettings() edgeSettings {
	return edgeSettings{HSTSMaxAge: 15552000, RateLimit: 100, AccessLog: true, AccessLogDays: 14, SessionHours: 12}
}

type edgeState struct {
	srv     *edge.Server
	certs   *edge.CertManager
	probeID string
	kick    chan struct{}
	logCh   chan edge.Access

	mu        sync.Mutex
	active    bool
	problems  map[string]string
	reachable map[string]bool
	joined    map[string]bool   // networks the own container joined
	joinErr   map[string]string // networks that could not be attached, with the reason
	self      string            // the own container ("" while unknown or not in one)
	selfKnown bool
	selfErr   string // why the own container could not be inspected (logged once)
	verified  map[string]time.Time
	// ui is the root handler (routes to the web interface).
	ui http.Handler
	// pruned is when the access log was last pruned (edge loop only).
	pruned time.Time
	// ports are the last checks of port 80/443 per address.
	ports map[netip.Addr]portCheck
}

type portCheck struct {
	ok  bool
	err string
}

// ingressMode returns the entrance: the stored choice, else GateControl
// when a connection exists, else none.
func (h *handlers) ingressMode(ctx context.Context) string {
	m := h.readIngressMode(ctx)
	h.ingressSeen.Store(&m)
	return m
}

func (h *handlers) readIngressMode(ctx context.Context) string {
	m, _ := h.readIngressModeChecked(ctx)
	return m
}

// readIngressModeChecked is readIngressMode with the error of the database:
// the mode it returns with an error is a guess.
func (h *handlers) readIngressModeChecked(ctx context.Context) (string, error) {
	if h.opts.Store == nil {
		return IngressNone, nil
	}
	v, ok, err := h.opts.Store.LookupSetting(ctx, settingIngress)
	if err != nil {
		return IngressNone, err
	}
	if ok {
		switch v {
		case IngressGateControl, IngressEdge, IngressNone:
			return v, nil
		}
	}
	_, ok, err = h.loadGCConnection(ctx)
	if ok {
		return IngressGateControl, nil
	}
	return IngressNone, err
}

// lastIngress is the entrance read last (for places without a context).
func (h *handlers) lastIngress() string {
	if m := h.ingressSeen.Load(); m != nil {
		return *m
	}
	return h.ingressMode(context.Background())
}

// reservedEntryPorts are the ports a TCP route cannot take with mode.
func (h *handlers) reservedEntryPorts(mode string) []int {
	if mode != IngressEdge || h.edge == nil || h.edge.srv == nil {
		return routes.ReservedPorts
	}
	hp, sp := h.edge.srv.Ports()
	out := []int{hp, sp, 53}
	if p := portOf(h.opts.Gateway.ListenAddr); p > 0 {
		out = append(out, p)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// checkEntryPort refuses a TCP entry port that another route uses: with
// GateControl over all hosts, with CON10ER Edge per address (routes of a
// tenant with own addresses answer only there).
func (h *handlers) checkEntryPort(ctx context.Context, r store.ProxyRoute, env store.Environment, mode string) error {
	if r.Kind != routes.KindTCP {
		return nil
	}
	uctx := store.Unscoped(ctx)
	rows, err := h.opts.Store.ListProxyRoutes(uctx, "")
	if err != nil {
		return err
	}
	tenants, _ := h.opts.Store.EnvironmentTenants(uctx)
	addrs := map[string][]netip.Addr{}
	if list, err := h.opts.Store.ListTenantAddresses(uctx, ""); err == nil {
		for _, a := range list {
			if ip, err := netip.ParseAddr(a.IP); err == nil {
				addrs[a.TenantID] = append(addrs[a.TenantID], ip)
			}
		}
	}
	mine := edge.GroupOfRoute(env.TenantID, addrs)
	for _, o := range rows {
		if o.ID == r.ID || o.Kind != routes.KindTCP || o.EntryPort != r.EntryPort {
			continue
		}
		if mode == IngressEdge && edge.GroupOfRoute(tenants[o.EnvironmentID], addrs) != mine {
			continue
		}
		if h.opts.Cloud.Enabled && tenants[o.EnvironmentID] != env.TenantID {
			// Customers do not learn each other's names.
			return errStatus(http.StatusConflict, "conflict", fmt.Sprintf("TCP-Port %d ist schon vergeben", r.EntryPort))
		}
		msg := fmt.Sprintf("TCP-Port %d ist schon vergeben (%s)", r.EntryPort, o.Hostname)
		if mode == IngressEdge {
			msg = fmt.Sprintf("TCP-Port %d ist auf dieser IP schon vergeben (%s)", r.EntryPort, o.Hostname)
		}
		return errStatus(http.StatusConflict, "conflict", msg)
	}
	return nil
}

func (h *handlers) loadEdgeSettings(ctx context.Context) edgeSettings {
	s, _ := h.readEdgeSettings(ctx)
	return s
}

// readEdgeSettings is loadEdgeSettings with the error of the database: the
// settings it returns with an error are the defaults.
func (h *handlers) readEdgeSettings(ctx context.Context) (edgeSettings, error) {
	s := defaultEdgeSettings()
	if h.opts.Store == nil {
		return s, nil
	}
	v, ok, err := h.opts.Store.LookupSetting(ctx, settingEdge)
	if err == nil && ok {
		_ = json.Unmarshal([]byte(v), &s)
	}
	if s.AccessLogDays <= 0 {
		s.AccessLogDays = 14
	}
	if s.SessionHours <= 0 {
		s.SessionHours = 12
	}
	return s, err
}

func (h *handlers) saveEdgeSettings(ctx context.Context, s edgeSettings) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return h.opts.Store.SetSetting(ctx, settingEdge, string(raw))
}

// acmeDirectory is the ACME server Edge uses.
func (h *handlers) acmeDirectory(s edgeSettings) (url string, fixed bool) {
	switch d := h.opts.Edge.ACMEDirectory; {
	case d == "production":
		return edge.LetsEncrypt, true
	case d == "staging":
		return edge.LetsEncryptStaging, true
	case d != "":
		return d, true
	}
	if s.ACMEStaging {
		return edge.LetsEncryptStaging, false
	}
	return edge.LetsEncrypt, false
}

// ---- certificate store ----

type edgeCertStore struct{ h *handlers }

func (s edgeCertStore) Get(ctx context.Context, key string) ([]byte, error) {
	v, err := s.h.opts.Store.GetACMECache(ctx, key)
	if err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return nil, err
	}
	if s.h.opts.Secrets == nil {
		return nil, errors.New("no secret key")
	}
	return s.h.opts.Secrets.Open(raw, edgeCacheAAD+key)
}

func (s edgeCertStore) Put(ctx context.Context, key string, data []byte) error {
	if s.h.opts.Secrets == nil {
		return errors.New("kein Schlüssel für Secrets konfiguriert: Zertifikate lassen sich nicht verschlüsselt speichern")
	}
	return s.h.opts.Store.PutACMECache(ctx, key, base64.StdEncoding.EncodeToString(s.h.opts.Secrets.Seal(data, edgeCacheAAD+key)))
}

// edgeCookieKey returns the key that signs route sessions (created once,
// stored encrypted).
func (h *handlers) edgeCookieKey(ctx context.Context) []byte {
	if h.opts.Store == nil || h.opts.Secrets == nil {
		return nil
	}
	if v, ok, err := h.opts.Store.LookupSetting(ctx, settingEdgeKey); err == nil && ok {
		if raw, err := base64.StdEncoding.DecodeString(v); err == nil {
			if key, err := h.opts.Secrets.Open(raw, edgeCookieKeyAAD); err == nil {
				return key
			}
		}
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	_ = h.opts.Store.SetSetting(ctx, settingEdgeKey, base64.StdEncoding.EncodeToString(h.opts.Secrets.Seal(key, edgeCookieKeyAAD)))
	return key
}

// ---- lifecycle ----

// startEdge prepares Edge; ui is the root handler for routes to the web
// interface. The loop starts the listeners while the entrance is Edge.
func (h *handlers) startEdge(ui http.Handler) {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	st := &edgeState{probeID: hex.EncodeToString(b), kick: make(chan struct{}, 1), logCh: make(chan edge.Access, 4096),
		problems: map[string]string{}, reachable: map[string]bool{}, joined: map[string]bool{}, joinErr: map[string]string{},
		verified: map[string]time.Time{}, ui: ui, ports: map[netip.Addr]portCheck{}}
	h.edge = st
	if h.opts.Store == nil {
		h.ready.done()
		return
	}
	ctx := withActor(h.bg, actor{Type: "system", Name: "edge"})
	http01 := edge.NewHTTP01()
	st.certs = edge.NewCertManager(edgeCertStore{h}, h.log, http01)
	st.certs.OnStatus = func(cs edge.CertStatus) { h.edgeCertStatus(ctx, cs) }
	st.certs.OnRemove = func(name string) { h.edgeCertRemoved(ctx, name) }
	o := edge.Options{HTTPAddr: h.opts.Edge.HTTPAddr, HTTPSAddr: h.opts.Edge.HTTPSAddr, ServerAddrs: h.edgeServerAddrs,
		Dialer: edgeDialer{h}, UI: ui, Auth: edgeAuth{h}, Certs: st.certs, HTTP01: http01, CookieKey: h.edgeCookieKey(ctx),
		ProbeID: st.probeID, AccessLog: h.edgeAccess, Log: h.log, ReservedPorts: []int{portOf(h.opts.Gateway.ListenAddr), 53}}
	if m := h.opts.TLS; m != nil {
		// The server's own TLS shares a port with Edge: its names go to it
		// (redirect, ACME challenge, the web interface), see edge_names.go.
		plain, secure := m.SharedHandler(), m.SharedTLSHandler()
		o.Fallback = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hs, _ := m.Sharing(); hs {
				plain.ServeHTTP(w, r)
				return
			}
			edge.NothingHere(w, r)
		})
		o.FallbackHTTPS = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ss := m.Sharing(); ss {
				secure.ServeHTTP(w, r)
				return
			}
			edge.NothingHere(w, r)
		})
		o.FallbackTLS = func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if _, ss := m.Sharing(); ss {
				return m.SharedTLS(hello)
			}
			return nil, errors.New("keine Route für " + hello.ServerName)
		}
	}
	st.srv = edge.New(o)
	interval := h.opts.Edge.Interval
	if interval <= 0 {
		interval = time.Minute
	}
	readyIn := h.opts.Edge.ReadyTimeout
	if readyIn <= 0 {
		readyIn = edgeReadyTimeout
	}
	h.loops.Add(4)
	go func() {
		defer h.loops.Done()
		h.readyWithin(ctx, readyIn)
	}()
	go func() {
		defer h.loops.Done()
		st.certs.Run(ctx)
	}()
	go func() {
		defer h.loops.Done()
		h.edgeLogWriter(ctx)
	}()
	go func() {
		defer h.loops.Done()
		defer st.srv.Stop()
		start := time.Now()
		lastErr := "" // logged once until it changes
		for {
			wait := interval
			err := h.edgeRound(ctx)
			switch {
			case err == nil:
				// The first complete round (networks attached, routes
				// applied) makes the server ready.
				if !h.ready.ok() {
					h.log.Info("edge: first round done, ready", "took", time.Since(start).Round(time.Millisecond))
				}
				h.ready.done()
				lastErr = ""
			case !h.ready.ok():
				// Not ready yet: try again soon, not only after the interval
				// (readyWithin bounds the wait).
				wait = edgeReadyRetry
				if err.Error() != lastErr {
					h.log.Info("edge: first round incomplete, retrying", "error", err)
					lastErr = err.Error()
				}
			case err.Error() != lastErr:
				h.log.Warn("edge: round incomplete", "error", err)
				lastErr = err.Error()
			}
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-st.kick:
			case <-t.C:
			}
			t.Stop()
		}
	}()
}

func portOf(addr string) int {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

// kickEdge rebuilds the routing table of Edge now.
func (h *handlers) kickEdge() {
	if h.edge == nil {
		return
	}
	select {
	case h.edge.kick <- struct{}{}:
	default:
	}
}

// edgeServerAddrs are the server addresses Edge binds when tenants have
// own addresses: the configured ones, else the global and private
// addresses of the interfaces.
func (h *handlers) edgeServerAddrs() []netip.Addr {
	if len(h.opts.Edge.ServerIPs) > 0 {
		return h.opts.Edge.ServerIPs
	}
	list := systemInterfaceAddrs
	if h.opts.InterfaceAddrs != nil {
		list = h.opts.InterfaceAddrs
	}
	all, err := list()
	if err != nil {
		return nil
	}
	out := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	for _, a := range all {
		if !a.IP.IsLinkLocalUnicast() && !slices.Contains(out, a.IP) {
			out = append(out, a.IP)
		}
	}
	return out
}

// edgeRound starts, updates or stops Edge according to the entrance. It
// returns why the round is incomplete (nil: complete): the entrance or the
// routes could not be read, the targets of a host could not be resolved or
// a project network could not be attached yet. Only a complete round makes
// the server ready.
func (h *handlers) edgeRound(ctx context.Context) error {
	st := h.edge
	uctx := store.Unscoped(ctx)
	mode, err := h.readIngressModeChecked(uctx)
	if err != nil {
		// A guessed entrance would stop Edge (or mark every route as
		// skipped) because of a database hiccup: keep the last state.
		return fmt.Errorf("reading the entrance: %w", err)
	}
	h.ingressSeen.Store(&mode)
	if h.opts.TLS != nil {
		hp, sp := st.srv.Ports()
		if mode == IngressEdge {
			h.opts.TLS.Share(hp, sp)
		} else {
			h.opts.TLS.Share(0, 0)
		}
	}
	if mode != IngressEdge {
		st.mu.Lock()
		was := st.active
		st.active = false
		st.mu.Unlock()
		if was {
			st.srv.Stop()
			st.certs.SetWildcards(uctx, nil)
			st.certs.SetHosts(uctx, nil)
			h.clearProxyCertificates(uctx)
		}
		if mode == IngressNone {
			h.markRoutes(uctx, "skipped", "not_connected", "Kein Eingang gewählt (Domains › Eingang): nur intern erreichbar")
		}
		return nil
	}
	if err := h.keepOldPublicHost(uctx); err != nil {
		h.log.Warn("edge: remembering the public address failed", "error", err)
	}
	s, err := h.readEdgeSettings(uctx)
	if err != nil {
		return fmt.Errorf("reading the settings of Edge: %w", err)
	}
	h.applyEdgeNames(uctx, s)
	dir, _ := h.acmeDirectory(s)
	st.certs.Configure(uctx, edge.ACMEConfig{DirectoryURL: dir, Email: s.ACMEEmail, HTTPClient: h.opts.Edge.ACMEClient})
	cfg, problems, reachable, unresolved, err := h.buildEdgeConfig(uctx, s)
	if err != nil {
		return fmt.Errorf("edge config: %w", err)
	}
	st.mu.Lock()
	first := !st.active
	st.active = true
	st.mu.Unlock()
	if first {
		h.clearProxyCertificates(uctx)
	}
	// Names the server's own HTTPS obtains a certificate for (shared ports)
	// get none from Edge as well: one owner per name.
	st.certs.SetExternal(uctx, h.serverTLSNames(uctx))
	// Wildcards before the hosts: their certificates decide which hosts
	// need one of their own.
	st.certs.SetWildcards(uctx, h.edgeWildcards(uctx))
	// The project networks before the routes (and, in the first round,
	// before Edge listens at all): only missing ones are connected.
	failed, pending := h.edgeJoinNetworks(uctx, cfg)
	if len(failed) > 0 {
		for _, r := range cfg.Routes {
			if why, ok := failed[r.Target.Network]; ok && r.Target.Kind == edge.TargetLocal && problems[r.ID] == "" {
				problems[r.ID] = "Netzwerk " + r.Target.Network + " lässt sich nicht mit CON10ER verbinden: " + why
			}
		}
	}
	h.edgeSharedAddrs(uctx)
	status := st.srv.Apply(uctx, cfg)
	for id, p := range status.Problems {
		problems[id] = p
	}
	st.mu.Lock()
	st.problems, st.reachable = problems, reachable
	st.mu.Unlock()
	h.gc.mu.Lock()
	h.gc.problems, h.gc.reachable = problems, reachable
	h.gc.mu.Unlock()
	h.edgeRouteSync(uctx, problems)
	h.pruneEdgeLog(uctx, s)
	return errors.Join(unresolved, pending)
}

// serverTLSNames are the names of the server's own Let's Encrypt
// certificate while it shares the ports with Edge.
func (h *handlers) serverTLSNames(ctx context.Context) []string {
	m := h.opts.TLS
	if m == nil {
		return nil
	}
	if _, shared := m.Sharing(); !shared {
		return nil
	}
	s, err := m.LoadSettings(ctx)
	if err != nil || s.Mode != tlsserve.ModeACME {
		return nil
	}
	return s.ACMEDomains
}

// markRoutes sets the sync state of all routes (no entrance).
func (h *handlers) markRoutes(ctx context.Context, status, code, msg string) {
	rows, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for _, r := range rows {
		if r.Sync.Status != status || r.Sync.Code != code {
			_ = h.opts.Store.SetProxyRouteSync(ctx, r.ID, store.RouteSync{Status: status, Code: code, Message: msg, SyncedAt: &now})
		}
	}
}

// edgeRouteSync stores per route whether Edge serves it.
func (h *handlers) edgeRouteSync(ctx context.Context, problems map[string]string) {
	rows, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for _, r := range rows {
		s := store.RouteSync{Status: gatecontrol.StatusApplied, SyncedAt: &now, Protection: "{}"}
		switch {
		case !r.Enabled:
			s.Status, s.Code, s.Message = "skipped", "disabled", "Route ist ausgeschaltet"
		case problems[r.ID] != "":
			s.Status, s.Code, s.Message = "skipped", "problem", problems[r.ID]
		}
		if r.Sync.Status == s.Status && r.Sync.Code == s.Code && r.Sync.Message == s.Message && r.Sync.GCRouteID == 0 {
			continue
		}
		if err := h.opts.Store.SetProxyRouteSync(ctx, r.ID, s); err != nil && !isStoreNotFound(err) {
			h.log.Debug("route sync state", "error", err)
		}
	}
}

// edgeTargetState says how Edge reaches the containers of a host.
func (h *handlers) edgeTargetState(env store.Environment) (state, problem string) {
	if isSlot(env) {
		s := h.slotOf(env.ID)
		if s == nil {
			return "agent_offline", ""
		}
		state, problem = h.edgeTargetState(store.Environment{ID: s.HostEnvID, Kind: store.EnvironmentAgent})
		if problem != "" {
			problem = "Die CON10ER Cloud kann diese Adresse gerade nicht bedienen. Wir kümmern uns darum."
		}
		return state, problem
	}
	switch runtimes.Runtime(env.Runtime) {
	case runtimes.Kubernetes:
		return "edge_kubernetes", ""
	case runtimes.Swarm:
		return h.swarmEdgeState(env)
	}
	switch env.Kind {
	case store.EnvironmentLocal, store.EnvironmentSocket:
		if h.plat.isRootless(env.ID) && !selfInContainer() {
			// The containers of a rootless engine live in the network
			// namespace of its user; only a container there reaches them.
			return "needs_agent", "Rootless: die Container-Adressen liegen im Netz-Namespace des Benutzers; installier den Agenten als Container dieses Benutzers, dann leitet CON10ER Edge über ihn weiter"
		}
		return "edge_direct", ""
	case store.EnvironmentAgent:
		if h.opts.Hub == nil || !h.opts.Hub.Online(env.ID) {
			return "agent_offline", ""
		}
		info, _ := h.opts.Hub.Info(env.ID)
		if !info.HasCapability(edgeproxy.Capability) {
			v := info.AgentVersion
			if v == "" {
				v = "unbekannt"
			}
			return "agent_update", "Agent aktualisieren: Version " + v + " kennt den Proxy-Stream von CON10ER Edge nicht"
		}
		return "edge_agent", ""
	}
	return "needs_agent", "Braucht Agent: der Host ist per Docker-TCP ohne Agent angebunden; CON10ER Edge leitet über die Agent-Verbindung weiter"
}

// buildEdgeConfig turns the routes into the configuration of Edge.
//
// unresolved names the hosts whose containers could not be listed: their
// routes use the default network of the project, a guess that can miss the
// network the service really is in.
func (h *handlers) buildEdgeConfig(ctx context.Context, s edgeSettings) (cfg edge.Config, problems map[string]string, reachable map[string]bool,
	unresolved, err error) {
	problems, reachable = map[string]string{}, map[string]bool{}
	rows, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return edge.Config{}, nil, nil, nil, err
	}
	ps, err := h.loadProxySettings(ctx)
	if err != nil {
		return edge.Config{}, nil, nil, nil, err
	}
	// Without the hosts every route would be dropped, without the tenant
	// addresses routes would answer on the wrong addresses: no config.
	list, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return edge.Config{}, nil, nil, nil, err
	}
	envs := map[string]store.Environment{}
	for _, e := range list {
		envs[e.ID] = e
	}
	addrs, err := h.opts.Store.ListTenantAddresses(ctx, "")
	if err != nil {
		return edge.Config{}, nil, nil, nil, err
	}
	cfg = edge.Config{TenantAddrs: map[string][]netip.Addr{}, HSTSMaxAge: s.HSTSMaxAge, SessionHours: s.SessionHours}
	for _, a := range addrs {
		if ip, err := netip.ParseAddr(a.IP); err == nil {
			cfg.TenantAddrs[a.TenantID] = append(cfg.TenantAddrs[a.TenantID], ip.Unmap())
		}
	}
	// Networks of the targets per host (Docker DNS names of the routes).
	nets := map[string]string{}
	byEnv := map[string]bool{}
	for _, r := range rows {
		byEnv[r.EnvironmentID] = true
	}
	for envID := range byEnv {
		env, ok := envs[envID]
		if !ok || env.Runtime == string(runtimes.Kubernetes) {
			continue
		}
		state, _ := h.edgeTargetState(env)
		if state != "edge_direct" && state != "edge_agent" && state != "edge_agent_manager" {
			continue
		}
		ht, err := h.resolveHostTargets(ctx, env, rows)
		if err != nil {
			// Only local targets need a network attached here; agent hosts
			// reconnect on their own, an unknown engine stays offline.
			if state == "edge_direct" && !errors.Is(err, docker.ErrUnknownEnvironment) {
				unresolved = errors.Join(unresolved, fmt.Errorf("targets on %s: %w", env.Name, err))
			}
			continue
		}
		for id, t := range ht.targets {
			if _, nw, ok := strings.Cut(t.Host, "."); ok && ht.found[id] {
				nets[id] = nw
			}
		}
		for id, ok := range ht.found {
			reachable[id] = ok
		}
		for id, p := range ht.problems {
			problems[id] = p
		}
	}
	// Clusters: the Edge agent in con10er-system (M31).
	for id, p := range h.kubeEdgeRound(ctx, rows, envs) {
		problems[id] = p
	}
	for _, r := range rows {
		if !r.Enabled {
			continue
		}
		env, ok := envs[r.EnvironmentID]
		if !ok {
			continue
		}
		rr := toRoute(r)
		er := edge.Route{ID: r.ID, TenantID: r.TenantID, Kind: r.Kind, Hostname: r.Hostname, PathPrefix: r.PathPrefix,
			StripPrefix: r.StripPrefix, EntryPort: r.EntryPort, TLS: r.TLSMode != routes.TLSNone}
		if er.TenantID == "" {
			er.TenantID = env.TenantID
		}
		if r.Kind == routes.KindHTTP {
			er.RedirectHTTPS = er.TLS && routes.BoolOr(rr.Options.RedirectHTTPS, ps.Defaults.RedirectHTTPS)
			er.HSTS = er.TLS && routes.BoolOr(rr.Options.HSTS, ps.Defaults.HSTS)
			mb := ps.Defaults.MaxUploadMB
			if rr.Options.MaxUploadMB != nil {
				mb = *rr.Options.MaxUploadMB
			}
			er.MaxBodyBytes = int64(mb) << 20
			if r.PathPrefix == "" {
				er.Aliases, er.RedirectAliases = rr.Options.Aliases, rr.Options.RedirectAliases
			}
			if r.RouteLogin {
				er.Login = edge.Login{Method: edge.LoginCON10ER, Groups: r.LoginGroups, MFA: r.LoginMFA}
				if r.LoginMethod == edge.LoginUsers {
					er.Login.Method = edge.LoginUsers
				}
			}
		}
		for _, c := range rr.Options.IPAllow {
			if p, err := routes.ParseCIDR(strings.TrimSpace(c)); err == nil {
				er.IPAllow = append(er.IPAllow, p)
			}
		}
		switch {
		case r.RateLimit < 0:
		case r.RateLimit > 0:
			er.RateLimit = r.RateLimit
		default:
			er.RateLimit = s.RateLimit
		}
		if r.TargetKind == routes.TargetUI {
			er.Target = edge.Target{Kind: edge.TargetUI}
			cfg.Routes = append(cfg.Routes, er)
			reachable[r.ID] = true
			continue
		}
		if p := problems[r.ID]; p != "" {
			continue
		}
		state, problem := h.edgeTargetState(env)
		switch state {
		case "edge_direct":
			er.Target.Kind = edge.TargetLocal
		case "edge_agent", "edge_agent_manager", "agent_offline":
			er.Target.Kind = edge.TargetAgent
		case "edge_kubernetes":
			er.Target.Kind = edge.TargetKubernetes
			reachable[r.ID] = true
		default:
			problems[r.ID] = problem
			continue
		}
		if env.Runtime == string(runtimes.Swarm) {
			er.Target.Platform = edge.PlatformSwarm
		}
		nw := nets[r.ID]
		if nw == "" && er.Target.Kind != edge.TargetKubernetes {
			nw = r.TargetProject + "_default"
		}
		er.Target.EnvID, er.Target.Project, er.Target.Service, er.Target.Network, er.Target.Port = env.ID, r.TargetProject, r.TargetService, nw, r.TargetPort
		if s := h.slotOf(env.ID); s != nil {
			held, err := h.cloudTenantHeld(ctx, s.TenantID)
			if err != nil {
				return edge.Config{}, nil, nil, nil, err
			}
			er.Off = held
			er.Upkeep = !held && h.moves().down(env.ID, r.TargetProject)
			// The agent of the real host looks for the real names.
			er.Target.EnvID, er.Target.Project, er.Target.Network = s.HostEnvID, s.Prefix+r.TargetProject, s.Prefix+nw
		}
		er.Target.BackendHTTPS = rr.Options.BackendHTTPS
		cfg.Routes = append(cfg.Routes, er)
	}
	return cfg, problems, reachable, unresolved, nil
}

// ---- dialer ----

type edgeDialer struct{ h *handlers }

// DialTarget connects to a container: locally through the project
// network, on agent hosts through a proxy stream of the agent connection.
func (d edgeDialer) DialTarget(ctx context.Context, t edge.Target) (net.Conn, error) {
	h := d.h
	switch t.Kind {
	case edge.TargetLocal:
		c, err := h.opts.Docker.Get(t.EnvID)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", edge.ErrOffline, err)
		}
		var ip netip.Addr
		if t.Platform == edge.PlatformSwarm {
			ip, err = edgeproxy.ResolveSwarmTask(ctx, c, t.Project, t.Service, t.Network)
		} else {
			ip, err = edgeproxy.ResolveContainer(ctx, c, t.Project, t.Service, t.Network)
		}
		if err != nil {
			return nil, err
		}
		h.edgeJoinNetwork(ctx, t.EnvID, t.Network)
		var nd net.Dialer
		return nd.DialContext(ctx, "tcp", netip.AddrPortFrom(ip, uint16(t.Port)).String()) //nolint:gosec // port 1–65535 (validated)
	case edge.TargetAgent:
		if h.opts.Hub == nil {
			return nil, edge.ErrOffline
		}
		stream, err := h.opts.Hub.Dial(ctx, t.EnvID)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", edge.ErrOffline, err)
		}
		mode := edgeproxy.ModeCompose
		if t.Platform == edge.PlatformSwarm {
			mode = edgeproxy.ModeSwarm
		}
		return edgeproxy.Open(ctx, stream, edgeproxy.Request{Mode: mode, Project: t.Project, Service: t.Service, Network: t.Network, Port: t.Port})
	case edge.TargetKubernetes:
		return h.dialKube(ctx, t)
	}
	return nil, errors.New("unknown target")
}

// edgeJoinNetwork attaches the own container to a project network the
// rounds of Edge have not attached yet (a stack deployed since the last
// round); see edgeJoinNetworks.
func (h *handlers) edgeJoinNetwork(ctx context.Context, envID, network string) {
	st := h.edge
	st.mu.Lock()
	done := st.joined[network]
	st.mu.Unlock()
	if done {
		return
	}
	_, _ = h.edgeJoinNetworks(ctx, edge.Config{Routes: []edge.Route{{Target: edge.Target{Kind: edge.TargetLocal, EnvID: envID, Network: network}}}})
}

// ---- route login ----

type edgeAuth struct{ h *handlers }

// CheckUser verifies a route user (Argon2id; successful checks are
// remembered for a few minutes so that Basic Auth stays fast).
func (a edgeAuth) CheckUser(ctx context.Context, r *edge.Route, username, password string) (string, bool) {
	h := a.h
	uctx := store.Unscoped(ctx)
	u, err := h.opts.Store.FindRouteUser(uctx, r.TenantID, strings.ToLower(strings.TrimSpace(username)))
	if err != nil || !u.Active(time.Now()) || !routeUserMayOpen(uctx, h, u, r) {
		_, _ = auth.VerifyPassword(password, dummyHash) // same time as a real check
		return "", false
	}
	sum := sha256.Sum256([]byte(u.ID + "\x00" + u.PasswordHash + "\x00" + password))
	key := hex.EncodeToString(sum[:])
	h.edge.mu.Lock()
	until, cached := h.edge.verified[key]
	h.edge.mu.Unlock()
	if !cached || time.Now().After(until) {
		ok, err := auth.VerifyPassword(password, u.PasswordHash)
		if err != nil || !ok {
			return "", false
		}
		h.edge.mu.Lock()
		if len(h.edge.verified) > 5000 {
			h.edge.verified = map[string]time.Time{}
		}
		h.edge.verified[key] = time.Now().Add(5 * time.Minute)
		h.edge.mu.Unlock()
	}
	if u.LastUsedAt == nil || time.Since(*u.LastUsedAt) > time.Minute {
		_ = h.opts.Store.TouchRouteUser(uctx, u.ID, time.Now().UTC())
	}
	return u.ID, true
}

// routeUserMayOpen: a route user opens the routes assigned to them and the
// path routes that inherit the login of an assigned route without path, as
// long as no route user is assigned to the path route itself.
func routeUserMayOpen(ctx context.Context, h *handlers, u store.RouteUser, r *edge.Route) bool {
	if slices.Contains(u.RouteIDs, r.ID) {
		return true
	}
	if r.Login.From == "" || !slices.Contains(u.RouteIDs, r.Login.From) {
		return false
	}
	all, err := h.opts.Store.ListRouteUsers(ctx)
	if err != nil {
		return false
	}
	for _, o := range all {
		if o.TenantID == r.TenantID && slices.Contains(o.RouteIDs, r.ID) {
			return false
		}
	}
	return true
}

var dummyHash = func() string {
	s, _ := auth.HashPassword("con10er-edge-dummy", auth.Argon2Params{Memory: 64 * 1024, Time: 2, Threads: 2})
	return s
}()

// Allowed checks again whether a signed-in user may open a route.
func (a edgeAuth) Allowed(ctx context.Context, r *edge.Route, method, userID string) bool {
	h := a.h
	uctx := store.Unscoped(ctx)
	switch method {
	case edge.LoginUsers:
		u, err := h.opts.Store.GetRouteUser(uctx, userID)
		return err == nil && u.TenantID == r.TenantID && u.Active(time.Now()) && routeUserMayOpen(uctx, h, u, r)
	case edge.LoginCON10ER:
		ok, _ := h.edgeUserAllowed(uctx, r, userID)
		return ok
	}
	return false
}

// edgeUserAllowed checks a CON10ER user for a route with the sign-in
// through CON10ER: active, in the tenant of the route (or a platform
// administrator) and in one of the groups when the route names groups.
func (h *handlers) edgeUserAllowed(ctx context.Context, r *edge.Route, userID string) (bool, string) {
	u, err := h.opts.Store.GetUser(ctx, userID)
	if err != nil || u.Disabled || u.Kind == store.UserKindService {
		return false, "Dieses Konto kann sich hier nicht anmelden."
	}
	g, err := h.opts.Auth.Grants(ctx, u, nil)
	if err != nil {
		return false, "Rechte lassen sich nicht prüfen."
	}
	tenant := u.TenantID
	if tenant == "" {
		tenant = store.DefaultTenantID
	}
	if tenant != r.TenantID && !g.PlatformAdmin() {
		return false, "Dein Konto gehört zu einem anderen Mandanten."
	}
	if len(r.Login.Groups) > 0 {
		groups, err := h.opts.Store.ListUserGroups(ctx, u.ID)
		if err != nil {
			return false, "Gruppen lassen sich nicht prüfen."
		}
		if !slices.ContainsFunc(groups, func(x store.Group) bool { return slices.Contains(r.Login.Groups, x.ID) }) {
			return false, "Diese Route ist nur für bestimmte Gruppen freigegeben."
		}
	}
	return true, ""
}

// SignInURL points to the sign-in endpoint of the server.
func (a edgeAuth) SignInURL(r *edge.Route, returnTo string) string {
	base := strings.TrimRight(a.h.opts.PublicURL, "/")
	if base == "" {
		return ""
	}
	return base + "/edge/sso?route=" + url.QueryEscape(r.ID) + "&rd=" + url.QueryEscape(returnTo)
}

// edgeSSO is the sign-in through CON10ER for routes of Edge: it checks
// the CON10ER session (or sends to the login page) and hands a one-time
// code to the route's hostname.
func (h *handlers) edgeSSO(w http.ResponseWriter, r *http.Request) {
	ctx := store.Unscoped(r.Context())
	routeID, rd := r.URL.Query().Get("route"), r.URL.Query().Get("rd")
	host, path, err := edge.ReturnURL(rd)
	if err != nil || h.edge == nil || h.edge.srv == nil || h.ingressMode(ctx) != IngressEdge {
		http.Error(w, "Ungültige Anmeldung", http.StatusBadRequest)
		return
	}
	var rt *edge.Route
	for _, cand := range h.edge.srv.Table().Routes() {
		if cand.ID == routeID {
			c := cand
			rt = &c
		}
	}
	if rt == nil || rt.Login.Method != edge.LoginCON10ER || !strings.EqualFold(rt.Hostname, host) {
		http.Error(w, "Für diese Route gibt es keine Anmeldung über CON10ER", http.StatusBadRequest)
		return
	}
	var (
		u    store.User
		sess store.Session
	)
	token, _ := sessionToken(r, reqFrom(ctx).secure)
	if token != "" {
		u, sess, err = h.opts.Auth.Authenticate(ctx, token)
	}
	if err != nil || token == "" {
		http.Redirect(w, r, "/login?next="+url.QueryEscape("/edge/sso?"+r.URL.RawQuery), http.StatusSeeOther)
		return
	}
	if ok, why := h.edgeUserAllowed(ctx, rt, u.ID); !ok {
		h.edgeDenied(w, http.StatusForbidden, why)
		return
	}
	if rt.Login.MFA && sess.MFAAt == nil {
		h.edgeDenied(w, http.StatusForbidden, "Diese Route verlangt einen zweiten Faktor. Richte unter Einstellungen › Persönlich › Sicherheit TOTP oder einen Passkey ein und melde dich damit erneut an.")
		return
	}
	code := h.edge.srv.IssueGrant(host, u.ID, path)
	scheme, port := "http", 0
	hp, sp := h.edge.srv.Ports()
	if rt.TLS {
		scheme = "https"
		if sp != 443 {
			port = sp
		}
	} else if hp != 80 {
		port = hp
	}
	target := scheme + "://" + host
	if port != 0 {
		target += ":" + strconv.Itoa(port)
	}
	h.audit(withActor(r.Context(), actor{Type: "user", Name: u.Username}), auditEntry{Action: "edge.login", ResourceType: "proxy-route",
		ResourceID: rt.ID, ResourceName: host, Outcome: outcomeSuccess, TenantID: rt.TenantID})
	// host is the hostname of the route (checked above), not free request data.
	http.Redirect(w, r, target+edge.SSOPath+"?code="+url.QueryEscape(code), http.StatusSeeOther) //nolint:gosec // see above
}

func (h *handlers) edgeDenied(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(msg + "\n"))
}

// ---- certificates ----

// edgeCertStatus mirrors the state of a certificate of Edge into the
// certificate cache and notifies about failures and expiry.
func (h *handlers) edgeCertStatus(ctx context.Context, cs edge.CertStatus) {
	uctx := store.Unscoped(ctx)
	if h.ingressMode(uctx) != IngressEdge {
		return
	}
	known, _ := h.opts.Store.ListProxyCertificates(uctx)
	k := store.ProxyCertificate{Name: cs.Name}
	for _, x := range known {
		if x.Name == cs.Name {
			k = x
		}
	}
	k.Status, k.Issuer, k.NotAfter, k.LastAttempt, k.LastError = cs.Status, cs.Issuer, cs.NotAfter, cs.LastAttempt, cs.Error
	if note, msg := certNotification(k, time.Now()); note != "" && note != k.Notified {
		k.Notified = note
		msg.body = strings.Replace(msg.body, "GateControl", "CON10ER Edge", 1)
		if d, ok := strings.CutPrefix(cs.Name, "*."); ok {
			msg.link = "/domains/dns/wildcard?domain=" + url.QueryEscape(d)
		}
		h.notify(uctx, h.routeEnv(uctx, cs.Name), msg)
	}
	_ = h.opts.Store.PutProxyCertificate(uctx, k)
}

func (h *handlers) routeEnv(ctx context.Context, host string) string {
	rows, _ := h.opts.Store.ListProxyRoutes(ctx, "")
	for _, r := range rows {
		if r.Hostname == host {
			return r.EnvironmentID
		}
	}
	return ""
}

// clearProxyCertificates empties the certificate cache when the entrance
// changes (the new entrance reports its own certificates).
func (h *handlers) clearProxyCertificates(ctx context.Context) {
	list, _ := h.opts.Store.ListProxyCertificates(ctx)
	for _, c := range list {
		_ = h.opts.Store.DeleteProxyCertificate(ctx, c.Name)
	}
}

// ---- access log ----

func (h *handlers) edgeAccess(a edge.Access) {
	select {
	case h.edge.logCh <- a:
	default: // full: drop rather than slow down requests
	}
}

func (h *handlers) edgeLogWriter(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	var batch []store.EdgeAccess
	enabled, checked := true, time.Time{}
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := h.opts.Store.AddEdgeAccess(context.WithoutCancel(ctx), batch); err != nil {
			h.log.Debug("edge access log", "error", err)
		}
		batch = batch[:0]
	}
	for {
		select {
		case <-ctx.Done():
			flush()
			return
		case a := <-h.edge.logCh:
			if time.Since(checked) > 30*time.Second {
				enabled, checked = h.loadEdgeSettings(store.Unscoped(ctx)).AccessLog, time.Now()
			}
			if !enabled {
				continue
			}
			batch = append(batch, store.EdgeAccess{At: a.At.UTC(), TenantID: a.TenantID, RouteID: a.RouteID, Host: a.Host, Method: a.Method,
				Path: truncate(a.Path, 512), Status: a.Status, DurationMS: int(a.Duration.Milliseconds()), Bytes: a.Bytes, ClientIP: a.ClientIP,
				LocalIP: a.LocalIP, Note: a.Note})
			if len(batch) >= 200 {
				flush()
			}
		case <-t.C:
			flush()
		}
	}
}

func (h *handlers) pruneEdgeLog(ctx context.Context, s edgeSettings) {
	if time.Since(h.edge.pruned) < time.Hour {
		return
	}
	h.edge.pruned = time.Now()
	if n, err := h.opts.Store.PruneEdgeAccess(ctx, time.Now().AddDate(0, 0, -s.AccessLogDays)); err == nil && n > 0 {
		h.log.Info("edge access log pruned", "entries", n)
	}
}

// ---- DNS targets ----

// ingressTargets are the addresses the DNS records of a tenant's routes
// point to: GateControl, or with Edge the own address of the tenant, else
// the public address of the server.
func (h *handlers) ingressTargets(ctx context.Context, tenantID string) (v4, v6 string, ok bool) {
	switch h.ingressMode(store.Unscoped(ctx)) {
	case IngressGateControl:
		return h.gcTargets(ctx)
	case IngressEdge:
		return h.edgeTargets(ctx, tenantID)
	}
	return "", "", false
}

func (h *handlers) edgeTargets(ctx context.Context, tenantID string) (v4, v6 string, ok bool) {
	if tenantID != "" {
		if addrs, err := h.opts.Store.ListTenantAddresses(store.Unscoped(ctx), tenantID); err == nil {
			for _, a := range addrs {
				if a.Family == "ipv4" && v4 == "" {
					v4 = a.IP
				}
				if a.Family == "ipv6" && v6 == "" {
					v6 = a.IP
				}
			}
		}
		if v4 != "" || v6 != "" {
			return v4, v6, true
		}
	}
	if h.dns == nil {
		return "", "", false
	}
	p4, p6 := h.publicIPs(ctx, false)
	if p4.IsValid() {
		v4 = p4.String()
	}
	if p6.IsValid() {
		v6 = p6.String()
	}
	return v4, v6, v4 != "" || v6 != ""
}

// ---- address checks ----

// edgePortCheck asks Edge on port 80 of ip for its probe and opens a
// connection to port 443: both from the server itself.
func (h *handlers) edgePortCheck(ctx context.Context, ip netip.Addr) (bool, string) {
	if h.edge == nil || h.edge.srv == nil {
		return false, "CON10ER Edge läuft nicht"
	}
	hp, sp := h.edge.srv.Ports()
	cl := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{Proxy: nil}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+netip.AddrPortFrom(ip, uint16(hp)).String()+"/.con10er-edge/probe", nil) //nolint:gosec // port from config
	res, err := cl.Do(req)
	if err != nil {
		return false, "Port " + strconv.Itoa(hp) + ": " + errMessage(err)
	}
	var body struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 4<<10)).Decode(&body)
	_ = res.Body.Close()
	if body.ID != h.edge.probeID {
		return false, "Port " + strconv.Itoa(hp) + " antwortet, aber nicht CON10ER Edge"
	}
	var d net.Dialer
	dctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	c, err := d.DialContext(dctx, "tcp", netip.AddrPortFrom(ip, uint16(sp)).String()) //nolint:gosec // port from config
	if err != nil {
		return false, "Port " + strconv.Itoa(sp) + ": " + errMessage(err)
	}
	_ = c.Close()
	return true, ""
}

// checkEdgePorts checks port 80/443 on the addresses of the server.
func (h *handlers) checkEdgePorts(ctx context.Context, server []InterfaceAddr) {
	if h.edge == nil {
		return
	}
	var wg sync.WaitGroup
	for _, a := range server {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, msg := h.edgePortCheck(ctx, a.IP)
			h.edge.mu.Lock()
			h.edge.ports[a.IP] = portCheck{ok: ok, err: msg}
			h.edge.mu.Unlock()
		}()
	}
	wg.Wait()
}

func (h *handlers) edgePortResult(ip netip.Addr) (portCheck, bool) {
	if h.edge == nil {
		return portCheck{}, false
	}
	h.edge.mu.Lock()
	defer h.edge.mu.Unlock()
	c, ok := h.edge.ports[ip]
	return c, ok
}

// agentInfo is a small helper for the hosts list.
func (h *handlers) agentInfo(envID string) agent.Info {
	if h.opts.Hub == nil {
		return agent.Info{}
	}
	i, _ := h.opts.Hub.Info(envID)
	return i
}
