// Package proxy builds and runs the managed reverse proxy of CON10ER (M25)
// and reads the certificates it obtains (M27).
//
// On every host with routes, CON10ER runs one Traefik container (on a Swarm:
// one service task on the manager CON10ER is connected to). Traefik reads its
// routing from a file provider directory in a managed volume; CON10ER writes
// the file through the Docker API (PUT /containers/{id}/archive), so the
// proxy needs neither the Docker socket nor a network path back to the
// server, and works the same over the local socket, the agent tunnel and
// Docker TCP. Certificates come from Traefik's ACME resolvers (HTTP-01 and
// DNS-01 through lego providers) and are read back from acme.json in the
// same volume.
package proxy

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Route kinds.
const (
	KindHTTP = "http"
	KindTCP  = "tcp"
)

// Target kinds: a service of a project (Compose project or Swarm stack) or
// the CON10ER web interface itself.
const (
	TargetService = "service"
	TargetUI      = "ui"
)

// TLS modes of a route. Auto uses the default challenge of the ACME
// settings; a wildcard certificate always needs DNS-01.
const (
	TLSAuto   = "auto"
	TLSHTTP01 = "http01"
	TLSDNS01  = "dns01"
	TLSNone   = "none"
)

// Resolver names in the static configuration.
const (
	ResolverHTTP = "le-http"
	// resolverDNSPrefix is followed by the ID of a DNS provider.
	resolverDNSPrefix = "le-dns-"
)

// Route is one hostname (and optional path) the proxy forwards.
type Route struct {
	ID         string
	Kind       string
	Hostname   string
	PathPrefix string
	// EntryPort is the host port of a TCP route.
	EntryPort  int
	TargetKind string
	Project    string
	Service    string
	Port       int
	TLS        string
	// CertDomain asks for a certificate for another name than the hostname,
	// e.g. *.shop.example.de (needs DNS-01).
	CertDomain string
	Options    RouteOptions
	// BasicAuth holds htpasswd lines (user:bcrypt-hash).
	BasicAuth []string
	Enabled   bool
}

// RouteOptions override the defaults for one route.
type RouteOptions struct {
	RedirectHTTPS   *bool    `json:"redirectHttps,omitempty"`
	HSTS            *bool    `json:"hsts,omitempty"`
	SecurityHeaders *bool    `json:"securityHeaders,omitempty"`
	MaxUploadMB     *int     `json:"maxUploadMb,omitempty"`
	IPAllow         []string `json:"ipAllow,omitempty"`
	// BackendHTTPS talks HTTPS to the target (certificate not checked).
	BackendHTTPS bool `json:"backendHttps,omitempty"`
}

// Defaults apply to every route unless it overrides them.
type Defaults struct {
	RedirectHTTPS   bool `json:"redirectHttps"`
	HSTS            bool `json:"hsts"`
	SecurityHeaders bool `json:"securityHeaders"`
	// MaxUploadMB limits request bodies (0: no limit).
	MaxUploadMB int `json:"maxUploadMb"`
	// AccessLogDays is how far back the access log is shown.
	AccessLogDays int `json:"accessLogDays"`
}

// DefaultDefaults are the defaults of a new installation.
func DefaultDefaults() Defaults {
	return Defaults{RedirectHTTPS: true, HSTS: true, SecurityHeaders: true, MaxUploadMB: 512, AccessLogDays: 14}
}

// Challenge types of the ACME settings.
const (
	ChallengeHTTP01 = "http01"
	ChallengeDNS01  = "dns01"
)

// ACME are the certificate settings shared by all proxies.
type ACME struct {
	Email            string `json:"email"`
	DefaultChallenge string `json:"defaultChallenge"`
	Staging          bool   `json:"staging"`
}

// Let's Encrypt directories.
const (
	LetsEncryptProduction = "https://acme-v02.api.letsencrypt.org/directory"
	LetsEncryptStaging    = "https://acme-staging-v02.api.letsencrypt.org/directory"
)

// DNSProvider is a DNS-01 resolver: a lego provider with its credentials,
// used for hostnames in Zone and its subdomains.
type DNSProvider struct {
	ID       string
	Zone     string
	Provider string
	// Env are the lego environment variables (credentials).
	Env map[string]string
}

// Resolver returns the name of the provider's certificate resolver.
func (p DNSProvider) Resolver() string { return resolverDNSPrefix + p.ID }

// providerVars lists the lego variables per supported provider: the
// required ones first, then optional ones.
var providerVars = map[string]struct{ required, optional []string }{
	"cloudflare": {[]string{"CF_DNS_API_TOKEN"}, []string{"CF_ZONE_API_TOKEN"}},
	"hetzner":    {[]string{"HETZNER_API_KEY"}, nil},
	"inwx":       {[]string{"INWX_USERNAME", "INWX_PASSWORD"}, []string{"INWX_SHARED_SECRET"}},
	"ionos":      {[]string{"IONOS_API_KEY"}, nil},
	"desec":      {[]string{"DESEC_TOKEN"}, nil},
	// RFC 2136 dynamic updates, e.g. CON10ER's own DNS server (M28).
	"rfc2136": {[]string{"RFC2136_NAMESERVER"}, []string{"RFC2136_TSIG_KEY", "RFC2136_TSIG_SECRET", "RFC2136_TSIG_ALGORITHM"}},
}

// Providers lists the supported DNS providers.
func Providers() []string {
	out := make([]string, 0, len(providerVars))
	for p := range providerVars {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// ProviderVars returns the required and optional variables of a provider.
func ProviderVars(provider string) (required, optional []string, ok bool) {
	v, ok := providerVars[provider]
	return v.required, v.optional, ok
}

// SecretVar reports whether a provider variable holds a secret (shown masked).
func SecretVar(name string) bool {
	return strings.HasSuffix(name, "_TOKEN") || strings.HasSuffix(name, "_KEY") || strings.HasSuffix(name, "_PASSWORD") ||
		strings.HasSuffix(name, "_SECRET")
}

// ValidateDNSProvider checks provider, zone and variables.
func ValidateDNSProvider(p DNSProvider) error {
	v, ok := providerVars[p.Provider]
	if !ok {
		return fmt.Errorf("unbekannter DNS-Anbieter %q (möglich: %s)", p.Provider, strings.Join(Providers(), ", "))
	}
	if !validHostname(p.Zone) {
		return fmt.Errorf("ungültige Zone %q", p.Zone)
	}
	for _, k := range v.required {
		if strings.TrimSpace(p.Env[k]) == "" {
			return fmt.Errorf("%s fehlt", k)
		}
	}
	for k, val := range p.Env {
		if !slices.Contains(v.required, k) && !slices.Contains(v.optional, k) {
			return fmt.Errorf("%s gehört nicht zu %s", k, p.Provider)
		}
		if strings.ContainsAny(val, "\n\r\x00") {
			return fmt.Errorf("%s enthält Zeilenumbrüche", k)
		}
	}
	return nil
}

var (
	labelRE   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	pathRE    = regexp.MustCompile(`^/[A-Za-z0-9._~!$&'()*+,;=:@%/-]*$`)
	projectRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	userRE    = regexp.MustCompile(`^[^:\s]{1,64}:\$(2[aby]|apr1)\$[./A-Za-z0-9$]{20,}$`)
)

func validHostname(h string) bool {
	if len(h) == 0 || len(h) > 253 {
		return false
	}
	labels := strings.Split(h, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if !labelRE.MatchString(l) {
			return false
		}
	}
	return true
}

// ValidHostname reports whether h is a lower-case DNS name with at least two labels.
func ValidHostname(h string) bool { return validHostname(h) }

// validCertDomain allows a hostname or a wildcard (*.example.de).
func validCertDomain(d string) bool {
	if rest, ok := strings.CutPrefix(d, "*."); ok {
		return validHostname(rest)
	}
	return validHostname(d)
}

// Wildcard reports whether the route asks for a wildcard certificate.
func (r Route) Wildcard() bool { return strings.HasPrefix(r.CertDomain, "*.") }

// Validate checks a route on its own (conflicts between routes are checked
// by the database).
func (r Route) Validate() error {
	var errs []string
	switch r.Kind {
	case KindHTTP:
		if r.EntryPort != 0 {
			errs = append(errs, "Eingangsport gibt es nur bei TCP-Routen")
		}
		if r.PathPrefix != "" && (!pathRE.MatchString(r.PathPrefix) || r.PathPrefix == "/" || strings.Contains(r.PathPrefix, "`")) {
			errs = append(errs, "Pfad muss mit / beginnen, z. B. /api")
		}
	case KindTCP:
		if r.EntryPort < 1 || r.EntryPort > 65535 {
			errs = append(errs, "TCP-Routen brauchen einen Eingangsport (1–65535)")
		}
		if r.PathPrefix != "" {
			errs = append(errs, "TCP-Routen haben keinen Pfad")
		}
		if r.TargetKind == TargetUI {
			errs = append(errs, "Die CON10ER-Oberfläche ist nur über HTTP erreichbar")
		}
		if r.Options.MaxUploadMB != nil || len(r.BasicAuth) > 0 || r.Options.HSTS != nil || r.Options.SecurityHeaders != nil ||
			r.Options.RedirectHTTPS != nil || r.Options.BackendHTTPS {
			errs = append(errs, "Basic Auth, Header, Umleitung und Upload-Grenze gibt es nur bei HTTP-Routen")
		}
	default:
		errs = append(errs, "Art muss http oder tcp sein")
	}
	if !validHostname(r.Hostname) {
		errs = append(errs, "Hostname muss ein Domainname wie app.example.de sein (Kleinbuchstaben)")
	}
	switch r.TargetKind {
	case TargetService:
		if !projectRE.MatchString(r.Project) || !projectRE.MatchString(r.Service) {
			errs = append(errs, "Ziel braucht Projekt und Dienst")
		}
		if r.Port < 1 || r.Port > 65535 {
			errs = append(errs, "Zielport muss zwischen 1 und 65535 liegen")
		}
	case TargetUI:
		if r.Project != "" || r.Service != "" || r.Port != 0 {
			errs = append(errs, "Die CON10ER-Oberfläche als Ziel hat kein Projekt, keinen Dienst und keinen Port")
		}
	default:
		errs = append(errs, "Ziel muss service oder ui sein")
	}
	switch r.TLS {
	case TLSAuto, TLSHTTP01, TLSDNS01, TLSNone:
	default:
		errs = append(errs, "TLS muss auto, http01, dns01 oder none sein")
	}
	if r.CertDomain != "" {
		if !validCertDomain(r.CertDomain) {
			errs = append(errs, "Zertifikatsname muss ein Domainname oder eine Wildcard wie *.example.de sein")
		} else if !certCovers(r.CertDomain, r.Hostname) {
			errs = append(errs, "Das Zertifikat muss den Hostnamen abdecken")
		}
		if r.TLS == TLSNone || r.TLS == TLSHTTP01 && r.Wildcard() {
			errs = append(errs, "Wildcard-Zertifikate gibt es nur mit DNS-01")
		}
	}
	for _, c := range r.Options.IPAllow {
		if _, err := parseCIDR(c); err != nil {
			errs = append(errs, fmt.Sprintf("IP-Freigabe %q ist keine IP-Adresse oder kein Netz", c))
		}
	}
	if m := r.Options.MaxUploadMB; m != nil && (*m < 0 || *m > 1<<20) {
		errs = append(errs, "Max. Upload muss zwischen 0 (unbegrenzt) und 1048576 MB liegen")
	}
	for _, u := range r.BasicAuth {
		if !userRE.MatchString(u) {
			errs = append(errs, "Basic-Auth-Einträge müssen benutzer:bcrypt-hash sein")
			break
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func parseCIDR(s string) (netip.Prefix, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p, nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// certCovers reports whether a certificate for name serves host.
func certCovers(name, host string) bool {
	if name == host {
		return true
	}
	if rest, ok := strings.CutPrefix(name, "*."); ok {
		i := strings.IndexByte(host, '.')
		return i > 0 && host[i+1:] == rest
	}
	return false
}

// CertCovers reports whether a certificate for name (maybe a wildcard) serves host.
func CertCovers(name, host string) bool { return certCovers(name, host) }

// ZoneFor returns the DNS provider whose zone is the longest suffix of host.
func ZoneFor(providers []DNSProvider, host string) (DNSProvider, bool) {
	host = strings.TrimPrefix(host, "*.")
	var best DNSProvider
	found := false
	for _, p := range providers {
		if host == p.Zone || strings.HasSuffix(host, "."+p.Zone) {
			if !found || len(p.Zone) > len(best.Zone) {
				best, found = p, true
			}
		}
	}
	return best, found
}

// ResolverFor returns the certificate resolver of a route ("" without TLS)
// and an explanation when the route cannot get a certificate as asked.
func ResolverFor(r Route, acme ACME, providers []DNSProvider) (resolver string, problem string) {
	if r.TLS == TLSNone {
		return "", ""
	}
	mode := r.TLS
	if mode == TLSAuto {
		mode = TLSHTTP01
		if acme.DefaultChallenge == ChallengeDNS01 || r.Wildcard() {
			mode = TLSDNS01
		}
	}
	if mode == TLSDNS01 {
		name := r.Hostname
		if r.CertDomain != "" {
			name = r.CertDomain
		}
		if p, ok := ZoneFor(providers, name); ok {
			return p.Resolver(), ""
		}
		if r.Wildcard() || r.TLS == TLSDNS01 {
			return "", "Für " + name + " ist kein DNS-Anbieter mit API-Zugang für DNS-01 eingerichtet"
		}
		// Auto with DNS-01 as default but no provider for this zone: HTTP-01.
	}
	if r.Kind == KindTCP {
		// HTTP-01 works for TCP routes too: the challenge runs on port 80.
		return ResolverHTTP, ""
	}
	return ResolverHTTP, ""
}

// EdgeTLS reports whether a route behind a tunnel gets its certificate
// only from the tunnel provider: HTTP routes that would use HTTP-01.
func EdgeTLS(r Route, acme ACME, providers []DNSProvider) bool {
	if r.Kind != KindHTTP || r.TLS == TLSNone {
		return false
	}
	res, _ := ResolverFor(r, acme, providers)
	return res == ResolverHTTP
}

// Upstream is where a route's target is reached from the proxy.
type Upstream struct {
	// Addresses are host:port pairs (container names on a shared network or
	// a Swarm service name).
	Addresses []string
}

// BuildInput is everything the dynamic configuration depends on.
type BuildInput struct {
	Routes    []Route
	Defaults  Defaults
	ACME      ACME
	Providers []DNSProvider
	// Upstreams by route ID; routes without one get a service without
	// servers (Traefik answers 503).
	Upstreams map[string]Upstream
	// UIUpstream is the address of the CON10ER server (host:port) for
	// routes to the web interface.
	UIUpstream string
	// HTTPSPort is the public HTTPS port (for redirects).
	HTTPSPort int
	// Tunnel adds a router on the tunnel entry point for every HTTP route
	// (M29) and leaves out HTTP-01: behind a tunnel the challenge cannot
	// reach the proxy, and visitors get the certificate of the tunnel
	// provider anyway.
	Tunnel bool
}

// Shared middleware names.
const (
	mwRedirect        = "c10-redirect-https"
	mwHSTS            = "c10-hsts"
	mwHSTSTunnel      = "c10-hsts-tunnel"
	mwSecurity        = "c10-security-headers"
	transportInsecure = "c10-backend-insecure"
)

// RouterName returns the name of a route's main router.
func RouterName(id string) string { return "r-" + id }

// ServiceName returns the name of a route's service.
func ServiceName(id string) string { return "s-" + id }

// EntryPointTCP returns the entry point name of a TCP port.
func EntryPointTCP(port int) string { return "tcp-" + strconv.Itoa(port) }

// BuildResult is the dynamic configuration plus notes about routes that
// could not be configured as asked.
type BuildResult struct {
	Config   map[string]any
	Problems map[string]string // route ID → explanation
}

// JSON returns the configuration as JSON, which Traefik's file provider
// reads as YAML.
func (b BuildResult) JSON() []byte {
	out, _ := json.MarshalIndent(b.Config, "", "  ")
	return append(out, '\n')
}

func boolOr(p *bool, def bool) bool {
	if p != nil {
		return *p
	}
	return def
}

func hostRule(r Route) string {
	rule := "Host(`" + r.Hostname + "`)"
	if r.PathPrefix != "" {
		rule += " && PathPrefix(`" + r.PathPrefix + "`)"
	}
	return rule
}

// Build creates the dynamic configuration (file provider) for a host.
func Build(in BuildInput) BuildResult {
	res := BuildResult{Problems: map[string]string{}}
	routers, services, middlewares := map[string]any{}, map[string]any{}, map[string]any{}
	tcpRouters, tcpServices, tcpMiddlewares := map[string]any{}, map[string]any{}, map[string]any{}
	used := map[string]bool{}

	routes := slices.Clone(in.Routes)
	sort.Slice(routes, func(i, j int) bool { return routes[i].ID < routes[j].ID })
	for _, r := range routes {
		if !r.Enabled {
			continue
		}
		resolver, problem := ResolverFor(r, in.ACME, in.Providers)
		if problem != "" {
			res.Problems[r.ID] = problem
		}
		if in.Tunnel && r.Kind == KindHTTP && resolver == ResolverHTTP {
			// Direct HTTPS (e.g. in the LAN) then uses Traefik's default
			// certificate.
			resolver = ""
		}
		tlsOn := r.TLS != TLSNone
		var tlsCfg map[string]any
		if tlsOn {
			tlsCfg = map[string]any{}
			if resolver != "" {
				tlsCfg["certResolver"] = resolver
			}
			if r.CertDomain != "" {
				tlsCfg["domains"] = []any{map[string]any{"main": r.CertDomain}}
			}
		}
		var addrs []string
		if r.TargetKind == TargetUI {
			if in.UIUpstream != "" {
				addrs = []string{in.UIUpstream}
			} else {
				res.Problems[r.ID] = "Die Adresse der CON10ER-Oberfläche ist für diesen Host nicht bekannt"
			}
		} else {
			addrs = in.Upstreams[r.ID].Addresses
		}

		if r.Kind == KindTCP {
			rule := "HostSNI(`*`)"
			if tlsOn {
				rule = "HostSNI(`" + r.Hostname + "`)"
			}
			router := map[string]any{"entryPoints": []string{EntryPointTCP(r.EntryPort)}, "rule": rule, "service": ServiceName(r.ID)}
			if tlsCfg != nil {
				router["tls"] = tlsCfg
			}
			if len(r.Options.IPAllow) > 0 {
				name := "r-" + r.ID + "-ip"
				tcpMiddlewares[name] = map[string]any{"ipAllowList": map[string]any{"sourceRange": r.Options.IPAllow}}
				router["middlewares"] = []string{name}
			}
			tcpRouters[RouterName(r.ID)] = router
			servers := []any{}
			for _, a := range addrs {
				servers = append(servers, map[string]any{"address": a})
			}
			tcpServices[ServiceName(r.ID)] = map[string]any{"loadBalancer": map[string]any{"servers": servers}}
			continue
		}

		var mws []string
		if len(r.Options.IPAllow) > 0 {
			name := "r-" + r.ID + "-ip"
			middlewares[name] = map[string]any{"ipAllowList": map[string]any{"sourceRange": r.Options.IPAllow}}
			mws = append(mws, name)
		}
		if len(r.BasicAuth) > 0 {
			name := "r-" + r.ID + "-auth"
			middlewares[name] = map[string]any{"basicAuth": map[string]any{"users": r.BasicAuth, "removeHeader": true}}
			mws = append(mws, name)
		}
		if tlsOn && boolOr(r.Options.HSTS, in.Defaults.HSTS) {
			mws = append(mws, mwHSTS)
			used[mwHSTS] = true
		}
		if boolOr(r.Options.SecurityHeaders, in.Defaults.SecurityHeaders) {
			mws = append(mws, mwSecurity)
			used[mwSecurity] = true
		}
		upload := in.Defaults.MaxUploadMB
		if r.Options.MaxUploadMB != nil {
			upload = *r.Options.MaxUploadMB
		}
		if upload > 0 {
			name := "r-" + r.ID + "-upload"
			middlewares[name] = map[string]any{"buffering": map[string]any{"maxRequestBodyBytes": int64(upload) << 20}}
			mws = append(mws, name)
		}
		servers := []any{}
		scheme := "http"
		if r.Options.BackendHTTPS {
			scheme = "https"
		}
		for _, a := range addrs {
			servers = append(servers, map[string]any{"url": scheme + "://" + a})
		}
		lb := map[string]any{"servers": servers, "passHostHeader": true}
		if r.Options.BackendHTTPS {
			lb["serversTransport"] = transportInsecure
			used[transportInsecure] = true
		}
		services[ServiceName(r.ID)] = map[string]any{"loadBalancer": lb}

		main := map[string]any{"rule": hostRule(r), "service": ServiceName(r.ID)}
		if len(mws) > 0 {
			main["middlewares"] = mws
		}
		if in.Tunnel {
			// Visitors come in over HTTPS at the tunnel provider: no redirect,
			// HSTS as for HTTPS. The IP allow list checks the visitor's
			// address from X-Forwarded-For instead of the connector's.
			tmws := slices.Clone(mws)
			if len(r.Options.IPAllow) > 0 {
				name := "r-" + r.ID + "-ip-tunnel"
				middlewares[name] = map[string]any{"ipAllowList": map[string]any{"sourceRange": r.Options.IPAllow,
					"ipStrategy": map[string]any{"depth": 1}}}
				tmws[0] = name
			}
			// The tunnel entry point speaks plain HTTP; visitors always use
			// HTTPS at the tunnel provider, so HSTS is sent anyway.
			if i := slices.Index(tmws, mwHSTS); i >= 0 {
				tmws[i] = mwHSTSTunnel
				used[mwHSTSTunnel] = true
			}
			t := map[string]any{"rule": hostRule(r), "entryPoints": []string{EntryPointTunnel}, "service": ServiceName(r.ID)}
			if len(tmws) > 0 {
				t["middlewares"] = tmws
			}
			routers[RouterName(r.ID)+"-tunnel"] = t
		}
		if tlsOn {
			main["entryPoints"] = []string{"websecure"}
			main["tls"] = tlsCfg
			routers[RouterName(r.ID)] = main
			plain := map[string]any{"rule": hostRule(r), "entryPoints": []string{"web"}, "service": ServiceName(r.ID)}
			if boolOr(r.Options.RedirectHTTPS, in.Defaults.RedirectHTTPS) {
				plain["middlewares"] = []string{mwRedirect}
				used[mwRedirect] = true
			} else if len(mws) > 0 {
				plain["middlewares"] = slices.DeleteFunc(slices.Clone(mws), func(m string) bool { return m == mwHSTS })
			}
			routers[RouterName(r.ID)+"-http"] = plain
		} else {
			main["entryPoints"] = []string{"web"}
			routers[RouterName(r.ID)] = main
		}
	}
	if used[mwRedirect] {
		redirect := map[string]any{"scheme": "https", "permanent": true}
		if in.HTTPSPort != 0 && in.HTTPSPort != 443 {
			redirect["port"] = strconv.Itoa(in.HTTPSPort)
		}
		middlewares[mwRedirect] = map[string]any{"redirectScheme": redirect}
	}
	if used[mwHSTS] {
		middlewares[mwHSTS] = map[string]any{"headers": map[string]any{"stsSeconds": 15552000, "stsIncludeSubdomains": false}}
	}
	if used[mwHSTSTunnel] {
		middlewares[mwHSTSTunnel] = map[string]any{"headers": map[string]any{"stsSeconds": 15552000, "stsIncludeSubdomains": false,
			"forceSTSHeader": true}}
	}
	if used[mwSecurity] {
		middlewares[mwSecurity] = map[string]any{"headers": map[string]any{"contentTypeNosniff": true,
			"referrerPolicy": "strict-origin-when-cross-origin", "customFrameOptionsValue": "SAMEORIGIN"}}
	}
	cfg := map[string]any{}
	httpCfg := map[string]any{}
	if len(routers) > 0 {
		httpCfg["routers"] = routers
		httpCfg["services"] = services
	}
	if len(middlewares) > 0 {
		httpCfg["middlewares"] = middlewares
	}
	if used[transportInsecure] {
		httpCfg["serversTransports"] = map[string]any{transportInsecure: map[string]any{"insecureSkipVerify": true}}
	}
	if len(httpCfg) > 0 {
		cfg["http"] = httpCfg
	}
	if len(tcpRouters) > 0 {
		tcp := map[string]any{"routers": tcpRouters, "services": tcpServices}
		if len(tcpMiddlewares) > 0 {
			tcp["middlewares"] = tcpMiddlewares
		}
		cfg["tcp"] = tcp
	}
	res.Config = cfg
	return res
}
