package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/edgeproxy"
	"github.com/callmetechie/con10er/internal/kube"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/runtimes"
	"github.com/callmetechie/con10er/internal/store"
)

// All platforms (M31): CON10ER Edge and the GateControl gateways for Docker
// Swarm and Kubernetes, Podman next to Docker.
//
//   - Swarm: Edge reaches the tasks of a service in an attachable overlay
//     network, through the agent on a manager (its container joins the
//     network) or, when CON10ER itself runs as a container on the manager,
//     directly. The GateControl gateway is a container on the manager in the
//     same networks. Networks that are not attachable are shown as a hint.
//   - Kubernetes: CON10ER deploys the agent image as Deployment
//     con10er-agent in the namespace con10er-system (mode kube-proxy, with a
//     NetworkPolicy that allows only the targets of the routes) and Edge
//     reaches it through a port forward of the API server; the targets are
//     <service>.<namespace>.svc.
//   - Podman: like Docker over its Docker-compatible socket; rootless is
//     detected and shown.

// settingKubeToken is the prefix of the sealed token of the Edge agent of
// a cluster (per environment).
const settingKubeToken = "edge.kubeToken." //nolint:gosec // a settings key, not a credential

const kubeTokenAAD = "edge/kube-token/" //nolint:gosec // an AAD label, not a credential

// platformState is what the last rounds found out about the clusters.
type platformState struct {
	mu   sync.Mutex
	kube map[string]*kubeEdge
	pods map[string]cachedPod
	// rootless remembers engines that run rootless (from Info).
	rootless map[string]bool
}

// setRootless remembers whether the engine of an environment runs rootless.
func (s *platformState) setRootless(envID string, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rootless == nil {
		s.rootless = map[string]bool{}
	}
	s.rootless[envID] = on
}

func (s *platformState) isRootless(envID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rootless[envID]
}

// rootlessInfo reports whether Info describes a rootless engine.
func rootlessInfo(opts []string) bool {
	return slices.ContainsFunc(opts, func(s string) bool { return strings.Contains(s, "name=rootless") })
}

// kubeEdge is the state of the Edge agent in one cluster.
type kubeEdge struct {
	status   kube.EdgeAgentStatus
	err      string
	problems map[string]string // route ID → problem
	targets  int
	checked  time.Time
}

type cachedPod struct {
	name string
	at   time.Time
}

func (s *platformState) kubeState(envID string) (kubeEdge, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.kube[envID]
	if !ok {
		return kubeEdge{}, false
	}
	return *k, true
}

func (s *platformState) setKube(envID string, k *kubeEdge) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kube == nil {
		s.kube = map[string]*kubeEdge{}
	}
	s.kube[envID] = k
}

// selfInContainer reports whether CON10ER runs in a container.
func selfInContainer() bool {
	for _, f := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(f); err == nil {
			return true
		}
	}
	return false
}

// swarmEdgeState says how Edge reaches the services of a swarm.
func (h *handlers) swarmEdgeState(env store.Environment) (state, problem string) {
	switch env.Kind {
	case store.EnvironmentLocal, store.EnvironmentSocket:
		if !selfInContainer() && !h.opts.Edge.SwarmDirect {
			return "unsupported", "CON10ER läuft nicht als Container und erreicht die Overlay-Netze des Swarms nicht; verbinde den Manager über den Agenten"
		}
		return "edge_direct", ""
	case store.EnvironmentAgent:
		if h.opts.Hub == nil || !h.opts.Hub.Online(env.ID) {
			return "agent_offline", ""
		}
		info, _ := h.opts.Hub.Info(env.ID)
		if !info.HasCapability(edgeproxy.SwarmCapability) {
			v := info.AgentVersion
			if v == "" {
				v = "unbekannt"
			}
			return "agent_update", "Agent aktualisieren: Version " + v + " erreicht die Dienste eines Swarms noch nicht"
		}
		return "edge_agent_manager", ""
	}
	return "needs_agent", "Braucht Agent: der Manager ist per Docker-TCP ohne Agent angebunden; CON10ER Edge leitet über den Agenten auf dem Manager weiter"
}

// ---- Kubernetes ----

// kubeEdgeToken returns the shared token of the Edge agent of a cluster
// (created on first use, sealed in the settings).
func (h *handlers) kubeEdgeToken(ctx context.Context, envID string) (string, error) {
	if h.opts.Secrets == nil {
		return "", errors.New("kein Schlüssel für Secrets konfiguriert")
	}
	key := settingKubeToken + envID
	if v, ok, err := h.opts.Store.LookupSetting(ctx, key); err == nil && ok {
		if raw, err := base64.StdEncoding.DecodeString(v); err == nil {
			if tok, err := h.opts.Secrets.Open(raw, kubeTokenAAD+envID); err == nil {
				return string(tok), nil
			}
		}
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	tok := base64.RawURLEncoding.EncodeToString(b)
	if err := h.opts.Store.SetSetting(ctx, key, base64.StdEncoding.EncodeToString(h.opts.Secrets.Seal([]byte(tok), kubeTokenAAD+envID))); err != nil {
		return "", err
	}
	return tok, nil
}

// kubeAgentImage is the image of the Edge agent in clusters.
func (h *handlers) kubeAgentImage() string {
	if h.opts.Edge.KubeAgentImage != "" {
		return h.opts.Edge.KubeAgentImage
	}
	if h.opts.AgentImage != "" {
		return h.opts.AgentImage
	}
	return DefaultAgentImage()
}

// kubeEdgeRound deploys or updates the Edge agent in every cluster with
// routes and returns the problems of its routes (Service missing, without
// selector or port, namespace out of scope, agent not deployable).
func (h *handlers) kubeEdgeRound(ctx context.Context, rows []store.ProxyRoute, envs map[string]store.Environment) map[string]string {
	problems := map[string]string{}
	byEnv := map[string][]store.ProxyRoute{}
	for _, r := range rows {
		env, ok := envs[r.EnvironmentID]
		if !ok || env.Runtime != string(runtimes.Kubernetes) || r.TargetKind != routes.TargetService || !r.Enabled {
			continue
		}
		byEnv[env.ID] = append(byEnv[env.ID], r)
	}
	for envID, rs := range byEnv {
		k := h.kubeEdgeApply(ctx, envs[envID], rs)
		h.plat.setKube(envID, k)
		for id, p := range k.problems {
			problems[id] = p
		}
	}
	return problems
}

func (h *handlers) kubeEdgeApply(ctx context.Context, env store.Environment, rs []store.ProxyRoute) *kubeEdge {
	k := &kubeEdge{problems: map[string]string{}, checked: time.Now()}
	fail := func(msg string) *kubeEdge {
		k.err = msg
		for _, r := range rs {
			k.problems[r.ID] = msg
		}
		return k
	}
	c, err := h.kubeConnect(env)
	if err != nil {
		return fail(errMessage(err))
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var refs []kube.ServiceRef
	refOf := map[string]kube.ServiceRef{}
	for _, r := range rs {
		ref := kube.ServiceRef{Namespace: r.TargetProject, Service: r.TargetService, Port: r.TargetPort}
		refs = append(refs, ref)
		refOf[r.ID] = ref
	}
	targets, tp := c.EdgeTargets(cctx, refs)
	for id, ref := range refOf {
		if p, ok := tp[ref]; ok {
			k.problems[id] = p
		}
	}
	k.targets = len(targets)
	tok, err := h.kubeEdgeToken(ctx, env.ID)
	if err != nil {
		return fail(err.Error())
	}
	spec := kube.EdgeAgentSpec{Image: h.kubeAgentImage(), Token: tok, Targets: targets}
	st, err := c.GetEdgeAgent(cctx)
	if err != nil {
		return fail(kubeEdgeMessage(err, env))
	}
	if !st.Exists || st.Spec != spec.Hash() {
		if err := c.ApplyEdgeAgent(cctx, spec); err != nil {
			h.audit(ctx, auditEntry{Action: "edge.kubernetes.apply", ResourceType: "environment", ResourceID: env.ID, ResourceName: env.Name,
				EnvironmentID: env.ID, Outcome: outcomeFailure, Details: map[string]any{"error": err.Error()}})
			return fail(kubeEdgeMessage(err, env))
		}
		h.audit(ctx, auditEntry{Action: "edge.kubernetes.apply", ResourceType: "environment", ResourceID: env.ID, ResourceName: env.Name,
			EnvironmentID: env.ID, Outcome: outcomeSuccess, Details: map[string]any{"namespace": kube.SystemNamespace,
				"image": spec.Image, "targets": len(targets)}})
		if st, err = c.GetEdgeAgent(cctx); err != nil {
			return fail(kubeEdgeMessage(err, env))
		}
	}
	k.status = st
	return k
}

func kubeEdgeMessage(err error, env store.Environment) string {
	var oos kube.ErrOutOfScope
	if errors.As(err, &oos) {
		return "Der Namespace " + kube.SystemNamespace + " liegt außerhalb des Zugriffs dieser Umgebung; gib ihn in den Zugangsdaten frei"
	}
	return kube.Message(err, env.DockerHost)
}

// dialKube connects to a Service of a cluster through the Edge agent.
func (h *handlers) dialKube(ctx context.Context, t edge.Target) (net.Conn, error) {
	env, err := h.opts.Store.GetEnvironment(store.Unscoped(ctx), t.EnvID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", edge.ErrOffline, err)
	}
	c, err := h.kubeConnect(env)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", edge.ErrOffline, err)
	}
	tok, err := h.kubeEdgeToken(store.Unscoped(ctx), env.ID)
	if err != nil {
		return nil, err
	}
	pod, err := h.kubeAgentPod(ctx, c, env.ID, false)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", edge.ErrOffline, err)
	}
	stream, err := c.DialPod(ctx, kube.SystemNamespace, pod, kube.EdgeAgentPort)
	if err != nil {
		// The pod may be gone (rollout): ask again once.
		if pod, err = h.kubeAgentPod(ctx, c, env.ID, true); err != nil {
			return nil, fmt.Errorf("%w: %w", edge.ErrOffline, err)
		}
		if stream, err = c.DialPod(ctx, kube.SystemNamespace, pod, kube.EdgeAgentPort); err != nil {
			return nil, fmt.Errorf("%w: %w", edge.ErrOffline, err)
		}
	}
	return edgeproxy.Open(ctx, stream, edgeproxy.Request{Mode: edgeproxy.ModeKubernetes, Project: t.Project, Service: t.Service,
		Port: t.Port, Token: tok})
}

// kubeAgentPod returns a ready pod of the Edge agent (cached for 30 s).
func (h *handlers) kubeAgentPod(ctx context.Context, c *kube.Client, envID string, fresh bool) (string, error) {
	s := &h.plat
	s.mu.Lock()
	cp, ok := s.pods[envID]
	s.mu.Unlock()
	if ok && !fresh && time.Since(cp.at) < 30*time.Second {
		return cp.name, nil
	}
	pod, err := c.ReadyPod(ctx, kube.SystemNamespace, kube.EdgeAgentSelector)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	if s.pods == nil {
		s.pods = map[string]cachedPod{}
	}
	s.pods[envID] = cachedPod{name: pod, at: time.Now()}
	s.mu.Unlock()
	return pod, nil
}

// ---- host list ----

// swarmHints lists the overlay networks of stacks on a swarm that are not
// attachable (Edge and the gateway cannot reach the services in them).
func swarmHints(ctx context.Context, c *client.Client) []api.IngressNetworkHint {
	res, err := c.NetworkList(ctx, client.NetworkListOptions{Filters: client.Filters{}.Add("driver", "overlay")})
	if err != nil {
		return nil
	}
	out := []api.IngressNetworkHint{}
	for _, n := range res.Items {
		stack := n.Labels[edgeproxy.StackLabel]
		if n.Ingress || n.Attachable || stack == "" {
			continue
		}
		out = append(out, api.IngressNetworkHint{Network: n.Name, Stack: stack, ComposeName: strings.TrimPrefix(n.Name, stack+"_")})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Network < out[j].Network })
	return out
}

// platformDetails fills the platform part of an entry of the host list.
func (h *handlers) platformDetails(ctx context.Context, e store.Environment, ih *api.IngressHost, mode string) {
	rt := runtimes.Runtime(e.Runtime)
	switch rt {
	case runtimes.Kubernetes:
		kd := api.IngressKubernetes{Namespace: kube.SystemNamespace, Deployment: kube.EdgeAgentName, Port: kube.EdgeAgentPort,
			TargetPattern: "<dienst>.<namespace>.svc"}
		if e.RuntimeVersion != "" {
			ih.RuntimeVersion = ptr(e.RuntimeVersion)
		}
		if k, ok := h.plat.kubeState(e.ID); ok {
			kd.Deployed = ptr(k.status.Exists)
			kd.Ready, kd.Desired = ptr(k.status.Ready), ptr(k.status.Desired)
			kd.NetworkPolicy = ptr(k.status.Policy)
			kd.PolicyTargets = ptr(k.status.PolicyTargets)
			if k.err != "" {
				kd.Message = ptr(k.err)
			}
		} else if mode == IngressEdge {
			// Not deployed yet (no route): read what is there.
			if c, err := h.kubeConnect(e); err == nil {
				cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				st, err := c.GetEdgeAgent(cctx)
				cancel()
				if err == nil {
					kd.Deployed, kd.Ready, kd.Desired = ptr(st.Exists), ptr(st.Ready), ptr(st.Desired)
					kd.NetworkPolicy, kd.PolicyTargets = ptr(st.Policy), ptr(st.PolicyTargets)
				}
			}
		}
		ih.Kubernetes = &kd
	case runtimes.Swarm:
		if c, err := h.opts.Docker.Get(e.ID); err == nil {
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if info, err := c.Info(cctx, client.InfoOptions{}); err == nil {
				ih.Nodes = ptr(info.Info.Swarm.Nodes)
				ih.RuntimeVersion = ptr(info.Info.ServerVersion)
			}
			if hints := swarmHints(cctx, c); hints != nil {
				ih.Networks = &hints
			}
		}
	default:
		if e.Kind == environmentKubernetes {
			return
		}
		if c, err := h.opts.Docker.Get(e.ID); err == nil {
			cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			if info, err := c.Info(cctx, client.InfoOptions{}); err == nil {
				rl := rootlessInfo(info.Info.SecurityOptions)
				h.plat.setRootless(e.ID, rl)
				ih.Rootless = ptr(rl)
				ih.RuntimeVersion = nonEmpty(e.RuntimeVersion)
			}
		}
	}
}
