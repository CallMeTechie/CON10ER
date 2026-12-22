package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/edgeproxy"
	"github.com/callmetechie/con10er/internal/gatecontrol"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/runtimes"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// GatewayOptions configures the GateControl connection and the gateways
// on the hosts (M25, M29).
type GatewayOptions struct {
	// Image overrides the gateway image (default gatecontrol.DefaultImage,
	// CON10ER_GATEWAY_IMAGE).
	Image string
	// UIUpstream is host:port where gateways reach the web interface of
	// CON10ER; empty means detect it (own container or host gateway).
	UIUpstream string
	// ListenAddr is the plain listener of the server (CON10ER_LISTEN), for
	// the port the gateways reach the web interface on.
	ListenAddr string
	// Interval is how often gateways, routes and certificates are synced
	// (default 1 minute; negative disables the loop).
	Interval time.Duration
	// HTTP replaces the HTTP client to GateControl (tests).
	HTTP *http.Client
	// Cmd replaces the command of the gateway container (tests with a
	// placeholder image).
	Cmd []string
}

// Settings keys of routes and GateControl.
const (
	settingProxy          = "proxy.settings"
	settingGCConnection   = "gatecontrol.connection"
	settingGCInstallation = "gatecontrol.installationId"
	// proxyRenewDays: certificates count as expiring this many days before they run out.
	proxyRenewDays         = 20
	proxyExpiringThreshold = proxyRenewDays * 24 * time.Hour
	gcTokenAAD             = "gatecontrol-token"
	gatewayEnvAAD          = "gateway-env:"
)

// Notification events of GateControl, the gateways and the certificates.
const (
	eventGatewayFailed      = "gateway.failed"
	eventGatewayOffline     = "gateway.offline"
	eventRouteConflict      = "gatecontrol.conflict"
	eventCertificateFailed  = "certificate.failed"
	eventCertificateExpires = "certificate.expiring"
)

func init() {
	notificationEvents = append(notificationEvents,
		eventInfo{eventGatewayFailed, "Das Gateway eines Hosts ließ sich nicht einrichten oder starten", sevError},
		eventInfo{eventGatewayOffline, "GateControl hört das Gateway eines Hosts nicht mehr (kein Herzschlag)", sevWarning},
		eventInfo{eventRouteConflict, "GateControl hat eine Route nicht übernommen (Hostname oder Port gibt es dort schon, Lizenz, Fehler)", sevWarning},
		eventInfo{eventCertificateFailed, "GateControl konnte ein Zertifikat nicht ausstellen", sevError},
		eventInfo{eventCertificateExpires, "Ein Zertifikat läuft bald ab und wurde noch nicht erneuert", sevWarning},
	)
}

// proxySettings is stored as JSON under proxy.settings.
type proxySettings struct {
	Defaults routes.Defaults `json:"defaults"`
}

func defaultProxySettings() proxySettings { return proxySettings{Defaults: routes.DefaultDefaults()} }

// gcSync is the result of the last route sync.
type gcSync struct {
	At        time.Time `json:"at"`
	Routes    int       `json:"routes"`
	Changed   int       `json:"changed"`
	Conflicts int       `json:"conflicts"`
	Errors    int       `json:"errors"`
	Error     string    `json:"error,omitempty"`
	Hash      string    `json:"hash,omitempty"`
}

// gcConnection is stored as JSON under gatecontrol.connection. Token is
// sealed with the server key.
type gcConnection struct {
	URL         string            `json:"url"`
	Token       []byte            `json:"token"`
	Name        string            `json:"name"`
	ConnectedAt time.Time         `json:"connectedAt"`
	ConnectedBy string            `json:"connectedBy"`
	Info        *gatecontrol.Info `json:"info,omitempty"`
	CheckedAt   *time.Time        `json:"checkedAt,omitempty"`
	Error       string            `json:"error,omitempty"`
	ErrorCode   string            `json:"errorCode,omitempty"`
	LastSync    *gcSync           `json:"lastSync,omitempty"`
}

// gatewayRuntime is what the last apply found out about a host.
type gatewayRuntime struct {
	container string   // state of the container
	networks  []string // networks the gateway should join
	report    *gatecontrol.Gateway
	// check is the last test by GateControl (V0.2), checkErr its error.
	check     *gatecontrol.CheckResult
	checkErr  string
	checkedAt time.Time
}

type gcState struct {
	mu     sync.Mutex
	connMu sync.Mutex // read-modify-write of the connection setting
	syncMu sync.Mutex // one route sync at a time
	locks  map[string]*sync.Mutex
	hosts  map[string]*gatewayRuntime
	// problems and reachable per route ID (last sync).
	problems  map[string]string
	reachable map[string]bool
	wg        sync.WaitGroup
	pending   bool // a route sync is queued
}

func newGCState() *gcState {
	return &gcState{locks: map[string]*sync.Mutex{}, hosts: map[string]*gatewayRuntime{}, problems: map[string]string{},
		reachable: map[string]bool{}}
}

func (s *gcState) lock(envID string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.locks[envID]
	if !ok {
		l = &sync.Mutex{}
		s.locks[envID] = l
	}
	return l
}

func (s *gcState) runtime(envID string) *gatewayRuntime {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.hosts[envID]
	if !ok {
		r = &gatewayRuntime{}
		s.hosts[envID] = r
	}
	return r
}

func (s *gcState) snapshot(envID string) gatewayRuntime {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.hosts[envID]; ok {
		return *r
	}
	return gatewayRuntime{}
}

func (s *gcState) routeState(id string) (string, *bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.reachable[id]; ok {
		return s.problems[id], &v
	}
	return s.problems[id], nil
}

func (h *handlers) gatewayImage() string {
	if h.opts.Gateway.Image != "" {
		return h.opts.Gateway.Image
	}
	return gatecontrol.DefaultImage
}

// imageVersion returns the tag of an image reference ("" without one).
func imageVersion(image string) string {
	ref, _, _ := strings.Cut(image, "@")
	i := strings.LastIndexByte(ref, ':')
	if i < 0 || strings.Contains(ref[i:], "/") {
		return ""
	}
	return strings.TrimPrefix(ref[i+1:], "v")
}

func (h *handlers) loadProxySettings(ctx context.Context) (proxySettings, error) {
	s := defaultProxySettings()
	v, ok, err := h.opts.Store.LookupSetting(ctx, settingProxy)
	if err != nil || !ok {
		return s, err
	}
	if err := json.Unmarshal([]byte(v), &s); err != nil {
		return defaultProxySettings(), nil
	}
	return s, nil
}

// toRoute converts a stored route into the route model.
func toRoute(r store.ProxyRoute) routes.Route {
	out := routes.Route{ID: r.ID, Kind: r.Kind, Hostname: r.Hostname, PathPrefix: r.PathPrefix, EntryPort: r.EntryPort,
		TargetKind: r.TargetKind, Project: r.TargetProject, Service: r.TargetService, Port: r.TargetPort, TLS: r.TLSMode,
		RouteLogin: r.RouteLogin, StripPrefix: r.StripPrefix, Enabled: r.Enabled}
	_ = json.Unmarshal([]byte(r.Options), &out.Options)
	return out
}

// ---- connection ----

var errGCNotConnected = errStatus(http.StatusConflict, "gatecontrol_not_connected",
	"CON10ER ist nicht mit GateControl verbunden (Domains › GateControl); ohne GateControl sind die Dienste nur intern erreichbar")

// installationID returns the stable ID of this installation (created on first use).
func (h *handlers) installationID(ctx context.Context) (string, error) {
	if v, ok, err := h.opts.Store.LookupSetting(ctx, settingGCInstallation); err != nil {
		return "", err
	} else if ok && v != "" {
		return v, nil
	}
	id := newInstallationID()
	if err := h.opts.Store.SetSetting(ctx, settingGCInstallation, id); err != nil {
		return "", err
	}
	return id, nil
}

// loadGCConnection returns the stored connection (ok false without one).
func (h *handlers) loadGCConnection(ctx context.Context) (gcConnection, bool, error) {
	var c gcConnection
	v, ok, err := h.opts.Store.LookupSetting(ctx, settingGCConnection)
	if err != nil || !ok || v == "" {
		return c, false, err
	}
	if err := json.Unmarshal([]byte(v), &c); err != nil || c.URL == "" || len(c.Token) == 0 {
		return c, false, nil
	}
	return c, true, nil
}

func (h *handlers) saveGCConnection(ctx context.Context, c gcConnection) error {
	raw, _ := json.Marshal(c)
	return h.opts.Store.SetSetting(ctx, settingGCConnection, string(raw))
}

// updateGCConnection changes the stored connection under the lock (no-op
// without a connection).
func (h *handlers) updateGCConnection(ctx context.Context, fn func(c *gcConnection)) {
	h.gc.connMu.Lock()
	defer h.gc.connMu.Unlock()
	c, ok, err := h.loadGCConnection(ctx)
	if err != nil || !ok {
		return
	}
	fn(&c)
	_ = h.saveGCConnection(ctx, c)
}

// newGCClient returns a client for url and token.
func (h *handlers) newGCClient(ctx context.Context, url, token string) (*gatecontrol.Client, error) {
	id, err := h.installationID(ctx)
	if err != nil {
		return nil, err
	}
	return &gatecontrol.Client{BaseURL: url, Token: token, InstallationID: id, HTTP: h.opts.Gateway.HTTP}, nil
}

// gcClient returns the client of the stored connection (errGCNotConnected without one).
func (h *handlers) gcClient(ctx context.Context) (*gatecontrol.Client, gcConnection, error) {
	c, ok, err := h.loadGCConnection(ctx)
	if err != nil {
		return nil, c, err
	}
	if !ok {
		return nil, c, errGCNotConnected
	}
	if h.opts.Secrets == nil {
		return nil, c, errStatus(http.StatusServiceUnavailable, "no_secret_key", "Kein Schlüssel für Secrets konfiguriert")
	}
	token, err := h.opts.Secrets.Open(c.Token, gcTokenAAD)
	if err != nil {
		return nil, c, errStatus(http.StatusConflict, "gatecontrol_token", "Das Token für GateControl lässt sich nicht entschlüsseln; verbinde neu")
	}
	cl, err := h.newGCClient(ctx, c.URL, string(token))
	return cl, c, err
}

// gcTargets are the public addresses of GateControl: the target of all
// DNS records of routes (empty without a connection).
func (h *handlers) gcTargets(ctx context.Context) (v4, v6 string, ok bool) {
	if h.opts.Store == nil {
		return "", "", false
	}
	c, connected, err := h.loadGCConnection(ctx)
	if err != nil || !connected || c.Info == nil {
		return "", "", false
	}
	return c.Info.PublicIPv4, c.Info.PublicIPv6, c.Info.PublicIPv4 != "" || c.Info.PublicIPv6 != ""
}

// refreshGCInfo asks GateControl for its info and caches it; a change of
// its public addresses rebuilds the DNS zones.
func (h *handlers) refreshGCInfo(ctx context.Context) (gatecontrol.Info, error) {
	cl, conn, err := h.gcClient(ctx)
	if err != nil {
		return gatecontrol.Info{}, err
	}
	info, err := cl.Info(ctx)
	if err == nil {
		err = info.CheckLevel()
	}
	now := time.Now().UTC()
	changed := false
	h.updateGCConnection(ctx, func(c *gcConnection) {
		c.CheckedAt = &now
		if err != nil {
			c.Error, c.ErrorCode = err.Error(), gcErrorCode(err)
			return
		}
		old := c.Info
		changed = old == nil || old.PublicIPv4 != info.PublicIPv4 || old.PublicIPv6 != info.PublicIPv6
		c.Info, c.Error, c.ErrorCode = &info, "", ""
	})
	if changed && conn.URL != "" {
		h.kickDNS() // records of the routes point to GateControl
	}
	return info, err
}

func gcErrorCode(err error) string {
	var e *gatecontrol.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return "invalid"
}

// gcHTTPError turns an error of GateControl into an API error.
func gcHTTPError(err error) error {
	var e *gatecontrol.Error
	if !errors.As(err, &e) {
		return errStatus(http.StatusBadGateway, "gatecontrol", err.Error())
	}
	status := http.StatusBadGateway
	switch e.Code {
	case gatecontrol.CodeUnauthorized, gatecontrol.CodeForbiddenScope, gatecontrol.CodeInstallationMismatch:
		status = http.StatusConflict
	case gatecontrol.CodeLicenseLimit:
		status = http.StatusPaymentRequired
	case gatecontrol.CodeConflictDomain, gatecontrol.CodeConflictPort:
		status = http.StatusConflict
	case gatecontrol.CodeInvalid:
		status = http.StatusBadRequest
	}
	return errStatus(status, "gatecontrol_"+e.Code, e.Error())
}

// ---- gateways ----

// gatewaySupported reports whether a gateway can run on a host and why not.
func gatewaySupported(env store.Environment) (bool, string) {
	if isSlot(env) {
		return false, "Domains in der CON10ER Cloud gehen über CON10ER Edge"
	}
	if runtimes.Runtime(env.Runtime) == runtimes.Kubernetes {
		// The container gateway (1.61) only dials addresses in the subnets
		// of its own interfaces (host guard, contract §5.2); Services of a
		// cluster are outside of them. CON10ER Edge reaches them (M31).
		return false, "Das GateControl-Gateway erreicht Kubernetes-Services erst mit einem Kubernetes-Profil (Vertrag); nutze bis dahin CON10ER Edge als Eingang"
	}
	if !runtimes.Runtime(env.Runtime).DockerAPI() && env.Runtime != "" {
		return false, "Gateways gibt es für Docker und Podman"
	}
	return true, ""
}

// gatewayCapable reports whether a host appears in the gateway lists.
func gatewayCapable(env store.Environment) bool {
	return runtimes.Runtime(env.Runtime).DockerAPI() || env.Runtime == "" || env.Runtime == string(runtimes.Kubernetes)
}

// uiUpstream finds where the gateway of an environment reaches the CON10ER
// web interface: the configured address, the own container on a shared
// network, or the host gateway when the server runs directly on the host.
func (h *handlers) uiUpstream(ctx context.Context, env store.Environment) (addr string, networks, extraHosts []string) {
	if h.opts.Gateway.UIUpstream != "" {
		return h.opts.Gateway.UIUpstream, nil, nil
	}
	return h.selfEndpoint(ctx, env, listenPort(h))
}

// selfEndpoint finds where a container on the local environment reaches
// this server on port: the own container on a shared network, its address
// on the default bridge, or the host gateway when the server runs directly
// on the host (or in the host network). Other environments get "".
func (h *handlers) selfEndpoint(ctx context.Context, env store.Environment, port string) (addr string, networks, extraHosts []string) {
	if env.Kind != store.EnvironmentLocal {
		return "", nil, nil
	}
	self := h.detectInstall(ctx)
	if self.containerID != "" {
		if c, err := h.opts.Docker.Get(env.ID); err == nil {
			ictx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if res, err := c.ContainerInspect(ictx, self.containerID, client.ContainerInspectOptions{}); err == nil &&
				res.Container.NetworkSettings != nil {
				for n := range res.Container.NetworkSettings.Networks {
					if n == "host" {
						return net.JoinHostPort("host.docker.internal", port), nil, []string{"host.docker.internal:host-gateway"}
					}
					if n != "none" && n != "bridge" {
						return net.JoinHostPort(self.name, port), []string{n}, nil
					}
				}
				for n, ep := range res.Container.NetworkSettings.Networks {
					if n == "bridge" && ep != nil && ep.IPAddress.IsValid() {
						return net.JoinHostPort(ep.IPAddress.String(), port), nil, nil
					}
				}
			}
		}
	}
	return net.JoinHostPort("host.docker.internal", port), nil, []string{"host.docker.internal:host-gateway"}
}

// listenPort is the port of the plain listener (CON10ER_LISTEN).
func listenPort(h *handlers) string {
	if h.opts.PublicURL != "" {
		if u, err := url.Parse(h.opts.PublicURL); err == nil && u.Port() != "" && u.Scheme == "http" {
			return u.Port()
		}
	}
	if l := h.opts.Gateway.ListenAddr; l != "" {
		if _, p, err := net.SplitHostPort(l); err == nil && p != "" {
			return p
		}
	}
	return "8080"
}

// hostTargets resolves the targets of the routes of a host: Docker DNS
// names and the networks the gateway joins, plus the web interface.
type hostTargets struct {
	targets    map[string]gatecontrol.Target
	found      map[string]bool
	networks   []string
	extraHosts []string
	// allow are targets outside the project networks the gateway may
	// reach (GC_ALLOW_TARGETS, contract §10.5): the web interface of
	// CON10ER when it is not reached through a shared network.
	allow []string
	// problems are routes without a target and why (Swarm: the network of
	// the service is not attachable, M31).
	problems map[string]string
}

func (h *handlers) resolveHostTargets(ctx context.Context, env store.Environment, rows []store.ProxyRoute) (hostTargets, error) {
	out := hostTargets{targets: map[string]gatecontrol.Target{}, found: map[string]bool{}, problems: map[string]string{}}
	var rs []routes.Route
	ui := false
	for _, r := range rows {
		if r.EnvironmentID != env.ID {
			continue
		}
		rr := toRoute(r)
		rs = append(rs, rr)
		if rr.TargetKind == routes.TargetService {
			host := gatecontrol.FallbackHost(rr.Project, rr.Service)
			if env.Runtime == string(runtimes.Swarm) {
				host = edgeproxy.SwarmServiceName(rr.Project, rr.Service) + "." + rr.Project + "_default"
			}
			out.targets[rr.ID] = gatecontrol.Target{Host: host, Port: rr.Port}
		} else {
			ui = true
		}
	}
	c, err := h.opts.Docker.Get(env.ID)
	if err != nil {
		return out, err
	}
	var resolved map[string]gatecontrol.ResolvedTarget
	if env.Runtime == string(runtimes.Swarm) {
		var problems map[string]gatecontrol.SwarmProblem
		resolved, problems = gatecontrol.ResolveSwarmTargets(ctx, c, rs)
		for id, p := range problems {
			out.problems[id] = p.Message
		}
	} else if resolved, err = gatecontrol.ResolveTargets(ctx, c, rs); err != nil {
		return out, err
	}
	for _, r := range rs {
		t, ok := resolved[r.ID]
		if !ok || r.TargetKind != routes.TargetService {
			continue
		}
		out.targets[r.ID] = gatecontrol.Target{Host: t.Host, Port: r.Port}
		out.found[r.ID] = true
		for _, n := range t.Networks {
			if !slices.Contains(out.networks, n) && n != "bridge" && n != "podman" {
				out.networks = append(out.networks, n)
			}
		}
	}
	if ui {
		addr, nws, hosts := h.uiUpstream(ctx, env)
		t, ok := gatecontrol.SplitHostPort(addr)
		for _, r := range rs {
			if r.TargetKind == routes.TargetUI {
				if ok {
					out.targets[r.ID] = t
				}
				out.found[r.ID] = ok
			}
		}
		for _, n := range nws {
			if !slices.Contains(out.networks, n) {
				out.networks = append(out.networks, n)
			}
		}
		out.extraHosts = append(out.extraHosts, hosts...)
		if ok && len(nws) == 0 {
			out.allow = append(out.allow, net.JoinHostPort(t.Host, strconv.Itoa(t.Port)))
		}
	}
	slices.Sort(out.networks)
	return out, nil
}

// applyGateway brings the gateway of an environment in line with the
// database (under the lock of the host): created and paired in
// GateControl, container started with gateway.env in its volume and
// connected to the project networks. Routes are synced afterwards by the
// caller (syncRoutes, for all hosts at once).
func (h *handlers) applyGateway(ctx context.Context, envID string) error {
	l := h.gc.lock(envID)
	l.Lock()
	defer l.Unlock()
	g, err := h.opts.Store.GetGatewayHost(ctx, envID)
	if err != nil {
		return err
	}
	env, err := h.opts.Store.GetEnvironment(ctx, envID)
	if err != nil {
		return err
	}
	if ok, why := gatewaySupported(env); !ok {
		return h.gatewayState(ctx, env, g, "unsupported", why)
	}
	cl, _, err := h.gcClient(ctx)
	if err != nil {
		return h.gatewayFailed(ctx, env, g, errMessage(err))
	}
	if h.opts.Secrets == nil {
		return h.gatewayFailed(ctx, env, g, "Kein Schlüssel für Secrets konfiguriert")
	}

	// 1. The gateway in GateControl, paired.
	in := gatecontrol.GatewayInput{ExternalRef: envID, Name: env.Name, Transport: g.Mode}
	if g.Mode == gatecontrol.ModeDirect {
		in.Endpoint = &gatecontrol.Endpoint{Host: g.EndpointHost, Port: g.EndpointPort}
	}
	needPair := g.GCGatewayID == 0 || len(g.EnvSecret) == 0
	var report *gatecontrol.Gateway
	var patchPairing *gatecontrol.Pairing
	if g.GCGatewayID != 0 {
		list, err := cl.Gateways(ctx)
		if err != nil {
			return h.gatewayFailed(ctx, env, g, errMessage(err))
		}
		i := slices.IndexFunc(list, func(x gatecontrol.Gateway) bool { return x.ID == g.GCGatewayID })
		switch {
		case i < 0:
			needPair = true // deleted in GateControl: created again
		case list[i].Transport != g.Mode || g.Mode == gatecontrol.ModeDirect && !sameEndpoint(list[i].Endpoint, in.Endpoint):
			gw, p, err := cl.UpdateGateway(ctx, g.GCGatewayID, gatecontrol.GatewayInput{Transport: g.Mode, Endpoint: in.Endpoint, Name: env.Name})
			if err != nil {
				return h.gatewayFailed(ctx, env, g, errMessage(err))
			}
			// New transport: a new gateway.env, with the code of the PATCH
			// (contract §8.4) or a new one from POST gateways.
			needPair, patchPairing = true, p
			if gw.ID != 0 {
				report = &gw
			}
		default:
			report = &list[i]
		}
	}
	if needPair {
		_ = h.opts.Store.SetGatewayState(ctx, envID, "pairing", "")
		var gw gatecontrol.Gateway
		var pairing gatecontrol.Pairing
		if patchPairing != nil && report != nil {
			gw, pairing = *report, *patchPairing
		} else {
			var err error
			if gw, pairing, err = cl.CreateGateway(ctx, in); err != nil {
				return h.gatewayFailed(ctx, env, g, errMessage(err))
			}
		}
		envFile, err := cl.Pair(ctx, pairing.Code)
		if err != nil {
			return h.gatewayFailed(ctx, env, g, errMessage(err))
		}
		sealed := h.opts.Secrets.Seal(envFile, gatewayEnvAAD+envID)
		if err := h.opts.Store.SetGatewayPairing(ctx, envID, gw.ID, sealed); err != nil {
			return err
		}
		g.GCGatewayID, g.EnvSecret = gw.ID, sealed
		report = &gw
		h.audit(ctx, auditEntry{Action: "gateway.pair", ResourceType: "gateway", ResourceID: envID, ResourceName: env.Name, EnvironmentID: envID,
			Outcome: outcomeSuccess, Details: map[string]any{"gatecontrolId": gw.ID, "mode": g.Mode}})
	}
	envFile, err := h.opts.Secrets.Open(g.EnvSecret, gatewayEnvAAD+envID)
	if err != nil {
		_ = h.opts.Store.SetGatewayPairing(ctx, envID, g.GCGatewayID, nil)
		return h.gatewayFailed(ctx, env, g, "gateway.env lässt sich nicht entschlüsseln; die Kopplung wird wiederholt")
	}

	// 2. The container, its networks.
	dc, err := h.opts.Docker.Get(envID)
	if err != nil {
		return h.gatewayFailed(ctx, env, g, "Umgebung ist nicht verbunden")
	}
	rows, err := h.opts.Store.ListProxyRoutes(ctx, envID)
	if err != nil {
		return err
	}
	ht, err := h.resolveHostTargets(ctx, env, rows)
	if err != nil {
		return h.gatewayFailed(ctx, env, g, cleanDockerMessage(err))
	}
	eng := gatecontrol.Engine{C: dc}
	image := h.gatewayImage()
	if err := eng.EnsureImage(ctx, image, h.pullAuthFor(ctx, envID, image)); err != nil {
		return h.gatewayFailed(ctx, env, g, cleanDockerMessage(err))
	}
	envFile = withAllowTargets(envFile, ht.allow)
	gen := sha256.Sum256(append(append([]byte{}, g.EnvSecret...), []byte(strings.Join(ht.allow, ","))...))
	sp := gatecontrol.Spec{Image: image, Mode: g.Mode, DirectPort: g.EndpointPort, Networks: ht.networks, ExtraHosts: ht.extraHosts,
		Version: version.Version, EnvGeneration: hex.EncodeToString(gen[:8]), Cmd: h.opts.Gateway.Cmd}
	st, err := eng.Apply(ctx, sp, envFile)
	rt := h.gc.runtime(envID)
	h.gc.mu.Lock()
	rt.networks, rt.container = ht.networks, st.State
	if report != nil {
		rt.report = report
	}
	h.gc.mu.Unlock()
	if err != nil {
		return h.gatewayFailed(ctx, env, g, cleanDockerMessage(err))
	}
	if st.State != "running" {
		return h.gatewayFailed(ctx, env, g, "Der Gateway-Container läuft nicht ("+st.State+")")
	}
	state := "pairing"
	if report != nil && report.Paired {
		state = "offline"
		if report.Alive {
			state = "running"
		}
	}
	return h.gatewayState(ctx, env, g, state, "")
}

// withAllowTargets sets GC_ALLOW_TARGETS in a gateway.env (at most 4
// host:port entries; none removes the line). GateControl does not send it;
// CON10ER adds it for the web interface (contract §10.5).
func withAllowTargets(env []byte, allow []string) []byte {
	var lines []string
	for _, l := range strings.Split(strings.TrimRight(string(env), "\n"), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "GC_ALLOW_TARGETS=") {
			lines = append(lines, l)
		}
	}
	if len(allow) > 4 {
		allow = allow[:4]
	}
	if len(allow) > 0 {
		lines = append(lines, "GC_ALLOW_TARGETS="+strings.Join(allow, ","))
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func sameEndpoint(a, b *gatecontrol.Endpoint) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Host == b.Host && a.Port == b.Port
}

func (h *handlers) gatewayState(ctx context.Context, env store.Environment, g store.GatewayHost, state, msg string) error {
	if err := h.opts.Store.SetGatewayState(ctx, env.ID, state, msg); err != nil {
		return err
	}
	if state == "offline" && g.State == "running" {
		h.notify(ctx, env.ID, message{event: eventGatewayOffline, severity: sevWarning, title: "Gateway auf " + env.Name + " offline",
			body: "GateControl hört das Gateway nicht mehr; die Routen dieses Hosts sind nicht erreichbar.", link: "/domains/gatecontrol"})
	}
	return nil
}

// gatewayFailed records an error and notifies when it is new.
func (h *handlers) gatewayFailed(ctx context.Context, env store.Environment, g store.GatewayHost, msg string) error {
	if err := h.opts.Store.SetGatewayState(ctx, env.ID, "error", msg); err != nil {
		return err
	}
	if g.State != "error" || g.Message != msg {
		h.notify(ctx, env.ID, message{event: eventGatewayFailed, severity: sevError,
			title: "Gateway auf " + env.Name + " fehlgeschlagen", body: msg, link: "/domains/gatecontrol"})
	}
	return errors.New(msg)
}

// ---- routes ----

// syncRoutes sends all routes to GateControl (PUT routes) and stores the
// results; unchanged specs are only sent again with force or after an
// error. Then it reads the protection of the routes.
func (h *handlers) syncRoutes(ctx context.Context, force bool) error {
	h.gc.syncMu.Lock()
	defer h.gc.syncMu.Unlock()
	h.gc.mu.Lock()
	h.gc.pending = false
	h.gc.mu.Unlock()
	rows, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return err
	}
	cl, conn, err := h.gcClient(ctx)
	if err != nil {
		now := time.Now().UTC()
		for _, r := range rows {
			if r.Sync.Status != "skipped" || r.Sync.Code != "not_connected" {
				_ = h.opts.Store.SetProxyRouteSync(ctx, r.ID, store.RouteSync{Status: "skipped", Code: "not_connected",
					Message: "Keine Verbindung zu GateControl: nur intern erreichbar", SyncedAt: &now})
			}
		}
		return err
	}
	gws, err := h.opts.Store.ListGatewayHosts(ctx)
	if err != nil {
		return err
	}
	gwID := map[string]int{}
	for _, g := range gws {
		if g.GCGatewayID != 0 && len(g.EnvSecret) > 0 {
			gwID[g.EnvironmentID] = g.GCGatewayID
		}
	}
	settings, err := h.loadProxySettings(ctx)
	if err != nil {
		return err
	}
	// Targets per host (fallback names when a host is not reachable).
	envIDs := map[string]bool{}
	for _, r := range rows {
		envIDs[r.EnvironmentID] = true
	}
	targets := map[string]gatecontrol.Target{}
	found := map[string]bool{}
	swarmProblems := map[string]string{}
	for envID := range envIDs {
		env, err := h.opts.Store.GetEnvironment(ctx, envID)
		if err != nil {
			continue
		}
		ht, _ := h.resolveHostTargets(ctx, env, rows)
		for id, t := range ht.targets {
			targets[id] = t
		}
		for id, ok := range ht.found {
			found[id] = ok
		}
		for id, p := range ht.problems {
			swarmProblems[id] = p
		}
	}
	items := make([]gatecontrol.Item, 0, len(rows))
	for _, r := range rows {
		items = append(items, gatecontrol.Item{Route: toRoute(r), GatewayID: gwID[r.EnvironmentID], Target: targets[r.ID]})
	}
	built := gatecontrol.Build(items, settings.Defaults, conn.Info != nil && conn.Info.HasCapability(gatecontrol.CapV02))
	for id, p := range swarmProblems {
		if _, ok := built.Problems[id]; !ok {
			if built.Problems == nil {
				built.Problems = map[string]string{}
			}
			built.Problems[id] = p
		}
	}
	h.gc.mu.Lock()
	h.gc.problems, h.gc.reachable = built.Problems, found
	h.gc.mu.Unlock()

	hash := built.Hash()
	if !force && conn.LastSync != nil && conn.LastSync.Hash == hash && conn.LastSync.Error == "" && conn.LastSync.Errors == 0 && conn.LastSync.Conflicts == 0 &&
		!slices.ContainsFunc(rows, func(r store.ProxyRoute) bool { return r.Sync.Status == "pending" }) {
		return h.readProtection(ctx, cl, rows, built)
	}
	now := time.Now().UTC()
	res, err := cl.PutRoutes(ctx, built.Specs)
	if err != nil {
		h.updateGCConnection(ctx, func(c *gcConnection) {
			c.LastSync = &gcSync{At: now, Routes: len(built.Specs), Error: err.Error()}
		})
		return err
	}
	byRef := map[string]gatecontrol.RouteResult{}
	for _, x := range res.Results {
		byRef[x.ExternalRef] = x
	}
	st := gcSync{At: now, Routes: len(built.Specs), Hash: hash}
	envNames := map[string]string{}
	for _, r := range rows {
		s := store.RouteSync{SyncedAt: &now, Protection: r.Sync.Protection}
		ref := built.Ref[r.ID]
		x, ok := byRef[ref]
		switch {
		case ref == "":
			s.Status, s.Code, s.Message = "skipped", "problem", built.Problems[r.ID]
		case !ok:
			s.Status, s.Code, s.Message = "error", "missing_result", "GateControl hat zu dieser Route nichts gemeldet"
		default:
			s.Status, s.GCRouteID, s.UIURL = x.Status, x.ID, x.UIURL
			if x.Error != nil {
				s.Code, s.Message = x.Error.Code, x.Error.Message
			}
		}
		if ref == r.ID && ok {
			switch x.Status {
			case gatecontrol.StatusApplied:
				st.Changed++
			case gatecontrol.StatusConflict:
				st.Conflicts++
			case gatecontrol.StatusError:
				st.Errors++
			}
		}
		if (s.Status == gatecontrol.StatusConflict || s.Status == gatecontrol.StatusError) && (r.Sync.Status != s.Status || r.Sync.Code != s.Code) {
			name, ok := envNames[r.EnvironmentID]
			if !ok {
				if env, err := h.opts.Store.GetEnvironment(ctx, r.EnvironmentID); err == nil {
					name = env.Name
				}
				envNames[r.EnvironmentID] = name
			}
			h.notify(ctx, r.EnvironmentID, message{event: eventRouteConflict, severity: sevWarning,
				title: "GateControl hat " + routeName(r) + " nicht übernommen", body: s.Message + " (" + s.Code + ", Host " + name + ")",
				link: "/domains/gatecontrol"})
		}
		if err := h.opts.Store.SetProxyRouteSync(ctx, r.ID, s); err != nil && !isStoreNotFound(err) {
			return err
		}
	}
	h.updateGCConnection(ctx, func(c *gcConnection) { c.LastSync = &st })
	rows, _ = h.opts.Store.ListProxyRoutes(ctx, "")
	return h.readProtection(ctx, cl, rows, built)
}

// readProtection stores the protection GateControl reports per route.
func (h *handlers) readProtection(ctx context.Context, cl *gatecontrol.Client, rows []store.ProxyRoute, built gatecontrol.BuildResult) error {
	states, err := cl.Routes(ctx)
	if err != nil {
		return err
	}
	byRef := map[string]gatecontrol.RouteState{}
	for _, s := range states {
		byRef[s.ExternalRef] = s
	}
	for _, r := range rows {
		s, ok := byRef[built.Ref[r.ID]]
		if !ok || s.Protection == nil {
			continue
		}
		raw, _ := json.Marshal(s.Protection)
		if string(raw) == r.Sync.Protection && r.Sync.UIURL == s.UIURL {
			continue
		}
		next := r.Sync
		next.Protection, next.UIURL = string(raw), s.UIURL
		if s.ID != 0 {
			next.GCRouteID = s.ID
		}
		_ = h.opts.Store.SetProxyRouteSync(ctx, r.ID, next)
	}
	return nil
}

func routeName(r store.ProxyRoute) string {
	if r.Kind == routes.KindTCP {
		return r.Hostname + ":" + strconv.Itoa(r.EntryPort)
	}
	return r.Hostname + r.PathPrefix
}

// readGateways stores what GateControl reports about the gateways
// (heartbeat, version) and moves their state between running and offline.
func (h *handlers) readGateways(ctx context.Context) error {
	cl, _, err := h.gcClient(ctx)
	if err != nil {
		return err
	}
	list, err := cl.Gateways(ctx)
	if err != nil {
		return err
	}
	gws, err := h.opts.Store.ListGatewayHosts(ctx)
	if err != nil {
		return err
	}
	for _, g := range gws {
		i := slices.IndexFunc(list, func(x gatecontrol.Gateway) bool { return x.ID == g.GCGatewayID && g.GCGatewayID != 0 })
		if i < 0 {
			continue
		}
		rep := list[i]
		_ = h.opts.Store.SetGatewayReport(ctx, g.EnvironmentID, rep.Version, rep.ConfigHash, rep.LastSeen)
		rt := h.gc.runtime(g.EnvironmentID)
		h.gc.mu.Lock()
		rt.report = &rep
		h.gc.mu.Unlock()
		if g.State != "running" && g.State != "offline" && g.State != "pairing" {
			continue
		}
		next := "pairing"
		if rep.Paired {
			next = "offline"
			if rep.Alive {
				next = "running"
			}
		}
		if next != g.State {
			if env, err := h.opts.Store.GetEnvironment(ctx, g.EnvironmentID); err == nil {
				_ = h.gatewayState(ctx, env, g, next, "")
			}
		}
	}
	return nil
}

// ---- certificates ----

// certStatus computes the state of a cached certificate.
func certStatus(c store.ProxyCertificate, now time.Time) string {
	switch c.Status {
	case "error":
		return "failed"
	case "paused":
		return "paused"
	case "pending":
		return "pending"
	}
	switch {
	case c.NotAfter == nil:
		return "pending"
	case !c.NotAfter.After(now):
		return "failed"
	case c.NotAfter.Sub(now) < proxyExpiringThreshold:
		return "expiring"
	}
	return "valid"
}

// syncCertificates caches the certificates of GateControl and notifies
// about failures and certificates about to expire.
func (h *handlers) syncCertificates(ctx context.Context) error {
	cl, _, err := h.gcClient(ctx)
	if err != nil {
		return err
	}
	list, err := cl.Certificates(ctx)
	if err != nil {
		return err
	}
	known, err := h.opts.Store.ListProxyCertificates(ctx)
	if err != nil {
		return err
	}
	byName := map[string]store.ProxyCertificate{}
	for _, k := range known {
		byName[k.Name] = k
	}
	rows, _ := h.opts.Store.ListProxyRoutes(ctx, "")
	envOf := map[string]string{}
	for _, r := range rows {
		if r.TLSMode != routes.TLSNone {
			envOf[r.Hostname] = r.EnvironmentID
		}
	}
	now := time.Now()
	seen := map[string]bool{}
	for _, c := range list {
		seen[c.Domain] = true
		k := byName[c.Domain]
		k.Name, k.Status, k.Issuer, k.NotAfter, k.LastAttempt = c.Domain, c.Status, c.Issuer, c.NotAfter, c.LastAttempt
		k.LastError = ""
		if c.Error != nil {
			k.LastError = truncate(*c.Error, 1000)
		}
		if note, msg := certNotification(k, now); note != "" && note != k.Notified {
			k.Notified = note
			h.notify(ctx, envOf[k.Name], msg)
		}
		if err := h.opts.Store.PutProxyCertificate(ctx, k); err != nil {
			return err
		}
	}
	for name := range byName {
		if !seen[name] {
			_ = h.opts.Store.DeleteProxyCertificate(ctx, name)
		}
	}
	return nil
}

// certNotification returns the note of the warning due for a certificate
// ("" when none) and its message.
func certNotification(c store.ProxyCertificate, now time.Time) (string, message) {
	if c.Status == "error" && c.LastError != "" {
		at := now
		if c.LastAttempt != nil {
			at = *c.LastAttempt
		}
		return "failed:" + strconv.FormatInt(at.Unix(), 10), message{event: eventCertificateFailed, severity: sevError,
			title: "Zertifikat für " + c.Name + " nicht ausgestellt", body: "GateControl: " + c.LastError, link: "/domains"}
	}
	if c.NotAfter != nil && c.NotAfter.Sub(now) < proxyExpiringThreshold {
		days := int(c.NotAfter.Sub(now).Hours() / 24)
		return "expiring:" + c.NotAfter.Format("2006-01-02"), message{event: eventCertificateExpires, severity: sevWarning,
			title: "Zertifikat für " + c.Name + " läuft ab",
			body: fmt.Sprintf("Das Zertifikat läuft in %d Tagen ab (%s); GateControl hat es bisher nicht erneuert.", days,
				c.NotAfter.Format("02.01.2006")), link: "/domains"}
	}
	return "", message{}
}

// ---- background ----

// gcRound applies the gateways (all or one), syncs the routes and reads
// gateways and certificates.
func (h *handlers) gcRound(ctx context.Context, only string, force bool) {
	if h.ingressMode(store.Unscoped(ctx)) != IngressGateControl {
		return // CON10ER Edge or no entrance: the edge loop owns the route states
	}
	if _, ok, err := h.loadGCConnection(ctx); err != nil || !ok {
		_ = h.syncRoutes(ctx, false) // marks the routes as not synced
		return
	}
	if _, err := h.refreshGCInfo(ctx); err != nil {
		h.log.Debug("gatecontrol info failed", "error", err)
	}
	gws, err := h.opts.Store.ListGatewayHosts(ctx)
	if err == nil {
		for _, g := range gws {
			if only != "" && g.EnvironmentID != only {
				continue
			}
			if err := h.applyGateway(ctx, g.EnvironmentID); err != nil && !isStoreNotFound(err) {
				h.log.Debug("applying gateway failed", "environment", g.EnvironmentID, "error", err)
			}
		}
	}
	if err := h.syncRoutes(ctx, force); err != nil {
		h.log.Debug("route sync failed", "error", err)
	}
	if err := h.readGateways(ctx); err != nil {
		h.log.Debug("reading gateways failed", "error", err)
	}
	if err := h.syncCertificates(ctx); err != nil {
		h.log.Debug("reading certificates failed", "error", err)
	}
}

// kickGateway applies the gateway of a host and syncs the routes in the background.
func (h *handlers) kickGateway(envID string) {
	if h.opts.Store == nil || h.opts.Docker == nil {
		return
	}
	h.gc.wg.Add(1)
	go func() {
		defer h.gc.wg.Done()
		ctx, cancel := context.WithTimeout(h.bg, 5*time.Minute)
		defer cancel()
		h.gcRound(ctx, envID, false)
	}()
}

// kickGateways applies all gateways in the background (force: send the
// routes even when unchanged).
func (h *handlers) kickGateways(force bool) {
	if h.opts.Store == nil || h.opts.Docker == nil {
		return
	}
	h.gc.wg.Add(1)
	go func() {
		defer h.gc.wg.Done()
		ctx, cancel := context.WithTimeout(h.bg, 5*time.Minute)
		defer cancel()
		h.gcRound(ctx, "", force)
	}()
}

// kickRoutes syncs the routes right after a change of routes or stacks
// (and refreshes the networks of the gateway of envID, if any).
func (h *handlers) kickRoutes(envID string) {
	if h.opts.Store == nil || h.opts.Docker == nil {
		return
	}
	h.gc.wg.Add(1)
	go func() {
		defer h.gc.wg.Done()
		ctx, cancel := context.WithTimeout(h.bg, 5*time.Minute)
		defer cancel()
		if envID != "" {
			if _, err := h.opts.Store.GetGatewayHost(ctx, envID); err == nil {
				_ = h.applyGateway(ctx, envID) // new project networks
			}
		}
		if h.ingressMode(store.Unscoped(ctx)) != IngressGateControl {
			return
		}
		if err := h.syncRoutes(ctx, false); err != nil {
			h.log.Debug("route sync failed", "error", err)
		}
	}()
	h.kickEdge()
	h.kickDNS() // authoritative zones answer for the route's host name
}

// releaseGateControlRoutes removes the managed routes of this installation
// from GateControl when another entrance takes over (the gateways stay).
func (h *handlers) releaseGateControlRoutes() {
	if h.gc == nil {
		return
	}
	h.gc.wg.Add(1)
	go func() {
		defer h.gc.wg.Done()
		ctx, cancel := context.WithTimeout(h.bg, 2*time.Minute)
		defer cancel()
		cl, _, err := h.gcClient(ctx)
		if err != nil {
			return
		}
		h.gc.syncMu.Lock()
		defer h.gc.syncMu.Unlock()
		if _, err := cl.PutRoutes(ctx, nil); err != nil {
			h.log.Warn("releasing routes in GateControl failed", "error", err)
		}
		h.updateGCConnection(ctx, func(c *gcConnection) { c.LastSync = nil })
	}()
}

// startGatewayLoop syncs gateways, routes and certificates periodically.
func (h *handlers) startGatewayLoop() {
	h.gc = newGCState()
	if h.opts.Store == nil || h.opts.Docker == nil || h.opts.Gateway.Interval < 0 {
		return
	}
	interval := h.opts.Gateway.Interval
	if interval == 0 {
		interval = time.Minute
	}
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		t := time.NewTicker(interval)
		defer t.Stop()
		first := time.After(5 * time.Second)
		for {
			select {
			case <-h.bg.Done():
				return
			case <-first:
			case <-t.C:
			}
			ctx, cancel := context.WithTimeout(h.bg, interval+4*time.Minute)
			h.gcRound(ctx, "", false)
			cancel()
		}
	}()
}

func newInstallationID() string { return uuid.NewString() }
