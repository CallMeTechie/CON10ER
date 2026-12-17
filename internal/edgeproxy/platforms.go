package edgeproxy

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"regexp"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
)

// ErrNotAttachable is returned when the overlay network of a swarm service
// is not attachable: no container outside the swarm services (the agent,
// CON10ER, the gateway) can join it.
var ErrNotAttachable = errors.New("overlay network is not attachable")

// StackLabel is the label docker stack deploy puts on the services of a stack.
const StackLabel = "com.docker.stack.namespace"

// SwarmServiceName returns the name of a swarm service: <stack>_<service>
// for a service of a stack (unless service already carries the prefix),
// else the service name as it is.
func SwarmServiceName(stack, service string) string {
	if stack == "" || strings.HasPrefix(service, stack+"_") {
		return service
	}
	return stack + "_" + service
}

// SwarmNetwork is an overlay network of a swarm service.
type SwarmNetwork struct {
	ID         string
	Name       string
	Attachable bool
	Ingress    bool
	Subnets    []netip.Prefix
}

// ServiceNetworks returns the overlay networks a swarm service is attached
// to (without the routing mesh "ingress"), its stack first by name.
func ServiceNetworks(ctx context.Context, c *client.Client, stack, service string) ([]SwarmNetwork, error) {
	name := SwarmServiceName(stack, service)
	if !nameRE.MatchString(name) {
		return nil, errors.New("invalid service name")
	}
	svc, err := c.ServiceInspect(ctx, name, client.ServiceInspectOptions{})
	if err != nil {
		return nil, fmt.Errorf("service %s: %w", name, err)
	}
	var ids []string
	for _, n := range svc.Service.Spec.TaskTemplate.Networks {
		ids = append(ids, n.Target)
	}
	for _, v := range svc.Service.Endpoint.VirtualIPs {
		ids = append(ids, v.NetworkID)
	}
	var out []SwarmNetwork
	seen := map[string]bool{}
	for _, id := range ids {
		nw, err := c.NetworkInspect(ctx, id, client.NetworkInspectOptions{})
		if err != nil {
			if cerrdefs.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		n := nw.Network
		if seen[n.ID] || n.Ingress || n.Driver != "overlay" {
			continue
		}
		seen[n.ID] = true
		sn := SwarmNetwork{ID: n.ID, Name: n.Name, Attachable: n.Attachable, Ingress: n.Ingress}
		for _, cfg := range n.IPAM.Config {
			if cfg.Subnet.IsValid() {
				sn.Subnets = append(sn.Subnets, cfg.Subnet)
			}
		}
		out = append(out, sn)
	}
	// The default network of the stack first, then attachable ones, by name.
	rank := func(n SwarmNetwork) int {
		switch {
		case n.Name == stack+"_default" && n.Attachable:
			return 0
		case n.Attachable:
			return 1
		}
		return 2
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && (rank(out[j]) < rank(out[j-1]) || rank(out[j]) == rank(out[j-1]) && out[j].Name < out[j-1].Name); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

// PickSwarmNetwork chooses the network a route reaches a service in: the
// first attachable one. Without one it returns the first network and
// ErrNotAttachable.
func PickSwarmNetwork(nets []SwarmNetwork) (SwarmNetwork, error) {
	if len(nets) == 0 {
		return SwarmNetwork{}, errors.New("the service is in no overlay network")
	}
	for _, n := range nets {
		if n.Attachable {
			return n, nil
		}
	}
	return nets[0], fmt.Errorf("%w: %s", ErrNotAttachable, nets[0].Name)
}

// ResolveSwarmTask finds a running task of a swarm service in an overlay
// network and returns its address there, checked by the host guard. It
// dials the task, not the virtual IP of the service, so that it also works
// where the kernel lacks IPVS; with several tasks one is picked at random.
func ResolveSwarmTask(ctx context.Context, c *client.Client, stack, service, network string) (netip.Addr, error) {
	name := SwarmServiceName(stack, service)
	if !nameRE.MatchString(name) || !nameRE.MatchString(network) || stack != "" && !nameRE.MatchString(stack) {
		return netip.Addr{}, errors.New("invalid target name")
	}
	nw, err := c.NetworkInspect(ctx, network, client.NetworkInspectOptions{})
	if err != nil {
		return netip.Addr{}, fmt.Errorf("network %s: %w", network, err)
	}
	if nw.Network.Driver != "overlay" || nw.Network.Ingress {
		return netip.Addr{}, fmt.Errorf("%w: network %s is no overlay network of a stack", ErrTargetBlocked, network)
	}
	if !nw.Network.Attachable {
		return netip.Addr{}, fmt.Errorf("%w: %s", ErrNotAttachable, network)
	}
	var subnets []netip.Prefix
	for _, cfg := range nw.Network.IPAM.Config {
		if cfg.Subnet.IsValid() {
			subnets = append(subnets, cfg.Subnet)
		}
	}
	f := client.Filters{}.Add("service", name).Add("desired-state", "running")
	tasks, err := c.TaskList(ctx, client.TaskListOptions{Filters: f})
	if err != nil {
		return netip.Addr{}, err
	}
	addrs := taskAddrs(tasks.Items, nw.Network.ID, subnets)
	if len(addrs) == 0 {
		return netip.Addr{}, fmt.Errorf("no running task of %s in %s", name, network)
	}
	return addrs[rand.IntN(len(addrs))], nil //nolint:gosec // load spreading, not security
}

func taskAddrs(tasks []swarm.Task, networkID string, subnets []netip.Prefix) []netip.Addr {
	var out []netip.Addr
	for _, t := range tasks {
		if t.Status.State != swarm.TaskStateRunning {
			continue
		}
		for _, na := range t.NetworksAttachments {
			if na.Network.ID != networkID {
				continue
			}
			for _, a := range na.Addresses {
				if ip := a.Addr().Unmap(); CheckTarget(ip, subnets) == nil {
					out = append(out, ip)
					break
				}
			}
		}
	}
	return out
}

// JoinNetwork connects a container (the agent or CON10ER itself) to a
// network unless it is in it already.
func JoinNetwork(ctx context.Context, c *client.Client, containerID, network string) error {
	res, err := c.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if err != nil {
		return err
	}
	if ns := res.Container.NetworkSettings; ns != nil {
		if _, ok := ns.Networks[network]; ok {
			return nil
		}
		if _, ok := ns.Networks["host"]; ok {
			return errors.New("the container runs in the host network and cannot join " + network)
		}
	}
	_, err = c.NetworkConnect(ctx, network, client.NetworkConnectOptions{Container: containerID})
	if err != nil && (cerrdefs.IsConflict(err) || strings.Contains(err.Error(), "already exists")) {
		return nil
	}
	return err
}

// dnsLabel is a Kubernetes name (RFC 1123 label).
var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// KubeServiceHost returns the cluster DNS name of a Service:
// <service>.<namespace>.svc.
func KubeServiceHost(namespace, service string) (string, error) {
	if !dnsLabel.MatchString(namespace) || !dnsLabel.MatchString(service) {
		return "", errors.New("invalid service or namespace name")
	}
	return service + "." + namespace + ".svc", nil
}

// CheckClusterTarget is the host guard of the proxy in a Kubernetes
// cluster: the address a Service name resolves to must not be loopback,
// link-local, a metadata address, unspecified or multicast. Which pods it
// may reach at all is limited by the NetworkPolicy CON10ER writes.
func CheckClusterTarget(ip netip.Addr) error {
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
	return nil
}

// ResolveKubeService resolves <service>.<namespace>.svc through the
// cluster DNS and checks the address.
func ResolveKubeService(ctx context.Context, r *net.Resolver, namespace, service string) (netip.Addr, error) {
	host, err := KubeServiceHost(namespace, service)
	if err != nil {
		return netip.Addr{}, err
	}
	if r == nil {
		r = net.DefaultResolver
	}
	ips, err := r.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("%s: %w", host, err)
	}
	for _, ip := range ips {
		if CheckClusterTarget(ip) == nil {
			return ip.Unmap(), nil
		}
	}
	if len(ips) == 0 {
		return netip.Addr{}, fmt.Errorf("%s: no address", host)
	}
	return netip.Addr{}, CheckClusterTarget(ips[0])
}
