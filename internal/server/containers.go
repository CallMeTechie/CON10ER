package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/store"
)

// maxLogDownload bounds the size of a log download held in memory.
const maxLogDownload = 50 << 20

// engine returns the Docker client of an environment that the caller may read.
func (h *handlers) engine(ctx context.Context, envID string) (*client.Client, store.Environment, error) {
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return nil, store.Environment{}, err
	}
	i := slices.IndexFunc(envs, func(e store.Environment) bool { return e.ID == envID })
	if i < 0 {
		return nil, store.Environment{}, errStatus(http.StatusNotFound, "not_found", "Umgebung nicht gefunden")
	}
	c, err := h.opts.Docker.Get(envID)
	if err != nil {
		return nil, envs[i], errStatus(http.StatusServiceUnavailable, "environment_unavailable", "Umgebung ist nicht verbunden")
	}
	return c, envs[i], nil
}

// dockerError maps Docker errors to API errors.
func dockerError(err error) error {
	switch {
	case err == nil:
		return nil
	case docker.IsNotFound(err):
		return errStatus(http.StatusNotFound, "not_found", "Container nicht gefunden")
	case docker.IsConflict(err):
		return errStatus(http.StatusConflict, "conflict", cleanDockerMessage(err))
	case docker.IsUnavailable(err):
		return errStatus(http.StatusServiceUnavailable, "environment_unavailable", "Docker ist nicht erreichbar")
	}
	return err
}

func cleanDockerMessage(err error) string {
	msg := err.Error()
	if i := strings.Index(msg, "Error response from daemon: "); i >= 0 {
		msg = msg[i+len("Error response from daemon: "):]
	}
	return msg
}

func (h *handlers) ListEnvironments(ctx context.Context, _ api.ListEnvironmentsRequestObject) (api.ListEnvironmentsResponseObject, error) {
	if _, err := require(ctx, auth.PermEnvironmentRead); err != nil {
		return nil, err
	}
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return nil, err
	}
	out := make(api.ListEnvironments200JSONResponse, len(envs))
	done := make(chan struct{})
	for i, e := range envs {
		go func() {
			out[i] = h.describeEnvironment(ctx, e)
			done <- struct{}{}
		}()
	}
	for range envs {
		<-done
	}
	return out, nil
}

func (h *handlers) GetEnvironment(ctx context.Context, req api.GetEnvironmentRequestObject) (api.GetEnvironmentResponseObject, error) {
	if _, err := require(ctx, auth.PermEnvironmentRead); err != nil {
		return nil, err
	}
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return nil, err
	}
	for _, e := range envs {
		if e.ID == req.EnvId {
			return api.GetEnvironment200JSONResponse(h.describeEnvironment(ctx, e)), nil
		}
	}
	return nil, errStatus(http.StatusNotFound, "not_found", "Umgebung nicht gefunden")
}

func (h *handlers) describeEnvironment(ctx context.Context, e store.Environment) api.Environment {
	out := api.Environment{Id: e.ID, Name: e.Name, Kind: api.EnvironmentKind(e.Kind), Status: api.EnvironmentStatusOffline}
	c, err := h.opts.Docker.Get(e.ID)
	if err != nil {
		out.StatusMessage = ptr("nicht verbunden")
		return out
	}
	ictx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	res, err := c.Info(ictx, client.InfoOptions{})
	if err != nil {
		out.StatusMessage = ptr("Docker ist nicht erreichbar")
		h.log.DebugContext(ctx, "environment unreachable", "env", e.ID, "error", err)
		return out
	}
	i := res.Info
	out.Status = api.EnvironmentStatusOnline
	out.DockerVersion, out.Os, out.Architecture = ptr(i.ServerVersion), ptr(i.OperatingSystem), ptr(i.Architecture)
	out.ApiVersion = ptr(c.ClientVersion())
	out.Cpus, out.MemoryBytes = ptr(i.NCPU), ptr(i.MemTotal)
	out.Containers = &api.ContainerCounts{
		Total:   i.ContainersRunning + i.ContainersPaused + i.ContainersStopped,
		Running: i.ContainersRunning, Paused: i.ContainersPaused, Stopped: i.ContainersStopped,
	}
	return out
}

func healthOf(h *container.HealthSummary) api.ContainerHealth {
	if h == nil || h.Status == "" {
		return api.ContainerHealthNone
	}
	return api.ContainerHealth(h.Status)
}

func toSummary(c container.Summary) api.ContainerSummary {
	ports := make([]api.PortMapping, 0, len(c.Ports))
	for _, p := range c.Ports {
		pm := api.PortMapping{PrivatePort: int(p.PrivatePort), Type: p.Type}
		if p.PublicPort != 0 {
			pm.PublicPort = ptr(int(p.PublicPort))
		}
		if p.IP.IsValid() {
			pm.Ip = ptr(p.IP.String())
		}
		ports = append(ports, pm)
	}
	labels := c.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	s := api.ContainerSummary{
		Id: c.ID, Name: docker.ContainerName(c.Names), Image: c.Image, State: api.ContainerState(c.State),
		Status: c.Status, Health: healthOf(c.Health), CreatedAt: time.Unix(c.Created, 0).UTC(), Ports: ports,
		Labels: labels, Protected: labels[docker.ProtectedLabel] != "",
	}
	if p := labels[docker.ComposeProjectLabel]; p != "" {
		s.Stack = ptr(p)
	}
	return s
}

func (h *handlers) ListContainers(ctx context.Context, req api.ListContainersRequestObject) (api.ListContainersResponseObject, error) {
	if _, err := require(ctx, auth.PermContainerRead); err != nil {
		return nil, err
	}
	c, _, err := h.engine(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	all := req.Params.All == nil || *req.Params.All
	res, err := c.ContainerList(ctx, client.ContainerListOptions{All: all})
	if err != nil {
		return nil, dockerError(err)
	}
	out := make(api.ListContainers200JSONResponse, 0, len(res.Items))
	for _, item := range res.Items {
		out = append(out, toSummary(item))
	}
	slices.SortFunc(out, func(a, b api.ContainerSummary) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func parseDockerTime(s string) *time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() < 1971 {
		return nil
	}
	t = t.UTC()
	return &t
}

func (h *handlers) GetContainer(ctx context.Context, req api.GetContainerRequestObject) (api.GetContainerResponseObject, error) {
	if _, err := require(ctx, auth.PermContainerRead); err != nil {
		return nil, err
	}
	c, _, err := h.engine(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	res, err := c.ContainerInspect(ctx, req.ContainerId, client.ContainerInspectOptions{})
	if err != nil {
		return nil, dockerError(err)
	}
	return api.GetContainer200JSONResponse(toDetail(res.Container)), nil
}

func toDetail(in container.InspectResponse) api.ContainerDetail {
	d := api.ContainerDetail{
		Id: in.ID, Name: strings.TrimPrefix(in.Name, "/"), Image: in.Image, Health: api.ContainerHealthNone,
		Labels: map[string]string{}, Ports: []api.PortMapping{}, Env: []api.EnvVar{}, Mounts: []api.Mount{},
		Networks: []api.NetworkAttachment{}, Command: []string{}, RestartCount: in.RestartCount,
	}
	if t, err := time.Parse(time.RFC3339Nano, in.Created); err == nil {
		d.CreatedAt = t.UTC()
	}
	if cfg := in.Config; cfg != nil {
		d.Image = cfg.Image
		if cfg.Labels != nil {
			d.Labels = cfg.Labels
		}
		d.Command = append(d.Command, cfg.Cmd...)
		if len(cfg.Entrypoint) > 0 {
			d.Entrypoint = ptr(slices.Clone(cfg.Entrypoint))
		}
		d.WorkingDir, d.User, d.Hostname = nonEmpty(cfg.WorkingDir), nonEmpty(cfg.User), nonEmpty(cfg.Hostname)
		d.Tty = cfg.Tty
		for _, kv := range cfg.Env {
			name, value := docker.SplitEnv(kv)
			masked := docker.LooksSecret(name)
			if masked {
				value = ""
			}
			d.Env = append(d.Env, api.EnvVar{Name: name, Value: value, Masked: masked})
		}
	}
	d.Protected = d.Labels[docker.ProtectedLabel] != ""
	if p := d.Labels[docker.ComposeProjectLabel]; p != "" {
		d.Stack = ptr(p)
	}
	if st := in.State; st != nil {
		d.State = api.ContainerState(st.Status)
		d.StartedAt, d.FinishedAt = parseDockerTime(st.StartedAt), parseDockerTime(st.FinishedAt)
		if !st.Running {
			d.ExitCode = ptr(st.ExitCode)
		}
		if st.Health != nil && st.Health.Status != "" {
			d.Health = api.ContainerHealth(st.Health.Status)
		}
		d.Status = string(st.Status)
	}
	if hc := in.HostConfig; hc != nil {
		d.RestartPolicy = string(hc.RestartPolicy.Name)
		d.Privileged = ptr(hc.Privileged)
	}
	if d.RestartPolicy == "" {
		d.RestartPolicy = "no"
	}
	for _, m := range in.Mounts {
		d.Mounts = append(d.Mounts, api.Mount{Type: string(m.Type), Name: nonEmpty(m.Name), Source: nonEmpty(m.Source),
			Destination: m.Destination, ReadOnly: !m.RW})
	}
	if ns := in.NetworkSettings; ns != nil {
		for name, ep := range ns.Networks {
			na := api.NetworkAttachment{Name: name}
			if ep != nil {
				if ep.IPAddress.IsValid() {
					na.IpAddress = ptr(ep.IPAddress.String())
				}
				if ep.Gateway.IsValid() {
					na.Gateway = ptr(ep.Gateway.String())
				}
				if len(ep.MacAddress) > 0 {
					na.MacAddress = ptr(ep.MacAddress.String())
				}
			}
			d.Networks = append(d.Networks, na)
		}
		slices.SortFunc(d.Networks, func(a, b api.NetworkAttachment) int { return strings.Compare(a.Name, b.Name) })
		for port, binds := range ns.Ports {
			if len(binds) == 0 {
				d.Ports = append(d.Ports, api.PortMapping{PrivatePort: int(port.Num()), Type: string(port.Proto())})
			}
			for _, b := range binds {
				pm := api.PortMapping{PrivatePort: int(port.Num()), Type: string(port.Proto())}
				if b.HostIP.IsValid() {
					pm.Ip = ptr(b.HostIP.String())
				}
				if n := parsePort(b.HostPort); n > 0 {
					pm.PublicPort = ptr(n)
				}
				d.Ports = append(d.Ports, pm)
			}
		}
		slices.SortFunc(d.Ports, func(a, b api.PortMapping) int { return a.PrivatePort - b.PrivatePort })
	}
	return d
}

func parsePort(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
		if n > 65535 {
			return 0
		}
	}
	return n
}

var actionPerm = map[api.ContainerAction]string{
	api.ContainerActionStart: auth.PermContainerStart, api.ContainerActionStop: auth.PermContainerStop, api.ContainerActionRestart: auth.PermContainerRestart,
	api.ContainerActionKill: auth.PermContainerKill, api.ContainerActionPause: auth.PermContainerPause, api.ContainerActionUnpause: auth.PermContainerPause,
}

// protectedTarget returns the container name and whether it belongs to CON10ER itself.
func protectedTarget(ctx context.Context, c *client.Client, id string) (string, string, bool, error) {
	res, err := c.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return "", "", false, dockerError(err)
	}
	var labels map[string]string
	if res.Container.Config != nil {
		labels = res.Container.Config.Labels
	}
	return res.Container.ID, strings.TrimPrefix(res.Container.Name, "/"), labels[docker.ProtectedLabel] != "", nil
}

func (h *handlers) ContainerAction(ctx context.Context, req api.ContainerActionRequestObject) (api.ContainerActionResponseObject, error) {
	perm, ok := actionPerm[req.Action]
	if !ok {
		return nil, badRequest("Unbekannte Aktion")
	}
	if _, err := require(ctx, perm); err != nil {
		return nil, err
	}
	c, env, err := h.engine(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	id, name, protected, err := protectedTarget(ctx, c, req.ContainerId)
	if err != nil {
		return nil, err
	}
	entry := auditEntry{Action: "container." + string(req.Action), ResourceType: "container", ResourceID: id,
		ResourceName: name, EnvironmentID: env.ID}
	if protected && req.Action != api.ContainerActionStart && req.Action != api.ContainerActionUnpause {
		entry.Outcome, entry.Details = outcomeDenied, map[string]any{"reason": "protected container"}
		h.audit(ctx, entry)
		return nil, errStatus(http.StatusConflict, "protected",
			"Dieser Container gehört zu CON10ER selbst und kann hier nicht angehalten oder entfernt werden")
	}
	var body api.ContainerActionRequest
	if req.Body != nil {
		body = *req.Body
	}
	switch req.Action {
	case api.ContainerActionStart:
		_, err = c.ContainerStart(ctx, id, client.ContainerStartOptions{})
	case api.ContainerActionStop:
		_, err = c.ContainerStop(ctx, id, client.ContainerStopOptions{Timeout: body.TimeoutSeconds})
	case api.ContainerActionRestart:
		_, err = c.ContainerRestart(ctx, id, client.ContainerRestartOptions{Timeout: body.TimeoutSeconds})
	case api.ContainerActionKill:
		_, err = c.ContainerKill(ctx, id, client.ContainerKillOptions{Signal: deref(body.Signal)})
	case api.ContainerActionPause:
		_, err = c.ContainerPause(ctx, id, client.ContainerPauseOptions{})
	case api.ContainerActionUnpause:
		_, err = c.ContainerUnpause(ctx, id, client.ContainerUnpauseOptions{})
	}
	if err != nil {
		entry.Outcome, entry.Details = outcomeFailure, map[string]any{"error": cleanDockerMessage(err)}
		h.audit(ctx, entry)
		return nil, dockerError(err)
	}
	entry.Outcome = outcomeSuccess
	h.audit(ctx, entry)
	return api.ContainerAction204Response{}, nil
}

func (h *handlers) RemoveContainer(ctx context.Context, req api.RemoveContainerRequestObject) (api.RemoveContainerResponseObject, error) {
	if _, err := require(ctx, auth.PermContainerRemove); err != nil {
		return nil, err
	}
	c, env, err := h.engine(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	id, name, protected, err := protectedTarget(ctx, c, req.ContainerId)
	if err != nil {
		return nil, err
	}
	opts := client.ContainerRemoveOptions{Force: deref(req.Params.Force), RemoveVolumes: deref(req.Params.Volumes)}
	entry := auditEntry{Action: "container.remove", ResourceType: "container", ResourceID: id, ResourceName: name,
		EnvironmentID: env.ID, Details: map[string]any{"force": opts.Force, "volumes": opts.RemoveVolumes}}
	if protected {
		entry.Outcome, entry.Details["reason"] = outcomeDenied, "protected container"
		h.audit(ctx, entry)
		return nil, errStatus(http.StatusConflict, "protected", "Dieser Container gehört zu CON10ER selbst und kann nicht entfernt werden")
	}
	if _, err := c.ContainerRemove(ctx, id, opts); err != nil {
		entry.Outcome, entry.Details["error"] = outcomeFailure, cleanDockerMessage(err)
		h.audit(ctx, entry)
		return nil, dockerError(err)
	}
	entry.Outcome = outcomeSuccess
	h.audit(ctx, entry)
	return api.RemoveContainer204Response{}, nil
}

func (h *handlers) GetContainerLogs(ctx context.Context, req api.GetContainerLogsRequestObject) (api.GetContainerLogsResponseObject, error) {
	if _, err := require(ctx, auth.PermContainerLogs); err != nil {
		return nil, err
	}
	c, env, err := h.engine(ctx, req.EnvId)
	if err != nil {
		return nil, err
	}
	insp, err := c.ContainerInspect(ctx, req.ContainerId, client.ContainerInspectOptions{})
	if err != nil {
		return nil, dockerError(err)
	}
	tail := deref(req.Params.Tail)
	if tail == "" {
		tail = "1000"
	}
	if tail != "all" && parsePort(tail) == 0 && tail != "0" {
		return nil, badRequest("tail muss eine Zahl oder \"all\" sein")
	}
	rc, err := c.ContainerLogs(ctx, insp.Container.ID, client.ContainerLogsOptions{
		ShowStdout: true, ShowStderr: true, Tail: tail, Since: deref(req.Params.Since), Timestamps: deref(req.Params.Timestamps),
	})
	if err != nil {
		return nil, dockerError(err)
	}
	defer func() { _ = rc.Close() }()
	var buf strings.Builder
	lw := &limitWriter{w: &buf, n: maxLogDownload}
	tty := insp.Container.Config != nil && insp.Container.Config.Tty
	if tty {
		_, err = io.Copy(lw, rc)
	} else {
		_, err = stdcopy.StdCopy(lw, lw, rc)
	}
	if err != nil && !errors.Is(err, errLimit) {
		return nil, dockerError(err)
	}
	h.audit(ctx, auditEntry{Action: "container.logs.download", ResourceType: "container", ResourceID: insp.Container.ID,
		ResourceName: strings.TrimPrefix(insp.Container.Name, "/"), EnvironmentID: env.ID, Outcome: outcomeSuccess,
		Details: map[string]any{"tail": tail, "bytes": buf.Len()}})
	if ri := reqFrom(ctx); ri.w != nil {
		name := strings.TrimPrefix(insp.Container.Name, "/")
		ri.w.Header().Set("Content-Disposition", `attachment; filename="`+safeFilename(name)+`.log"`)
	}
	return api.GetContainerLogs200TextResponse(buf.String()), nil
}

var errLimit = errors.New("size limit reached")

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
	if err == nil && l.n <= 0 {
		err = errLimit
	}
	return n, err
}

func safeFilename(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == '_' || r == '.' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '_'
	}, s)
}
