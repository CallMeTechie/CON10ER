package proxy

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Paths inside the proxy container. Everything lives in one managed volume.
const (
	DataDir    = "/data"
	DynamicDir = "/data/dynamic"
	// DynamicFile is the routing written by CON10ER.
	DynamicFile = "con10er.yml"
	// CAFile is an extra ACME CA certificate (tests, private ACME servers).
	CAFile = "/data/acme-ca.pem"

	// EntryPointTunnel takes the requests of a tunnel (M29): plain HTTP on
	// TunnelPort inside the container, reachable only on the network shared
	// with the tunnel connector, never published on the host. TLS for the
	// visitors terminates at the tunnel provider.
	EntryPointTunnel = "tunnel"
	TunnelPort       = 8880
)

// AcmeStorage returns the storage file of a resolver.
func AcmeStorage(resolver string) string { return DataDir + "/acme-" + resolver + ".json" }

// StaticInput is everything the static configuration (container command)
// depends on. A change recreates the proxy.
type StaticInput struct {
	HTTPPort, HTTPSPort int
	// TCPPorts are the entry points of TCP routes.
	TCPPorts  []int
	ACME      ACME
	Providers []DNSProvider
	// DirectoryURL overrides the ACME directory (tests, private CAs).
	DirectoryURL string
	// CAPEM is trusted for the ACME directory (with DirectoryURL).
	CAPEM string
	// DNSResolvers are used for the DNS-01 propagation check ("" = system).
	DNSResolvers []string
	// SkipPropagationCheck disables lego's DNS propagation check (tests
	// against a private DNS server).
	SkipPropagationCheck bool
	// Tunnel adds the tunnel entry point (M29).
	Tunnel bool
}

// DirectoryURLFor returns the ACME directory of the settings.
func (s StaticInput) directoryURL() string {
	if s.DirectoryURL != "" {
		return s.DirectoryURL
	}
	if s.ACME.Staging {
		return LetsEncryptStaging
	}
	return LetsEncryptProduction
}

// Args returns the command line of the Traefik container. Inside the
// container the HTTP and HTTPS entry points listen on 80 and 443; TCP entry
// points on their own port number.
func (s StaticInput) Args() []string {
	args := []string{
		"--entrypoints.web.address=:80",
		"--entrypoints.websecure.address=:443",
		"--entrypoints.websecure.http.tls=true",
		"--providers.file.directory=" + DynamicDir,
		"--providers.file.watch=true",
		"--accesslog=true",
		"--accesslog.format=json",
		"--accesslog.fields.headers.defaultmode=drop",
		"--log.level=INFO",
		"--log.format=json",
		"--ping=true",
		"--global.checknewversion=false",
		"--global.sendanonymoususage=false",
	}
	if s.Tunnel {
		// Only the tunnel connector reaches this entry point, so the
		// forwarded headers (visitor IP, https) are trusted.
		args = append(args, "--entrypoints."+EntryPointTunnel+".address=:"+strconv.Itoa(TunnelPort),
			"--entrypoints."+EntryPointTunnel+".forwardedheaders.insecure=true")
	}
	ports := slices.Clone(s.TCPPorts)
	slices.Sort(ports)
	for _, p := range slices.Compact(ports) {
		args = append(args, "--entrypoints."+EntryPointTCP(p)+".address=:"+strconv.Itoa(p))
	}
	// Without an e-mail Let's Encrypt still issues certificates; the account
	// just gets no expiry warnings.
	resolver := func(name string) []string {
		pre := "--certificatesresolvers." + name + ".acme."
		out := []string{pre + "storage=" + AcmeStorage(name), pre + "caserver=" + s.directoryURL()}
		if s.ACME.Email != "" {
			out = append(out, pre+"email="+s.ACME.Email)
		}
		return out
	}
	args = append(args, resolver(ResolverHTTP)...)
	args = append(args, "--certificatesresolvers."+ResolverHTTP+".acme.httpchallenge.entrypoint=web")
	provs := slices.Clone(s.Providers)
	sort.Slice(provs, func(i, j int) bool { return provs[i].ID < provs[j].ID })
	for _, p := range provs {
		pre := "--certificatesresolvers." + p.Resolver() + ".acme.dnschallenge."
		args = append(args, resolver(p.Resolver())...)
		args = append(args, pre+"provider="+p.Provider)
		if len(s.DNSResolvers) > 0 {
			args = append(args, pre+"resolvers="+strings.Join(s.DNSResolvers, ","))
		}
		if s.SkipPropagationCheck {
			args = append(args, pre+"propagation.disableChecks=true")
		}
	}
	return args
}

// Env returns the environment of the container: the credentials of the DNS
// providers and the extra CA. lego reads credentials from the environment,
// so each provider type can have only one set of credentials per host;
// Validate reports a conflict.
func (s StaticInput) Env() []string {
	vars := map[string]string{}
	for _, p := range s.Providers {
		for k, v := range p.Env {
			vars[k] = v
		}
	}
	if s.CAPEM != "" {
		vars["LEGO_CA_CERTIFICATES"] = CAFile
	}
	out := make([]string, 0, len(vars))
	for k, v := range vars {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// ProviderConflicts returns zones whose provider shares the type of an
// earlier provider with different credentials (lego reads one set per type).
func ProviderConflicts(providers []DNSProvider) []string {
	seen := map[string]DNSProvider{}
	var out []string
	provs := slices.Clone(providers)
	sort.Slice(provs, func(i, j int) bool { return provs[i].ID < provs[j].ID })
	for _, p := range provs {
		if q, ok := seen[p.Provider]; ok {
			if fmt.Sprint(q.Env) != fmt.Sprint(p.Env) {
				out = append(out, p.Zone)
			}
			continue
		}
		seen[p.Provider] = p
	}
	return out
}

// Hash identifies a static configuration; a change recreates the container.
func (s StaticInput) Hash(image string) string {
	h := sha256.New()
	_, _ = fmt.Fprintln(h, image, s.HTTPPort, s.HTTPSPort)
	for _, a := range s.Args() {
		_, _ = fmt.Fprintln(h, a)
	}
	for _, e := range s.Env() {
		_, _ = fmt.Fprintln(h, e)
	}
	_, _ = fmt.Fprintln(h, s.CAPEM)
	return hex.EncodeToString(h.Sum(nil))[:16]
}
