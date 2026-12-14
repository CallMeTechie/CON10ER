package server

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/proxy"
	"github.com/callmetechie/con10er/internal/store"
)

// The DNS zones (M28) and the proxy (M25-M27) work together in two ways:
// authoritative zones answer for the host names of the proxy routes, and
// the proxy's certificates use the zones for DNS-01 (RFC 2136 against the
// built-in DNS server, or the provider API of a wildcard zone).

// wireDNSProxy connects both; it runs after startProxyLoop and before startDNS.
func (h *handlers) wireDNSProxy() {
	if h.opts.DNS.RouteHosts == nil {
		h.opts.DNS.RouteHosts = h.proxyRouteHosts
	}
	if h.proxy != nil {
		h.registerACMEDNSSource(h.dnsACMESource)
	}
	// DNS states of stacks and the overview (M26) use the live checks of the DNS module.
	h.registerDNSResolver(dnsModuleResolver{h: h})
}

// dnsACMESource turns the DNS-01 providers of the zones into proxy providers.
func (h *handlers) dnsACMESource(ctx context.Context) ([]proxy.DNSProvider, error) {
	list, err := h.dnsACMEProviders(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]proxy.DNSProvider, 0, len(list))
	for _, p := range list {
		out = append(out, proxy.DNSProvider{ID: p.ID, Zone: p.Zone, Provider: p.Provider, Env: p.Env})
	}
	return out, nil
}

// ownDNSProvider reports whether p sends RFC 2136 updates to the built-in
// DNS server at its default (public) address.
func (h *handlers) ownDNSProvider(p proxy.DNSProvider) bool {
	return p.Provider == "rfc2136" && strings.HasPrefix(p.ID, "dns-") && h.opts.DNS.ACMENameserver == ""
}

// localDNSProviders points the RFC 2136 providers of the built-in DNS
// server at an address the proxy on this server's own host reaches
// without leaving the machine: the server's container on a shared network,
// its bridge address, or the host gateway. The public address on port 53
// would need a published port 53 and hairpin NAT. Other hosts keep the
// public address; CON10ER_DNS_ACME_NAMESERVER overrides both.
func (h *handlers) localDNSProviders(ctx context.Context, env store.Environment, providers []proxy.DNSProvider) ([]proxy.DNSProvider, []string, []string) {
	if env.Kind != store.EnvironmentLocal || h.opts.DNS.Disabled || !slices.ContainsFunc(providers, h.ownDNSProvider) {
		return providers, nil, nil
	}
	host, port, err := net.SplitHostPort(h.opts.DNS.listen())
	if err != nil {
		return providers, nil, nil
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.IsLoopback() {
		// Only on loopback: a container cannot reach it.
		return providers, nil, nil
	}
	addr, networks, extraHosts := h.selfEndpoint(ctx, env, port)
	if addr == "" {
		return providers, nil, nil
	}
	out := make([]proxy.DNSProvider, len(providers))
	for i, p := range providers {
		if h.ownDNSProvider(p) {
			vars := make(map[string]string, len(p.Env))
			for k, v := range p.Env {
				vars[k] = v
			}
			vars["RFC2136_NAMESERVER"] = addr
			p.Env = vars
		}
		out[i] = p
	}
	return out, networks, extraHosts
}

// proxyRouteHosts lists the host names of the enabled proxy routes for the
// authoritative zones. Addresses: the public addresses stored for the proxy
// host (M26) first; without them, routes on this server's own engines point
// to the zone's server addresses and routes on hosts reached over TCP to the
// public address of that host; agent hosts need stored addresses. HTTP
// names of a host with a tunnel (M29) are CNAMEs to the tunnel.
func (h *handlers) proxyRouteHosts(ctx context.Context) ([]RouteHost, error) {
	if h.opts.Store == nil {
		return nil, nil
	}
	routes, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return nil, err
	}
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]store.Environment, len(envs))
	for _, e := range envs {
		byID[e.ID] = e
	}
	stored := h.hostAddresses(ctx)
	tunnels := h.tunnelTargets(ctx)
	addrs := map[string][2]string{}
	var out []RouteHost
	for _, r := range routes {
		if !r.Enabled || r.Hostname == "" {
			continue
		}
		env, ok := byID[r.EnvironmentID]
		if !ok {
			continue
		}
		rh := RouteHost{Hostname: r.Hostname, Project: r.TargetProject}
		if r.TargetKind == proxy.TargetUI {
			rh.Project = "CON10ER"
		}
		if t := tunnels[env.ID]; t != "" && r.Kind == proxy.KindHTTP {
			rh.CNAME = t
			out = append(out, rh)
			continue
		}
		if a, ok := stored[env.ID]; ok && !a.Empty() {
			rh.IPv4, rh.IPv6 = a.IPv4, a.IPv6
			out = append(out, rh)
			continue
		}
		switch env.Kind {
		case store.EnvironmentLocal, store.EnvironmentSocket:
			// The zone's server addresses.
		case store.EnvironmentTCP:
			a, seen := addrs[env.ID]
			if !seen {
				a[0], a[1] = publicHostIPs(ctx, env.DockerHost)
				addrs[env.ID] = a
			}
			if a[0] == "" && a[1] == "" {
				continue
			}
			rh.IPv4, rh.IPv6 = a[0], a[1]
		default:
			// Agent hosts: no address known until one is stored.
			continue
		}
		out = append(out, rh)
	}
	return out, nil
}

// publicHostIPs resolves the host of a Docker endpoint (tcp://host:2376)
// and keeps its public addresses.
func publicHostIPs(ctx context.Context, endpoint string) (v4, v6 string) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" {
		return "", ""
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		ips = []netip.Addr{ip}
	} else {
		lctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		ips, _ = net.DefaultResolver.LookupNetIP(lctx, "ip", u.Hostname())
	}
	for _, ip := range ips {
		ip = ip.Unmap()
		if !publicAddr(ip) {
			continue
		}
		if ip.Is4() && v4 == "" {
			v4 = ip.String()
		} else if ip.Is6() && v6 == "" {
			v6 = ip.String()
		}
	}
	return v4, v6
}

// publicAddr reports whether ip is reachable from the internet.
func publicAddr(ip netip.Addr) bool {
	return ip.IsValid() && ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() &&
		!netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
}
