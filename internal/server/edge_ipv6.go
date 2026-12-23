package server

import (
	"context"
	"net/netip"
	"slices"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
)

// IPv6 visitors behind the Docker gateway. Docker publishes ports on IPv6
// even when the container only has an IPv4 address; docker-proxy then opens
// a new connection to the container and every IPv6 visitor arrives with the
// address of the gateway. Edge is told that address (edge/shared.go), and
// the operator gets a hint as soon as requests really arrive that way.

// sharedHintFor is how long a request over a shared address keeps the hint.
const sharedHintFor = 24 * time.Hour

// sharedGateways returns the gateway addresses that stand for many IPv6
// visitors of a container that listens on ports.
func sharedGateways(ns *container.NetworkSettings, ports ...int) []netip.Addr {
	if ns == nil {
		return nil
	}
	published := false
	for p, bindings := range ns.Ports {
		if !slices.Contains(ports, int(p.Num())) {
			continue
		}
		for _, b := range bindings {
			published = published || b.HostIP.Is6() && !b.HostIP.Is4In6()
		}
	}
	if !published {
		return nil
	}
	var v4, v6 []netip.Addr
	for _, ep := range ns.Networks {
		if ep == nil {
			continue
		}
		if ep.Gateway.IsValid() {
			v4 = append(v4, ep.Gateway)
		}
		// With an IPv6 address of its own the container sees the visitors,
		// unless Docker does not manage ip6tables: then docker-proxy comes
		// from the IPv6 gateway.
		if ep.GlobalIPv6Address.IsValid() && ep.IPv6Gateway.IsValid() {
			v6 = append(v6, ep.IPv6Gateway)
		}
	}
	if len(v6) > 0 {
		// The IPv4 gateway then only stands for the host itself.
		v4 = nil
	}
	out := append(v4, v6...)
	slices.SortFunc(out, netip.Addr.Compare)
	return slices.Compact(out)
}

// edgeSharedAddrs tells Edge which client addresses many visitors share. It
// keeps the last answer while the engine cannot be asked.
func (h *handlers) edgeSharedAddrs(ctx context.Context) {
	if h.opts.Docker == nil {
		return
	}
	local, err := h.opts.Store.GetLocalEnvironment(ctx)
	if err != nil {
		return
	}
	c, err := h.opts.Docker.Get(local.ID)
	if err != nil {
		return
	}
	self, known := h.edgeSelf(ctx, c)
	if !known || self == "" {
		return
	}
	ictx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := c.ContainerInspect(ictx, self, client.ContainerInspectOptions{})
	if err != nil {
		return
	}
	hp, sp := h.edge.srv.Ports()
	h.edge.srv.SetSharedAddrs(sharedGateways(res.Container.NetworkSettings, hp, sp))
}

// ipv6Hint reports that visitors arrive with a shared address (nil: no).
func (h *handlers) ipv6Hint() *api.EdgeSharedAddress {
	n, last := h.edge.srv.SharedSeen()
	if n == 0 || time.Since(last) > sharedHintFor {
		return nil
	}
	addrs := []string{}
	for _, a := range h.edge.srv.SharedAddrs() {
		addrs = append(addrs, a.String())
	}
	if len(addrs) == 0 {
		return nil // solved since then
	}
	return &api.EdgeSharedAddress{Addresses: addrs, Requests: int(min(n, 1<<31-1)), LastSeen: last}
}
