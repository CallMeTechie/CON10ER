package server

import (
	"context"

	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// The DNS zones (M28) and GateControl (M25) work together: authoritative
// zones answer for the hostnames of the routes with the public addresses
// of GateControl, and for managed routes without a matching A record they
// answer _gatecontrol-challenge.<hostname> with gc-verify=<installation>,
// which GateControl accepts as proof of the domain (contract §4.4).

// challengePrefix is the label GateControl asks for its domain check.
const challengePrefix = "_gatecontrol-challenge"

// wireDNSGateControl connects both; it runs after startGatewayLoop and before startDNS.
func (h *handlers) wireDNSGateControl() {
	if h.opts.DNS.RouteHosts == nil {
		h.opts.DNS.RouteHosts = h.gatewayRouteHosts
	}
	// DNS states of stacks and the overview (M26) use the live checks of the DNS module.
	h.registerDNSResolver(dnsModuleResolver{h: h})
}

// gatewayRouteHosts lists the hostnames of the enabled routes for the
// authoritative zones, pointing to GateControl. Without a GateControl
// connection there is no public entrance and no records.
func (h *handlers) gatewayRouteHosts(ctx context.Context) ([]RouteHost, error) {
	if h.opts.Store == nil {
		return nil, nil
	}
	mode := h.ingressMode(store.Unscoped(ctx))
	if mode == IngressNone {
		return nil, nil
	}
	id, err := h.installationID(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return nil, err
	}
	var out []RouteHost
	for _, r := range rows {
		if !r.Enabled || r.Hostname == "" {
			continue
		}
		v4, v6, ok := h.ingressTargets(ctx, r.TenantID)
		if !ok {
			continue
		}
		rh := RouteHost{Hostname: r.Hostname, Project: r.TargetProject, IPv4: v4, IPv6: v6}
		if r.TargetKind == routes.TargetUI {
			rh.Project = "CON10ER"
		}
		if r.Kind == routes.KindHTTP && mode == IngressGateControl {
			rh.Verify = "gc-verify=" + id
		}
		out = append(out, rh)
	}
	return out, nil
}
