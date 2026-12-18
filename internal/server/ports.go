package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/appcatalog"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/files"
	"github.com/callmetechie/con10er/internal/portcheck"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/runtimes"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/tlsserve"
)

// Port check (0.6.2): before an app is installed and when a stack is
// planned, CON10ER checks per host and protocol whether the host ports are
// free. See internal/portcheck for how; this file connects it to the hosts,
// the rights of the caller and CON10ER's own ports.

// PortProbeOptions configure the port check.
type PortProbeOptions struct {
	// Disabled switches the probe container off (CON10ER_PORT_PROBE=off):
	// ports no container holds are reported as unknown.
	Disabled bool
}

// portProbeLabel marks the probe containers (value of files.HelperLabel).
const portProbeLabel = "portprobe"

// portState serialises the probes per host: two probes publishing the same
// port at once would report each other.
type portState struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
	// cache keeps results for a few seconds: the install form checks again
	// whenever any field changes, not only the ports.
	cache map[string]cachedPorts
}

type cachedPorts struct {
	at  time.Time
	res portcheck.Result
}

// portCacheTTL is how long a result of a host is reused.
const portCacheTTL = 5 * time.Second

func (s *portState) cached(key string) (portcheck.Result, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cache[key]
	if !ok || time.Since(c.at) > portCacheTTL {
		return portcheck.Result{}, false
	}
	return c.res, true
}

func (s *portState) store(key string, res portcheck.Result) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache == nil {
		s.cache = map[string]cachedPorts{}
	}
	for k, c := range s.cache {
		if time.Since(c.at) > portCacheTTL {
			delete(s.cache, k)
		}
	}
	s.cache[key] = cachedPorts{at: time.Now(), res: res}
}

func (s *portState) lock(envID string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locks == nil {
		s.locks = map[string]*sync.Mutex{}
	}
	if s.locks[envID] == nil {
		s.locks[envID] = &sync.Mutex{}
	}
	return s.locks[envID]
}

// dockerPorts is portcheck.Engine for one host.
type dockerPorts struct {
	h     *handlers
	c     *client.Client
	envID string
}

func (d dockerPorts) Containers(ctx context.Context) ([]portcheck.Container, error) {
	res, err := d.c.ContainerList(ctx, client.ContainerListOptions{})
	if err != nil {
		return nil, fmt.Errorf("docker: Container nicht lesbar: %s", cleanDockerMessage(err))
	}
	var out []portcheck.Container
	for _, it := range res.Items {
		if it.Labels[files.HelperLabel] == portProbeLabel {
			continue
		}
		c := portcheck.Container{ID: it.ID, Project: it.Labels[docker.ComposeProjectLabel], Role: it.Labels[docker.ProtectedLabel]}
		if len(it.Names) > 0 {
			c.Name = strings.TrimPrefix(it.Names[0], "/")
		}
		for _, p := range it.Ports {
			if p.PublicPort == 0 {
				continue
			}
			ip := ""
			if p.IP.IsValid() {
				ip = p.IP.String()
			}
			c.Ports = append(c.Ports, portcheck.Published{HostIP: ip, Port: int(p.PublicPort), Protocol: strings.ToLower(p.Type)})
		}
		if len(c.Ports) > 0 {
			out = append(out, c)
		}
	}
	return out, nil
}

// Probe creates a container from the helper image of the file browser that
// publishes exactly the given ports and starts it: Docker binds the ports
// on the host before the process runs ("true", which ends at once). The
// container is removed in any case.
func (d dockerPorts) Probe(ctx context.Context, bs []portcheck.Binding) error {
	if err := d.h.ensureHelperImage(ctx, d.envID, d.c); err != nil {
		return fmt.Errorf("probe: Prüf-Container fehlt: %s", errMessage(err))
	}
	d.removeStale(ctx)
	exposed := network.PortSet{}
	bindings := network.PortMap{}
	for _, b := range bs {
		p, ok := network.PortFrom(uint16(b.Port), network.IPProtocol(b.Protocol)) //nolint:gosec // G115: 1..65535 checked by portcheck
		if !ok {
			continue
		}
		exposed[p] = struct{}{}
		pb := network.PortBinding{HostPort: strconv.Itoa(b.Port)}
		if b.HostIP != "" {
			if ip, err := netip.ParseAddr(b.HostIP); err == nil {
				pb.HostIP = ip
			}
		}
		bindings[p] = append(bindings[p], pb)
	}
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix)
	res, err := d.c.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: "con10er-portprobe-" + hex.EncodeToString(suffix),
		Config: &container.Config{
			Image:        d.h.opts.Files.HelperImage,
			Cmd:          []string{"true"},
			User:         "65534:65534",
			ExposedPorts: exposed,
			Labels:       map[string]string{files.HelperLabel: portProbeLabel},
		},
		HostConfig: &container.HostConfig{
			PortBindings:   bindings,
			ReadonlyRootfs: true,
			CapDrop:        []string{"ALL"},
			SecurityOpt:    []string{"no-new-privileges"},
		},
	})
	if err != nil {
		return fmt.Errorf("probe: Prüf-Container nicht angelegt: %s", cleanDockerMessage(err))
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, _ = d.c.ContainerRemove(rctx, res.ID, client.ContainerRemoveOptions{Force: true})
	}()
	if _, err := d.c.ContainerStart(ctx, res.ID, client.ContainerStartOptions{}); err != nil {
		return err
	}
	return nil
}

// removeStale removes probe containers left behind (e.g. by a restart of
// the server during a probe).
func (d dockerPorts) removeStale(ctx context.Context) {
	res, err := d.c.ContainerList(ctx, client.ContainerListOptions{All: true,
		Filters: make(client.Filters).Add("label", files.HelperLabel+"="+portProbeLabel)})
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-5 * time.Minute).Unix()
	for _, it := range res.Items {
		if it.Created < cutoff {
			_, _ = d.c.ContainerRemove(ctx, it.ID, client.ContainerRemoveOptions{Force: true})
		}
	}
}

// con10erPorts are the ports CON10ER itself listens on when env is the
// machine of the server (this server and further sockets on it).
func (h *handlers) con10erPorts(ctx context.Context, env store.Environment) []portcheck.Reserved {
	if env.Kind != store.EnvironmentLocal && env.Kind != store.EnvironmentSocket {
		return nil
	}
	var out []portcheck.Reserved
	add := func(port int, what string, protos ...string) {
		if port <= 0 {
			return
		}
		for _, p := range protos {
			out = append(out, portcheck.Reserved{Port: port, Protocol: p, What: what})
		}
	}
	// Edge and DNS first: a port shared with the web interface is named
	// after the more specific part.
	if h.lastIngress() == IngressEdge && h.edge != nil && h.edge.srv != nil {
		hp, sp := h.edge.srv.Ports()
		add(hp, "edge", portcheck.TCP)
		add(sp, "edge", portcheck.TCP)
		if rows, err := h.opts.Store.ListProxyRoutes(store.Unscoped(ctx), ""); err == nil {
			for _, r := range rows {
				if r.Kind == routes.KindTCP {
					add(r.EntryPort, "route", portcheck.TCP)
				}
			}
		}
	}
	if h.dns != nil && h.dns.srv != nil && !h.opts.DNS.Disabled {
		if running, _, _ := h.dns.srv.Status(); running {
			add(portOf(h.opts.DNS.listen()), "dns", portcheck.TCP, portcheck.UDP)
		}
	}
	add(portOf(h.opts.Gateway.ListenAddr), "server", portcheck.TCP)
	if h.opts.TLS != nil {
		if s, err := h.opts.TLS.LoadSettings(ctx); err == nil && s.Mode != tlsserve.ModeOff {
			add(s.HTTPSPort, "tls", portcheck.TCP)
			add(s.HTTPPort, "tls", portcheck.TCP)
		}
	}
	return out
}

// checkPorts runs the port check on env. A host that cannot be checked
// yields unknown ports with the reason in Error, never an error.
func (h *handlers) checkPorts(ctx context.Context, env store.Environment, bs []portcheck.Binding, project string, suggest bool) api.PortCheck {
	o := portcheck.Options{Project: project, Reserved: h.con10erPorts(ctx, env), Probe: !h.opts.PortProbe.Disabled,
		ProbeState: portcheck.ProbeOff, Suggest: suggest}
	var res portcheck.Result
	rt := runtimes.Runtime(env.Runtime)
	switch {
	case len(bs) == 0:
		res = portcheck.Result{Probe: portcheck.ProbeNone, Containers: true}
	case rt != "" && rt != runtimes.Docker && rt != runtimes.Podman:
		res = portcheck.Check(ctx, nil, bs, o)
		res.Probe, res.Error = portcheck.ProbeUnsupported, "Die Portprüfung gibt es für Docker- und Podman-Hosts"
	default:
		c, _, err := h.engine(ctx, env.ID)
		if err != nil {
			res = portcheck.Check(ctx, nil, bs, o)
			res.Error = errMessage(err)
			break
		}
		key := fmt.Sprintf("%s|%s|%v|%v|%v", env.ID, project, o.Probe, suggest, bs)
		if r, ok := h.ports.cached(key); ok {
			res = r
			break
		}
		lk := h.ports.lock(env.ID)
		lk.Lock()
		cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		res = portcheck.Check(cctx, dockerPorts{h: h, c: c, envID: env.ID}, bs, o)
		cancel()
		lk.Unlock()
		if res.Error == "" {
			h.ports.store(key, res)
		}
	}
	return h.toAPIPortCheck(ctx, env, res)
}

func (h *handlers) toAPIPortCheck(ctx context.Context, env store.Environment, res portcheck.Result) api.PortCheck {
	out := api.PortCheck{Checked: res.Containers, Blocking: res.Blocking(), Probe: api.PortCheckProbe(res.Probe),
		Error: nonEmpty(res.Error), Ports: []api.PortCheckEntry{}}
	seeContainers := false
	if p, err := require(ctx, ""); err == nil {
		seeContainers = p.Grants.HasEnv(auth.PermContainerRead, env.ID)
	}
	var stacks []store.Stack
	if slices.ContainsFunc(res.Entries, func(e portcheck.Entry) bool { return e.Holder != nil && e.Holder.Container != nil }) {
		stacks, _ = h.opts.Store.ListStacks(ctx, env.ID)
	}
	for _, e := range res.Entries {
		pe := api.PortCheckEntry{Port: e.Port, Protocol: api.PortCheckEntryProtocol(e.Protocol), State: api.PortCheckEntryState(e.State),
			Hints: []api.PortCheckEntryHints{}, Param: nonEmpty(e.Param), Service: nonEmpty(e.Service), HostIp: nonEmpty(e.HostIP),
			Detail: nonEmpty(e.Detail)}
		if e.PortEnd > 0 {
			pe.PortEnd = ptr(e.PortEnd)
		}
		if e.Target > 0 {
			pe.Target = ptr(e.Target)
		}
		if e.Suggestion > 0 {
			pe.Suggestion = ptr(e.Suggestion)
		}
		for _, hint := range e.Hints {
			pe.Hints = append(pe.Hints, api.PortCheckEntryHints(hint))
		}
		if hd := e.Holder; hd != nil {
			ph := &api.PortHolder{Kind: api.PortHolderKind(hd.Kind), What: nonEmpty(hd.What)}
			if c := hd.Container; c != nil && hd.Kind == portcheck.HolderContainer {
				if seeContainers {
					ph.ContainerId, ph.ContainerName = ptr(c.ID), nonEmpty(c.Name)
				}
				if i := slices.IndexFunc(stacks, func(s store.Stack) bool { return c.Project != "" && s.Name == c.Project }); i >= 0 {
					ph.StackId, ph.StackName = ptr(stacks[i].ID), ptr(stacks[i].Name)
				}
			}
			pe.Holder = ph
		}
		out.Ports = append(out.Ports, pe)
	}
	return out
}

// composeBindings returns the published ports of a Compose project: from
// the normalized configuration when Compose is there, else read from the
// file. Unreadable entries are skipped (the validation reports them).
func (h *handlers) composeBindings(ctx context.Context, p compose.Project) []portcheck.Binding {
	if h.opts.Compose != nil {
		if svcs, err := h.opts.Compose.Services(ctx, p); err == nil {
			bs, _ := portcheck.FromConfig(svcs)
			return bs
		}
	}
	bs, _ := portcheck.FromCompose(p.Compose, p.Env)
	return bs
}

// tagParams marks the bindings of host port parameters of a template.
func tagParams(bs []portcheck.Binding, t *appcatalog.Template, values map[string]string) {
	for _, prm := range t.Parameters {
		if prm.Type != appcatalog.TypeHostPort {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(values[prm.Name]))
		if err != nil || n <= 0 {
			continue
		}
		for i := range bs {
			if bs[i].Param == "" && bs[i].Port == n && (prm.Service == "" || bs[i].Service == prm.Service) {
				bs[i].Param = prm.Name
			}
		}
	}
}

// portProblem describes a busy port for the problems of an installation.
func portProblem(e api.PortCheckEntry, host string) string {
	port := fmt.Sprintf("%d/%s", e.Port, e.Protocol)
	by := "etwas anderes"
	if e.Holder != nil {
		switch e.Holder.Kind {
		case api.PortHolderKindContainer:
			by = "einen anderen Container"
			if e.Holder.ContainerName != nil {
				by = "den Container " + *e.Holder.ContainerName
			}
		case api.PortHolderKindCon10er:
			by = "CON10ER"
			switch deref(e.Holder.What) {
			case "edge":
				by = "CON10ER Edge"
			case "dns":
				by = "den DNS-Server von CON10ER"
			}
		case api.PortHolderKindProcess:
			by = "ein Programm außerhalb von Docker"
		case api.PortHolderKindFile:
			return fmt.Sprintf("Port %s wird in dieser Installation zweimal veröffentlicht (auch beim Dienst %s)", port, deref(e.Holder.What))
		case api.PortHolderKindDenied:
			return fmt.Sprintf("Port %s darf auf %s nicht veröffentlicht werden (Ports unter 1024 bei rootless Docker/Podman)", port, host)
		}
	}
	msg := fmt.Sprintf("Port %s ist auf %s belegt durch %s", port, host, by)
	if e.Suggestion != nil {
		msg += fmt.Sprintf(" – frei wäre z. B. %d", *e.Suggestion)
	}
	return msg
}

func (h *handlers) CheckHostPorts(ctx context.Context, req api.CheckHostPortsRequestObject) (api.CheckHostPortsResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermStackRead, req.EnvId); err != nil {
		return nil, err
	}
	env, err := h.opts.Store.GetEnvironment(ctx, req.EnvId)
	if err != nil {
		return nil, envNotFound(err)
	}
	b := req.Body
	if b == nil || len(b.Ports) == 0 {
		return nil, badRequest("Keine Ports angegeben")
	}
	if len(b.Ports) > portcheck.MaxPorts {
		return nil, badRequest(fmt.Sprintf("Höchstens %d Ports auf einmal", portcheck.MaxPorts))
	}
	var bs []portcheck.Binding
	for _, p := range b.Ports {
		if p.Port < 1 || p.Port > 65535 {
			return nil, badRequest(fmt.Sprintf("Port %d ist keine Portnummer", p.Port))
		}
		ip := strings.TrimSpace(deref(p.HostIp))
		if ip != "" {
			if _, err := netip.ParseAddr(strings.Trim(ip, "[]")); err != nil {
				return nil, badRequest("Keine IP-Adresse: " + ip)
			}
		}
		protos := []string{string(p.Protocol)}
		if p.Protocol == api.PortCheckPortProtocolTcpUdp {
			protos = []string{portcheck.TCP, portcheck.UDP}
		}
		for _, proto := range protos {
			bs = append(bs, portcheck.Binding{HostIP: strings.Trim(ip, "[]"), Port: p.Port, Protocol: proto})
		}
	}
	project := ""
	if id := deref(b.StackId); id != "" {
		s, err := h.opts.Store.GetStack(ctx, id)
		if err != nil || s.EnvironmentID != env.ID {
			return nil, errStatus(http.StatusNotFound, "not_found", "Stack nicht gefunden")
		}
		project = s.Name
	}
	suggest := b.Suggest == nil || *b.Suggest
	return api.CheckHostPorts200JSONResponse(h.checkPorts(ctx, env, bs, project, suggest)), nil
}
