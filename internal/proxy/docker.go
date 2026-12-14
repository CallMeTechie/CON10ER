package proxy

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
)

// Names and labels of the managed proxy.
const (
	// DefaultImage is Traefik v3, pinned by the digest of its signed
	// multi-architecture index.
	DefaultImage = "traefik:v3.8.2@sha256:2726607832a1f9475c4b011547ccc27bba3d29bca70841696e46fd3f3cdaf267"

	ContainerName = "con10er-proxy"
	ServiceNameSw = "con10er-proxy"
	VolumeName    = "con10er-proxy-data"

	LabelRole    = "io.con10er.role"
	RoleProxy    = "proxy"
	LabelStatic  = "io.con10er.proxy.static"
	LabelVersion = "io.con10er.proxy.version"
)

// Spec describes the proxy of one host.
type Spec struct {
	Image  string
	Static StaticInput
	// Version is the CON10ER version that manages the proxy (label).
	Version string
	// Networks the proxy joins besides its default network.
	Networks []string
	// ExtraHosts such as host.docker.internal:host-gateway.
	ExtraHosts []string
	// Swarm runs the proxy as a service pinned to NodeID.
	Swarm  bool
	NodeID string
}

// Engine runs the proxy on one Docker Engine (Docker, Podman or a Swarm manager).
type Engine struct {
	C *client.Client
}

// Status is what the engine reports about the proxy.
type Status struct {
	// State: missing, created, running, restarting, exited, …
	State       string
	ContainerID string
	Image       string
	Version     string
	StaticHash  string
	Networks    []string
	StartedAt   time.Time
	// Replicas of the Swarm service (running/desired); 0/0 elsewhere.
	Running, Desired int
}

func isNotFound(err error) bool { return cerrdefs.IsNotFound(err) }

// Inspect returns the state of the proxy (State "missing" without one).
func (e Engine) Inspect(ctx context.Context, swarmMode bool) (Status, error) {
	if swarmMode {
		return e.inspectService(ctx)
	}
	res, err := e.C.ContainerInspect(ctx, ContainerName, client.ContainerInspectOptions{})
	if isNotFound(err) {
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
	}
	if ct.Config != nil {
		st.Image = ct.Config.Image
		st.Version = ct.Config.Labels[LabelVersion]
		st.StaticHash = ct.Config.Labels[LabelStatic]
	}
	if ct.NetworkSettings != nil {
		for n := range ct.NetworkSettings.Networks {
			st.Networks = append(st.Networks, n)
		}
		slices.Sort(st.Networks)
	}
	return st, nil
}

func (e Engine) inspectService(ctx context.Context) (Status, error) {
	res, err := e.C.ServiceInspect(ctx, ServiceNameSw, client.ServiceInspectOptions{})
	if isNotFound(err) {
		return Status{State: "missing"}, nil
	}
	if err != nil {
		return Status{}, err
	}
	sv := res.Service
	st := Status{State: "created", Desired: 1}
	if cs := sv.Spec.TaskTemplate.ContainerSpec; cs != nil {
		st.Image = cs.Image
	}
	st.Version = sv.Spec.Labels[LabelVersion]
	st.StaticHash = sv.Spec.Labels[LabelStatic]
	for _, n := range sv.Spec.TaskTemplate.Networks {
		st.Networks = append(st.Networks, n.Target)
	}
	if id, err := e.taskContainer(ctx); err == nil && id != "" {
		st.ContainerID, st.State, st.Running = id, "running", 1
	}
	return st, nil
}

// taskContainer finds the running container of the proxy service on the
// node this engine is.
func (e Engine) taskContainer(ctx context.Context) (string, error) {
	f := client.Filters{}.Add("label", "com.docker.swarm.service.name="+ServiceNameSw).Add("status", "running")
	res, err := e.C.ContainerList(ctx, client.ContainerListOptions{Filters: f})
	if err != nil {
		return "", err
	}
	if len(res.Items) == 0 {
		return "", nil
	}
	return res.Items[0].ID, nil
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

func portBindings(s StaticInput) (network.PortSet, network.PortMap) {
	exposed, bindings := network.PortSet{}, network.PortMap{}
	add := func(inside, outside int) {
		p, ok := network.PortFrom(uint16(inside), network.TCP) //nolint:gosec // G115: ports are validated (1–65535)
		if !ok {
			return
		}
		exposed[p] = struct{}{}
		bindings[p] = []network.PortBinding{{HostPort: strconv.Itoa(outside)}}
	}
	add(80, s.HTTPPort)
	add(443, s.HTTPSPort)
	for _, tp := range s.TCPPorts {
		add(tp, tp)
	}
	return exposed, bindings
}

// Apply creates or recreates the proxy when its static configuration
// changed, starts it and connects it to the networks. initial is written
// into the volume before the start (dynamic configuration and CA).
func (e Engine) Apply(ctx context.Context, sp Spec, initial []File) (Status, error) {
	if sp.Swarm {
		return e.applyService(ctx, sp, initial)
	}
	hash := sp.Static.Hash(sp.Image)
	if len(sp.ExtraHosts) > 0 {
		// Extra hosts are fixed at creation: a change needs a new container.
		sum := sha256.Sum256([]byte(hash + "\n" + strings.Join(sp.ExtraHosts, "\n")))
		hash = hex.EncodeToString(sum[:8])
	}
	cur, err := e.Inspect(ctx, false)
	if err != nil {
		return Status{}, err
	}
	if cur.State != "missing" && (cur.StaticHash != hash || cur.Image != sp.Image || cur.Version != sp.Version) {
		if _, err := e.C.ContainerRemove(ctx, ContainerName, client.ContainerRemoveOptions{Force: true}); err != nil && !isNotFound(err) {
			return Status{}, fmt.Errorf("alten Proxy entfernen: %w", err)
		}
		cur = Status{State: "missing"}
	}
	if cur.State == "missing" {
		if _, err := e.C.VolumeCreate(ctx, client.VolumeCreateOptions{Name: VolumeName,
			Labels: map[string]string{LabelRole: RoleProxy}}); err != nil {
			return Status{}, fmt.Errorf("volume anlegen: %w", err)
		}
		exposed, bindings := portBindings(sp.Static)
		cfg := &container.Config{Image: sp.Image, Cmd: sp.Static.Args(), Env: sp.Static.Env(), ExposedPorts: exposed,
			Labels: map[string]string{LabelRole: RoleProxy, LabelStatic: hash, LabelVersion: sp.Version}}
		hc := &container.HostConfig{PortBindings: bindings, ExtraHosts: sp.ExtraHosts,
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
			Mounts:        []mount.Mount{{Type: mount.TypeVolume, Source: VolumeName, Target: DataDir}},
			LogConfig:     container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "50m", "max-file": "5"}},
			SecurityOpt:   []string{"no-new-privileges:true"},
		}
		created, err := e.C.ContainerCreate(ctx, client.ContainerCreateOptions{Name: ContainerName, Config: cfg, HostConfig: hc})
		if err != nil {
			return Status{}, fmt.Errorf("proxy anlegen: %w", err)
		}
		if err := e.WriteFiles(ctx, created.ID, initial); err != nil {
			_, _ = e.C.ContainerRemove(context.WithoutCancel(ctx), created.ID, client.ContainerRemoveOptions{Force: true})
			return Status{}, err
		}
		cur.ContainerID = created.ID
	}
	if err := e.connect(ctx, cur.ContainerID, sp.Networks); err != nil {
		return Status{}, err
	}
	if cur.State != "running" {
		if _, err := e.C.ContainerStart(ctx, cur.ContainerID, client.ContainerStartOptions{}); err != nil {
			return Status{}, fmt.Errorf("proxy starten: %w", explainPort(err))
		}
	}
	return e.Inspect(ctx, false)
}

// explainPort turns "port is already allocated" into a plain message.
func explainPort(err error) error {
	msg := err.Error()
	if strings.Contains(msg, "address already in use") || strings.Contains(msg, "port is already allocated") {
		return fmt.Errorf("ein Port ist auf dem Host schon belegt (oft ein anderer Webserver auf 80/443): %w", err)
	}
	return err
}

// connect joins the networks the proxy is not in yet and leaves managed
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

func (e Engine) applyService(ctx context.Context, sp Spec, initial []File) (Status, error) {
	hash := sp.Static.Hash(sp.Image)
	one := uint64(1)
	spec := swarm.ServiceSpec{
		Annotations: swarm.Annotations{Name: ServiceNameSw,
			Labels: map[string]string{LabelRole: RoleProxy, LabelStatic: hash, LabelVersion: sp.Version}},
		Mode: swarm.ServiceMode{Replicated: &swarm.ReplicatedService{Replicas: &one}},
		TaskTemplate: swarm.TaskSpec{
			ContainerSpec: &swarm.ContainerSpec{Image: sp.Image, Args: sp.Static.Args(), Env: sp.Static.Env(),
				Labels: map[string]string{LabelRole: RoleProxy},
				Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: VolumeName, Target: DataDir}}},
			RestartPolicy: &swarm.RestartPolicy{Condition: swarm.RestartPolicyConditionAny},
		},
		EndpointSpec: &swarm.EndpointSpec{},
	}
	if sp.NodeID != "" {
		spec.TaskTemplate.Placement = &swarm.Placement{Constraints: []string{"node.id==" + sp.NodeID}}
	}
	for _, n := range sp.Networks {
		spec.TaskTemplate.Networks = append(spec.TaskTemplate.Networks, swarm.NetworkAttachmentConfig{Target: n})
	}
	add := func(inside, outside int) {
		in, out := uint32(inside), uint32(outside) //nolint:gosec // G115: ports are validated (1–65535)
		spec.EndpointSpec.Ports = append(spec.EndpointSpec.Ports, swarm.PortConfig{Protocol: network.TCP, TargetPort: in,
			PublishedPort: out, PublishMode: swarm.PortConfigPublishModeIngress})
	}
	add(80, sp.Static.HTTPPort)
	add(443, sp.Static.HTTPSPort)
	for _, p := range sp.Static.TCPPorts {
		add(p, p)
	}
	res, err := e.C.ServiceInspect(ctx, ServiceNameSw, client.ServiceInspectOptions{})
	switch {
	case isNotFound(err):
		if _, err := e.C.ServiceCreate(ctx, client.ServiceCreateOptions{Spec: spec}); err != nil {
			return Status{}, fmt.Errorf("proxy-Service anlegen: %w", err)
		}
	case err != nil:
		return Status{}, err
	default:
		old := res.Service.Spec
		same := old.Labels[LabelStatic] == hash && old.Labels[LabelVersion] == sp.Version &&
			slices.Equal(networkTargets(old.TaskTemplate.Networks), networkTargets(spec.TaskTemplate.Networks))
		if !same {
			if _, err := e.C.ServiceUpdate(ctx, res.Service.ID, client.ServiceUpdateOptions{Version: res.Service.Version, Spec: spec}); err != nil {
				return Status{}, fmt.Errorf("proxy-Service ändern: %w", err)
			}
		}
	}
	// Wait for the task on this node and write the files into it.
	deadline := time.Now().Add(90 * time.Second)
	for {
		id, err := e.taskContainer(ctx)
		if err != nil {
			return Status{}, err
		}
		if id != "" {
			if err := e.WriteFiles(ctx, id, initial); err != nil {
				return Status{}, err
			}
			break
		}
		if time.Now().After(deadline) {
			return Status{State: "created", Desired: 1}, errors.New("der Proxy-Task startet nicht (Image, Ports oder Platzierung prüfen)")
		}
		select {
		case <-ctx.Done():
			return Status{}, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return e.inspectService(ctx)
}

func networkTargets(n []swarm.NetworkAttachmentConfig) []string {
	out := make([]string, 0, len(n))
	for _, a := range n {
		out = append(out, a.Target)
	}
	slices.Sort(out)
	return out
}

// Remove deletes the proxy; with volume also its data (certificates).
func (e Engine) Remove(ctx context.Context, swarmMode, volume bool) error {
	if swarmMode {
		if _, err := e.C.ServiceRemove(ctx, ServiceNameSw, client.ServiceRemoveOptions{}); err != nil && !isNotFound(err) {
			return err
		}
	} else if _, err := e.C.ContainerRemove(ctx, ContainerName, client.ContainerRemoveOptions{Force: true}); err != nil && !isNotFound(err) {
		return err
	}
	if volume {
		// A Swarm task may still be shutting down; retry briefly.
		for i := 0; i < 10; i++ {
			_, err := e.C.VolumeRemove(ctx, VolumeName, client.VolumeRemoveOptions{Force: true})
			if err == nil || isNotFound(err) {
				return nil
			}
			time.Sleep(time.Second)
		}
	}
	return nil
}

// Restart restarts the proxy container (a Swarm task is restarted by
// forcing an update).
func (e Engine) Restart(ctx context.Context, swarmMode bool) error {
	if swarmMode {
		res, err := e.C.ServiceInspect(ctx, ServiceNameSw, client.ServiceInspectOptions{})
		if err != nil {
			return err
		}
		spec := res.Service.Spec
		spec.TaskTemplate.ForceUpdate++
		_, err = e.C.ServiceUpdate(ctx, res.Service.ID, client.ServiceUpdateOptions{Version: res.Service.Version, Spec: spec})
		return err
	}
	timeout := 10
	_, err := e.C.ContainerRestart(ctx, ContainerName, client.ContainerRestartOptions{Timeout: &timeout})
	return err
}

// File is a file written into the proxy volume (path relative to DataDir).
type File struct {
	Path string
	Data []byte
	Mode int64
}

// WriteFiles writes files into the data volume of a proxy container.
func (e Engine) WriteFiles(ctx context.Context, id string, files []File) error {
	if len(files) == 0 {
		return nil
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	dirs := map[string]bool{}
	now := time.Now()
	for _, f := range files {
		if i := strings.LastIndexByte(f.Path, '/'); i > 0 && !dirs[f.Path[:i]] {
			dirs[f.Path[:i]] = true
			if err := tw.WriteHeader(&tar.Header{Name: f.Path[:i] + "/", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: now}); err != nil {
				return err
			}
		}
		mode := f.Mode
		if mode == 0 {
			mode = 0o644
		}
		if err := tw.WriteHeader(&tar.Header{Name: f.Path, Typeflag: tar.TypeReg, Mode: mode, Size: int64(len(f.Data)), ModTime: now}); err != nil {
			return err
		}
		if _, err := tw.Write(f.Data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if _, err := e.C.CopyToContainer(ctx, id, client.CopyToContainerOptions{DestinationPath: DataDir, Content: &buf}); err != nil {
		return fmt.Errorf("dateien in den Proxy schreiben: %w", err)
	}
	return nil
}

// ErrNoFile is returned by ReadFile for missing files.
var ErrNoFile = errors.New("file not found")

// ReadFile reads one file from the proxy container (absolute path).
func (e Engine) ReadFile(ctx context.Context, id, path string) ([]byte, error) {
	res, err := e.C.CopyFromContainer(ctx, id, client.CopyFromContainerOptions{SourcePath: path})
	if err != nil {
		if isNotFound(err) {
			return nil, ErrNoFile
		}
		return nil, err
	}
	defer func() { _ = res.Content.Close() }()
	tr := tar.NewReader(res.Content)
	for {
		h, err := tr.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, ErrNoFile
			}
			return nil, err
		}
		if h.Typeflag == tar.TypeReg {
			return io.ReadAll(io.LimitReader(tr, 16<<20))
		}
	}
}

// Logs returns the container output since a point in time (both streams,
// demultiplexed).
func (e Engine) Logs(ctx context.Context, id string, since time.Time, tail int) ([]byte, error) {
	opts := client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true}
	if !since.IsZero() {
		opts.Since = strconv.FormatInt(since.Unix(), 10)
	}
	if tail > 0 {
		opts.Tail = strconv.Itoa(tail)
	}
	rc, err := e.C.ContainerLogs(ctx, id, opts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	var out bytes.Buffer
	lw := &limitWriter{w: &out, n: 32 << 20}
	if _, err := stdcopy.StdCopy(lw, lw, rc); err != nil && !errors.Is(err, errLimit) {
		return out.Bytes(), err
	}
	return out.Bytes(), nil
}

var errLimit = errors.New("log limit reached")

type limitWriter struct {
	w io.Writer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, errLimit
	}
	if len(p) > l.n {
		p = p[:l.n]
	}
	n, err := l.w.Write(p)
	l.n -= n
	return n, err
}

// Target is one route target resolved on the engine.
type Target struct {
	Addresses []string
	Networks  []string
}

// ResolveTargets finds the containers (or Swarm services) of the route
// targets: project and service by Compose labels (Docker, Podman) or stack
// namespace (Swarm). The proxy joins the networks returned.
func (e Engine) ResolveTargets(ctx context.Context, swarmMode bool, routes []Route) (map[string]Target, error) {
	out := map[string]Target{}
	if swarmMode {
		res, err := e.C.ServiceList(ctx, client.ServiceListOptions{})
		if err != nil {
			return nil, err
		}
		for _, r := range routes {
			if r.TargetKind != TargetService {
				continue
			}
			name := r.Project + "_" + r.Service
			for _, sv := range res.Items {
				if sv.Spec.Name != name {
					continue
				}
				t := Target{Addresses: []string{net.JoinHostPort(name, strconv.Itoa(r.Port))}}
				for _, n := range sv.Spec.TaskTemplate.Networks {
					t.Networks = append(t.Networks, n.Target)
				}
				out[r.ID] = t
			}
		}
		return out, nil
	}
	f := client.Filters{}.Add("label", "com.docker.compose.project")
	res, err := e.C.ContainerList(ctx, client.ContainerListOptions{Filters: f})
	if err != nil {
		return nil, err
	}
	for _, r := range routes {
		if r.TargetKind != TargetService {
			continue
		}
		var t Target
		for _, ct := range res.Items {
			if ct.Labels["com.docker.compose.project"] != r.Project || ct.Labels["com.docker.compose.service"] != r.Service {
				continue
			}
			if ct.NetworkSettings == nil {
				continue
			}
			addr, nw := pickNetwork(ct)
			if addr == "" {
				continue
			}
			t.Addresses = append(t.Addresses, net.JoinHostPort(addr, strconv.Itoa(r.Port)))
			if !slices.Contains(t.Networks, nw) {
				t.Networks = append(t.Networks, nw)
			}
		}
		slices.Sort(t.Addresses)
		out[r.ID] = t
	}
	return out, nil
}

// pickNetwork chooses how the proxy reaches a container: by name on a
// user-defined network (Docker DNS), else by IP on the default bridge.
func pickNetwork(ct container.Summary) (addr, nw string) {
	names := make([]string, 0, len(ct.NetworkSettings.Networks))
	for n := range ct.NetworkSettings.Networks {
		names = append(names, n)
	}
	slices.Sort(names)
	// Prefer the project's default network, then any user-defined one.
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
	name := ""
	if len(ct.Names) > 0 {
		name = strings.TrimPrefix(ct.Names[0], "/")
	}
	for _, n := range names {
		if n == "host" || n == "none" || n == "bridge" || n == "podman" {
			continue
		}
		return name, n
	}
	for _, n := range names {
		if ep := ct.NetworkSettings.Networks[n]; (n == "bridge" || n == "podman") && ep != nil && ep.IPAddress.IsValid() {
			return ep.IPAddress.String(), n
		}
	}
	return "", ""
}
