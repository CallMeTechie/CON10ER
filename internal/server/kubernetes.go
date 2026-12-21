package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/kube"
	"github.com/callmetechie/con10er/internal/runtimes"
	"github.com/callmetechie/con10er/internal/secrets"
	"github.com/callmetechie/con10er/internal/store"
)

// Kubernetes (M22). A cluster is an environment of kind "kubernetes"; its
// credentials (token or kubeconfig plus the namespace scope) are sealed in
// the tls column with their own AAD, docker_host holds the API server URL.
// Clients are created on first use and kept in kube.Registry.
//
// Permissions reuse the container and stack permissions of the
// environment: container:read lists everything, container:logs reads pod
// logs, container:exec opens a terminal in a pod, container:restart
// restarts workloads, stack:deploy scales and applies manifests.

// environmentKubernetes is the kind of Kubernetes environments.
const environmentKubernetes = "kubernetes"

func kubeAAD(envID string) string { return "environment-kube/" + envID }

func sealKube(box *secrets.Box, envID string, c kube.Credentials) ([]byte, error) {
	if box == nil {
		return nil, errors.New("secret key not configured")
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return box.Seal(raw, kubeAAD(envID)), nil
}

func openKube(box *secrets.Box, envID string, sealed []byte) (kube.Credentials, error) {
	var c kube.Credentials
	if box == nil {
		return c, errors.New("secret key not configured")
	}
	if len(sealed) == 0 {
		return c, errors.New("no Kubernetes credentials stored")
	}
	raw, err := box.Open(sealed, kubeAAD(envID))
	if err != nil {
		return c, fmt.Errorf("kubernetes credentials cannot be decrypted (wrong CON10ER_SECRET_KEY?): %w", err)
	}
	err = json.Unmarshal(raw, &c)
	return c, err
}

// kubeRegistry is the registry of the handlers (created on first use).
func (h *handlers) kubeRegistry() *kube.Registry {
	h.kubeOnce.Do(func() { h.kube = kube.NewRegistry() })
	return h.kube
}

// kubeClient returns the client of a Kubernetes environment after checking
// perm for it.
func (h *handlers) kubeClient(ctx context.Context, perm, envID string) (*kube.Client, store.Environment, error) {
	if _, err := requireEnv(ctx, perm, envID); err != nil {
		return nil, store.Environment{}, err
	}
	e, err := h.opts.Store.GetEnvironment(ctx, envID)
	if err != nil {
		return nil, e, envNotFound(err)
	}
	c, err := h.kubeConnect(e)
	return c, e, err
}

// kubeConnect returns the (cached) client of an environment.
func (h *handlers) kubeConnect(e store.Environment) (*kube.Client, error) {
	if e.Kind != environmentKubernetes {
		return nil, errStatus(http.StatusConflict, "not_kubernetes", "Diese Umgebung ist kein Kubernetes-Cluster")
	}
	reg := h.kubeRegistry()
	if c, ok := reg.Get(e.ID); ok {
		return c, nil
	}
	creds, err := openKube(h.opts.Secrets, e.ID, e.TLS)
	if err != nil {
		return nil, err
	}
	c, err := kube.New(creds)
	if err != nil {
		return nil, errStatus(http.StatusServiceUnavailable, "environment_unavailable", kube.Message(err, e.DockerHost))
	}
	reg.Set(e.ID, c)
	return c, nil
}

// kubeError maps errors of the Kubernetes API to API errors.
func kubeError(err error, server string) error {
	if err == nil {
		return nil
	}
	var he *httpError
	if errors.As(err, &he) {
		return err
	}
	var oos kube.ErrOutOfScope
	switch {
	case errors.Is(err, context.Canceled):
		// The browser went away (e.g. navigated on); nothing to report.
		return errStatus(499, "canceled", "Anfrage abgebrochen")
	case errors.As(err, &oos):
		return errStatus(http.StatusForbidden, "out_of_scope", oos.Error())
	case errors.Is(err, kube.ErrInvalid):
		return badRequest(kube.InvalidMessage(err))
	case apierrors.IsNotFound(err):
		return errStatus(http.StatusNotFound, "not_found", kube.Message(err, server))
	case apierrors.IsForbidden(err):
		return errStatus(http.StatusForbidden, "cluster_forbidden", kube.Message(err, server))
	case apierrors.IsConflict(err), apierrors.IsAlreadyExists(err):
		return errStatus(http.StatusConflict, "conflict", kube.Message(err, server))
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		return badRequest(kube.Message(err, server))
	}
	return errStatus(http.StatusBadGateway, "cluster_error", kube.Message(err, server))
}

// kubeCredentials converts the API connection into credentials.
func kubeCredentials(c api.KubernetesConnection) (kube.Credentials, error) {
	creds := kube.Credentials{}
	switch c.Auth {
	case api.KubernetesConnectionAuthToken:
		creds.Server, creds.CA, creds.Token = deref(c.Server), deref(c.Ca), deref(c.Token)
	case api.KubernetesConnectionAuthKubeconfig:
		creds.Kubeconfig, creds.Context = deref(c.Kubeconfig), deref(c.Context)
		if strings.TrimSpace(creds.Kubeconfig) == "" {
			return creds, badRequest("Die Kubeconfig fehlt")
		}
	default:
		return creds, badRequest("auth muss token oder kubeconfig sein")
	}
	if c.Namespaces != nil {
		creds.Namespaces = *c.Namespaces
	}
	creds, err := creds.Normalize()
	if err != nil {
		return creds, badRequest(kube.InvalidMessage(err))
	}
	return creds, nil
}

// kubeCA returns the CA certificate of credentials (token or kubeconfig).
func kubeCA(creds kube.Credentials) string {
	if creds.Kubeconfig == "" {
		return creds.CA
	}
	cfg, err := creds.RESTConfig()
	if err != nil {
		return ""
	}
	return string(cfg.CAData)
}

func (h *handlers) TestKubernetesConnection(ctx context.Context, req api.TestKubernetesConnectionRequestObject) (api.TestKubernetesConnectionResponseObject, error) {
	if _, err := require(ctx, auth.PermEnvironmentManage); err != nil {
		return nil, err
	}
	if err := h.cloudAgentOnly(ctx); err != nil {
		return nil, err
	}
	creds, err := kubeCredentials(*req.Body)
	if err != nil {
		var he *httpError
		if errors.As(err, &he) {
			return api.TestKubernetesConnection200JSONResponse{Ok: false, Message: ptr(he.Message)}, nil
		}
		return nil, err
	}
	out := api.TestKubernetesConnection200JSONResponse{Server: ptr(creds.Endpoint())}
	if ca := kubeCA(creds); ca != "" {
		if ci, err := (runtimes.TLSBundle{CA: ca}).CACert(); err == nil {
			out.CaFingerprint, out.CaExpiresAt = ptr(ci.Fingerprint), ptr(ci.NotAfter)
		}
	}
	if exp := kube.TokenExpiry(creds.BearerToken()); !exp.IsZero() {
		out.TokenExpiresAt = ptr(exp)
	}
	c, err := kube.New(creds)
	if err != nil {
		out.Message = ptr(kube.Message(err, creds.Endpoint()))
		return out, nil
	}
	res, err := c.ProbeDetails(ctx)
	if err != nil {
		h.log.DebugContext(ctx, "kubernetes connection test failed", "server", creds.Endpoint(), "error", err)
		out.Message = ptr(kube.Message(err, creds.Endpoint()))
		return out, nil
	}
	out.Ok = true
	out.Version = ptr(res.Version)
	if res.Nodes >= 0 {
		out.Nodes = ptr(res.Nodes)
	}
	out.Granted = ptr(res.GrantedLabels())
	rights := make([]api.KubernetesNamespaceRights, 0, len(res.Namespaces))
	for _, nr := range res.Namespaces {
		rights = append(rights, api.KubernetesNamespaceRights{Namespace: nr.Namespace, Exists: nr.Exists, Read: nr.Allowed["read"],
			Change: nr.Allowed["change"], Logs: nr.Allowed["logs"], Exec: nr.Allowed["exec"]})
	}
	out.Namespaces = &rights
	if len(res.Warnings) > 0 {
		out.Warnings = ptr(res.Warnings)
	}
	return out, nil
}

func (h *handlers) ListKubernetesNamespaces(ctx context.Context, req api.ListKubernetesNamespacesRequestObject) (api.ListKubernetesNamespacesResponseObject, error) {
	if _, err := require(ctx, auth.PermEnvironmentManage); err != nil {
		return nil, err
	}
	if err := h.cloudAgentOnly(ctx); err != nil {
		return nil, err
	}
	body := *req.Body
	body.Namespaces = nil
	creds, err := kubeCredentials(body)
	out := api.ListKubernetesNamespaces200JSONResponse{Namespaces: []string{}}
	if err != nil {
		var he *httpError
		if errors.As(err, &he) {
			out.Message = ptr(he.Message)
			return out, nil
		}
		return nil, err
	}
	c, err := kube.New(creds)
	if err == nil {
		var ns []string
		if ns, err = c.ListNamespaces(ctx); err == nil {
			out.Ok, out.Namespaces = true, ns
			return out, nil
		}
	}
	msg := kube.Message(err, creds.Endpoint())
	if apierrors.IsForbidden(err) {
		msg = "Das Dienstkonto darf keine Namespaces auflisten (dafür braucht es eine ClusterRole). Trage die Namespaces von Hand ein."
	}
	out.Message = ptr(msg)
	return out, nil
}

func (h *handlers) ListKubeconfigContexts(ctx context.Context, req api.ListKubeconfigContextsRequestObject) (api.ListKubeconfigContextsResponseObject, error) {
	if _, err := require(ctx, auth.PermEnvironmentManage); err != nil {
		return nil, err
	}
	if err := h.cloudAgentOnly(ctx); err != nil {
		return nil, err
	}
	out := api.ListKubeconfigContexts200JSONResponse{Contexts: []api.KubeconfigContext{}}
	if len(req.Body.Kubeconfig) > kube.MaxCredentialSize {
		out.Message = ptr("Die Kubeconfig ist zu groß")
		return out, nil
	}
	list, err := kube.Contexts(req.Body.Kubeconfig)
	if err != nil {
		out.Message = ptr(kube.Message(err, ""))
		return out, nil
	}
	for _, c := range list {
		kc := api.KubeconfigContext{Name: c.Name, Cluster: c.Cluster, Server: c.Server, Current: c.Current}
		if c.Namespace != "" {
			kc.Namespace = ptr(c.Namespace)
		}
		if c.User != "" {
			kc.User = ptr(c.User)
		}
		out.Contexts = append(out.Contexts, kc)
	}
	return out, nil
}

func (h *handlers) CreateKubernetesEnvironment(ctx context.Context, req api.CreateKubernetesEnvironmentRequestObject) (api.CreateKubernetesEnvironmentResponseObject, error) {
	if _, err := require(ctx, auth.PermEnvironmentManage); err != nil {
		return nil, err
	}
	if err := h.cloudAgentOnly(ctx); err != nil {
		return nil, err
	}
	name, err := validEnvName(req.Body.Name)
	if err != nil {
		return nil, err
	}
	if err := h.checkHostLimit(ctx); err != nil {
		return nil, err
	}
	if req.Body.Location != nil || req.Body.Labels != nil {
		if err := validateHostLabelInput(req.Body.Location, req.Body.Labels); err != nil {
			return nil, err
		}
	}
	creds, err := kubeCredentials(req.Body.Connection)
	if err != nil {
		return nil, err
	}
	c, err := kube.New(creds)
	if err != nil {
		return nil, errStatus(http.StatusBadGateway, "connection_failed", kube.Message(err, creds.Endpoint()))
	}
	res, err := c.ProbeDetails(ctx)
	if err != nil {
		return nil, errStatus(http.StatusBadGateway, "connection_failed", kube.Message(err, creds.Endpoint()))
	}
	e := store.Environment{ID: uuid.NewString(), Name: name, Kind: environmentKubernetes, DockerHost: creds.Endpoint(), CreatedAt: time.Now(),
		Runtime: string(runtimes.Kubernetes), Connection: creds.Connection(), RuntimeVersion: res.Version}
	if e.TLS, err = sealKube(h.opts.Secrets, e.ID, creds); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateEnvironment(ctx, e); err != nil {
		return nil, envConflict(err)
	}
	h.kubeRegistry().Set(e.ID, c)
	h.audit(ctx, auditEntry{Action: "environment.create", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name, EnvironmentID: e.ID, Outcome: "success",
		Details: map[string]any{"connection": e.Connection, "runtime": e.Runtime, "endpoint": e.DockerHost, "namespaces": scopeText(creds)}})
	if req.Body.Location != nil || req.Body.Labels != nil {
		if err := h.updateHostLabels(ctx, e, req.Body.Location, req.Body.Labels); err != nil {
			return nil, err
		}
	}
	e, _ = h.opts.Store.GetEnvironment(ctx, e.ID)
	return api.CreateKubernetesEnvironment201JSONResponse(h.describeEnvironment(ctx, e)), nil
}

func scopeText(c kube.Credentials) string {
	if c.AllNamespaces() {
		return "alle"
	}
	return strings.Join(c.Namespaces, ", ")
}

// describeKubernetes fills status and version of a cluster for the
// environment list. It answers from the API server's version endpoint.
func (h *handlers) describeKubernetes(ctx context.Context, e store.Environment, out *api.Environment) {
	out.Endpoint = ptr(e.DockerHost)
	c, err := h.kubeConnect(e)
	if err != nil {
		out.StatusMessage, out.StatusCode = ptr("nicht verbunden"), ptr(api.EnvironmentStatusCodeNotConnected)
		return
	}
	if exp := kube.TokenExpiry(c.Creds.BearerToken()); !exp.IsZero() {
		out.CertificateExpiresAt = ptr(exp)
	}
	vctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	info, err := c.ServerVersion(vctx)
	if err != nil {
		out.StatusMessage, out.StatusCode = ptr("Cluster nicht erreichbar: "+kube.Message(err, e.DockerHost)), ptr(api.EnvironmentStatusCodeDockerUnreachable)
		return
	}
	out.Status = api.EnvironmentStatusOnline
	if info.GitVersion != "" && info.GitVersion != e.RuntimeVersion {
		if err := h.opts.Store.SetEnvironmentRuntime(context.WithoutCancel(ctx), e.ID, string(runtimes.Kubernetes), info.GitVersion); err == nil {
			out.RuntimeVersion = ptr(info.GitVersion)
		}
	}
	if info.Platform != "" {
		out.Architecture = ptr(info.Platform)
	}
}

// kubeForget drops the client of a removed environment.
func (h *handlers) kubeForget(id string) { h.kubeRegistry().Remove(id) }

func kubeNS(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func apiWorkload(w kube.Workload) api.KubernetesWorkload {
	out := api.KubernetesWorkload{Kind: api.KubernetesWorkloadKind(w.Kind), Namespace: w.Namespace, Name: w.Name, Desired: w.Desired,
		Ready: w.Ready, Updated: w.Updated, Available: w.Available, Images: w.Images, CreatedAt: w.CreatedAt}
	if out.Images == nil {
		out.Images = []string{}
	}
	if w.Strategy != "" {
		out.Strategy = ptr(w.Strategy)
	}
	if w.Selector != "" {
		out.Selector = ptr(w.Selector)
	}
	if w.Paused {
		out.Paused = ptr(true)
	}
	return out
}

func apiPod(p kube.Pod) api.KubernetesPod {
	out := api.KubernetesPod{Namespace: p.Namespace, Name: p.Name, Status: p.Status, Phase: p.Phase, Ready: p.Ready, Total: p.Total,
		Restarts: p.Restarts, Node: p.Node, Containers: p.Containers, CreatedAt: p.CreatedAt}
	if out.Containers == nil {
		out.Containers = []string{}
	}
	if p.IP != "" {
		out.Ip = ptr(p.IP)
	}
	if p.Owner != "" {
		out.Owner = ptr(p.Owner)
	}
	if t := p.LastTerm; t != nil {
		out.LastTermination = &api.KubernetesTermination{Container: t.Container, Reason: t.Reason, ExitCode: t.ExitCode}
		if t.Message != "" {
			out.LastTermination.Message = ptr(t.Message)
		}
		if !t.FinishedAt.IsZero() {
			out.LastTermination.FinishedAt = ptr(t.FinishedAt)
		}
	}
	return out
}

func (h *handlers) GetKubernetesOverview(ctx context.Context, req api.GetKubernetesOverviewRequestObject) (api.GetKubernetesOverviewResponseObject, error) {
	c, e, err := h.kubeClient(ctx, auth.PermContainerRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	o, err := c.Overview(ctx)
	if err != nil {
		return nil, kubeError(err, e.DockerHost)
	}
	out := api.GetKubernetesOverview200JSONResponse{Version: o.Version, Namespaces: o.Namespaces, AllNamespaces: o.AllScope,
		Workloads: o.Workloads, Pods: o.Pods, Endpoint: ptr(e.DockerHost)}
	if o.Nodes >= 0 {
		out.Nodes = ptr(o.Nodes)
	}
	if exp := kube.TokenExpiry(c.Creds.BearerToken()); !exp.IsZero() {
		out.TokenExpiresAt = ptr(exp)
	}
	return out, nil
}

func (h *handlers) ListKubernetesWorkloads(ctx context.Context, req api.ListKubernetesWorkloadsRequestObject) (api.ListKubernetesWorkloadsResponseObject, error) {
	c, e, err := h.kubeClient(ctx, auth.PermContainerRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	list, err := c.Workloads(ctx, kubeNS(req.Params.Namespace))
	if err != nil {
		return nil, kubeError(err, e.DockerHost)
	}
	out := make(api.ListKubernetesWorkloads200JSONResponse, 0, len(list))
	for _, w := range list {
		out = append(out, apiWorkload(w))
	}
	return out, nil
}

func (h *handlers) GetKubernetesWorkloadPods(ctx context.Context, req api.GetKubernetesWorkloadPodsRequestObject) (api.GetKubernetesWorkloadPodsResponseObject, error) {
	c, e, err := h.kubeClient(ctx, auth.PermContainerRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	w, pods, err := c.WorkloadPods(ctx, req.Namespace, string(req.Kind), req.Name)
	if err != nil {
		return nil, kubeError(err, e.DockerHost)
	}
	out := api.GetKubernetesWorkloadPods200JSONResponse{Workload: apiWorkload(w), Pods: make([]api.KubernetesPod, 0, len(pods))}
	for _, p := range pods {
		out.Pods = append(out.Pods, apiPod(p))
	}
	return out, nil
}

func (h *handlers) RestartKubernetesWorkload(ctx context.Context, req api.RestartKubernetesWorkloadRequestObject) (api.RestartKubernetesWorkloadResponseObject, error) {
	c, e, err := h.kubeClient(ctx, auth.PermContainerRestart, req.EnvId)
	if err != nil {
		return nil, err
	}
	err = c.Restart(ctx, req.Namespace, string(req.Kind), req.Name, time.Now())
	h.auditKube(ctx, e, "kubernetes.workload.restart", string(req.Kind), req.Namespace, req.Name, err, nil)
	if err != nil {
		return nil, kubeError(err, e.DockerHost)
	}
	return api.RestartKubernetesWorkload204Response{}, nil
}

func (h *handlers) ScaleKubernetesWorkload(ctx context.Context, req api.ScaleKubernetesWorkloadRequestObject) (api.ScaleKubernetesWorkloadResponseObject, error) {
	c, e, err := h.kubeClient(ctx, auth.PermStackDeploy, req.EnvId)
	if err != nil {
		return nil, err
	}
	n := req.Body.Replicas
	if n < 0 || n > 1000 {
		return nil, badRequest("replicas muss zwischen 0 und 1000 liegen")
	}
	old, err := c.Scale(ctx, req.Namespace, string(req.Kind), req.Name, int32(n)) //nolint:gosec // bounded above
	h.auditKube(ctx, e, "kubernetes.workload.scale", string(req.Kind), req.Namespace, req.Name, err, map[string]any{"replicas": n, "previous": old})
	if err != nil {
		return nil, kubeError(err, e.DockerHost)
	}
	w, err := c.Workload(ctx, req.Namespace, string(req.Kind), req.Name)
	if err != nil {
		return nil, kubeError(err, e.DockerHost)
	}
	return api.ScaleKubernetesWorkload200JSONResponse(apiWorkload(w)), nil
}

// auditKube records a change of a Kubernetes object.
func (h *handlers) auditKube(ctx context.Context, e store.Environment, action, kind, ns, name string, err error, details map[string]any) {
	if details == nil {
		details = map[string]any{}
	}
	details["kind"], details["namespace"] = kind, ns
	outcome := outcomeSuccess
	if err != nil {
		outcome = "failure"
		details["error"] = kube.Message(err, e.DockerHost)
	}
	h.audit(ctx, auditEntry{Action: action, ResourceType: "kubernetes", ResourceID: kind + "/" + ns + "/" + name, ResourceName: name,
		EnvironmentID: e.ID, Outcome: outcome, Details: details})
}

func (h *handlers) GetKubernetesObjectYaml(ctx context.Context, req api.GetKubernetesObjectYamlRequestObject) (api.GetKubernetesObjectYamlResponseObject, error) {
	c, e, err := h.kubeClient(ctx, auth.PermContainerRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	y, err := c.ObjectYAML(ctx, string(req.Params.Kind), kubeNS(req.Params.Namespace), req.Params.Name)
	if err != nil {
		return nil, kubeError(err, e.DockerHost)
	}
	return api.GetKubernetesObjectYaml200JSONResponse{Yaml: y}, nil
}

func (h *handlers) ListKubernetesPods(ctx context.Context, req api.ListKubernetesPodsRequestObject) (api.ListKubernetesPodsResponseObject, error) {
	c, e, err := h.kubeClient(ctx, auth.PermContainerRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	list, err := c.Pods(ctx, kubeNS(req.Params.Namespace), "")
	if err != nil {
		return nil, kubeError(err, e.DockerHost)
	}
	out := make(api.ListKubernetesPods200JSONResponse, 0, len(list))
	for _, p := range list {
		out = append(out, apiPod(p))
	}
	return out, nil
}

func (h *handlers) GetKubernetesPod(ctx context.Context, req api.GetKubernetesPodRequestObject) (api.GetKubernetesPodResponseObject, error) {
	c, e, err := h.kubeClient(ctx, auth.PermContainerRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	p, err := c.Pod(ctx, req.Namespace, req.Name)
	if err != nil {
		return nil, kubeError(err, e.DockerHost)
	}
	return api.GetKubernetesPod200JSONResponse(apiPod(kube.FromPod(*p))), nil
}

func (h *handlers) ListKubernetesServices(ctx context.Context, req api.ListKubernetesServicesRequestObject) (api.ListKubernetesServicesResponseObject, error) {
	c, e, err := h.kubeClient(ctx, auth.PermContainerRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	svcs, ings, err := c.Services(ctx, kubeNS(req.Params.Namespace))
	if err != nil {
		return nil, kubeError(err, e.DockerHost)
	}
	out := api.ListKubernetesServices200JSONResponse{Services: make([]api.KubernetesService, 0, len(svcs)), Ingresses: make([]api.KubernetesIngress, 0, len(ings))}
	for _, s := range svcs {
		as := api.KubernetesService{Namespace: s.Namespace, Name: s.Name, Type: s.Type, ClusterIP: s.ClusterIP, ExternalIPs: s.ExternalIP,
			Ports: s.Ports, CreatedAt: s.CreatedAt}
		if as.Ports == nil {
			as.Ports = []string{}
		}
		if s.Selector != "" {
			as.Selector = ptr(s.Selector)
		}
		out.Services = append(out.Services, as)
	}
	for _, i := range ings {
		ai := api.KubernetesIngress{Namespace: i.Namespace, Name: i.Name, Tls: i.TLS, Address: i.Address, CreatedAt: i.CreatedAt}
		if i.Class != "" {
			ai.Class = ptr(i.Class)
		}
		ai.Rules = make([]struct {
			Host    string `json:"host"`
			Path    string `json:"path"`
			Port    string `json:"port"`
			Service string `json:"service"`
		}, 0, len(i.Rules))
		for _, r := range i.Rules {
			ai.Rules = append(ai.Rules, struct {
				Host    string `json:"host"`
				Path    string `json:"path"`
				Port    string `json:"port"`
				Service string `json:"service"`
			}{r.Host, r.Path, r.Port, r.Service})
		}
		out.Ingresses = append(out.Ingresses, ai)
	}
	return out, nil
}

func (h *handlers) ListKubernetesConfigs(ctx context.Context, req api.ListKubernetesConfigsRequestObject) (api.ListKubernetesConfigsResponseObject, error) {
	c, e, err := h.kubeClient(ctx, auth.PermContainerRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	list, err := c.Configs(ctx, kubeNS(req.Params.Namespace))
	if err != nil {
		return nil, kubeError(err, e.DockerHost)
	}
	out := make(api.ListKubernetesConfigs200JSONResponse, 0, len(list))
	for _, o := range list {
		ao := api.KubernetesConfigObject{Kind: api.KubernetesConfigObjectKind(o.Kind), Namespace: o.Namespace, Name: o.Name, Keys: o.Keys, CreatedAt: o.CreatedAt}
		if o.Type != "" {
			ao.Type = ptr(o.Type)
		}
		out = append(out, ao)
	}
	return out, nil
}

func (h *handlers) ListKubernetesNodes(ctx context.Context, req api.ListKubernetesNodesRequestObject) (api.ListKubernetesNodesResponseObject, error) {
	c, e, err := h.kubeClient(ctx, auth.PermContainerRead, req.EnvId)
	if err != nil {
		return nil, err
	}
	pods, err := c.Pods(ctx, "", "")
	if err != nil {
		return nil, kubeError(err, e.DockerHost)
	}
	list, err := c.Nodes(ctx, pods)
	if err != nil {
		return nil, kubeError(err, e.DockerHost)
	}
	out := make(api.ListKubernetesNodes200JSONResponse, 0, len(list))
	for _, n := range list {
		out = append(out, api.KubernetesNode{Name: n.Name, Ready: n.Ready, Unschedulable: n.Unschedulable, Roles: n.Roles, Version: n.Version,
			InternalIP: n.InternalIP, OsImage: n.OSImage, Runtime: n.Runtime, Architecture: n.Architecture, Cpu: n.CPU,
			MemoryBytes: n.MemoryBytes, Pods: n.Pods, PodCapacity: n.PodCapacity, Conditions: n.Conditions, CreatedAt: n.CreatedAt})
	}
	return out, nil
}

func apiChanges(changes []kube.ObjectChange) []api.KubernetesObjectChange {
	out := make([]api.KubernetesObjectChange, 0, len(changes))
	for _, ch := range changes {
		oc := api.KubernetesObjectChange{ApiVersion: ch.APIVersion, Kind: ch.Kind, Namespace: ch.Namespace, Name: ch.Name,
			Action: api.KubernetesObjectChangeAction(ch.Action), Before: ch.Before, After: ch.After}
		if ch.Rollout != "" {
			oc.Rollout = ptr(ch.Rollout)
		}
		out = append(out, oc)
	}
	return out
}

// manifestFailure turns an error of a dry run or apply into a result with
// a message; errors of CON10ER itself (rights, unknown environment) stay
// errors.
func manifestFailure(err error, server string, done []kube.ObjectChange) (api.KubernetesManifestResult, error) {
	var he *httpError
	if errors.As(err, &he) {
		return api.KubernetesManifestResult{}, err
	}
	var oos kube.ErrOutOfScope
	msg := kube.Message(err, server)
	if errors.As(err, &oos) {
		msg = oos.Error()
	}
	// Keep the object prefix ("Deployment web: …") of wrapped errors.
	if s := err.Error(); !errors.Is(err, kube.ErrInvalid) && !errors.As(err, &oos) {
		if i := strings.Index(s, ": "); i > 0 && strings.Count(s[:i], " ") == 1 && !strings.HasPrefix(msg, s[:i+2]) {
			msg = s[:i] + ": " + msg
		}
	}
	return api.KubernetesManifestResult{Ok: false, Message: ptr(msg), Objects: apiChanges(done)}, nil
}

func (h *handlers) PreviewKubernetesManifest(ctx context.Context, req api.PreviewKubernetesManifestRequestObject) (api.PreviewKubernetesManifestResponseObject, error) {
	c, e, err := h.kubeClient(ctx, auth.PermStackDeploy, req.EnvId)
	if err != nil {
		return nil, err
	}
	changes, err := c.Apply(ctx, req.Body.Manifest, kubeNS(req.Body.Namespace), true)
	if err != nil {
		res, ferr := manifestFailure(err, e.DockerHost, nil)
		if ferr != nil {
			return nil, ferr
		}
		return api.PreviewKubernetesManifest200JSONResponse(res), nil
	}
	return api.PreviewKubernetesManifest200JSONResponse{Ok: true, Objects: apiChanges(changes)}, nil
}

// rolloutTimeout bounds "Auf Rollout warten".
const rolloutTimeout = 2 * time.Minute

func (h *handlers) ApplyKubernetesManifest(ctx context.Context, req api.ApplyKubernetesManifestRequestObject) (api.ApplyKubernetesManifestResponseObject, error) {
	c, e, err := h.kubeClient(ctx, auth.PermStackDeploy, req.EnvId)
	if err != nil {
		return nil, err
	}
	changes, err := c.Apply(ctx, req.Body.Manifest, kubeNS(req.Body.Namespace), false)
	details := map[string]any{"objects": kube.SummaryLine(changes), "namespace": kubeNS(req.Body.Namespace)}
	if err != nil {
		details["error"] = kube.Message(err, e.DockerHost)
		h.audit(ctx, auditEntry{Action: "kubernetes.manifest.apply", ResourceType: "kubernetes", ResourceID: e.ID, ResourceName: e.Name,
			EnvironmentID: e.ID, Outcome: "failure", Details: details})
		res, ferr := manifestFailure(err, e.DockerHost, changes)
		if ferr != nil {
			return nil, ferr
		}
		return api.ApplyKubernetesManifest200JSONResponse(res), nil
	}
	h.audit(ctx, auditEntry{Action: "kubernetes.manifest.apply", ResourceType: "kubernetes", ResourceID: e.ID, ResourceName: e.Name,
		EnvironmentID: e.ID, Outcome: outcomeSuccess, Details: details})
	if req.Body.Wait != nil && *req.Body.Wait {
		c.WaitRollouts(ctx, changes, rolloutTimeout)
	}
	h.k8sCheckAfterApply(ctx, e)
	return api.ApplyKubernetesManifest200JSONResponse{Ok: true, Objects: apiChanges(changes)}, nil
}
