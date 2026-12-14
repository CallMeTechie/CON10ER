package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/proxy"
	"github.com/callmetechie/con10er/internal/store"
)

// Domains per project (M26): a stack gets a domain, CON10ER proposes per
// service how it is reachable (internal/domains), creates the routes of the
// built-in proxy (source "stack") and removes host ports that are no longer
// needed in a new revision of compose.yaml.

// domainState holds the DNS checker. The DNS module (M28) can replace the
// resolver with registerDNSResolver before the first check.
type domainState struct {
	mu       sync.Mutex
	resolver domains.Resolver
	checker  *domains.Checker
}

// registerDNSResolver replaces the resolver of the DNS checks (e.g. the live
// check of the DNS module over public resolvers).
func (h *handlers) registerDNSResolver(r domains.Resolver) {
	h.dom.mu.Lock()
	defer h.dom.mu.Unlock()
	h.dom.resolver = r
	h.dom.checker = domains.NewChecker(r)
}

func (h *handlers) dnsChecker() *domains.Checker {
	h.dom.mu.Lock()
	defer h.dom.mu.Unlock()
	if h.dom.checker == nil {
		r := domains.NetResolver{Servers: h.opts.Proxy.DNSResolvers}
		h.dom.resolver, h.dom.checker = r, domains.NewChecker(r)
	}
	return h.dom.checker
}

// savedChoice is a decision per service as stored in stack_domains.choices.
type savedChoice = api.StackDomainChoice

// domainContext is everything a proposal is computed from.
type domainContext struct {
	stack    store.Stack
	env      store.Environment
	services []domains.Service
	proposal []domains.Choice
	saved    *store.StackDomain
	savedCh  []savedChoice
	keep     []string
	routes   []store.ProxyRoute // routes of the stack (source stack, same project and host)
	others   []store.ProxyRoute // all other routes of the host
	certs    []store.ProxyCertificate
	targets  domains.Targets
	guessed  bool
	parseErr string
}

// servicesHash identifies the set of services a decision was made for.
func servicesHash(svcs []domains.Service) string {
	parts := make([]string, 0, len(svcs))
	for _, s := range svcs {
		img := s.Image
		if i := strings.LastIndexAny(img, ":@"); i > strings.LastIndexByte(img, '/') {
			img = img[:i]
		}
		parts = append(parts, s.Name+"="+img)
	}
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:8])
}

// imageExpose adds the ports images declare (EXPOSE) when the image is on the host.
func (h *handlers) imageExpose(ctx context.Context, envID string, svcs []domains.Service) {
	c, err := h.opts.Docker.Get(envID)
	if err != nil {
		return
	}
	ictx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	seen := map[string][]int{}
	for i := range svcs {
		img := svcs[i].Image
		if img == "" {
			continue
		}
		ports, ok := seen[img]
		if !ok {
			if res, err := c.ImageInspect(ictx, img); err == nil && res.Config != nil {
				for p := range res.Config.ExposedPorts {
					num, proto, _ := strings.Cut(p, "/")
					if n, err := strconv.Atoi(num); err == nil && (proto == "" || proto == "tcp") {
						ports = append(ports, n)
					}
				}
				slices.Sort(ports)
			}
			seen[img] = ports
		}
		svcs[i].ImageExpose = ports
	}
}

// guessAddresses derives the public address of a host from the public URL
// (local host) or the Docker address (TCP hosts) when it resolves to a
// public address.
func (h *handlers) guessAddresses(ctx context.Context, env store.Environment) domains.Targets {
	var host string
	switch env.Kind {
	case store.EnvironmentLocal:
		if u, err := url.Parse(h.opts.PublicURL); err == nil {
			host = u.Hostname()
		}
	case store.EnvironmentTCP:
		if u, err := url.Parse(env.DockerHost); err == nil {
			host = u.Hostname()
		}
	}
	if host == "" {
		return h.detectedTargets(ctx, env)
	}
	var t domains.Targets
	public := func(s string) bool {
		a, err := netip.ParseAddr(s)
		return err == nil && a.IsGlobalUnicast() && !a.IsPrivate()
	}
	if a, err := netip.ParseAddr(host); err == nil {
		if public(host) {
			if a.Is4() {
				t.IPv4 = host
			} else {
				t.IPv6 = host
			}
		}
		if t.Empty() {
			return h.detectedTargets(ctx, env)
		}
		return t
	}
	lctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(lctx, host)
	if err != nil {
		return h.detectedTargets(ctx, env)
	}
	for _, ip := range ips {
		s := ip.IP.String()
		if !public(s) {
			continue
		}
		if ip.IP.To4() != nil && t.IPv4 == "" {
			t.IPv4 = s
		} else if ip.IP.To4() == nil && t.IPv6 == "" {
			t.IPv6 = s
		}
	}
	return t
}

// loadDomainContext reads the stack, its services and routes. compose and
// envFile default to the draft.
func (h *handlers) loadDomainContext(ctx context.Context, s store.Stack, env store.Environment) (*domainContext, error) {
	dc := &domainContext{stack: s, env: env}
	svcs, err := domains.ParseServices(s.DraftCompose, s.DraftEnv)
	if err != nil {
		dc.parseErr = err.Error()
	} else {
		h.imageExpose(ctx, env.ID, svcs)
		dc.services = svcs
	}
	if sd, err := h.opts.Store.GetStackDomain(ctx, s.ID); err == nil {
		dc.saved = &sd
		_ = json.Unmarshal([]byte(sd.Choices), &dc.savedCh)
		_ = json.Unmarshal([]byte(sd.KeepPorts), &dc.keep)
	} else if !isStoreNotFound(err) {
		return nil, err
	}
	rows, err := h.opts.Store.ListProxyRoutes(ctx, env.ID)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Source == "stack" && r.TargetKind == proxy.TargetService && r.TargetProject == s.Name {
			dc.routes = append(dc.routes, r)
		} else {
			dc.others = append(dc.others, r)
		}
	}
	if dc.certs, err = h.opts.Store.ListProxyCertificates(ctx, env.ID); err != nil {
		return nil, err
	}
	if a, err := h.opts.Store.GetProxyHostAddresses(ctx, env.ID); err == nil {
		dc.targets = domains.Targets{IPv4: a.IPv4, IPv6: a.IPv6}
	} else if isStoreNotFound(err) {
		dc.targets, dc.guessed = h.guessAddresses(ctx, env), true
	} else {
		return nil, err
	}
	return dc, nil
}

// clientAddr is the address of the caller (for IP allow lists of admin tools).
func clientAddr(ctx context.Context) string {
	return reqFrom(ctx).meta.IP
}

// effectiveChoices merges the proposal with saved decisions and those of the
// request (in that order). Unknown services in input are refused.
func effectiveChoices(proposal []domains.Choice, saved, input []savedChoice) ([]domains.Choice, error) {
	out := slices.Clone(proposal)
	idx := map[string]int{}
	for i, c := range out {
		idx[c.Service] = i
	}
	apply := func(list []savedChoice, strict bool) error {
		for _, in := range list {
			i, ok := idx[in.Service]
			if !ok {
				if strict {
					return badRequest("Unbekannter Dienst: " + in.Service)
				}
				continue
			}
			mode := domains.Mode(in.Mode)
			if !domains.ValidMode(mode) {
				return badRequest(in.Service + ": unbekannte Art " + string(in.Mode))
			}
			c := out[i]
			base := proposal[i]
			c.Mode = mode
			if in.Port != nil {
				c.Port = *in.Port
			} else if c.Port == 0 && len(base.HTTPPorts) > 0 {
				c.Port = base.HTTPPorts[0]
			}
			if in.Label != nil {
				c.Label = strings.ToLower(strings.TrimSpace(*in.Label))
			} else if c.Label == "" && (mode == domains.ModeSubdomain || mode == domains.ModeTCP) {
				c.Label = labelFor(c.Service)
			}
			if in.Path != nil {
				c.Path = strings.TrimRight(strings.TrimSpace(*in.Path), "/")
			} else if c.Path == "" && mode == domains.ModePath {
				c.Path = "/" + labelFor(c.Service)
			}
			if in.EntryPort != nil {
				c.EntryPort = *in.EntryPort
			} else if c.EntryPort == 0 && mode == domains.ModeTCP {
				c.EntryPort = c.Port
			}
			if in.Tls != nil {
				c.TLS = *in.Tls
			} else if mode == domains.ModeTCP && base.Mode != domains.ModeTCP {
				c.TLS = false
			}
			if in.BasicAuth != nil {
				c.BasicAuth = *in.BasicAuth
			}
			if in.IpAllow != nil {
				c.IPAllow = nil
				for _, a := range *in.IpAllow {
					if a = strings.TrimSpace(a); a != "" {
						c.IPAllow = append(c.IPAllow, a)
					}
				}
			}
			out[i] = c
		}
		return nil
	}
	if err := apply(saved, false); err != nil {
		return nil, err
	}
	if err := apply(input, true); err != nil {
		return nil, err
	}
	return out, nil
}

func labelFor(service string) string {
	l := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		case r == '_' || r == '.':
			return '-'
		}
		return -1
	}, service)
	return strings.Trim(l, "-")
}

func toSavedChoices(cs []domains.Choice) []savedChoice {
	out := make([]savedChoice, 0, len(cs))
	for _, c := range cs {
		sc := savedChoice{Service: c.Service, Mode: api.StackDomainChoiceMode(c.Mode)}
		if c.Mode != domains.ModeInternal {
			sc.Port, sc.Label, sc.Path, sc.EntryPort = ptr(c.Port), nonEmpty(c.Label), nonEmpty(c.Path), ptrIf(c.EntryPort)
			sc.Tls, sc.BasicAuth, sc.IpAllow = ptr(c.TLS), ptr(c.BasicAuth), ptr(append([]string{}, c.IPAllow...))
		}
		out = append(out, sc)
	}
	return out
}

func ptrIf(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

// certPlan decides how the routes of the domain get certificates.
type certPlan struct {
	mode      string // wildcard, single, none
	name      string
	challenge string
	zone      string
	provider  string
}

func (h *handlers) certPlanFor(ctx context.Context, domain string, cs []domains.Choice) certPlan {
	public, below := 0, 0
	for _, c := range cs {
		if c.Mode == domains.ModeInternal || c.Mode == domains.ModeTCP && !c.TLS {
			continue
		}
		public++
		if c.Mode == domains.ModeSubdomain || c.Mode == domains.ModeTCP {
			below++
		}
	}
	cp := certPlan{mode: "none"}
	providers, _ := h.dnsProviders(ctx)
	if p, ok := proxy.ZoneFor(providers, domain); ok {
		cp.zone, cp.provider = p.Zone, p.Provider
	}
	if public == 0 {
		return cp
	}
	settings, _ := h.loadProxySettings(ctx)
	cp.mode, cp.name, cp.challenge = "single", domain, proxy.ChallengeHTTP01
	if settings.ACME.DefaultChallenge == proxy.ChallengeDNS01 && cp.zone != "" {
		cp.challenge = proxy.ChallengeDNS01
	}
	if cp.zone != "" && below >= 2 {
		cp.mode, cp.name, cp.challenge = "wildcard", "*."+domain, proxy.ChallengeDNS01
	}
	return cp
}

// plannedRoute is a route the domain needs.
type plannedRoute struct {
	choice   domains.Choice
	route    store.ProxyRoute
	existing bool
}

// planRoutes turns choices into routes, reusing the IDs of existing routes
// of the same service and kind.
func planRoutes(dc *domainContext, domain string, cs []domains.Choice, cp certPlan) []plannedRoute {
	var out []plannedRoute
	used := map[string]bool{}
	for _, c := range cs {
		if c.Mode == domains.ModeInternal {
			continue
		}
		kind := proxy.KindHTTP
		if c.Mode == domains.ModeTCP {
			kind = proxy.KindTCP
		}
		r := store.ProxyRoute{Kind: kind, Hostname: domains.Hostname(domain, c), TargetKind: proxy.TargetService,
			TargetProject: dc.stack.Name, TargetService: c.Service, TargetPort: c.Port, TLSMode: proxy.TLSAuto, Enabled: true, Source: "stack",
			EnvironmentID: dc.env.ID}
		if c.Mode == domains.ModePath {
			r.PathPrefix = c.Path
		}
		if kind == proxy.KindTCP {
			r.EntryPort = c.EntryPort
			if !c.TLS {
				r.TLSMode = proxy.TLSNone
			}
		}
		if cp.mode == "wildcard" && r.TLSMode != proxy.TLSNone && r.Hostname != domain {
			r.CertDomain = cp.name
		}
		pr := plannedRoute{choice: c, route: r}
		for _, old := range dc.routes {
			if !used[old.ID] && old.TargetService == c.Service && old.Kind == kind {
				pr.existing, pr.route.ID, pr.route.CreatedAt, pr.route.CreatedBy = true, old.ID, old.CreatedAt, old.CreatedBy
				pr.route.BasicAuth = old.BasicAuth
				used[old.ID] = true
				break
			}
		}
		out = append(out, pr)
	}
	return out
}

// removedRoutes are the routes of the stack the new decision drops.
func removedRoutes(dc *domainContext, planned []plannedRoute) []store.ProxyRoute {
	var out []store.ProxyRoute
	for _, old := range dc.routes {
		if !slices.ContainsFunc(planned, func(p plannedRoute) bool { return p.existing && p.route.ID == old.ID }) {
			out = append(out, old)
		}
	}
	return out
}

// defaultKeep lists the services whose host ports stay unless asked otherwise:
// internal services the proposal does not know (their ports may be used from
// outside on purpose) and those it cannot route (host network, UDP).
func defaultKeep(cs []domains.Choice) []string {
	var out []string
	for _, c := range cs {
		if c.Mode == domains.ModeInternal && (c.Reason.Code == "unknown_port" || c.Reason.Code == "host_network" || c.UDP) {
			out = append(out, c.Service)
		}
	}
	return out
}

// composeChange computes the new compose.yaml without the host ports that are
// no longer needed.
func composeChange(dc *domainContext, cs []domains.Choice, keep []string) (string, map[string][]domains.Port, error) {
	return domains.RemovePorts(dc.stack.DraftCompose, dc.stack.DraftEnv, func(svc string, p domains.Port) bool {
		if slices.Contains(keep, svc) || p.Local() || p.Protocol == "udp" || p.Protocol == "sctp" {
			return false
		}
		return slices.ContainsFunc(cs, func(c domains.Choice) bool { return c.Service == svc })
	})
}

// domainInput is a request normalised.
type domainInput struct {
	domain   string
	choices  []savedChoice
	keep     []string
	keepSet  bool
	refresh  bool
	backup   bool
	deploy   bool
	plan     bool
	addrs    *api.DomainHostAddresses
	clientIP string
}

func normDomain(d string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(d), "."))
}

func toDomainInput(ctx context.Context, b api.StackDomainInput) (domainInput, error) {
	in := domainInput{domain: normDomain(b.Domain), refresh: deref(b.Refresh), backup: deref(b.Backup), deploy: b.Deploy == nil || *b.Deploy,
		plan: b.Apply != nil && *b.Apply == api.StackDomainInputApply("plan"), addrs: b.Addresses, clientIP: clientAddr(ctx)}
	if in.domain != "" && (!proxy.ValidHostname(in.domain) || strings.HasPrefix(in.domain, "*.")) {
		return in, badRequest("Ungültige Domain: " + b.Domain)
	}
	if b.Services != nil {
		in.choices = *b.Services
	}
	if b.KeepHostPorts != nil {
		in.keep, in.keepSet = *b.KeepHostPorts, true
	}
	return in, nil
}

// validAddresses checks the public addresses of a host.
func validAddresses(a api.DomainHostAddresses) (domains.Targets, error) {
	t := domains.Targets{IPv4: strings.TrimSpace(deref(a.Ipv4)), IPv6: strings.TrimSpace(deref(a.Ipv6))}
	if t.IPv4 != "" {
		ip, err := netip.ParseAddr(t.IPv4)
		if err != nil || !ip.Is4() {
			return t, badRequest("IPv4-Adresse ungültig: " + t.IPv4)
		}
	}
	if t.IPv6 != "" {
		ip, err := netip.ParseAddr(t.IPv6)
		if err != nil || !ip.Is6() || ip.Is4In6() {
			return t, badRequest("IPv6-Adresse ungültig: " + t.IPv6)
		}
		t.IPv6 = ip.String()
	}
	return t, nil
}

// domainCheck is the DNS state of the hostnames of a proposal.
// envID is the host whose proxy serves the name; tunnel is the CNAME target
// when the name goes through the host's tunnel (M29), else "".
func (h *handlers) dnsStatus(ctx context.Context, host string, t domains.Targets, fresh bool, providers []proxy.DNSProvider,
	envID, tunnel string) api.DomainDnsStatus {
	st := h.dnsChecker().Check(ctx, host, t, fresh)
	out := api.DomainDnsStatus{Hostname: host, Status: api.DomainDnsStatusStatus(st.Status), Ipv4: st.Found.IPv4, Ipv6: st.Found.IPv6,
		CheckedAt: ptr(st.CheckedAt)}
	if out.Ipv4 == nil {
		out.Ipv4 = []string{}
	}
	if out.Ipv6 == nil {
		out.Ipv6 = []string{}
	}
	if st.Error != "" {
		out.Error = ptr(st.Error)
	}
	if t.IPv4 != "" {
		out.Expected = ptr(t.IPv4)
	} else if t.IPv6 != "" {
		out.Expected = ptr(t.IPv6)
	}
	if p, ok := proxy.ZoneFor(providers, host); ok {
		out.Zone, out.Provider = ptr(p.Zone), ptr(p.Provider)
	}
	if i := strings.IndexByte(host, '.'); i > 0 && st.Status != domains.DNSMissing && st.Status != domains.DNSUnknown {
		w := h.dnsChecker().CheckWildcard(ctx, host[i+1:], t, fresh)
		if w.Wildcard && slices.Equal(w.Found.IPv4, st.Found.IPv4) && slices.Equal(w.Found.IPv6, st.Found.IPv6) {
			out.Wildcard = ptr(true)
		}
	}
	h.enrichDNSStatus(ctx, &out, envID, tunnel)
	return out
}

// buildProposal computes the full answer for a domain and choices.
func (h *handlers) buildProposal(ctx context.Context, dc *domainContext, in domainInput) (api.StackDomainProposal, []domains.Choice, error) {
	out := api.StackDomainProposal{StackId: dc.stack.ID, StackName: dc.stack.Name, EnvironmentId: dc.env.ID, EnvironmentName: dc.env.Name,
		Domain: in.domain, Services: []api.StackDomainService{}, DnsRecords: []api.DomainDnsRecord{}, NewServices: []string{},
		RemovedServices: []string{}, Supported: proxyCapable(dc.env) && !proxySwarm(dc.env),
		Addresses: api.DomainHostAddresses{Ipv4: nonEmpty(dc.targets.IPv4), Ipv6: nonEmpty(dc.targets.IPv6)},
		Preview: api.StackDomainPreview{RemovedPorts: []api.StackDomainPort{}, KeptPorts: []api.StackDomainPort{},
			Routes: []api.StackDomainRouteChange{}, RemovedRoutes: []string{}, Certificates: []string{}, Recreated: []string{},
			LostPorts: []string{}}}
	out.Backup.Volumes = []string{}
	if dc.guessed {
		out.Addresses.Guessed = ptr(true)
	}
	if !out.Supported {
		out.UnsupportedReason = ptr("Domains pro Projekt gibt es für Compose-Stacks auf Docker und Podman. In Swarm und Kubernetes legst du Routen unter Domains › Proxy an.")
	}
	if ph, err := h.opts.Store.GetProxyHost(ctx, dc.env.ID); err == nil {
		state := ph.State
		if !ph.Enabled {
			state = "stopped"
		}
		out.ProxyState = ptr(state)
		out.ProxyHttpPort, out.ProxyHttpsPort = ptr(ph.HTTPPort), ptr(ph.HTTPSPort)
	} else {
		out.ProxyState = ptr("off")
	}
	if dc.saved != nil {
		out.Configured = true
		out.AppliedAt = dc.saved.AppliedAt
		out.AppliedBy = nonEmpty(dc.saved.AppliedBy)
		if out.Domain == "" {
			out.Domain = dc.saved.Domain
			in.domain = dc.saved.Domain
		}
	}
	if dc.parseErr != "" {
		out.Error = ptr(dc.parseErr)
		out.Certificate.Mode = "none"
		return out, nil, nil
	}
	dc.proposal = domains.Propose(dc.services, domains.Options{ClientIP: in.clientIP})
	saved := dc.savedCh
	if dc.saved != nil && in.domain != dc.saved.Domain {
		saved = nil
	}
	cs, err := effectiveChoices(dc.proposal, saved, in.choices)
	if err != nil {
		return out, nil, err
	}
	// Changes of the services since the domain was applied.
	if dc.saved != nil {
		known := map[string]bool{}
		for _, c := range dc.savedCh {
			known[c.Service] = true
		}
		for _, s := range dc.services {
			if !known[s.Name] {
				out.NewServices = append(out.NewServices, s.Name)
			}
			delete(known, s.Name)
		}
		for n := range known {
			out.RemovedServices = append(out.RemovedServices, n)
		}
		sort.Strings(out.RemovedServices)
		out.Stale = len(out.NewServices)+len(out.RemovedServices) > 0 || dc.saved.ServicesHash != servicesHash(dc.services)
	}
	keep := in.keep
	if !in.keepSet {
		if dc.saved != nil && in.domain == dc.saved.Domain {
			keep = dc.keep
		} else {
			keep = defaultKeep(cs)
		}
	}
	cp := h.certPlanFor(ctx, in.domain, cs)
	out.Certificate.Mode = api.StackDomainProposalCertificateMode(cp.mode)
	if cp.mode != "none" {
		out.Certificate.Name = ptr(cp.name)
		out.Certificate.Challenge = (*api.StackDomainProposalCertificateChallenge)(ptr(cp.challenge))
	}
	out.Zone, out.ZoneProvider = nonEmpty(cp.zone), nonEmpty(cp.provider)
	if in.domain != "" {
		h.dnsZoneInfo(ctx, &out, in.domain)
	}

	var planned []plannedRoute
	if in.domain != "" {
		planned = planRoutes(dc, in.domain, cs, cp)
	}
	providers, _ := h.dnsProviders(ctx)
	now := time.Now()
	// DNS checks run in parallel.
	dnsByHost := map[string]api.DomainDnsStatus{}
	var hosts []string
	for _, p := range planned {
		if !slices.Contains(hosts, p.route.Hostname) {
			hosts = append(hosts, p.route.Hostname)
		}
	}
	tunnel := h.tunnelTargets(ctx)[dc.env.ID]
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, host := range hosts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st := h.dnsStatus(ctx, host, dc.targets, in.refresh, providers, dc.env.ID, tunnel)
			mu.Lock()
			dnsByHost[host] = st
			mu.Unlock()
		}()
	}
	wg.Wait()

	newSet := map[string]bool{}
	for _, n := range out.NewServices {
		newSet[n] = true
	}
	for i, c := range cs {
		svc := dc.services[i]
		s := api.StackDomainService{Service: c.Service, Image: c.Image, Kind: c.Kind, Mode: api.StackDomainServiceMode(c.Mode),
			ProposedMode: api.StackDomainServiceProposedMode(dc.proposal[i].Mode), Reason: toAPIReason(c.Reason),
			HostPorts: []string{}, HttpPorts: append([]int{}, c.HTTPPorts...), BasicAuth: c.BasicAuth,
			IpAllow: append([]string{}, c.IPAllow...), Tls: c.TLS, BackendHttps: c.BackendHTTPS}
		if c.Alternative != "" {
			s.Alternative = (*api.StackDomainServiceAlternative)(ptr(string(c.Alternative)))
		}
		if c.Port > 0 {
			s.Port = ptr(c.Port)
		}
		s.Label, s.Path, s.EntryPort = nonEmpty(c.Label), nonEmpty(c.Path), ptrIf(c.EntryPort)
		if c.UDP {
			s.Udp = ptr(true)
		}
		if newSet[c.Service] {
			s.New = ptr(true)
		}
		for _, p := range svc.Ports {
			s.HostPorts = append(s.HostPorts, p.Raw)
		}
		if c.Mode != domains.ModeInternal && in.domain != "" {
			host := domains.Hostname(in.domain, c)
			s.Hostname, s.Address = ptr(host), ptr(domains.Address(in.domain, c))
			if st, ok := dnsByHost[host]; ok {
				s.Dns = ptr(st)
			}
		}
		for _, p := range planned {
			if p.choice.Service != c.Service {
				continue
			}
			if p.existing {
				s.RouteId = ptr(p.route.ID)
				cert := routeCertificate(p.route, dc.certs, now)
				s.Certificate = &cert
				pr := h.toProxyRoute(p.route)
				users := []string{}
				for _, l := range pr.BasicAuth {
					u, _, _ := strings.Cut(l, ":")
					users = append(users, u)
				}
				s.BasicAuthUsers = &users
			}
		}
		out.Services = append(out.Services, s)
	}

	// Records to set and their state.
	if in.domain != "" && len(hosts) > 0 {
		for _, r := range domains.NeededRecords(ctx, h.dnsChecker(), in.domain, hosts, dc.targets, in.refresh) {
			found := r.Found
			if found == nil {
				found = []string{}
			}
			out.DnsRecords = append(out.DnsRecords, api.DomainDnsRecord{Name: r.Name, Type: api.DomainDnsRecordType(r.Type),
				Value: r.Value, Status: api.DomainDnsRecordStatus(r.Status), Found: found})
		}
		out.CheckedAt = ptr(now)
	}
	if v := h.dnsChecker().R.Via(); v != "" {
		out.DnsVia = ptr(v)
	}

	// Preview.
	newCompose, removed, err := composeChange(dc, cs, keep)
	if err != nil {
		return out, nil, badRequest(err.Error())
	}
	pv := &out.Preview
	entries := map[int]bool{}
	for _, p := range planned {
		pv.Routes = append(pv.Routes, api.StackDomainRouteChange{Kind: api.StackDomainRouteChangeKind(p.route.Kind),
			Hostname: p.route.Hostname, Path: nonEmpty(p.route.PathPrefix), EntryPort: ptrIf(p.route.EntryPort), Service: p.choice.Service,
			Port: p.route.TargetPort, Existing: p.existing})
		if p.route.Kind == proxy.KindTCP {
			entries[p.route.EntryPort] = true
		}
		if p.route.TLSMode == proxy.TLSNone {
			continue
		}
		name := p.route.Hostname
		if p.route.CertDomain != "" {
			name = p.route.CertDomain
		}
		if st := routeCertificate(p.route, dc.certs, now); st.Status != "valid" && st.Status != "expiring" && !slices.Contains(pv.Certificates, name) {
			pv.Certificates = append(pv.Certificates, name)
		}
	}
	for _, r := range removedRoutes(dc, planned) {
		name := r.Hostname + r.PathPrefix
		if r.Kind == proxy.KindTCP {
			name = r.Hostname + ":" + strconv.Itoa(r.EntryPort)
		}
		pv.RemovedRoutes = append(pv.RemovedRoutes, name)
	}
	httpPort, httpsPort := 80, 443
	if ph, err := h.opts.Store.GetProxyHost(ctx, dc.env.ID); err == nil {
		httpPort, httpsPort = ph.HTTPPort, ph.HTTPSPort
	}
	for i, c := range cs {
		svc := dc.services[i]
		for _, p := range removed[c.Service] {
			pv.RemovedPorts = append(pv.RemovedPorts, api.StackDomainPort{Service: c.Service, Port: p.Raw})
			replaced := p.Published == httpPort || p.Published == httpsPort || entries[p.Published] ||
				c.Mode != domains.ModeInternal && c.Mode != domains.ModeTCP && (domains.IsWebPort(p.Target) || slices.Contains(c.HTTPPorts, p.Target))
			if !replaced && p.Published > 0 {
				pv.LostPorts = append(pv.LostPorts, strconv.Itoa(p.Published))
			}
		}
		if len(removed[c.Service]) > 0 && !slices.Contains(pv.Recreated, c.Service) {
			pv.Recreated = append(pv.Recreated, c.Service)
		}
		for _, p := range svc.Ports {
			if !slices.ContainsFunc(removed[c.Service], func(r domains.Port) bool { return r.Raw == p.Raw }) {
				pv.KeptPorts = append(pv.KeptPorts, api.StackDomainPort{Service: c.Service, Port: p.Raw})
			}
		}
	}
	pv.ComposeChanged = newCompose != dc.stack.DraftCompose
	if pv.ComposeChanged {
		pv.Compose = ptr(newCompose)
		next := int64(1)
		if revs, err := h.opts.Store.ListStackRevisions(ctx, dc.stack.ID); err == nil && len(revs) > 0 {
			next = revs[0].Revision + 1
		}
		pv.Revision = ptr(int(next))
	}
	if dc.stack.ActiveRevision != nil {
		if r, err := h.opts.Store.GetStackRevision(ctx, dc.stack.ID, *dc.stack.ActiveRevision); err == nil &&
			(r.Compose != dc.stack.DraftCompose || r.Env != dc.stack.DraftEnv) {
			pv.DraftDiffers = ptr(true)
		}
	}
	if len(planned) > 0 {
		pv.Network = ptr(projectNetwork(dc.stack.Name, dc.services, cs))
	}

	// Backup before the change.
	if repo, ok := h.domainBackupRepo(ctx, dc.env.ID); ok {
		out.Backup.Available, out.Backup.RepositoryId, out.Backup.RepositoryName = true, ptr(repo.ID), ptr(repo.Name)
	}
	if vols := h.stackVolumes(ctx, dc.env.ID, dc.stack.Name); len(vols) > 0 {
		out.Backup.Volumes = vols
	}
	return out, cs, nil
}

// projectNetwork names the network the proxy joins: the project's default
// network, or the first network of the main service.
func projectNetwork(project string, svcs []domains.Service, cs []domains.Choice) string {
	for i, c := range cs {
		if c.Mode != domains.ModeInternal && len(svcs[i].Networks) > 0 && !slices.Contains(svcs[i].Networks, "default") {
			return project + "_" + svcs[i].Networks[0]
		}
	}
	return project + "_default"
}

func toAPIReason(r domains.Reason) api.DomainReason {
	out := api.DomainReason{Code: r.Code, Text: r.Text}
	if len(r.Params) > 0 {
		p := r.Params
		out.Params = &p
	}
	return out
}

// domainBackupRepo picks the backup target for "backup before the change":
// the one of the assistant rules, else the first one usable from the host.
func (h *handlers) domainBackupRepo(ctx context.Context, envID string) (store.BackupRepository, bool) {
	repos, err := h.opts.Store.ListBackupRepositories(ctx)
	if err != nil || len(repos) == 0 {
		return store.BackupRepository{}, false
	}
	if rules, err := h.assistantRules(ctx); err == nil && rules.BackupRepositoryID != "" {
		for _, r := range repos {
			if r.ID == rules.BackupRepositoryID && h.repoUsableFrom(ctx, r.ID, envID) == nil {
				return r, true
			}
		}
	}
	for _, r := range repos {
		if r.InitializedAt != nil && h.repoUsableFrom(ctx, r.ID, envID) == nil {
			return r, true
		}
	}
	return store.BackupRepository{}, false
}

// domainStack loads a stack for the domain endpoints and checks the second
// permission (proxy:read or proxy:manage) on its host.
func (h *handlers) domainStack(ctx context.Context, stackPerm, proxyPerm, id string) (store.Stack, store.Environment, error) {
	s, env, err := h.loadStack(ctx, stackPerm, id)
	if err != nil {
		return s, env, err
	}
	if _, err := requireEnv(ctx, proxyPerm, s.EnvironmentID); err != nil {
		return s, env, err
	}
	return s, env, nil
}

func (h *handlers) GetStackDomains(ctx context.Context, req api.GetStackDomainsRequestObject) (api.GetStackDomainsResponseObject, error) {
	s, env, err := h.domainStack(ctx, auth.PermStackRead, auth.PermProxyRead, req.StackId)
	if err != nil {
		return nil, err
	}
	dc, err := h.loadDomainContext(ctx, s, env)
	if err != nil {
		return nil, err
	}
	in := domainInput{refresh: deref(req.Params.Refresh), clientIP: clientAddr(ctx)}
	if dc.saved != nil {
		in.domain = dc.saved.Domain
	}
	out, _, err := h.buildProposal(ctx, dc, in)
	if err != nil {
		return nil, err
	}
	return api.GetStackDomains200JSONResponse(out), nil
}

func (h *handlers) ProposeStackDomains(ctx context.Context, req api.ProposeStackDomainsRequestObject) (api.ProposeStackDomainsResponseObject, error) {
	s, env, err := h.domainStack(ctx, auth.PermStackRead, auth.PermProxyRead, req.StackId)
	if err != nil {
		return nil, err
	}
	in, err := toDomainInput(ctx, *req.Body)
	if err != nil {
		return nil, err
	}
	if in.domain == "" {
		return nil, badRequest("Domain fehlt")
	}
	dc, err := h.loadDomainContext(ctx, s, env)
	if err != nil {
		return nil, err
	}
	if in.addrs != nil {
		t, err := validAddresses(*in.addrs)
		if err != nil {
			return nil, err
		}
		dc.targets, dc.guessed = t, false
	}
	out, cs, err := h.buildProposal(ctx, dc, in)
	if err != nil {
		return nil, err
	}
	if cs != nil {
		if err := domains.Check(in.domain, cs); err != nil {
			out.Error = ptr(err.Error())
		}
	}
	return api.ProposeStackDomains200JSONResponse(out), nil
}

// generatePassword returns a random password of n characters without
// characters that are easily confused.
func generatePassword(n int) string {
	const chars = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, n)
	for i := range b {
		k, _ := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		b[i] = chars[k.Int64()]
	}
	return string(b)
}

// domainApplied is what applying the routes produced.
type domainApplied struct {
	routes      []store.ProxyRoute
	credentials []api.StackDomainCredential
	removed     []store.ProxyRoute
}

// applyDomainRoutes validates and writes the routes of a domain and stores
// the decision. Everything is validated before anything is written.
func (h *handlers) applyDomainRoutes(ctx context.Context, dc *domainContext, in domainInput, cs []domains.Choice) (domainApplied, error) {
	var res domainApplied
	if err := domains.Check(in.domain, cs); err != nil {
		return res, badRequest(err.Error())
	}
	cp := h.certPlanFor(ctx, in.domain, cs)
	planned := planRoutes(dc, in.domain, cs, cp)
	now := time.Now().UTC()
	by := actorName(ctx)
	rows := make([]store.ProxyRoute, 0, len(planned))
	for _, p := range planned {
		r := p.route
		if !p.existing {
			r.ID, r.CreatedAt, r.CreatedBy = uuid.NewString(), now, by
		}
		r.UpdatedAt = now
		target := api.ProxyRouteTarget{Kind: api.ProxyRouteTargetKind(proxy.TargetService), Project: ptr(r.TargetProject),
			Service: ptr(r.TargetService), Port: ptr(r.TargetPort)}
		input := api.ProxyRouteInput{EnvironmentId: dc.env.ID, Kind: api.ProxyRouteInputKind(r.Kind), Hostname: r.Hostname,
			PathPrefix: nonEmpty(r.PathPrefix), EntryPort: ptrIf(r.EntryPort), Target: target, Tls: (*api.ProxyRouteInputTls)(ptr(r.TLSMode)),
			CertDomain: nonEmpty(r.CertDomain), Enabled: ptr(true), Source: ptr("stack"), IpAllow: ptr(append([]string{}, p.choice.IPAllow...)),
			BackendHttps: ptr(p.choice.BackendHTTPS), Note: ptr("Domain " + in.domain + " von Stack " + dc.stack.Name)}
		switch {
		case !p.choice.BasicAuth:
			input.BasicAuth = &[]api.ProxyBasicAuthUser{}
		case len(r.BasicAuth) == 0:
			pw := generatePassword(20)
			input.BasicAuth = &[]api.ProxyBasicAuthUser{{Username: "admin", Password: ptr(pw)}}
			res.credentials = append(res.credentials, api.StackDomainCredential{Service: p.choice.Service, Hostname: r.Hostname,
				Username: "admin", Password: pw})
		}
		if err := h.routeFromInput(ctx, input, dc.env, &r); err != nil {
			var he *httpError
			if errors.As(err, &he) {
				return res, &httpError{Status: he.Status, Code: he.Code, Message: p.choice.Service + ": " + he.Message}
			}
			return res, err
		}
		// A hostname (and path or port) taken by a route that is not the stack's.
		for _, o := range dc.others {
			if o.Kind == r.Kind && o.Hostname == r.Hostname && o.PathPrefix == r.PathPrefix && o.EntryPort == r.EntryPort {
				return res, errStatus(http.StatusConflict, "conflict", fmt.Sprintf("%s: Für %s gibt es auf dem Host schon eine andere Route",
					p.choice.Service, r.Hostname+r.PathPrefix))
			}
		}
		rows = append(rows, r)
	}
	for i, r := range rows {
		var err error
		if planned[i].existing {
			err = h.opts.Store.UpdateProxyRoute(ctx, r)
		} else {
			err = h.opts.Store.CreateProxyRoute(ctx, r)
		}
		if err != nil {
			return res, routeConflict(err)
		}
		action := "proxy.route.create"
		if planned[i].existing {
			action = "proxy.route.update"
		}
		h.audit(ctx, auditEntry{Action: action, ResourceType: "proxy-route", ResourceID: r.ID, ResourceName: r.Hostname,
			EnvironmentID: dc.env.ID, Outcome: outcomeSuccess, Details: routeAuditDetails(r)})
	}
	for _, r := range removedRoutes(dc, planned) {
		if err := h.opts.Store.DeleteProxyRoute(ctx, r.ID); err != nil && !isStoreNotFound(err) {
			return res, err
		}
		h.audit(ctx, auditEntry{Action: "proxy.route.delete", ResourceType: "proxy-route", ResourceID: r.ID, ResourceName: r.Hostname,
			EnvironmentID: dc.env.ID, Outcome: outcomeSuccess, Details: routeAuditDetails(r)})
		res.removed = append(res.removed, r)
	}
	keep := in.keep
	if !in.keepSet {
		keep = defaultKeep(cs)
		if dc.saved != nil && dc.saved.Domain == in.domain {
			keep = dc.keep
		}
	}
	choices, _ := json.Marshal(toSavedChoices(cs))
	keepJSON, _ := json.Marshal(append([]string{}, keep...))
	if err := h.opts.Store.PutStackDomain(ctx, store.StackDomain{StackID: dc.stack.ID, Domain: in.domain, Choices: string(choices),
		KeepPorts: string(keepJSON), ServicesHash: servicesHash(dc.services), AppliedAt: &now, AppliedBy: by}); err != nil {
		return res, err
	}
	res.routes = rows
	h.ensureProxyHost(ctx, dc.env.ID)
	return res, nil
}

// prepareDomainApply loads the context and computes the choices of a request.
func (h *handlers) prepareDomainApply(ctx context.Context, stackID string, in domainInput) (*domainContext, []domains.Choice, error) {
	s, env, err := h.domainStack(ctx, auth.PermStackWrite, auth.PermProxyManage, stackID)
	if err != nil {
		return nil, nil, err
	}
	if _, err := requireEnv(ctx, auth.PermStackDeploy, s.EnvironmentID); err != nil {
		return nil, nil, err
	}
	if !proxyCapable(env) || proxySwarm(env) {
		return nil, nil, errStatus(http.StatusConflict, "unsupported",
			"Domains pro Projekt gibt es für Compose-Stacks auf Docker und Podman; in Swarm legst du Routen unter Domains › Proxy an")
	}
	if in.domain == "" {
		return nil, nil, badRequest("Domain fehlt")
	}
	dc, err := h.loadDomainContext(ctx, s, env)
	if err != nil {
		return nil, nil, err
	}
	if dc.parseErr != "" {
		return nil, nil, badRequest(dc.parseErr)
	}
	dc.proposal = domains.Propose(dc.services, domains.Options{ClientIP: in.clientIP})
	saved := dc.savedCh
	if dc.saved != nil && dc.saved.Domain != in.domain {
		saved = nil
	}
	cs, err := effectiveChoices(dc.proposal, saved, in.choices)
	if err != nil {
		return nil, nil, err
	}
	if err := domains.Check(in.domain, cs); err != nil {
		return nil, nil, badRequest(err.Error())
	}
	return dc, cs, nil
}

func (h *handlers) saveAddresses(ctx context.Context, env store.Environment, a api.DomainHostAddresses) (domains.Targets, error) {
	t, err := validAddresses(a)
	if err != nil {
		return t, err
	}
	if err := h.opts.Store.PutProxyHostAddresses(ctx, store.ProxyHostAddresses{EnvironmentID: env.ID, IPv4: t.IPv4, IPv6: t.IPv6}); err != nil {
		return t, err
	}
	h.audit(ctx, auditEntry{Action: "proxy.addresses.set", ResourceType: "environment", ResourceID: env.ID, ResourceName: env.Name,
		EnvironmentID: env.ID, Outcome: outcomeSuccess, Details: map[string]any{"ipv4": t.IPv4, "ipv6": t.IPv6}})
	h.kickDNS() // records of authoritative zones follow the addresses
	return t, nil
}

// applyDomainNow applies a decision directly: routes, the new revision of
// compose.yaml and its deploy (in the background, as a stack operation).
func (h *handlers) applyDomainNow(ctx context.Context, stackID string, in domainInput) (api.StackDomainApplyResult, *liveOp, error) {
	out := api.StackDomainApplyResult{Domain: in.domain, Routes: []api.ProxyRoute{}, Credentials: []api.StackDomainCredential{}}
	dc, cs, err := h.prepareDomainApply(ctx, stackID, in)
	if err != nil {
		return out, nil, err
	}
	if in.addrs != nil {
		if dc.targets, err = h.saveAddresses(ctx, dc.env, *in.addrs); err != nil {
			return out, nil, err
		}
	}
	var repo store.BackupRepository
	if in.backup {
		ok := false
		if repo, ok = h.domainBackupRepo(ctx, dc.env.ID); !ok {
			return out, nil, errStatus(http.StatusConflict, "backup_target", "Für ein Backup vorher fehlt ein Backup-Ziel, das dieser Host erreicht")
		}
		if _, err := requireEnv(ctx, auth.PermBackupRun, dc.env.ID); err != nil {
			return out, nil, err
		}
	}
	keep := in.keep
	if !in.keepSet {
		keep = defaultKeep(cs)
		if dc.saved != nil && dc.saved.Domain == in.domain {
			keep = dc.keep
		}
	}
	newCompose, removed, err := composeChange(dc, cs, keep)
	if err != nil {
		return out, nil, badRequest(err.Error())
	}
	applied, err := h.applyDomainRoutes(ctx, dc, in, cs)
	if err != nil {
		return out, nil, err
	}
	out.Credentials = applied.credentials
	for _, r := range applied.routes {
		ar, err := h.routeResponse(ctx, r, dc.env.Name)
		if err != nil {
			return out, nil, err
		}
		out.Routes = append(out.Routes, ar)
	}
	ports := []string{}
	for svc, ps := range removed {
		for _, p := range ps {
			ports = append(ports, svc+" "+p.Raw)
		}
	}
	sort.Strings(ports)
	h.audit(ctx, auditEntry{Action: "stack.domain.apply", ResourceType: "stack", ResourceID: dc.stack.ID, ResourceName: dc.stack.Name,
		EnvironmentID: dc.env.ID, Outcome: outcomeSuccess, Details: map[string]any{"domain": in.domain, "routes": len(applied.routes),
			"removedRoutes": len(applied.removed), "removedPorts": ports, "backup": in.backup, "deploy": in.deploy}})
	out.ComposeChanged = newCompose != dc.stack.DraftCompose
	if !out.ComposeChanged {
		return out, nil, nil
	}
	p, err := require(ctx, "")
	if err != nil {
		return out, nil, err
	}
	v, err := h.opts.Store.SaveStackDraft(ctx, dc.stack.ID, newCompose, dc.stack.DraftEnv, dc.stack.DraftVersion, p.User.Username, time.Now())
	if errors.Is(err, store.ErrVersionConflict) {
		return out, nil, errStatus(http.StatusConflict, "draft_conflict", "Der Entwurf wurde gerade geändert – bitte neu laden")
	}
	if err != nil {
		return out, nil, err
	}
	h.audit(ctx, auditEntry{Action: "stack.draft.save", ResourceType: "stack", ResourceID: dc.stack.ID, ResourceName: dc.stack.Name,
		EnvironmentID: dc.env.ID, Outcome: outcomeSuccess, Details: map[string]any{"version": v, "reason": "domain " + in.domain}})
	if !in.deploy {
		return out, nil, nil
	}
	s := dc.stack
	s.DraftCompose, s.DraftVersion = newCompose, v
	d := deployment{kind: "deploy", compose: newCompose, env: s.DraftEnv,
		comment: fmt.Sprintf("Domain %s: Host-Ports entfernt (%s)", in.domain, strings.Join(ports, ", "))}
	if in.backup {
		d.before = func(bctx context.Context, log io.Writer) error {
			_, _ = fmt.Fprintf(log, "Backup vor der Änderung nach %s …\n", repo.Name)
			snap, err := h.backupStackNow(bctx, repo.ID, dc.env.ID, s.ID, p.User.Username)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(log, "Snapshot %s angelegt\n", shortSnap(snap))
			return nil
		}
	}
	envID := dc.env.ID
	d.after = func(context.Context) { h.kickProxy(envID) }
	op, live, err := h.deploy(ctx, s, dc.env, d)
	if err != nil {
		return out, nil, err
	}
	out.Operation = &op
	return out, live, nil
}

// backupStackNow backs up a stack (volumes and compose files) as a job and
// waits for it; the caller checked backup:run.
func (h *handlers) backupStackNow(ctx context.Context, repoID, envID, stackID, by string) (string, error) {
	if h.opts.JobsDisabled || h.runner == nil {
		return "", errors.New("hintergrund-Jobs sind abgeschaltet")
	}
	a := assistantBackupArgs{RepositoryID: repoID, EnvironmentID: envID, StackID: stackID}
	if rules, err := h.assistantRules(ctx); err == nil && rules.BackupRepositoryID == repoID {
		a.RetentionDays = rules.BackupRetentionDays
	}
	j, err := h.runner.Enqueue(ctx, jobSpecBackup(a, by))
	if err != nil {
		return "", err
	}
	for {
		select {
		case <-ctx.Done():
			_, _ = h.runner.Cancel(context.WithoutCancel(ctx), j.ID)
			return "", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		cur, err := h.opts.Store.GetJob(ctx, j.ID)
		if err != nil {
			return "", err
		}
		switch cur.Status {
		case store.JobSucceeded:
			var res struct {
				SnapshotID string `json:"snapshotId"`
			}
			_ = json.Unmarshal([]byte(cur.Result), &res)
			return res.SnapshotID, nil
		case store.JobFailed, store.JobCancelled:
			return "", fmt.Errorf("backup vor der Änderung fehlgeschlagen: %s", truncate(cur.Error, 500))
		}
	}
}

func (h *handlers) ApplyStackDomains(ctx context.Context, req api.ApplyStackDomainsRequestObject) (api.ApplyStackDomainsResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	in, err := toDomainInput(ctx, *req.Body)
	if err != nil {
		return nil, err
	}
	if h.actorKind(ctx, p) == "assistant" && !in.plan {
		return nil, errStatus(http.StatusForbidden, "assistant_plan_required",
			"Assistent-Konten ändern nichts direkt: mit \"apply\": \"plan\" wird daraus ein Plan zur Freigabe")
	}
	if in.plan {
		a, err := h.proposeDomainPlan(ctx, p, req.StackId, *req.Body)
		if err != nil {
			return nil, err
		}
		return api.ApplyStackDomains202JSONResponse{Domain: in.domain, Routes: []api.ProxyRoute{}, Credentials: []api.StackDomainCredential{},
			Approval: &a}, nil
	}
	out, _, err := h.applyDomainNow(ctx, req.StackId, in)
	if err != nil {
		return nil, err
	}
	return api.ApplyStackDomains202JSONResponse(out), nil
}

// proposeDomainPlan turns a request into a plan (approval request) with the
// steps of domains_apply.
func (h *handlers) proposeDomainPlan(ctx context.Context, p *principal, stackID string, body api.StackDomainInput) (api.ApprovalRequest, error) {
	body.Apply, body.Refresh = nil, nil
	args := domainApplyArgs{StackID: stackID, StackDomainInput: body}
	raw, _ := json.Marshal(args)
	s, _, err := h.loadStack(ctx, auth.PermStackRead, stackID)
	if err != nil {
		return api.ApprovalRequest{}, err
	}
	in := planInput{title: fmt.Sprintf("%s für %s", normDomain(body.Domain), s.Name), connection: connAPI,
		steps: []stepInput{{tool: toolDomainsApply, args: raw}}}
	if h.actorKind(ctx, p) == "assistant" {
		ctx = withAssistant(ctx, assistantCtx{Assistant: true, Connection: connAPI})
	}
	return h.proposePlan(ctx, p, in)
}

func (h *handlers) RemoveStackDomains(ctx context.Context, req api.RemoveStackDomainsRequestObject) (api.RemoveStackDomainsResponseObject, error) {
	s, env, err := h.domainStack(ctx, auth.PermStackRead, auth.PermProxyManage, req.StackId)
	if err != nil {
		return nil, err
	}
	sd, err := h.opts.Store.GetStackDomain(ctx, s.ID)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Der Stack hat keine Domain")
		}
		return nil, err
	}
	rows, err := h.opts.Store.ListProxyRoutes(ctx, env.ID)
	if err != nil {
		return nil, err
	}
	n := 0
	for _, r := range rows {
		if r.Source != "stack" || r.TargetProject != s.Name {
			continue
		}
		if err := h.opts.Store.DeleteProxyRoute(ctx, r.ID); err != nil && !isStoreNotFound(err) {
			return nil, err
		}
		h.audit(ctx, auditEntry{Action: "proxy.route.delete", ResourceType: "proxy-route", ResourceID: r.ID, ResourceName: r.Hostname,
			EnvironmentID: env.ID, Outcome: outcomeSuccess, Details: routeAuditDetails(r)})
		n++
	}
	if err := h.opts.Store.DeleteStackDomain(ctx, s.ID); err != nil && !isStoreNotFound(err) {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "stack.domain.remove", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: env.ID, Outcome: outcomeSuccess, Details: map[string]any{"domain": sd.Domain, "routes": n}})
	if _, err := h.opts.Store.GetProxyHost(ctx, env.ID); err == nil {
		h.kickProxy(env.ID)
	}
	h.kickDNS()
	return api.RemoveStackDomains204Response{}, nil
}

func (h *handlers) SetProxyHostAddresses(ctx context.Context, req api.SetProxyHostAddressesRequestObject) (api.SetProxyHostAddressesResponseObject, error) {
	env, err := h.proxyEnv(ctx, auth.PermProxyManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	t, err := h.saveAddresses(ctx, env, *req.Body)
	if err != nil {
		return nil, err
	}
	return api.SetProxyHostAddresses200JSONResponse{Ipv4: ptr(t.IPv4), Ipv6: ptr(t.IPv6)}, nil
}

// routeStacks maps "environment/project" to the stack ID for routes of stacks.
func (h *handlers) routeStacks(ctx context.Context) map[string]string {
	out := map[string]string{}
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return out
	}
	for _, e := range envs {
		stacks, err := h.opts.Store.ListStacks(ctx, e.ID)
		if err != nil {
			continue
		}
		for _, s := range stacks {
			out[e.ID+"/"+s.Name] = s.ID
		}
	}
	return out
}

// routesDNS adds the DNS state to routes (in parallel, answers are cached).
func (h *handlers) routesDNS(ctx context.Context, routes []api.ProxyRoute) {
	addrs := map[string]domains.Targets{}
	if list, err := h.opts.Store.ListProxyHostAddresses(ctx); err == nil {
		for _, a := range list {
			addrs[a.EnvironmentID] = domains.Targets{IPv4: a.IPv4, IPv6: a.IPv6}
		}
	}
	for _, r := range routes {
		if _, ok := addrs[r.EnvironmentId]; !ok {
			if env, err := h.opts.Store.GetEnvironment(ctx, r.EnvironmentId); err == nil {
				addrs[r.EnvironmentId] = h.guessAddresses(ctx, env)
			}
		}
	}
	providers, _ := h.dnsProviders(ctx)
	tunnels := h.tunnelTargets(ctx)
	httpHost := map[string]bool{}
	for _, r := range routes {
		if r.Kind == api.ProxyRouteKindHttp {
			httpHost[r.EnvironmentId+"/"+r.Hostname] = true
		}
	}
	type key struct{ host, env string }
	results := map[key]api.DomainDnsStatus{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	for _, r := range routes {
		k := key{r.Hostname, r.EnvironmentId}
		mu.Lock()
		_, seen := results[k]
		if !seen {
			results[k] = api.DomainDnsStatus{}
		}
		mu.Unlock()
		if seen {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			tunnel := ""
			if httpHost[k.env+"/"+k.host] {
				tunnel = tunnels[k.env]
			}
			st := h.dnsStatus(ctx, k.host, addrs[k.env], false, providers, k.env, tunnel)
			mu.Lock()
			results[k] = st
			mu.Unlock()
		}()
	}
	wg.Wait()
	for i := range routes {
		st := results[key{routes[i].Hostname, routes[i].EnvironmentId}]
		routes[i].Dns = &st
	}
}

func jobSpecBackup(a assistantBackupArgs, by string) jobs.Spec {
	return jobs.Spec{Type: jobAssistantBackup, EnvironmentID: a.EnvironmentID, Target: a, LockKey: backupLockPrefix + a.RepositoryID,
		CreatedBy: by, ActorType: "system"}
}
