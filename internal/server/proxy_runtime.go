package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/cftunnel"
	"github.com/callmetechie/con10er/internal/proxy"
	"github.com/callmetechie/con10er/internal/runtimes"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/tlsserve"
	"github.com/callmetechie/con10er/internal/version"
)

// ProxyOptions configures the built-in proxy (M25) and its certificates (M27).
type ProxyOptions struct {
	// Image overrides the Traefik image (default proxy.DefaultImage).
	Image string
	// ACMEDirectory replaces the Let's Encrypt directory (tests, private CAs).
	ACMEDirectory string
	// ACMECAFile is a PEM file the proxies trust for ACMEDirectory.
	ACMECAFile string
	// UIUpstream is host:port where proxies reach the web interface of
	// CON10ER; empty means detect it (own container or host gateway).
	UIUpstream string
	// DNSResolvers are used for the DNS-01 propagation check.
	DNSResolvers []string
	// SkipPropagationCheck turns lego's DNS propagation check off (tests
	// against a private DNS server).
	SkipPropagationCheck bool
	// TunnelImage overrides the cloudflared image (default cftunnel.DefaultImage).
	TunnelImage string
	// CloudflareAPI replaces the Cloudflare API base URL (tests).
	CloudflareAPI string
	// ListenAddr is the plain listener of the server (CON10ER_LISTEN), for
	// the port the proxies reach the web interface on.
	ListenAddr string
	// Interval is how often the proxies are checked and their certificates
	// read (default 1 minute; negative disables the loop).
	Interval time.Duration
}

// Settings keys of the proxy.
const (
	settingProxy           = "proxy.settings"
	settingACMERegistered  = "proxy.acme.registeredAt"
	proxyRenewDays         = 30
	proxyExpiringThreshold = 20 * 24 * time.Hour
)

// Notification events of the proxy and its certificates.
const (
	eventProxyFailed        = "proxy.failed"
	eventCertificateFailed  = "certificate.failed"
	eventCertificateExpires = "certificate.expiring"
)

// ACMEDNSSource adds DNS providers for DNS-01 from other modules: the DNS
// module (M28) registers CON10ER's own zones with RFC 2136 (TSIG key and
// endpoint of the built-in DNS server) through registerACMEDNSSource.
type ACMEDNSSource func(ctx context.Context) ([]proxy.DNSProvider, error)

// proxySettings is stored as JSON under proxy.settings.
type proxySettings struct {
	Defaults proxy.Defaults `json:"defaults"`
	ACME     proxy.ACME     `json:"acme"`
}

func defaultProxySettings() proxySettings {
	return proxySettings{Defaults: proxy.DefaultDefaults(), ACME: proxy.ACME{DefaultChallenge: proxy.ChallengeHTTP01}}
}

// proxyHostRuntime is what the last apply found out about a host.
type proxyHostRuntime struct {
	problems  map[string]string // route ID → problem
	reachable map[string]bool   // route ID → target found
	logsSince time.Time         // certificate failures read up to here
}

type proxyState struct {
	mu      sync.Mutex
	hosts   map[string]*proxyHostRuntime
	locks   map[string]*sync.Mutex
	sources []ACMEDNSSource
	wg      sync.WaitGroup
	tunnels map[string]*tunnelRuntime // tunnel (M29), see tunnel.go
}

func newProxyState() *proxyState {
	return &proxyState{hosts: map[string]*proxyHostRuntime{}, locks: map[string]*sync.Mutex{}}
}

// registerACMEDNSSource adds a source of DNS-01 providers (see ACMEDNSSource).
func (h *handlers) registerACMEDNSSource(src ACMEDNSSource) {
	h.proxy.mu.Lock()
	defer h.proxy.mu.Unlock()
	h.proxy.sources = append(h.proxy.sources, src)
}

func (s *proxyState) lock(envID string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.locks[envID]
	if !ok {
		l = &sync.Mutex{}
		s.locks[envID] = l
	}
	return l
}

func (s *proxyState) runtime(envID string) *proxyHostRuntime {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.hosts[envID]
	if !ok {
		r = &proxyHostRuntime{problems: map[string]string{}, reachable: map[string]bool{}}
		s.hosts[envID] = r
	}
	return r
}

func (s *proxyState) snapshot(envID string) (map[string]string, map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.hosts[envID]
	if !ok {
		return nil, nil
	}
	return r.problems, r.reachable
}

func (h *handlers) proxyImage() string {
	if h.opts.Proxy.Image != "" {
		return h.opts.Proxy.Image
	}
	return proxy.DefaultImage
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
	if s.ACME.DefaultChallenge == "" {
		s.ACME.DefaultChallenge = proxy.ChallengeHTTP01
	}
	if s.Defaults.AccessLogDays <= 0 {
		s.Defaults.AccessLogDays = proxy.DefaultDefaults().AccessLogDays
	}
	return s, nil
}

// dnsProviders returns the DNS-01 providers with their credentials.
func (h *handlers) dnsProviders(ctx context.Context) ([]proxy.DNSProvider, error) {
	rows, err := h.opts.Store.ListACMEDNSProviders(ctx)
	if err != nil {
		return nil, err
	}
	var out []proxy.DNSProvider
	for _, r := range rows {
		env := map[string]string{}
		if h.opts.Secrets != nil {
			plain, err := h.opts.Secrets.Open(r.Credentials, "acme-dns:"+r.ID)
			if err != nil {
				h.log.WarnContext(ctx, "cannot open DNS provider credentials", "zone", r.Zone, "error", err)
				continue
			}
			_ = json.Unmarshal(plain, &env)
		}
		out = append(out, proxy.DNSProvider{ID: r.ID, Zone: r.Zone, Provider: r.Provider, Env: env})
	}
	h.proxy.mu.Lock()
	sources := slices.Clone(h.proxy.sources)
	h.proxy.mu.Unlock()
	for _, src := range sources {
		more, err := src(ctx)
		if err != nil {
			h.log.WarnContext(ctx, "DNS provider source failed", "error", err)
			continue
		}
		for _, p := range more {
			if !slices.ContainsFunc(out, func(q proxy.DNSProvider) bool { return q.Zone == p.Zone }) {
				out = append(out, p)
			}
		}
	}
	return out, nil
}

// toProxyRoute converts a stored route (basic auth decrypted).
func (h *handlers) toProxyRoute(r store.ProxyRoute) proxy.Route {
	out := proxy.Route{ID: r.ID, Kind: r.Kind, Hostname: r.Hostname, PathPrefix: r.PathPrefix, EntryPort: r.EntryPort,
		TargetKind: r.TargetKind, Project: r.TargetProject, Service: r.TargetService, Port: r.TargetPort, TLS: r.TLSMode,
		CertDomain: r.CertDomain, Enabled: r.Enabled}
	_ = json.Unmarshal([]byte(r.Options), &out.Options)
	if len(r.BasicAuth) > 0 && h.opts.Secrets != nil {
		if plain, err := h.opts.Secrets.Open(r.BasicAuth, "proxy-route:"+r.ID); err == nil {
			for _, l := range strings.Split(string(plain), "\n") {
				if l = strings.TrimSpace(l); l != "" {
					out.BasicAuth = append(out.BasicAuth, l)
				}
			}
		}
	}
	return out
}

// uiUpstream finds where the proxy of an environment reaches the CON10ER
// web interface: the configured address, the own container on a shared
// network, or the host gateway when the server runs directly on the host.
func (h *handlers) uiUpstream(ctx context.Context, env store.Environment) (addr string, networks, extraHosts []string) {
	if h.opts.Proxy.UIUpstream != "" {
		return h.opts.Proxy.UIUpstream, nil, nil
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
	if l := h.opts.Proxy.ListenAddr; l != "" {
		if _, p, err := net.SplitHostPort(l); err == nil && p != "" {
			return p
		}
	}
	return "8080"
}

func proxySwarm(env store.Environment) bool { return env.Runtime == string(runtimes.Swarm) }

// proxyCapable reports whether a host can run the managed proxy.
func proxyCapable(env store.Environment) bool {
	return runtimes.Runtime(env.Runtime).DockerAPI() || env.Runtime == ""
}

// applyProxy brings the proxy of an environment in line with the database.
func (h *handlers) applyProxy(ctx context.Context, envID string) error {
	l := h.proxy.lock(envID)
	l.Lock()
	defer l.Unlock()
	host, err := h.opts.Store.GetProxyHost(ctx, envID)
	if err != nil {
		return err
	}
	env, err := h.opts.Store.GetEnvironment(ctx, envID)
	if err != nil {
		return err
	}
	c, err := h.opts.Docker.Get(envID)
	if err != nil {
		return h.proxyFailed(ctx, env, host, "Umgebung ist nicht verbunden", "")
	}
	eng := proxy.Engine{C: c}
	swarmMode := proxySwarm(env)
	if !host.Enabled {
		if err := eng.Remove(ctx, swarmMode, false); err != nil {
			return h.proxyFailed(ctx, env, host, cleanDockerMessage(err), "")
		}
		return h.opts.Store.SetProxyHostState(ctx, envID, "stopped", "", "")
	}
	settings, err := h.loadProxySettings(ctx)
	if err != nil {
		return err
	}
	providers, err := h.dnsProviders(ctx)
	if err != nil {
		return err
	}
	providers, dnsNetworks, dnsHosts := h.localDNSProviders(ctx, env, providers)
	rows, err := h.opts.Store.ListProxyRoutes(ctx, envID)
	if err != nil {
		return err
	}
	tunnelOn := false
	if t, err := h.opts.Store.GetProxyTunnel(ctx, envID); err == nil && t.Enabled {
		tunnelOn = true
	}
	routes := make([]proxy.Route, 0, len(rows))
	var tcpPorts []int
	ui := false
	for _, r := range rows {
		pr := h.toProxyRoute(r)
		routes = append(routes, pr)
		if pr.Enabled && pr.Kind == proxy.KindTCP {
			tcpPorts = append(tcpPorts, pr.EntryPort)
		}
		if pr.Enabled && pr.TargetKind == proxy.TargetUI {
			ui = true
		}
	}
	targets, err := eng.ResolveTargets(ctx, swarmMode, routes)
	if err != nil {
		return h.proxyFailed(ctx, env, host, cleanDockerMessage(err), "")
	}
	networks, extraHosts := slices.Clone(dnsNetworks), slices.Clone(dnsHosts)
	upstreams := map[string]proxy.Upstream{}
	reachable := map[string]bool{}
	for id, t := range targets {
		upstreams[id] = proxy.Upstream{Addresses: t.Addresses}
		reachable[id] = len(t.Addresses) > 0
		for _, n := range t.Networks {
			if !slices.Contains(networks, n) {
				networks = append(networks, n)
			}
		}
	}
	uiAddr := ""
	if ui {
		var nws, hosts []string
		uiAddr, nws, hosts = h.uiUpstream(ctx, env)
		for _, n := range nws {
			if !slices.Contains(networks, n) {
				networks = append(networks, n)
			}
		}
		for _, x := range hosts {
			if !slices.Contains(extraHosts, x) {
				extraHosts = append(extraHosts, x)
			}
		}
		for _, r := range routes {
			if r.TargetKind == proxy.TargetUI {
				reachable[r.ID] = uiAddr != ""
			}
		}
	}
	if tunnelOn {
		if err := (cftunnel.Engine{C: c}).EnsureNetwork(ctx, swarmMode); err != nil {
			return h.proxyFailed(ctx, env, host, cleanDockerMessage(err), "")
		}
		networks = append(networks, cftunnel.NetworkName)
	}
	slices.Sort(networks)
	static := proxy.StaticInput{Tunnel: tunnelOn, HTTPPort: host.HTTPPort, HTTPSPort: host.HTTPSPort, TCPPorts: tcpPorts, ACME: settings.ACME,
		Providers: providers, DirectoryURL: h.opts.Proxy.ACMEDirectory, DNSResolvers: h.opts.Proxy.DNSResolvers,
		SkipPropagationCheck: h.opts.Proxy.SkipPropagationCheck}
	if h.opts.Proxy.ACMECAFile != "" {
		pem, err := os.ReadFile(h.opts.Proxy.ACMECAFile)
		if err != nil {
			return h.proxyFailed(ctx, env, host, "ACME-CA-Datei nicht lesbar: "+err.Error(), "")
		}
		static.CAPEM = string(pem)
	}
	built := proxy.Build(proxy.BuildInput{Routes: routes, Defaults: settings.Defaults, ACME: settings.ACME, Providers: providers,
		Upstreams: upstreams, UIUpstream: uiAddr, HTTPSPort: host.HTTPSPort, Tunnel: tunnelOn})
	for _, zone := range proxy.ProviderConflicts(providers) {
		for _, r := range routes {
			if p, ok := proxy.ZoneFor(providers, r.Hostname); ok && p.Zone == zone {
				built.Problems[r.ID] = "Für " + zone + " gilt derselbe DNS-Anbieter mit anderen Zugangsdaten; pro Host geht nur ein Zugang je Anbieter"
			}
		}
	}
	rt := h.proxy.runtime(envID)
	h.proxy.mu.Lock()
	rt.problems, rt.reachable = built.Problems, reachable
	h.proxy.mu.Unlock()

	dynamic := built.JSON()
	files := []proxy.File{{Path: "dynamic/" + proxy.DynamicFile, Data: dynamic}}
	if static.CAPEM != "" {
		files = append(files, proxy.File{Path: strings.TrimPrefix(proxy.CAFile, proxy.DataDir+"/"), Data: []byte(static.CAPEM)})
	}
	sum := sha256.Sum256(append([]byte(static.Hash(h.proxyImage())), dynamic...))
	hash := hex.EncodeToString(sum[:8]) + "-" + strings.Join(networks, ",")

	if err := eng.EnsureImage(ctx, h.proxyImage(), h.pullAuthFor(ctx, envID, h.proxyImage())); err != nil {
		return h.proxyFailed(ctx, env, host, cleanDockerMessage(err), "")
	}
	spec := proxy.Spec{Image: h.proxyImage(), Static: static, Version: version.Version, Networks: networks, ExtraHosts: extraHosts,
		Swarm: swarmMode}
	if swarmMode {
		if info, err := c.Info(ctx, client.InfoOptions{}); err == nil {
			spec.NodeID = info.Info.Swarm.NodeID
		}
	}
	before, _ := eng.Inspect(ctx, swarmMode)
	st, err := eng.Apply(ctx, spec, files)
	if err != nil {
		return h.proxyFailed(ctx, env, host, cleanDockerMessage(err), "")
	}
	recreated := before.ContainerID != st.ContainerID
	if (recreated || hash != host.ConfigHash || host.State != "running") && st.ContainerID != "" {
		if err := eng.WriteFiles(ctx, st.ContainerID, files); err != nil {
			return h.proxyFailed(ctx, env, host, cleanDockerMessage(err), "")
		}
	}
	state, msg := "running", ""
	if st.State != "running" {
		state, msg = "error", "Der Proxy-Container läuft nicht ("+st.State+")"
	}
	if state == "error" {
		return h.proxyFailed(ctx, env, host, msg, hash)
	}
	return h.opts.Store.SetProxyHostState(ctx, envID, state, msg, hash)
}

// proxyFailed records an error and notifies when it is new.
func (h *handlers) proxyFailed(ctx context.Context, env store.Environment, host store.ProxyHost, msg, hash string) error {
	if err := h.opts.Store.SetProxyHostState(ctx, env.ID, "error", msg, hash); err != nil {
		return err
	}
	if host.State != "error" || host.Message != msg {
		h.notify(ctx, env.ID, message{event: eventProxyFailed, severity: sevError,
			title: "Proxy auf " + env.Name + " fehlgeschlagen", body: msg, link: "/domains/proxy"})
	}
	return errors.New(msg)
}

// kickProxy applies the proxy of an environment in the background.
func (h *handlers) kickProxy(envID string) {
	if h.opts.Store == nil || h.opts.Docker == nil {
		return
	}
	h.proxy.wg.Add(1)
	go func() {
		defer h.proxy.wg.Done()
		ctx, cancel := context.WithTimeout(h.bg, 5*time.Minute)
		defer cancel()
		if err := h.applyProxy(ctx, envID); err != nil && !isStoreNotFound(err) {
			h.log.Warn("applying proxy failed", "environment", envID, "error", err)
		}
		if err := h.applyTunnel(ctx, envID); isStoreNotFound(err) {
			// No tunnel (any more): container and shared network go (the
			// network once the proxy left it).
			h.removeStrayTunnel(ctx, envID)
		} else if err != nil {
			h.log.Warn("applying tunnel failed", "environment", envID, "error", err)
		}
		if err := h.syncCertificates(ctx, envID); err != nil {
			h.log.Debug("reading certificates failed", "environment", envID, "error", err)
		}
	}()
}

// kickProxies applies all enabled proxies in the background.
func (h *handlers) kickProxies(ctx context.Context) int {
	hosts, err := h.opts.Store.ListProxyHosts(ctx)
	if err != nil {
		return 0
	}
	n := 0
	for _, ph := range hosts {
		h.kickProxy(ph.EnvironmentID)
		n++
	}
	return n
}

// startProxyLoop checks the proxies and reads their certificates periodically.
func (h *handlers) startProxyLoop() {
	h.proxy = newProxyState()
	if h.opts.Store == nil || h.opts.Docker == nil || h.opts.Proxy.Interval < 0 {
		return
	}
	interval := h.opts.Proxy.Interval
	if interval == 0 {
		interval = time.Minute
	}
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		t := time.NewTicker(interval)
		defer t.Stop()
		// First round shortly after the start.
		first := time.After(5 * time.Second)
		for {
			select {
			case <-h.bg.Done():
				return
			case <-first:
			case <-t.C:
			}
			ctx, cancel := context.WithTimeout(h.bg, interval+4*time.Minute)
			hosts, err := h.opts.Store.ListProxyHosts(ctx)
			if err == nil {
				for _, ph := range hosts {
					if !ph.Enabled {
						continue
					}
					if err := h.applyProxy(ctx, ph.EnvironmentID); err != nil && !isStoreNotFound(err) {
						h.log.Debug("proxy check failed", "environment", ph.EnvironmentID, "error", err)
					}
					if err := h.applyTunnel(ctx, ph.EnvironmentID); isStoreNotFound(err) {
						h.removeStrayTunnel(ctx, ph.EnvironmentID)
					} else if err != nil {
						h.log.Debug("tunnel check failed", "environment", ph.EnvironmentID, "error", err)
					}
					if err := h.syncCertificates(ctx, ph.EnvironmentID); err != nil {
						h.log.Debug("reading certificates failed", "environment", ph.EnvironmentID, "error", err)
					}
				}
			}
			cancel()
		}
	}()
}

// proxyContainer returns the engine and the running proxy container of a host.
func (h *handlers) proxyContainer(ctx context.Context, env store.Environment) (proxy.Engine, string, error) {
	c, err := h.opts.Docker.Get(env.ID)
	if err != nil {
		return proxy.Engine{}, "", err
	}
	eng := proxy.Engine{C: c}
	st, err := eng.Inspect(ctx, proxySwarm(env))
	if err != nil {
		return eng, "", err
	}
	if st.ContainerID == "" {
		return eng, "", errors.New("proxy not running")
	}
	return eng, st.ContainerID, nil
}

// readCertificates reads all acme.json files of a proxy.
func (h *handlers) readCertificates(ctx context.Context, eng proxy.Engine, id string, providers []proxy.DNSProvider) ([]proxy.Certificate, []proxy.Account) {
	resolvers := []string{proxy.ResolverHTTP}
	for _, p := range providers {
		resolvers = append(resolvers, p.Resolver())
	}
	var certs []proxy.Certificate
	var accounts []proxy.Account
	for _, r := range resolvers {
		data, err := eng.ReadFile(ctx, id, proxy.AcmeStorage(r))
		if err != nil {
			continue
		}
		c, a, err := proxy.ParseACME(data)
		if err != nil {
			continue
		}
		certs = append(certs, c...)
		accounts = append(accounts, a...)
	}
	return certs, accounts
}

// syncCertificates stores the certificates and errors of a proxy and sends
// notifications for failures and certificates about to expire.
func (h *handlers) syncCertificates(ctx context.Context, envID string) error {
	env, err := h.opts.Store.GetEnvironment(ctx, envID)
	if err != nil {
		return err
	}
	eng, id, err := h.proxyContainer(ctx, env)
	if err != nil {
		return err
	}
	providers, err := h.dnsProviders(ctx)
	if err != nil {
		return err
	}
	certs, accounts := h.readCertificates(ctx, eng, id, providers)
	for _, a := range accounts {
		if a.Status == "valid" {
			if _, ok, _ := h.opts.Store.LookupSetting(ctx, settingACMERegistered); !ok {
				_ = h.opts.Store.SetSetting(ctx, settingACMERegistered, time.Now().UTC().Format(time.RFC3339))
			}
			break
		}
	}
	rt := h.proxy.runtime(envID)
	h.proxy.mu.Lock()
	since := rt.logsSince
	h.proxy.mu.Unlock()
	now := time.Now()
	if since.IsZero() {
		since = now.Add(-24 * time.Hour)
	}
	var failures []proxy.Failure
	if logs, err := eng.Logs(ctx, id, since, 0); err == nil {
		_, failures, _ = proxy.ParseLogs(bytes.NewReader(logs))
		h.proxy.mu.Lock()
		rt.logsSince = now
		h.proxy.mu.Unlock()
	}
	known, err := h.opts.Store.ListProxyCertificates(ctx, envID)
	if err != nil {
		return err
	}
	byName := map[string]store.ProxyCertificate{}
	for _, k := range known {
		byName[k.Name] = k
	}
	seen := map[string]bool{}
	for _, c := range certs {
		seen[c.Main] = true
		k := byName[c.Main]
		nb, na := c.NotBefore, c.NotAfter
		k.EnvironmentID, k.Name, k.Resolver, k.SANs, k.Issuer, k.NotBefore, k.NotAfter = envID, c.Main, c.Resolver, c.SANs, c.Issuer, &nb, &na
		// A certificate issued after the last error clears it, and so does
		// one that is not due for renewal (Traefik only asks for missing
		// certificates and those due for renewal).
		if k.ErrorAt != nil && (nb.After(*k.ErrorAt) || na.Sub(now) > proxyRenewDays*24*time.Hour) {
			k.LastError, k.ErrorAt = "", nil
		}
		byName[c.Main] = k
	}
	for _, f := range failures {
		for _, d := range f.Domains {
			k := byName[d]
			if k.ErrorAt != nil && !f.Time.After(*k.ErrorAt) {
				continue
			}
			if k.NotAfter != nil && k.NotAfter.Sub(now) > proxyRenewDays*24*time.Hour &&
				slices.ContainsFunc(certs, func(c proxy.Certificate) bool { return c.Main == d }) {
				continue // an older failure; the certificate is there now
			}
			t := f.Time
			if t.IsZero() {
				t = now
			}
			k.EnvironmentID, k.Name, k.LastError, k.ErrorAt = envID, d, truncate(f.Message, 1000), &t
			if k.Resolver == "" {
				k.Resolver = f.Resolver
			}
			byName[d] = k
			seen[d] = true
		}
	}
	routes, _ := h.opts.Store.ListProxyRoutes(ctx, envID)
	// Behind a tunnel, routes that would use HTTP-01 get no certificate
	// (TLS ends at the tunnel provider): old failures for them go.
	edge := map[string]bool{}
	if t, err := h.opts.Store.GetProxyTunnel(ctx, envID); err == nil && t.Enabled {
		settings, _ := h.loadProxySettings(ctx)
		for _, r := range routes {
			if proxy.EdgeTLS(h.toProxyRoute(r), settings.ACME, providers) {
				edge[r.Hostname] = true
			}
		}
	}
	wanted := func(name string) bool {
		return !edge[name] && slices.ContainsFunc(routes, func(r store.ProxyRoute) bool { return r.Hostname == name || r.CertDomain == name })
	}
	for name, k := range byName {
		if edge[name] && k.NotAfter == nil || !seen[name] && k.NotAfter == nil && !wanted(name) {
			_ = h.opts.Store.DeleteProxyCertificate(ctx, envID, name)
			continue
		}
		if !seen[name] && k.NotAfter != nil && !wanted(name) && slices.IndexFunc(certs, func(c proxy.Certificate) bool { return c.Main == name }) < 0 {
			// Removed from acme.json (e.g. renewal requested) and no longer used.
			_ = h.opts.Store.DeleteProxyCertificate(ctx, envID, name)
			continue
		}
		if note, msg := certNotification(env, k, now); note != "" && note != k.Notified {
			k.Notified = note
			h.notify(ctx, envID, msg)
		}
		if err := h.opts.Store.PutProxyCertificate(ctx, k); err != nil {
			return err
		}
	}
	return nil
}

// certNotification returns the note of the warning due for a certificate
// ("" when none) and its message.
func certNotification(env store.Environment, c store.ProxyCertificate, now time.Time) (string, message) {
	if c.LastError != "" && c.ErrorAt != nil {
		return "failed:" + strconv.FormatInt(c.ErrorAt.Unix(), 10), message{event: eventCertificateFailed, severity: sevError,
			title: "Zertifikat für " + c.Name + " nicht ausgestellt",
			body:  "Auf " + env.Name + ": " + c.LastError, link: "/domains"}
	}
	if c.NotAfter != nil && c.NotAfter.Sub(now) < proxyExpiringThreshold {
		days := int(c.NotAfter.Sub(now).Hours() / 24)
		return "expiring:" + c.NotAfter.Format("2006-01-02"), message{event: eventCertificateExpires, severity: sevWarning,
			title: "Zertifikat für " + c.Name + " läuft ab",
			body: fmt.Sprintf("Auf %s läuft das Zertifikat in %d Tagen ab (%s); die Erneuerung hat bisher nicht geklappt.", env.Name, days,
				c.NotAfter.Format("02.01.2006")), link: "/domains"}
	}
	return "", message{}
}

// serverTLSActive reports whether HTTPS in the server (M18) is switched on.
func (h *handlers) serverTLSActive(ctx context.Context) bool {
	if h.opts.TLS == nil {
		return false
	}
	s, err := h.opts.TLS.LoadSettings(ctx)
	return err == nil && s.Mode != tlsserve.ModeOff
}
