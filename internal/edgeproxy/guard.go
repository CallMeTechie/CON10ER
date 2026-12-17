package edgeproxy

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"regexp"

	"github.com/moby/moby/client"
)

// ErrTargetBlocked is returned when a resolved target is outside the
// project networks (host guard).
var ErrTargetBlocked = errors.New("target outside the project networks")

var metadata = []netip.Prefix{
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("fd00:ec2::254/128"),
	netip.MustParsePrefix("100.100.100.200/32"),
}

// CheckTarget is the host guard of Edge and of the agent: a target is
// only dialed when it is a container address inside one of the subnets of
// its project network. Loopback, link-local and metadata addresses,
// unspecified and multicast addresses are always refused, also when a
// subnet would contain them.
func CheckTarget(ip netip.Addr, subnets []netip.Prefix) error {
	ip = ip.Unmap()
	switch {
	case !ip.IsValid(), ip.IsUnspecified(), ip.IsLoopback(), ip.IsMulticast(), ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast():
		return fmt.Errorf("%w: %s", ErrTargetBlocked, ip)
	}
	for _, m := range metadata {
		if m.Contains(ip) {
			return fmt.Errorf("%w: %s (metadata)", ErrTargetBlocked, ip)
		}
	}
	for _, s := range subnets {
		if s.Contains(ip) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrTargetBlocked, ip)
}

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// blockedNetworks are never project networks.
var blockedNetworks = map[string]bool{"host": true, "none": true, "bridge": true, "podman": true, "con10er-gc": true}

// ResolveContainer finds a running container of service in project on
// network through the Docker API and returns its address in that network,
// checked by the host guard. With several replicas one is picked at random.
func ResolveContainer(ctx context.Context, c *client.Client, project, service, network string) (netip.Addr, error) {
	if !nameRE.MatchString(service) || !nameRE.MatchString(network) || project != "" && !nameRE.MatchString(project) {
		return netip.Addr{}, errors.New("invalid target name")
	}
	if blockedNetworks[network] {
		return netip.Addr{}, fmt.Errorf("%w: network %s is not a project network", ErrTargetBlocked, network)
	}
	nw, err := c.NetworkInspect(ctx, network, client.NetworkInspectOptions{})
	if err != nil {
		return netip.Addr{}, fmt.Errorf("network %s: %w", network, err)
	}
	if d := nw.Network.Driver; d == "host" || d == "null" {
		return netip.Addr{}, fmt.Errorf("%w: network %s uses driver %s", ErrTargetBlocked, network, d)
	}
	var subnets []netip.Prefix
	for _, cfg := range nw.Network.IPAM.Config {
		if cfg.Subnet.IsValid() {
			subnets = append(subnets, cfg.Subnet)
		}
	}
	if len(subnets) == 0 {
		return netip.Addr{}, fmt.Errorf("%w: network %s has no subnet", ErrTargetBlocked, network)
	}
	f := client.Filters{}.Add("label", "com.docker.compose.service="+service).Add("network", network).Add("status", "running")
	if project != "" {
		f = f.Add("label", "com.docker.compose.project="+project)
	}
	list, err := c.ContainerList(ctx, client.ContainerListOptions{Filters: f})
	if err != nil {
		return netip.Addr{}, err
	}
	var addrs []netip.Addr
	for _, ct := range list.Items {
		if ct.NetworkSettings == nil {
			continue
		}
		ep := ct.NetworkSettings.Networks[network]
		if ep == nil {
			continue
		}
		for _, a := range []netip.Addr{ep.IPAddress, ep.GlobalIPv6Address} {
			if a.IsValid() && CheckTarget(a, subnets) == nil {
				addrs = append(addrs, a.Unmap())
				break
			}
		}
	}
	if len(addrs) == 0 {
		return netip.Addr{}, fmt.Errorf("no running container of %s in %s", service, network)
	}
	return addrs[rand.IntN(len(addrs))], nil //nolint:gosec // load spreading, not security
}
