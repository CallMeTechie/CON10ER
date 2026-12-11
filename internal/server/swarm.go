package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/runtimes"
	"github.com/callmetechie/con10er/internal/store"
	sw "github.com/callmetechie/con10er/internal/swarm"
)

// Docker Swarm (M21). A Swarm environment reaches a manager node over the
// connection of any Docker environment (agent, socket, TCP with TLS); the
// manager's Docker API answers for the whole swarm. Stacks are deployed with
// the docker CLI (docker stack deploy), everything else uses the API.

const (
	swarmStackTimeout = 5 * time.Minute
	// serviceTaskHistory is how many finished tasks a service shows besides the current ones.
	serviceTaskHistory = 3
)

var (
	errNotSwarm       = errStatus(http.StatusConflict, "not_swarm", "Diese Umgebung ist keine Swarm-Umgebung")
	errSwarmCLIAbsent = errStatus(http.StatusNotImplemented, "docker_cli_unavailable",
		"Die docker-CLI ist auf dem Server nicht verfügbar (CON10ER_DOCKER_CLI); Stacks lassen sich nicht deployen")
	serviceNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)
	objectNameRe  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
	envVarRe      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
)

// swarmEngine checks perm for the environment and returns the client of its
// manager. The environment must be a Swarm environment.
func (h *handlers) swarmEngine(ctx context.Context, perm, envID string) (*client.Client, store.Environment, error) {
	if _, err := requireEnv(ctx, perm, envID); err != nil {
		return nil, store.Environment{}, err
	}
	c, e, err := h.engine(ctx, envID)
	if err != nil {
		return nil, e, err
	}
	if e.Runtime != string(runtimes.Swarm) {
		return nil, e, errNotSwarm
	}
	return c, e, nil
}

// swarmError maps errors of the swarm API.
func swarmError(err error, what string) error {
	switch {
	case err == nil:
		return nil
	case docker.IsNotFound(err):
		return errStatus(http.StatusNotFound, "not_found", what+" nicht gefunden")
	case docker.IsConflict(err):
		return errStatus(http.StatusConflict, "conflict", cleanDockerMessage(err))
	case docker.IsUnavailable(err):
		return errStatus(http.StatusServiceUnavailable, "environment_unavailable", "Docker ist nicht erreichbar")
	}
	msg := cleanDockerMessage(err)
	low := strings.ToLower(msg)
	if strings.Contains(low, "not a swarm manager") || strings.Contains(low, "this node is not a swarm manager") {
		return errStatus(http.StatusConflict, "not_manager", "Der verbundene Docker-Host ist kein Swarm-Manager (mehr)")
	}
	if strings.Contains(low, "invalid") || strings.Contains(low, "already exists") || strings.Contains(low, "in use") {
		return errStatus(http.StatusBadRequest, "bad_request", msg)
	}
	if strings.Contains(low, "blocked by con10er-agent") || strings.Contains(low, "con10er-agent:") {
		return errStatus(http.StatusForbidden, "agent_denied", msg)
	}
	return err
}

func (h *handlers) GetSwarmInfo(ctx context.Context, req api.GetSwarmInfoRequestObject) (api.GetSwarmInfoResponseObject, error) {
	c, _, err := h.swarmEngine(ctx, auth.PermSwarmRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	res, err := c.Info(ctx, client.InfoOptions{})
	if err != nil {
		return nil, dockerError(err)
	}
	return api.GetSwarmInfo200JSONResponse(swarmInfo(res.Info.Name, res.Info.ServerVersion, res.Info.Swarm)), nil
}

func swarmInfo(hostname, engine string, i swarm.Info) api.SwarmInfo {
	out := api.SwarmInfo{Nodes: i.Nodes, Managers: i.Managers, ControlAvailable: i.ControlAvailable,
		LocalNodeState: string(i.LocalNodeState), NodeId: nonEmpty(i.NodeID), NodeName: nonEmpty(hostname), EngineVersion: nonEmpty(engine)}
	if i.Cluster != nil {
		out.ClusterId = i.Cluster.ID
		if !i.Cluster.CreatedAt.IsZero() {
			out.CreatedAt = ptr(i.Cluster.CreatedAt)
		}
	}
	return out
}

// selfNode returns the ID of the node the connection reaches.
func selfNode(ctx context.Context, c *client.Client) string {
	if res, err := c.Info(ctx, client.InfoOptions{}); err == nil {
		return res.Info.Swarm.NodeID
	}
	return ""
}

func (h *handlers) ListSwarmNodes(ctx context.Context, req api.ListSwarmNodesRequestObject) (api.ListSwarmNodesResponseObject, error) {
	c, _, err := h.swarmEngine(ctx, auth.PermSwarmRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	nodes, err := c.NodeList(ctx, client.NodeListOptions{})
	if err != nil {
		return nil, swarmError(err, "Node")
	}
	tasks, err := c.TaskList(ctx, client.TaskListOptions{Filters: make(client.Filters).Add("desired-state", "running")})
	if err != nil {
		return nil, swarmError(err, "Task")
	}
	self := selfNode(ctx, c)
	out := make(api.ListSwarmNodes200JSONResponse, 0, len(nodes.Items))
	for _, n := range nodes.Items {
		out = append(out, toAPINode(n, tasks.Items, self))
	}
	sortNodes(out)
	return out, nil
}

// sortNodes puts managers first, then sorts by name.
func sortNodes(ns []api.SwarmNode) {
	sort.SliceStable(ns, func(i, j int) bool {
		if (ns[i].Role == api.SwarmNodeRoleManager) != (ns[j].Role == api.SwarmNodeRoleManager) {
			return ns[i].Role == api.SwarmNodeRoleManager
		}
		return ns[i].Name < ns[j].Name
	})
}

func toAPINode(n swarm.Node, tasks []swarm.Task, self string) api.SwarmNode {
	cpu, mem, running := sw.Reservations(tasks, n.ID)
	name := n.Description.Hostname
	if n.Spec.Name != "" {
		name = n.Spec.Name
	}
	out := api.SwarmNode{Id: n.ID, Name: name, Role: api.SwarmNodeRole(n.Spec.Role), State: string(n.Status.State),
		Availability: api.SwarmNodeAvailability(n.Spec.Availability), Address: nonEmpty(n.Status.Addr),
		EngineVersion: nonEmpty(n.Description.Engine.EngineVersion), Os: nonEmpty(n.Description.Platform.OS),
		Architecture: nonEmpty(n.Description.Platform.Architecture), Message: nonEmpty(n.Status.Message),
		Cpus: float32(n.Description.Resources.NanoCPUs) / 1e9, MemoryBytes: n.Description.Resources.MemoryBytes,
		ReservedCpus: float32(cpu) / 1e9, ReservedMemoryBytes: mem, Tasks: running, Self: n.ID == self}
	if n.ManagerStatus != nil {
		out.Leader = n.ManagerStatus.Leader
		out.Reachability = nonEmpty(string(n.ManagerStatus.Reachability))
	}
	if len(n.Spec.Labels) > 0 {
		out.Labels = ptr(maps.Clone(n.Spec.Labels))
	}
	return out
}

func (h *handlers) UpdateSwarmNode(ctx context.Context, req api.UpdateSwarmNodeRequestObject) (api.UpdateSwarmNodeResponseObject, error) {
	c, e, err := h.swarmEngine(ctx, auth.PermSwarmManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	av := swarm.NodeAvailability(req.Body.Availability)
	if av != swarm.NodeAvailabilityActive && av != swarm.NodeAvailabilityPause && av != swarm.NodeAvailabilityDrain {
		return nil, badRequest("Verfügbarkeit muss active, pause oder drain sein")
	}
	n, err := c.NodeInspect(ctx, req.NodeId, client.NodeInspectOptions{})
	if err != nil {
		return nil, swarmError(err, "Node")
	}
	before := n.Node.Spec.Availability
	spec := n.Node.Spec
	spec.Availability = av
	_, err = c.NodeUpdate(ctx, n.Node.ID, client.NodeUpdateOptions{Version: n.Node.Version, Spec: spec})
	entry := auditEntry{Action: "swarm.node.availability", ResourceType: "swarm-node", ResourceID: n.Node.ID,
		ResourceName: n.Node.Description.Hostname, EnvironmentID: e.ID, Outcome: outcomeSuccess,
		Details: map[string]any{"from": string(before), "to": string(av)}}
	if err != nil {
		entry.Outcome, entry.Details["error"] = "failure", cleanDockerMessage(err)
		h.audit(ctx, entry)
		return nil, swarmError(err, "Node")
	}
	h.audit(ctx, entry)
	n, err = c.NodeInspect(ctx, req.NodeId, client.NodeInspectOptions{})
	if err != nil {
		return nil, swarmError(err, "Node")
	}
	tasks, _ := c.TaskList(ctx, client.TaskListOptions{Filters: make(client.Filters).Add("node", n.Node.ID).Add("desired-state", "running")})
	return api.UpdateSwarmNode200JSONResponse(toAPINode(n.Node, tasks.Items, selfNode(ctx, c))), nil
}

// toAPIService describes a service; tasks may contain tasks of other services.
func toAPIService(s swarm.Service, tasks []swarm.Task, now time.Time) api.SwarmService {
	out := api.SwarmService{Id: s.ID, Name: s.Spec.Name, Image: sw.Image(s.Spec.TaskTemplate),
		Mode: api.SwarmServiceMode(sw.Mode(s.Spec)), Desired: sw.Desired(s), Stack: nonEmpty(s.Spec.Labels[sw.StackLabel]),
		Ports: []api.SwarmPort{}}
	if s.Spec.Mode.Replicated != nil && s.Spec.Mode.Replicated.Replicas != nil {
		out.Replicas = ptr(int(*s.Spec.Mode.Replicated.Replicas)) //nolint:gosec // replica counts are small
	}
	if s.ServiceStatus != nil {
		out.Running = int(s.ServiceStatus.RunningTasks) //nolint:gosec // task counts are small
	} else {
		for _, t := range tasks {
			if t.ServiceID == s.ID && t.DesiredState == swarm.TaskStateRunning && t.Status.State == swarm.TaskStateRunning {
				out.Running++
			}
		}
	}
	ports := s.Endpoint.Ports
	if len(ports) == 0 && s.Spec.EndpointSpec != nil {
		ports = s.Spec.EndpointSpec.Ports
	}
	for _, p := range ports {
		ap := api.SwarmPort{Target: int(p.TargetPort), Protocol: string(p.Protocol), Mode: string(p.PublishMode)}
		if ap.Protocol == "" {
			ap.Protocol = "tcp"
		}
		if ap.Mode == "" {
			ap.Mode = "ingress"
		}
		if p.PublishedPort > 0 {
			ap.Published = ptr(int(p.PublishedPort))
		}
		out.Ports = append(out.Ports, ap)
	}
	u := sw.Update(s, tasks, now)
	out.Update = api.SwarmUpdate{State: api.SwarmUpdateState(u.State), StartedAt: u.StartedAt, CompletedAt: u.CompletedAt,
		Message: nonEmpty(u.Message)}
	if u.State == sw.StateUpdating || u.State == sw.StateRollbackStarted {
		out.Update.Done, out.Update.Total = ptr(u.Done), ptr(u.Total)
	}
	if !s.CreatedAt.IsZero() {
		out.CreatedAt = ptr(s.CreatedAt)
	}
	if !s.UpdatedAt.IsZero() {
		out.UpdatedAt = ptr(s.UpdatedAt)
	}
	return out
}

func (h *handlers) ListSwarmServices(ctx context.Context, req api.ListSwarmServicesRequestObject) (api.ListSwarmServicesResponseObject, error) {
	c, _, err := h.swarmEngine(ctx, auth.PermSwarmRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	services, tasks, err := listServicesAndTasks(ctx, c, nil)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := make(api.ListSwarmServices200JSONResponse, 0, len(services))
	for _, s := range services {
		out = append(out, toAPIService(s, tasks, now))
	}
	return out, nil
}

// listServicesAndTasks lists services (optionally filtered) sorted by stack
// and name, and the tasks of the swarm.
func listServicesAndTasks(ctx context.Context, c *client.Client, filters client.Filters) ([]swarm.Service, []swarm.Task, error) {
	res, err := c.ServiceList(ctx, client.ServiceListOptions{Status: true, Filters: filters})
	if err != nil {
		return nil, nil, swarmError(err, "Service")
	}
	tasks, err := c.TaskList(ctx, client.TaskListOptions{})
	if err != nil {
		return nil, nil, swarmError(err, "Task")
	}
	sort.SliceStable(res.Items, func(i, j int) bool {
		a, b := res.Items[i].Spec, res.Items[j].Spec
		if sa, sb := a.Labels[sw.StackLabel], b.Labels[sw.StackLabel]; sa != sb {
			return sa < sb
		}
		return a.Name < b.Name
	})
	return res.Items, tasks.Items, nil
}

func toAPIUpdateConfig(u *swarm.UpdateConfig) *api.SwarmUpdateConfig {
	if u == nil {
		return nil
	}
	fa := string(u.FailureAction)
	if fa == "" {
		fa = string(swarm.UpdateFailureActionPause)
	}
	order := string(u.Order)
	if order == "" {
		order = string(swarm.UpdateOrderStopFirst)
	}
	return &api.SwarmUpdateConfig{Parallelism: int(u.Parallelism), DelaySeconds: float32(u.Delay.Seconds()), //nolint:gosec // small numbers
		FailureAction: fa, Order: order, MonitorSeconds: float32(u.Monitor.Seconds())}
}

// serviceDetail loads a service with its tasks.
func (h *handlers) serviceDetail(ctx context.Context, c *client.Client, id string) (api.SwarmServiceDetail, swarm.Service, error) {
	res, err := c.ServiceInspect(ctx, id, client.ServiceInspectOptions{})
	if err != nil {
		return api.SwarmServiceDetail{}, swarm.Service{}, swarmError(err, "Service")
	}
	s := res.Service
	// The inspect answer has no task counts; take them from the list.
	if l, err := c.ServiceList(ctx, client.ServiceListOptions{Status: true, Filters: make(client.Filters).Add("id", s.ID)}); err == nil {
		for _, ls := range l.Items {
			if ls.ID == s.ID {
				s.ServiceStatus = ls.ServiceStatus
			}
		}
	}
	tasks, err := c.TaskList(ctx, client.TaskListOptions{Filters: make(client.Filters).Add("service", s.ID)})
	if err != nil {
		return api.SwarmServiceDetail{}, s, swarmError(err, "Task")
	}
	nodeNames := map[string]string{}
	if nodes, err := c.NodeList(ctx, client.NodeListOptions{}); err == nil {
		for _, n := range nodes.Items {
			nodeNames[n.ID] = n.Description.Hostname
		}
	}
	base := toAPIService(s, tasks.Items, time.Now())
	d := api.SwarmServiceDetail{Id: base.Id, Name: base.Name, Stack: base.Stack, Image: base.Image,
		Mode: api.SwarmServiceDetailMode(base.Mode), Replicas: base.Replicas, Running: base.Running, Desired: base.Desired,
		Ports: base.Ports, Update: base.Update, CreatedAt: base.CreatedAt, UpdatedAt: base.UpdatedAt,
		UpdateConfig: toAPIUpdateConfig(s.Spec.UpdateConfig), RollbackConfig: toAPIUpdateConfig(s.Spec.RollbackConfig),
		Tasks: []api.SwarmTask{}}
	if d.UpdateConfig == nil {
		// The swarm's defaults: one task at a time, no pause, pause on failure.
		d.UpdateConfig = &api.SwarmUpdateConfig{Parallelism: 1, FailureAction: "pause", Order: "stop-first", MonitorSeconds: 5}
	}
	if s.PreviousSpec != nil {
		d.PreviousImage = nonEmpty(sw.Image(s.PreviousSpec.TaskTemplate))
	}
	var nets []string
	for _, n := range s.Spec.TaskTemplate.Networks {
		nets = append(nets, n.Target)
	}
	if names := networkNames(ctx, c, nets); len(names) > 0 {
		d.Networks = &names
	}
	if p := s.Spec.TaskTemplate.Placement; p != nil && len(p.Constraints) > 0 {
		d.Constraints = ptr(slices.Clone(p.Constraints))
	}
	if cs := s.Spec.TaskTemplate.ContainerSpec; cs != nil && len(cs.Env) > 0 {
		names := make([]string, 0, len(cs.Env))
		for _, kv := range cs.Env {
			k, _ := docker.SplitEnv(kv)
			names = append(names, k)
		}
		d.EnvNames = &names
	}
	for _, t := range sw.CurrentTasks(tasks.Items, s.ID, serviceTaskHistory) {
		at := api.SwarmTask{Id: t.ID, Name: sw.TaskName(s.Spec.Name, t, nodeNames[t.NodeID]), State: string(t.Status.State),
			DesiredState: string(t.DesiredState), Image: sw.Image(t.Spec), NodeId: nonEmpty(t.NodeID),
			NodeName: nonEmpty(nodeNames[t.NodeID]), Message: nonEmpty(t.Status.Message), Error: nonEmpty(t.Status.Err)}
		if t.Slot > 0 {
			at.Slot = ptr(t.Slot)
		}
		if !t.Status.Timestamp.IsZero() {
			at.Since = ptr(t.Status.Timestamp)
		}
		if t.Status.ContainerStatus != nil {
			at.ContainerId = nonEmpty(t.Status.ContainerStatus.ContainerID)
		}
		d.Tasks = append(d.Tasks, at)
	}
	return d, s, nil
}

// networkNames resolves network IDs to names (unknown ones stay as they are).
func networkNames(ctx context.Context, c *client.Client, ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	names := map[string]string{}
	if res, err := c.NetworkList(ctx, client.NetworkListOptions{}); err == nil {
		for _, n := range res.Items {
			names[n.ID] = n.Name
		}
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if n, ok := names[id]; ok {
			out = append(out, n)
		} else {
			out = append(out, id)
		}
	}
	return out
}

func (h *handlers) GetSwarmService(ctx context.Context, req api.GetSwarmServiceRequestObject) (api.GetSwarmServiceResponseObject, error) {
	c, _, err := h.swarmEngine(ctx, auth.PermSwarmRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	d, _, err := h.serviceDetail(ctx, c, req.ServiceId)
	if err != nil {
		return nil, err
	}
	return api.GetSwarmService200JSONResponse(d), nil
}

// validServiceImage checks an image reference for a service.
func validServiceImage(ref string) bool {
	return imageRefRe.MatchString(ref) && !strings.Contains(ref, "..")
}

func (h *handlers) CreateSwarmService(ctx context.Context, req api.CreateSwarmServiceRequestObject) (api.CreateSwarmServiceResponseObject, error) {
	c, e, err := h.swarmEngine(ctx, auth.PermSwarmManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	b := req.Body
	name, image := strings.TrimSpace(b.Name), strings.TrimSpace(b.Image)
	if !serviceNameRe.MatchString(name) {
		return nil, badRequest("Name: Buchstaben, Ziffern, Punkt, Binde- und Unterstrich, höchstens 63 Zeichen")
	}
	if !validServiceImage(image) {
		return nil, badRequest("Ungültige Image-Referenz")
	}
	spec := swarm.ServiceSpec{Annotations: swarm.Annotations{Name: name},
		TaskTemplate: swarm.TaskSpec{ContainerSpec: &swarm.ContainerSpec{Image: image}}}
	if b.Mode != nil && *b.Mode == api.SwarmServiceCreateModeGlobal {
		spec.Mode.Global = &swarm.GlobalService{}
	} else {
		n := uint64(1)
		if b.Replicas != nil {
			if *b.Replicas < 0 || *b.Replicas > 1000 {
				return nil, badRequest("Replicas: 0 bis 1000")
			}
			n = uint64(*b.Replicas)
		}
		spec.Mode.Replicated = &swarm.ReplicatedService{Replicas: &n}
	}
	if b.Ports != nil && len(*b.Ports) > 0 {
		spec.EndpointSpec = &swarm.EndpointSpec{}
		for _, p := range *b.Ports {
			pc, err := portConfig(p)
			if err != nil {
				return nil, err
			}
			spec.EndpointSpec.Ports = append(spec.EndpointSpec.Ports, pc)
		}
	}
	for _, kv := range deref(b.Env) {
		if !envVarRe.MatchString(kv) {
			return nil, badRequest("Umgebungsvariablen als NAME=Wert angeben")
		}
		spec.TaskTemplate.ContainerSpec.Env = append(spec.TaskTemplate.ContainerSpec.Env, kv)
	}
	for _, n := range deref(b.Networks) {
		if strings.TrimSpace(n) == "" {
			continue
		}
		spec.TaskTemplate.Networks = append(spec.TaskTemplate.Networks, swarm.NetworkAttachmentConfig{Target: strings.TrimSpace(n)})
	}
	res, err := c.ServiceCreate(ctx, client.ServiceCreateOptions{Spec: spec, EncodedRegistryAuth: h.pullAuthFor(ctx, e.ID, image), QueryRegistry: true})
	entry := auditEntry{Action: "swarm.service.create", ResourceType: "swarm-service", ResourceName: name, EnvironmentID: e.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"image": image, "mode": sw.Mode(spec)}}
	if err != nil {
		entry.Outcome, entry.Details["error"] = "failure", cleanDockerMessage(err)
		h.audit(ctx, entry)
		return nil, swarmError(err, "Service")
	}
	entry.ResourceID = res.ID
	h.audit(ctx, entry)
	d, _, err := h.serviceDetail(ctx, c, res.ID)
	if err != nil {
		return nil, err
	}
	return api.CreateSwarmService201JSONResponse(d), nil
}

func portConfig(p api.SwarmPort) (swarm.PortConfig, error) {
	if p.Target < 1 || p.Target > 65535 {
		return swarm.PortConfig{}, badRequest("Zielport: 1 bis 65535")
	}
	pc := swarm.PortConfig{TargetPort: uint32(p.Target), Protocol: network.TCP, PublishMode: swarm.PortConfigPublishModeIngress} //nolint:gosec // checked above
	switch strings.ToLower(p.Protocol) {
	case "", "tcp":
	case "udp":
		pc.Protocol = network.UDP
	case "sctp":
		pc.Protocol = network.SCTP
	default:
		return pc, badRequest("Protokoll: tcp, udp oder sctp")
	}
	switch p.Mode {
	case "", "ingress":
	case "host":
		pc.PublishMode = swarm.PortConfigPublishModeHost
	default:
		return pc, badRequest("Modus: ingress oder host")
	}
	if p.Published != nil {
		if *p.Published < 1 || *p.Published > 65535 {
			return pc, badRequest("Veröffentlichter Port: 1 bis 65535")
		}
		pc.PublishedPort = uint32(*p.Published) //nolint:gosec // checked above
	}
	return pc, nil
}

func (h *handlers) RemoveSwarmService(ctx context.Context, req api.RemoveSwarmServiceRequestObject) (api.RemoveSwarmServiceResponseObject, error) {
	c, e, err := h.swarmEngine(ctx, auth.PermSwarmManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	s, err := c.ServiceInspect(ctx, req.ServiceId, client.ServiceInspectOptions{})
	if err != nil {
		return nil, swarmError(err, "Service")
	}
	_, err = c.ServiceRemove(ctx, s.Service.ID, client.ServiceRemoveOptions{})
	entry := auditEntry{Action: "swarm.service.remove", ResourceType: "swarm-service", ResourceID: s.Service.ID,
		ResourceName: s.Service.Spec.Name, EnvironmentID: e.ID, Outcome: outcomeSuccess,
		Details: map[string]any{"image": sw.Image(s.Service.Spec.TaskTemplate)}}
	if err != nil {
		entry.Outcome, entry.Details["error"] = "failure", cleanDockerMessage(err)
	}
	h.audit(ctx, entry)
	if err != nil {
		return nil, swarmError(err, "Service")
	}
	return api.RemoveSwarmService204Response{}, nil
}

func (h *handlers) SwarmServiceAction(ctx context.Context, req api.SwarmServiceActionRequestObject) (api.SwarmServiceActionResponseObject, error) {
	c, e, err := h.swarmEngine(ctx, auth.PermSwarmManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	res, err := c.ServiceInspect(ctx, req.ServiceId, client.ServiceInspectOptions{})
	if err != nil {
		return nil, swarmError(err, "Service")
	}
	s := res.Service
	spec := s.Spec
	opts := client.ServiceUpdateOptions{Version: s.Version}
	details := map[string]any{"action": string(req.Body.Action)}
	switch req.Body.Action {
	case api.SwarmServiceActionActionScale:
		if spec.Mode.Replicated == nil {
			return nil, errStatus(http.StatusConflict, "not_replicated", "Nur replizierte Services lassen sich skalieren")
		}
		if req.Body.Replicas == nil || *req.Body.Replicas < 0 || *req.Body.Replicas > 1000 {
			return nil, badRequest("Replicas: 0 bis 1000")
		}
		n := uint64(*req.Body.Replicas)
		if spec.Mode.Replicated.Replicas != nil {
			details["from"] = *spec.Mode.Replicated.Replicas
		}
		details["to"] = n
		spec.Mode.Replicated = &swarm.ReplicatedService{Replicas: &n}
	case api.SwarmServiceActionActionImage:
		img := strings.TrimSpace(deref(req.Body.Image))
		if !validServiceImage(img) {
			return nil, badRequest("Ungültige Image-Referenz")
		}
		if spec.TaskTemplate.ContainerSpec == nil {
			return nil, errStatus(http.StatusConflict, "conflict", "Der Service hat keinen Container")
		}
		details["from"], details["to"] = sw.Image(spec.TaskTemplate), img
		spec.TaskTemplate.ContainerSpec.Image = img
		opts.EncodedRegistryAuth = h.pullAuthFor(ctx, e.ID, img)
		opts.QueryRegistry = true
	case api.SwarmServiceActionActionRollback:
		if s.PreviousSpec == nil {
			return nil, errStatus(http.StatusConflict, "no_previous", "Es gibt keinen vorherigen Stand, auf den du zurückrollen kannst")
		}
		details["from"], details["to"] = sw.Image(spec.TaskTemplate), sw.Image(s.PreviousSpec.TaskTemplate)
		opts.Rollback = "previous"
	case api.SwarmServiceActionActionResume:
		if s.UpdateStatus == nil || (s.UpdateStatus.State != swarm.UpdateStatePaused && s.UpdateStatus.State != swarm.UpdateStateRollbackPaused) {
			return nil, errStatus(http.StatusConflict, "not_paused", "Es gibt kein pausiertes Update")
		}
		// Sending the spec again restarts a paused update (docker service update without flags).
	case api.SwarmServiceActionActionRestart:
		spec.TaskTemplate.ForceUpdate++
	default:
		return nil, badRequest("Unbekannte Aktion")
	}
	opts.Spec = spec
	upd, err := c.ServiceUpdate(ctx, s.ID, opts)
	entry := auditEntry{Action: "swarm.service." + string(req.Body.Action), ResourceType: "swarm-service", ResourceID: s.ID,
		ResourceName: s.Spec.Name, EnvironmentID: e.ID, Outcome: outcomeSuccess, Details: details}
	if err != nil {
		entry.Outcome, entry.Details["error"] = "failure", cleanDockerMessage(err)
		h.audit(ctx, entry)
		return nil, swarmError(err, "Service")
	}
	if len(upd.Warnings) > 0 {
		entry.Details["warnings"] = upd.Warnings
	}
	h.audit(ctx, entry)
	d, _, err := h.serviceDetail(ctx, c, s.ID)
	if err != nil {
		return nil, err
	}
	return api.SwarmServiceAction200JSONResponse(d), nil
}

// taskNames maps the task IDs of a service to their display names and nodes.
func taskNames(ctx context.Context, c *client.Client, s swarm.Service) (names, nodes map[string]string) {
	names, nodes = map[string]string{}, map[string]string{}
	nodeNames := map[string]string{}
	if ns, err := c.NodeList(ctx, client.NodeListOptions{}); err == nil {
		for _, n := range ns.Items {
			nodeNames[n.ID] = n.Description.Hostname
		}
	}
	if ts, err := c.TaskList(ctx, client.TaskListOptions{Filters: make(client.Filters).Add("service", s.ID)}); err == nil {
		for _, t := range ts.Items {
			names[t.ID] = sw.TaskName(s.Spec.Name, t, nodeNames[t.NodeID])
			nodes[t.ID] = nodeNames[t.NodeID]
		}
	}
	return names, nodes
}

// serviceLogs opens the logs of a service with details (task and node of each line).
func serviceLogs(ctx context.Context, c *client.Client, id, tail, since string, follow, timestamps bool) (io.ReadCloser, error) {
	return c.ServiceLogs(ctx, id, client.ServiceLogsOptions{ShowStdout: true, ShowStderr: true, Follow: follow,
		Tail: tail, Since: since, Timestamps: timestamps, Details: true})
}

func (h *handlers) GetSwarmServiceLogs(ctx context.Context, req api.GetSwarmServiceLogsRequestObject) (api.GetSwarmServiceLogsResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermContainerLogs, req.EnvId); err != nil {
		return nil, err
	}
	c, _, err := h.swarmEngine(ctx, auth.PermSwarmRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	res, err := c.ServiceInspect(ctx, req.ServiceId, client.ServiceInspectOptions{})
	if err != nil {
		return nil, swarmError(err, "Service")
	}
	tail := deref(req.Params.Tail)
	if n, err := strconv.Atoi(tail); tail != "all" && (err != nil || n < 0 || n > 100000) {
		tail = "1000"
	}
	timestamps := deref(req.Params.Timestamps)
	lctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rc, err := serviceLogs(lctx, c, res.Service.ID, tail, "", false, timestamps)
	if err != nil {
		return nil, swarmError(err, "Service")
	}
	defer func() { _ = rc.Close() }()
	names, _ := taskNames(ctx, c, res.Service)
	var lines []sw.LogLine
	emit := func(m logMessage) {
		l := sw.ParseLogLine(m.Line, timestamps)
		if req.Params.Task != nil && *req.Params.Task != "" && l.TaskID != *req.Params.Task {
			return
		}
		lines = append(lines, l)
	}
	if err := demuxServiceLogs(rc, res.Service, emit); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return nil, err
	}
	// The swarm answers task by task; with timestamps the lines are merged in time order.
	if timestamps {
		at := func(l sw.LogLine) time.Time { t, _ := time.Parse(time.RFC3339Nano, l.Time); return t }
		sort.SliceStable(lines, func(i, j int) bool { return at(lines[i]).Before(at(lines[j])) })
	}
	var buf bytes.Buffer
	for _, l := range lines {
		name := names[l.TaskID]
		if name == "" {
			name = l.TaskID
		}
		if l.Time != "" {
			buf.WriteString(l.Time + " ")
		}
		buf.WriteString(name + "  " + l.Text + "\n")
	}
	return api.GetSwarmServiceLogs200TextResponse(buf.String()), nil
}

// demuxServiceLogs splits a service log stream into lines.
func demuxServiceLogs(rc io.Reader, s swarm.Service, emit func(logMessage)) error {
	stdout := &lineSplitter{stream: "stdout", emit: emit}
	stderr := &lineSplitter{stream: "stderr", emit: emit}
	var err error
	if cs := s.Spec.TaskTemplate.ContainerSpec; cs != nil && cs.TTY {
		_, err = io.Copy(stdout, rc)
	} else {
		_, err = stdcopy.StdCopy(stdout, stderr, rc)
	}
	stdout.flush()
	stderr.flush()
	return err
}

// swarmStackOf groups services by their stack label.
func swarmStackOf(services []swarm.Service) map[string][]swarm.Service {
	out := map[string][]swarm.Service{}
	for _, s := range services {
		if ns := s.Spec.Labels[sw.StackLabel]; ns != "" {
			out[ns] = append(out[ns], s)
		}
	}
	return out
}

func toAPISwarmStack(name string, services []swarm.Service, rec *store.SwarmStack) api.SwarmStack {
	st := api.SwarmStack{Name: name, Services: len(services)}
	for _, s := range services {
		st.Desired += sw.Desired(s)
		if s.ServiceStatus != nil {
			st.Running += int(s.ServiceStatus.RunningTasks) //nolint:gosec // task counts are small
		}
	}
	if rec != nil {
		st.Managed = true
		st.Revision = ptr(int(rec.Revision))
		st.DeployedAt = ptr(rec.DeployedAt)
		st.DeployedBy = nonEmpty(rec.DeployedBy)
	}
	return st
}

func (h *handlers) ListSwarmStacks(ctx context.Context, req api.ListSwarmStacksRequestObject) (api.ListSwarmStacksResponseObject, error) {
	c, e, err := h.swarmEngine(ctx, auth.PermSwarmRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	res, err := c.ServiceList(ctx, client.ServiceListOptions{Status: true, Filters: make(client.Filters).Add("label", sw.StackLabel)})
	if err != nil {
		return nil, swarmError(err, "Service")
	}
	groups := swarmStackOf(res.Items)
	recs, err := h.opts.Store.ListSwarmStacks(ctx, e.ID)
	if err != nil {
		return nil, err
	}
	byName := map[string]*store.SwarmStack{}
	for i := range recs {
		byName[recs[i].Name] = &recs[i]
		if _, ok := groups[recs[i].Name]; !ok {
			groups[recs[i].Name] = nil // deployed by CON10ER, removed elsewhere: keep it to deploy again
		}
	}
	out := make(api.ListSwarmStacks200JSONResponse, 0, len(groups))
	for _, name := range slices.Sorted(maps.Keys(groups)) {
		out = append(out, toAPISwarmStack(name, groups[name], byName[name]))
	}
	return out, nil
}

func (h *handlers) GetSwarmStack(ctx context.Context, req api.GetSwarmStackRequestObject) (api.GetSwarmStackResponseObject, error) {
	c, e, err := h.swarmEngine(ctx, auth.PermSwarmRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	services, tasks, err := listServicesAndTasks(ctx, c, make(client.Filters).Add("label", sw.StackLabel+"="+req.StackName))
	if err != nil {
		return nil, err
	}
	var rec *store.SwarmStack
	if r, err := h.opts.Store.GetSwarmStack(ctx, e.ID, req.StackName); err == nil {
		rec = &r
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if rec == nil && len(services) == 0 {
		return nil, errStatus(http.StatusNotFound, "not_found", "Stack nicht gefunden")
	}
	base := toAPISwarmStack(req.StackName, services, rec)
	out := api.SwarmStackDetail{Name: base.Name, Services: base.Services, Running: base.Running, Desired: base.Desired,
		Managed: base.Managed, Revision: base.Revision, DeployedAt: base.DeployedAt, DeployedBy: base.DeployedBy,
		ServiceList: make([]api.SwarmService, 0, len(services))}
	if rec != nil {
		out.Compose, out.Env = ptr(rec.Compose), ptr(rec.Env)
	}
	now := time.Now()
	for _, s := range services {
		out.ServiceList = append(out.ServiceList, toAPIService(s, tasks, now))
	}
	return api.GetSwarmStack200JSONResponse(out), nil
}

// composeImages lists the images of the services of a compose file.
func composeImages(src string) []string {
	var out []string
	for _, block := range composeServices(src) {
		if im := serviceBlockImage(block); im != "" && !slices.Contains(out, im) {
			out = append(out, im)
		}
	}
	sort.Strings(out)
	return out
}

func (h *handlers) DeploySwarmStack(ctx context.Context, req api.DeploySwarmStackRequestObject) (api.DeploySwarmStackResponseObject, error) {
	_, e, err := h.swarmEngine(ctx, auth.PermStackDeploy, req.EnvId)
	if err != nil {
		return nil, err
	}
	if h.opts.SwarmCLI == nil {
		return nil, errSwarmCLIAbsent
	}
	name := req.StackName
	if !sw.ValidStackName(name) {
		return nil, badRequest("Stack-Name: Kleinbuchstaben, Ziffern, - und _, höchstens 63 Zeichen")
	}
	b := req.Body
	if strings.TrimSpace(b.Compose) == "" {
		return nil, badRequest("Die Compose-Datei ist leer")
	}
	if len(b.Compose) > maxStackFile || len(deref(b.Env)) > maxStackFile {
		return nil, badRequest("Die Datei ist zu groß")
	}
	vars, bad := sw.ParseEnv(deref(b.Env))
	if bad > 0 {
		return nil, badRequest(fmt.Sprintf("Variablen, Zeile %d: erwartet NAME=Wert", bad))
	}
	host, err := h.dockerHostFor(e)
	if err != nil {
		return nil, err
	}
	prune := b.Prune == nil || *b.Prune
	var out bytes.Buffer
	dctx, cancel := context.WithTimeout(ctx, swarmStackTimeout)
	defer cancel()
	err = h.opts.SwarmCLI.Deploy(dctx, host, sw.Deployment{Name: name, Compose: b.Compose, Env: vars, Prune: prune,
		DockerConfig: h.dockerConfigFor(ctx, e.ID, composeImages(b.Compose))}, &out)
	output := strings.TrimSpace(out.String())
	entry := auditEntry{Action: "swarm.stack.deploy", ResourceType: "swarm-stack", ResourceID: name, ResourceName: name,
		EnvironmentID: e.ID, Outcome: outcomeSuccess, Details: map[string]any{"prune": prune, "images": composeImages(b.Compose)}}
	if err != nil {
		entry.Outcome, entry.Details["error"] = "failure", lastLine(output)
		h.audit(ctx, entry)
		msg := "docker stack deploy ist fehlgeschlagen"
		if l := lastLine(output); l != "" {
			msg += ": " + l
		}
		return nil, errStatus(http.StatusUnprocessableEntity, "deploy_failed", msg)
	}
	rev, err := h.opts.Store.SaveSwarmStackDeploy(context.WithoutCancel(ctx), store.SwarmStack{EnvironmentID: e.ID, Name: name,
		Compose: b.Compose, Env: deref(b.Env), DeployedAt: time.Now(), DeployedBy: actorName(ctx)})
	if err != nil {
		return nil, err
	}
	entry.Details["revision"] = rev
	h.audit(ctx, entry)
	return api.DeploySwarmStack200JSONResponse{Name: name, Revision: int(rev), Output: output}, nil
}

func (h *handlers) RemoveSwarmStack(ctx context.Context, req api.RemoveSwarmStackRequestObject) (api.RemoveSwarmStackResponseObject, error) {
	_, e, err := h.swarmEngine(ctx, auth.PermStackDeploy, req.EnvId)
	if err != nil {
		return nil, err
	}
	if h.opts.SwarmCLI == nil {
		return nil, errSwarmCLIAbsent
	}
	if !sw.ValidStackName(req.StackName) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Stack nicht gefunden")
	}
	host, err := h.dockerHostFor(e)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	rctx, cancel := context.WithTimeout(ctx, swarmStackTimeout)
	defer cancel()
	err = h.opts.SwarmCLI.Remove(rctx, host, req.StackName, &out)
	entry := auditEntry{Action: "swarm.stack.remove", ResourceType: "swarm-stack", ResourceID: req.StackName, ResourceName: req.StackName,
		EnvironmentID: e.ID, Outcome: outcomeSuccess, Details: map[string]any{}}
	if err != nil {
		entry.Outcome, entry.Details["error"] = "failure", lastLine(out.String())
		h.audit(ctx, entry)
		return nil, errStatus(http.StatusUnprocessableEntity, "remove_failed", "docker stack rm ist fehlgeschlagen: "+lastLine(out.String()))
	}
	if err := h.opts.Store.DeleteSwarmStack(context.WithoutCancel(ctx), e.ID, req.StackName); err != nil {
		return nil, err
	}
	h.audit(ctx, entry)
	return api.RemoveSwarmStack204Response{}, nil
}

func (h *handlers) ListSwarmNetworks(ctx context.Context, req api.ListSwarmNetworksRequestObject) (api.ListSwarmNetworksResponseObject, error) {
	c, _, err := h.swarmEngine(ctx, auth.PermNetworkRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	res, err := c.NetworkList(ctx, client.NetworkListOptions{Filters: make(client.Filters).Add("scope", "swarm")})
	if err != nil {
		return nil, dockerError(err)
	}
	attached := map[string][]string{}
	if svcs, err := c.ServiceList(ctx, client.ServiceListOptions{}); err == nil {
		for _, s := range svcs.Items {
			seen := map[string]bool{}
			for _, vip := range s.Endpoint.VirtualIPs {
				seen[vip.NetworkID] = true
			}
			for _, n := range s.Spec.TaskTemplate.Networks {
				seen[n.Target] = true
			}
			for id := range seen {
				attached[id] = append(attached[id], s.Spec.Name)
			}
		}
	}
	out := make(api.ListSwarmNetworks200JSONResponse, 0, len(res.Items))
	for _, n := range res.Items {
		services := append(attached[n.ID], attached[n.Name]...)
		sort.Strings(services)
		out = append(out, toAPISwarmNetwork(n.Network, slices.Compact(services)))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func toAPISwarmNetwork(n network.Network, services []string) api.SwarmNetwork {
	subnets := []string{}
	for _, cfg := range n.IPAM.Config {
		if cfg.Subnet.IsValid() {
			subnets = append(subnets, cfg.Subnet.String())
		}
	}
	if services == nil {
		services = []string{}
	}
	_, encrypted := n.Options["encrypted"]
	out := api.SwarmNetwork{Id: n.ID, Name: n.Name, Driver: n.Driver, Scope: n.Scope, Attachable: n.Attachable,
		Internal: n.Internal, Ingress: n.Ingress, Encrypted: ptr(encrypted), Subnets: &subnets, Services: services,
		Stack: nonEmpty(n.Labels[sw.StackLabel])}
	if !n.Created.IsZero() {
		out.Created = ptr(n.Created)
	}
	return out
}

func (h *handlers) CreateSwarmNetwork(ctx context.Context, req api.CreateSwarmNetworkRequestObject) (api.CreateSwarmNetworkResponseObject, error) {
	c, e, err := h.swarmEngine(ctx, auth.PermNetworkManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	b := req.Body
	name := strings.TrimSpace(b.Name)
	if !serviceNameRe.MatchString(name) {
		return nil, badRequest("Name: Buchstaben, Ziffern, Punkt, Binde- und Unterstrich, höchstens 63 Zeichen")
	}
	opts := client.NetworkCreateOptions{Driver: "overlay", Scope: "swarm", Attachable: deref(b.Attachable), Internal: deref(b.Internal)}
	if deref(b.Encrypted) {
		opts.Options = map[string]string{"encrypted": ""}
	}
	if s := strings.TrimSpace(deref(b.Subnet)); s != "" {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, badRequest("Subnetz als CIDR angeben, z. B. 10.20.0.0/24")
		}
		opts.IPAM = &network.IPAM{Config: []network.IPAMConfig{{Subnet: p.Masked()}}}
	}
	res, err := c.NetworkCreate(ctx, name, opts)
	entry := auditEntry{Action: "swarm.network.create", ResourceType: "network", ResourceName: name, EnvironmentID: e.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"driver": "overlay", "attachable": opts.Attachable, "encrypted": deref(b.Encrypted)}}
	if err != nil {
		entry.Outcome, entry.Details["error"] = "failure", cleanDockerMessage(err)
		h.audit(ctx, entry)
		return nil, swarmError(err, "Netzwerk")
	}
	entry.ResourceID = res.ID
	h.audit(ctx, entry)
	n, err := c.NetworkInspect(ctx, res.ID, client.NetworkInspectOptions{})
	if err != nil {
		return nil, dockerError(err)
	}
	return api.CreateSwarmNetwork201JSONResponse(toAPISwarmNetwork(n.Network.Network, nil)), nil
}

// objectUsers maps config or secret IDs to the services that use them.
func objectUsers(ctx context.Context, c *client.Client, secrets bool) map[string][]string {
	out := map[string][]string{}
	res, err := c.ServiceList(ctx, client.ServiceListOptions{})
	if err != nil {
		return out
	}
	for _, s := range res.Items {
		cs := s.Spec.TaskTemplate.ContainerSpec
		if cs == nil {
			continue
		}
		if secrets {
			for _, r := range cs.Secrets {
				out[r.SecretID] = append(out[r.SecretID], s.Spec.Name)
			}
		} else {
			for _, r := range cs.Configs {
				out[r.ConfigID] = append(out[r.ConfigID], s.Spec.Name)
			}
		}
	}
	return out
}

func toAPISwarmObject(id string, meta swarm.Meta, a swarm.Annotations, users []string) api.SwarmObject {
	if users == nil {
		users = []string{}
	}
	sort.Strings(users)
	o := api.SwarmObject{Id: id, Name: a.Name, Services: users, Stack: nonEmpty(a.Labels[sw.StackLabel])}
	if !meta.CreatedAt.IsZero() {
		o.CreatedAt = ptr(meta.CreatedAt)
	}
	if !meta.UpdatedAt.IsZero() {
		o.UpdatedAt = ptr(meta.UpdatedAt)
	}
	if len(a.Labels) > 0 {
		o.Labels = ptr(maps.Clone(a.Labels))
	}
	return o
}

func validObjectInput(b *api.SwarmObjectCreate) (string, error) {
	name := strings.TrimSpace(b.Name)
	if !objectNameRe.MatchString(name) {
		return "", badRequest("Name: Buchstaben, Ziffern, Punkt, Binde- und Unterstrich, höchstens 64 Zeichen")
	}
	if b.Data == "" {
		return "", badRequest("Der Inhalt ist leer")
	}
	if len(b.Data) > 500*1024 {
		return "", badRequest("Der Inhalt ist größer als 500 KB")
	}
	return name, nil
}

func (h *handlers) ListSwarmConfigs(ctx context.Context, req api.ListSwarmConfigsRequestObject) (api.ListSwarmConfigsResponseObject, error) {
	c, _, err := h.swarmEngine(ctx, auth.PermSwarmRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	res, err := c.ConfigList(ctx, client.ConfigListOptions{})
	if err != nil {
		return nil, swarmError(err, "Config")
	}
	users := objectUsers(ctx, c, false)
	out := make(api.ListSwarmConfigs200JSONResponse, 0, len(res.Items))
	for _, o := range res.Items {
		out = append(out, toAPISwarmObject(o.ID, o.Meta, o.Spec.Annotations, users[o.ID]))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (h *handlers) CreateSwarmConfig(ctx context.Context, req api.CreateSwarmConfigRequestObject) (api.CreateSwarmConfigResponseObject, error) {
	c, e, err := h.swarmEngine(ctx, auth.PermSwarmManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	name, err := validObjectInput(req.Body)
	if err != nil {
		return nil, err
	}
	res, err := c.ConfigCreate(ctx, client.ConfigCreateOptions{Spec: swarm.ConfigSpec{Annotations: swarm.Annotations{Name: name},
		Data: []byte(req.Body.Data)}})
	entry := auditEntry{Action: "swarm.config.create", ResourceType: "swarm-config", ResourceName: name, EnvironmentID: e.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"bytes": len(req.Body.Data)}}
	if err != nil {
		entry.Outcome, entry.Details["error"] = "failure", cleanDockerMessage(err)
		h.audit(ctx, entry)
		return nil, swarmError(err, "Config")
	}
	entry.ResourceID = res.ID
	h.audit(ctx, entry)
	o, err := c.ConfigInspect(ctx, res.ID, client.ConfigInspectOptions{})
	if err != nil {
		return nil, swarmError(err, "Config")
	}
	return api.CreateSwarmConfig201JSONResponse(toAPISwarmObject(o.Config.ID, o.Config.Meta, o.Config.Spec.Annotations, nil)), nil
}

func (h *handlers) RemoveSwarmConfig(ctx context.Context, req api.RemoveSwarmConfigRequestObject) (api.RemoveSwarmConfigResponseObject, error) {
	c, e, err := h.swarmEngine(ctx, auth.PermSwarmManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	o, err := c.ConfigInspect(ctx, req.ObjectId, client.ConfigInspectOptions{})
	if err != nil {
		return nil, swarmError(err, "Config")
	}
	_, err = c.ConfigRemove(ctx, o.Config.ID, client.ConfigRemoveOptions{})
	if err := h.auditRemoval(ctx, "swarm.config.remove", "swarm-config", o.Config.ID, o.Config.Spec.Name, e.ID, err); err != nil {
		return nil, swarmError(err, "Config")
	}
	return api.RemoveSwarmConfig204Response{}, nil
}

func (h *handlers) auditRemoval(ctx context.Context, action, typ, id, name, envID string, err error) error {
	entry := auditEntry{Action: action, ResourceType: typ, ResourceID: id, ResourceName: name, EnvironmentID: envID, Outcome: outcomeSuccess}
	if err != nil {
		entry.Outcome, entry.Details = "failure", map[string]any{"error": cleanDockerMessage(err)}
	}
	h.audit(ctx, entry)
	return err
}

func (h *handlers) ListSwarmSecrets(ctx context.Context, req api.ListSwarmSecretsRequestObject) (api.ListSwarmSecretsResponseObject, error) {
	c, _, err := h.swarmEngine(ctx, auth.PermSwarmRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	res, err := c.SecretList(ctx, client.SecretListOptions{})
	if err != nil {
		return nil, swarmError(err, "Secret")
	}
	users := objectUsers(ctx, c, true)
	out := make(api.ListSwarmSecrets200JSONResponse, 0, len(res.Items))
	for _, o := range res.Items {
		out = append(out, toAPISwarmObject(o.ID, o.Meta, o.Spec.Annotations, users[o.ID]))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (h *handlers) CreateSwarmSecret(ctx context.Context, req api.CreateSwarmSecretRequestObject) (api.CreateSwarmSecretResponseObject, error) {
	c, e, err := h.swarmEngine(ctx, auth.PermSwarmManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	name, err := validObjectInput(req.Body)
	if err != nil {
		return nil, err
	}
	res, err := c.SecretCreate(ctx, client.SecretCreateOptions{Spec: swarm.SecretSpec{Annotations: swarm.Annotations{Name: name},
		Data: []byte(req.Body.Data)}})
	// The value never goes into the audit log, only its size.
	entry := auditEntry{Action: "swarm.secret.create", ResourceType: "swarm-secret", ResourceName: name, EnvironmentID: e.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"bytes": len(req.Body.Data)}}
	if err != nil {
		entry.Outcome, entry.Details["error"] = "failure", cleanDockerMessage(err)
		h.audit(ctx, entry)
		return nil, swarmError(err, "Secret")
	}
	entry.ResourceID = res.ID
	h.audit(ctx, entry)
	o, err := c.SecretInspect(ctx, res.ID, client.SecretInspectOptions{})
	if err != nil {
		return nil, swarmError(err, "Secret")
	}
	return api.CreateSwarmSecret201JSONResponse(toAPISwarmObject(o.Secret.ID, o.Secret.Meta, o.Secret.Spec.Annotations, nil)), nil
}

func (h *handlers) RemoveSwarmSecret(ctx context.Context, req api.RemoveSwarmSecretRequestObject) (api.RemoveSwarmSecretResponseObject, error) {
	c, e, err := h.swarmEngine(ctx, auth.PermSwarmManage, req.EnvId)
	if err != nil {
		return nil, err
	}
	o, err := c.SecretInspect(ctx, req.ObjectId, client.SecretInspectOptions{})
	if err != nil {
		return nil, swarmError(err, "Secret")
	}
	_, err = c.SecretRemove(ctx, o.Secret.ID, client.SecretRemoveOptions{})
	if err := h.auditRemoval(ctx, "swarm.secret.remove", "swarm-secret", o.Secret.ID, o.Secret.Spec.Name, e.ID, err); err != nil {
		return nil, swarmError(err, "Secret")
	}
	return api.RemoveSwarmSecret204Response{}, nil
}
