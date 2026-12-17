package gatecontrol

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/edgeproxy"
	"github.com/callmetechie/con10er/internal/routes"
)

// Names and labels of the managed gateway container.
const (
	// DefaultImage is the container gateway CON10ER is tested with,
	// pinned by tag and digest (multi-arch index of release 1.61.1).
	// CON10ER_GATEWAY_IMAGE overrides it.
	DefaultImage = "ghcr.io/callmetechie/gatecontrol-gateway-container:1.61.1@sha256:8fe1d93b012dc19406a667520a71c318bcee0cfefb2cec3d891ab36c4c35758c"

	ContainerName = "con10er-gateway"
	VolumeName    = "con10er-gateway-config"
	// LocalNetwork is the network of mode local: GateControl on the same
	// machine reaches the gateway at its address in this network.
	LocalNetwork = "con10er-gc"
	// ConfigDir is the volume inside the container; EnvFile is written there.
	ConfigDir = "/config"
	EnvFile   = "gateway.env"

	// DefaultDirectPort is the mTLS port of mode direct.
	DefaultDirectPort = 8443
	// APIPort is the management API of the gateway inside the container.
	APIPort = 9876

	LabelRole    = "io.con10er.role"
	RoleGateway  = "gateway"
	LabelSpec    = "io.con10er.gateway.spec"
	LabelMode    = "io.con10er.gateway.mode"
	LabelVersion = "io.con10er.gateway.version"
)

// Spec describes the gateway container of one host.
type Spec struct {
	Image string
	// Mode is tunnel, direct or local.
	Mode string
	// DirectPort is published on the host in mode direct.
	DirectPort int
	// Networks the gateway joins besides its default network (project
	// networks, the network of the CON10ER container).
	Networks []string
	// ExtraHosts such as host.docker.internal:host-gateway.
	ExtraHosts []string
	// Version is the CON10ER version that manages the gateway (label).
	Version string
	// EnvGeneration changes whenever a new gateway.env was issued; a change
	// recreates the container (it is not the content of the file).
	EnvGeneration string
	// Cmd replaces the command of the image (tests with a placeholder image).
	Cmd []string
	// Env adds environment variables (tests, e.g. NODE_ENV=test); never
	// the content of gateway.env.
	Env []string
}

// hash identifies everything fixed at creation of the container.
func (s Spec) hash() string {
	parts := []string{s.Image, s.Mode, strconv.Itoa(s.DirectPort), s.Version, s.EnvGeneration, strings.Join(s.ExtraHosts, ","),
		strings.Join(s.Cmd, "\x00"), strings.Join(s.Env, "\x00")}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:8])
}

// Engine runs the gateway on one Docker Engine (local socket, agent or TCP).
type Engine struct {
	C *client.Client
	// Container and Volume replace ContainerName and VolumeName (tests).
	Container, Volume string
}

func (e Engine) container() string {
	if e.Container != "" {
		return e.Container
	}
	return ContainerName
}

func (e Engine) volume() string {
	if e.Volume != "" {
		return e.Volume
	}
	return VolumeName
}

// Status is what the engine reports about the gateway container.
type Status struct {
	// State: missing, created, running, restarting, exited, …
	State       string
	ContainerID string
	Image       string
	Mode        string
	SpecHash    string
	Health      string
	Networks    []string
	StartedAt   time.Time
}

// Inspect returns the state of the gateway container (State "missing" without one).
func (e Engine) Inspect(ctx context.Context) (Status, error) {
	res, err := e.C.ContainerInspect(ctx, e.container(), client.ContainerInspectOptions{})
	if cerrdefs.IsNotFound(err) {
		return Status{State: "missing"}, nil
	}
	if err != nil {
		return Status{}, err
	}
	ct := res.Container
	st := Status{ContainerID: ct.ID}
	if ct.State != nil {
		st.State = string(ct.State.Status)
		if t, err := time.Parse(time.RFC3339Nano, ct.State.StartedAt); err == nil {
			st.StartedAt = t
		}
		if ct.State.Health != nil {
			st.Health = string(ct.State.Health.Status)
		}
	}
	if ct.Config != nil {
		st.Image = ct.Config.Image
		st.SpecHash = ct.Config.Labels[LabelSpec]
		st.Mode = ct.Config.Labels[LabelMode]
	}
	if ct.NetworkSettings != nil {
		for n := range ct.NetworkSettings.Networks {
			st.Networks = append(st.Networks, n)
		}
		slices.Sort(st.Networks)
	}
	return st, nil
}

// EnsureImage pulls the image unless it is present.
func (e Engine) EnsureImage(ctx context.Context, image, auth string) error {
	if _, err := e.C.ImageInspect(ctx, image); err == nil {
		return nil
	}
	rc, err := e.C.ImagePull(ctx, image, client.ImagePullOptions{RegistryAuth: auth})
	if err != nil {
		return fmt.Errorf("image %s laden: %w", image, err)
	}
	defer func() { _ = rc.Close() }()
	if err := rc.Wait(ctx); err != nil {
		return fmt.Errorf("image %s laden: %w", image, err)
	}
	return nil
}

// EnsureLocalNetwork creates the network of mode local unless it exists.
func (e Engine) EnsureLocalNetwork(ctx context.Context) error {
	if _, err := e.C.NetworkInspect(ctx, LocalNetwork, client.NetworkInspectOptions{}); err == nil {
		return nil
	}
	_, err := e.C.NetworkCreate(ctx, LocalNetwork, client.NetworkCreateOptions{Driver: "bridge",
		Labels: map[string]string{LabelRole: RoleGateway}})
	if err != nil && !cerrdefs.IsConflict(err) && !strings.Contains(err.Error(), "already exists") {
		return fmt.Errorf("netz %s anlegen: %w", LocalNetwork, err)
	}
	return nil
}

// containerConfig returns the configuration of the gateway container with
// the least rights its mode needs (contract §7): read-only root file
// system, all capabilities dropped (tunnel: NET_ADMIN and /dev/net/tun for
// wireguard-go, SETUID/SETGID to drop root after wg), no Docker socket,
// no host network; mode direct publishes only its mTLS port.
func containerConfig(sp Spec, hash, volume string) (*container.Config, *container.HostConfig) {
	labels := map[string]string{LabelRole: RoleGateway, LabelSpec: hash, LabelMode: sp.Mode, LabelVersion: sp.Version}
	cfg := &container.Config{Image: sp.Image, Labels: labels, Cmd: sp.Cmd, Env: sp.Env,
		Healthcheck: &container.HealthConfig{Test: []string{"CMD", "wget", "-q", "-O", "/dev/null",
			"http://127.0.0.1:" + strconv.Itoa(APIPort) + "/api/status"}, Interval: 30 * time.Second, Timeout: 5 * time.Second,
			StartPeriod: 30 * time.Second, Retries: 3}}
	hc := &container.HostConfig{
		ExtraHosts:     sp.ExtraHosts,
		RestartPolicy:  container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
		Mounts:         []mount.Mount{{Type: mount.TypeVolume, Source: volume, Target: ConfigDir}},
		LogConfig:      container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "20m", "max-file": "3"}},
		SecurityOpt:    []string{"no-new-privileges:true"},
		ReadonlyRootfs: true,
		// /run holds the WireGuard configuration of mode tunnel.
		Tmpfs:   map[string]string{"/tmp": "rw,noexec,nosuid,size=16m", "/run": "rw,noexec,nosuid,size=4m"},
		CapDrop: []string{"ALL"},
	}
	switch sp.Mode {
	case ModeTunnel:
		// The image runs as node (UID 1000). WireGuard needs root inside the
		// container, with NET_ADMIN as the only capability; gateway.env is
		// owned by UID 0 in this mode (EnvFileOwner).
		cfg.User = "0:0"
		hc.CapAdd = []string{"NET_ADMIN"}
		hc.Devices = []container.DeviceMapping{{PathOnHost: "/dev/net/tun", PathInContainer: "/dev/net/tun", CgroupPermissions: "rwm"}}
	case ModeDirect:
		if p, ok := network.PortFrom(uint16(sp.DirectPort), network.TCP); ok { //nolint:gosec // G115: the port is validated (1–65535)
			cfg.ExposedPorts = network.PortSet{p: struct{}{}}
			hc.PortBindings = network.PortMap{p: []network.PortBinding{{HostPort: strconv.Itoa(sp.DirectPort)}}}
		}
	}
	return cfg, hc
}

// Apply creates the gateway container (again when its spec changed),
// writes gateway.env into its volume before the start, starts it and
// connects it to the networks.
func (e Engine) Apply(ctx context.Context, sp Spec, envFile []byte) (Status, error) {
	hash := sp.hash()
	cur, err := e.Inspect(ctx)
	if err != nil {
		return Status{}, err
	}
	if cur.State != "missing" && (cur.SpecHash != hash || cur.Image != sp.Image) {
		if _, err := e.C.ContainerRemove(ctx, e.container(), client.ContainerRemoveOptions{Force: true}); err != nil && !cerrdefs.IsNotFound(err) {
			return Status{}, fmt.Errorf("altes Gateway entfernen: %w", err)
		}
		cur = Status{State: "missing"}
	}
	want := slices.Clone(sp.Networks)
	if sp.Mode == ModeLocal {
		if err := e.EnsureLocalNetwork(ctx); err != nil {
			return Status{}, err
		}
		want = append(want, LocalNetwork)
	}
	if cur.State == "missing" {
		if _, err := e.C.VolumeCreate(ctx, client.VolumeCreateOptions{Name: e.volume(),
			Labels: map[string]string{LabelRole: RoleGateway}}); err != nil {
			return Status{}, fmt.Errorf("volume anlegen: %w", err)
		}
		cfg, hc := containerConfig(sp, hash, e.volume())
		created, err := e.C.ContainerCreate(ctx, client.ContainerCreateOptions{Name: e.container(), Config: cfg, HostConfig: hc})
		if err != nil {
			return Status{}, fmt.Errorf("gateway anlegen: %w", err)
		}
		if err := e.WriteEnv(ctx, created.ID, EnvFileOwner(sp.Mode), envFile); err != nil {
			_, _ = e.C.ContainerRemove(context.WithoutCancel(ctx), created.ID, client.ContainerRemoveOptions{Force: true})
			return Status{}, err
		}
		cur.ContainerID = created.ID
	}
	if err := e.connect(ctx, cur.ContainerID, want); err != nil {
		return Status{}, err
	}
	if cur.State != "running" {
		if _, err := e.C.ContainerStart(ctx, cur.ContainerID, client.ContainerStartOptions{}); err != nil {
			return Status{}, fmt.Errorf("gateway starten: %w", explainPort(err))
		}
	}
	return e.Inspect(ctx)
}

// explainPort turns "port is already allocated" into a plain message.
func explainPort(err error) error {
	msg := err.Error()
	if strings.Contains(msg, "address already in use") || strings.Contains(msg, "port is already allocated") {
		return fmt.Errorf("der mTLS-Port ist auf dem Host schon belegt: %w", err)
	}
	return err
}

// connect joins the networks the gateway is not in yet and leaves managed
// networks that are no longer needed (the default network stays).
func (e Engine) connect(ctx context.Context, id string, want []string) error {
	res, err := e.C.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return err
	}
	have := map[string]bool{}
	if res.Container.NetworkSettings != nil {
		for n := range res.Container.NetworkSettings.Networks {
			have[n] = true
		}
	}
	for _, n := range want {
		if have[n] {
			continue
		}
		if _, err := e.C.NetworkConnect(ctx, n, client.NetworkConnectOptions{Container: id}); err != nil && !cerrdefs.IsConflict(err) &&
			!strings.Contains(err.Error(), "already exists") {
			return fmt.Errorf("netz %s verbinden: %w", n, err)
		}
	}
	for n := range have {
		if slices.Contains(want, n) || n == "bridge" || n == "podman" {
			continue
		}
		_, _ = e.C.NetworkDisconnect(ctx, n, client.NetworkDisconnectOptions{Container: id})
	}
	return nil
}

// EnvFileOwner returns the owner of gateway.env in the volume per mode:
// root in mode tunnel (wg runs as root before dropping its rights), the
// image's user node (1000) otherwise. /config in the image belongs to
// node:root with 0770.
func EnvFileOwner(mode string) int {
	if mode == ModeTunnel {
		return 0
	}
	return 1000
}

// WriteEnv writes gateway.env (0600, owner uid) into the volume of a
// (created) gateway container through the archive API: never as an
// environment variable, so it shows up neither in docker inspect nor in
// the process list.
func (e Engine) WriteEnv(ctx context.Context, id string, uid int, data []byte) error {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: EnvFile, Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(data)), Uid: uid, Gid: 0,
		ModTime: time.Now()}); err != nil {
		return err
	}
	if _, err := tw.Write(data); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if _, err := e.C.CopyToContainer(ctx, id, client.CopyToContainerOptions{DestinationPath: ConfigDir, Content: &buf}); err != nil {
		return fmt.Errorf("gateway.env schreiben: %w", err)
	}
	return nil
}

// Remove deletes the gateway container; with volume also its
// configuration (gateway.env, key, certificate).
func (e Engine) Remove(ctx context.Context, volume bool) error {
	if _, err := e.C.ContainerRemove(ctx, e.container(), client.ContainerRemoveOptions{Force: true}); err != nil && !cerrdefs.IsNotFound(err) {
		return err
	}
	if volume {
		if _, err := e.C.VolumeRemove(ctx, e.volume(), client.VolumeRemoveOptions{Force: true}); err != nil && !cerrdefs.IsNotFound(err) {
			return err
		}
	}
	return nil
}

// RemoveLocalNetwork deletes the network of mode local when it is unused.
func (e Engine) RemoveLocalNetwork(ctx context.Context) {
	_, _ = e.C.NetworkRemove(ctx, LocalNetwork, client.NetworkRemoveOptions{})
}

// ResolvedTarget is where the gateway reaches the target of a route.
type ResolvedTarget struct {
	// Host is the Docker DNS name (container name) or an address.
	Host string
	// Networks the gateway must join to reach it.
	Networks []string
}

// TargetResolver finds the targets of routes on one engine. It is a
// variable so that the naming can be swapped without touching the callers.
type TargetResolver func(ctx context.Context, c *client.Client, rs []routes.Route) (map[string]ResolvedTarget, error)

// ResolveTargets is the resolver in use; the default finds the containers
// of project and service by their Compose labels and addresses them as
// <service>.<network> on a user-defined network: Docker DNS resolves that
// unambiguously even when several projects share a service name (container
// names have no dot, so it cannot clash with one).
var ResolveTargets TargetResolver = ResolveContainerTargets

// ResolveContainerTargets is the default TargetResolver.
func ResolveContainerTargets(ctx context.Context, c *client.Client, rs []routes.Route) (map[string]ResolvedTarget, error) {
	out := map[string]ResolvedTarget{}
	f := client.Filters{}.Add("label", "com.docker.compose.project")
	res, err := c.ContainerList(ctx, client.ContainerListOptions{Filters: f})
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		if r.TargetKind != routes.TargetService {
			continue
		}
		var hosts []ResolvedTarget
		for _, ct := range res.Items {
			if ct.Labels["com.docker.compose.project"] != r.Project || ct.Labels["com.docker.compose.service"] != r.Service ||
				ct.NetworkSettings == nil {
				continue
			}
			if addr, nw := pickNetwork(ct); addr != "" {
				hosts = append(hosts, ResolvedTarget{Host: addr, Networks: []string{nw}})
			}
		}
		if len(hosts) == 0 {
			continue
		}
		// Several replicas share the alias; the first network by name wins.
		slices.SortFunc(hosts, func(a, b ResolvedTarget) int { return strings.Compare(a.Host, b.Host) })
		out[r.ID] = hosts[0]
	}
	return out, nil
}

// FallbackHost is the name of a service in the default network of its
// project; it is used while the container is not there (stack stopped),
// so that the route stays in GateControl.
func FallbackHost(project, service string) string { return service + "." + project + "_default" }

// pickNetwork chooses how the gateway reaches a container: as
// <service>.<network> on a user-defined network (Docker DNS), else by IP on
// the default bridge.
func pickNetwork(ct container.Summary) (addr, nw string) {
	names := make([]string, 0, len(ct.NetworkSettings.Networks))
	for n := range ct.NetworkSettings.Networks {
		names = append(names, n)
	}
	slices.Sort(names)
	project := ct.Labels["com.docker.compose.project"]
	slices.SortStableFunc(names, func(a, b string) int {
		ra, rb := a == project+"_default", b == project+"_default"
		switch {
		case ra && !rb:
			return -1
		case rb && !ra:
			return 1
		}
		return 0
	})
	service := ct.Labels["com.docker.compose.service"]
	for _, n := range names {
		if n == "host" || n == "none" || n == "bridge" || n == "podman" || n == LocalNetwork {
			continue
		}
		return service + "." + n, n
	}
	for _, n := range names {
		if ep := ct.NetworkSettings.Networks[n]; (n == "bridge" || n == "podman") && ep != nil && ep.IPAddress.IsValid() {
			return ep.IPAddress.String(), n
		}
	}
	return "", ""
}

// SplitHostPort splits host:port of an upstream address.
func SplitHostPort(addr string) (Target, bool) {
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		return Target{}, false
	}
	port, err := strconv.Atoi(p)
	if err != nil || port < 1 || port > 65535 || h == "" {
		return Target{}, false
	}
	return Target{Host: h, Port: port}, true
}

// SwarmProblem says why a route to a swarm service has no target.
type SwarmProblem struct {
	// Network is set when the network of the service is not attachable.
	Network string
	Message string
}

// ResolveSwarmTargets finds the targets of routes to the services of a
// swarm (M31): <stack>_<service>.<network> in an attachable overlay network
// of the service, which the gateway (a container on the manager) joins.
// Routes whose service has no attachable network get a problem.
func ResolveSwarmTargets(ctx context.Context, c *client.Client, rs []routes.Route) (map[string]ResolvedTarget, map[string]SwarmProblem) {
	out, problems := map[string]ResolvedTarget{}, map[string]SwarmProblem{}
	for _, r := range rs {
		if r.TargetKind != routes.TargetService {
			continue
		}
		nets, err := edgeproxy.ServiceNetworks(ctx, c, r.Project, r.Service)
		if err != nil {
			problems[r.ID] = SwarmProblem{Message: "Dienst " + edgeproxy.SwarmServiceName(r.Project, r.Service) + " nicht gefunden"}
			continue
		}
		n, err := edgeproxy.PickSwarmNetwork(nets)
		if err != nil {
			p := SwarmProblem{Message: "Der Dienst liegt in keinem Overlay-Netz"}
			if errors.Is(err, edgeproxy.ErrNotAttachable) {
				p = SwarmProblem{Network: n.Name, Message: "Das Overlay-Netz " + n.Name + " ist nicht attachable; Routen dorthin bleiben aus"}
			}
			problems[r.ID] = p
			continue
		}
		out[r.ID] = ResolvedTarget{Host: edgeproxy.SwarmServiceName(r.Project, r.Service) + "." + n.Name, Networks: []string{n.Name}}
	}
	return out, problems
}
