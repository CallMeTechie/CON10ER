package server

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/assistant"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/kube"
)

// Assistant and MCP tools for Kubernetes environments (M22). Reading runs
// directly; restart, scale and apply become plans that people approve. The
// tools call the API handlers, so scope, permissions and audit apply.

type kubeListArgs struct {
	EnvironmentID string `json:"environmentId"`
	Namespace     string `json:"namespace,omitempty"`
}

type kubeWorkloadArgs struct {
	EnvironmentID string `json:"environmentId"`
	Namespace     string `json:"namespace"`
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	Replicas      *int   `json:"replicas,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

type kubeLogArgs struct {
	EnvironmentID string `json:"environmentId"`
	Namespace     string `json:"namespace"`
	Pod           string `json:"pod"`
	Container     string `json:"container,omitempty"`
	Tail          int    `json:"tail,omitempty"`
	Previous      bool   `json:"previous,omitempty"`
}

type kubeManifestArgs struct {
	EnvironmentID string `json:"environmentId"`
	Namespace     string `json:"namespace,omitempty"`
	Manifest      string `json:"manifest"`
	Wait          bool   `json:"wait,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

func (a *kubeWorkloadArgs) check() error {
	err := errors.Join(requireArg("environmentId", a.EnvironmentID), requireArg("namespace", a.Namespace), requireArg("name", a.Name))
	if err != nil {
		return err
	}
	if a.Kind != kube.KindDeployment && a.Kind != kube.KindStatefulSet && a.Kind != kube.KindDaemonSet {
		return badRequest("kind muss Deployment, StatefulSet oder DaemonSet sein")
	}
	return nil
}

func kubernetesTools() []toolDef {
	nsProp := strProp("Namespace (leer: alle Namespaces der Umgebung)")
	envProp := strProp("ID der Kubernetes-Umgebung (runtime kubernetes in list_environments)")
	listSchema := objSchema(map[string]any{"environmentId": envProp, "namespace": nsProp}, "environmentId")
	workloadProps := func() map[string]any {
		return map[string]any{"environmentId": envProp, "namespace": strProp("Namespace des Workloads"),
			"kind": map[string]any{"type": "string", "enum": kube.WorkloadKinds, "description": "Art des Workloads"},
			"name": strProp("Name des Workloads")}
	}
	listCheck := func(_ context.Context, a *kubeListArgs) error { return requireArg("environmentId", a.EnvironmentID) }
	return []toolDef{
		readOnly(toolDef{name: "k8s_list_workloads", title: "Kubernetes-Workloads auflisten", perm: auth.PermContainerRead,
			description: "Deployments, StatefulSets und DaemonSets eines Kubernetes-Clusters mit bereiten Replicas, Images und Alter.", schema: listSchema},
			listCheck,
			func(ctx context.Context, h *handlers, a *kubeListArgs) (any, error) {
				return h.ListKubernetesWorkloads(ctx, api.ListKubernetesWorkloadsRequestObject{EnvId: a.EnvironmentID,
					Params: api.ListKubernetesWorkloadsParams{Namespace: optString(a.Namespace)}})
			}),
		readOnly(toolDef{name: "k8s_get_workload", title: "Kubernetes-Workload mit Pods", perm: auth.PermContainerRead,
			description: "Ein Workload mit seinen Pods: Status (z. B. CrashLoopBackOff), Restarts, Node und letzter Abbruch mit Grund, Exit-Code und letzter Log-Zeile.",
			schema:      objSchema(workloadProps(), "environmentId", "namespace", "kind", "name")},
			func(_ context.Context, a *kubeWorkloadArgs) error { return a.check() },
			func(ctx context.Context, h *handlers, a *kubeWorkloadArgs) (any, error) {
				if err := a.check(); err != nil {
					return nil, err
				}
				return h.GetKubernetesWorkloadPods(ctx, api.GetKubernetesWorkloadPodsRequestObject{EnvId: a.EnvironmentID, Namespace: a.Namespace,
					Kind: api.KubernetesWorkloadKind(a.Kind), Name: a.Name})
			}),
		readOnly(toolDef{name: "k8s_list_pods", title: "Kubernetes-Pods auflisten", perm: auth.PermContainerRead,
			description: "Pods eines Kubernetes-Clusters mit Status, Restarts und Node.", schema: listSchema},
			listCheck,
			func(ctx context.Context, h *handlers, a *kubeListArgs) (any, error) {
				return h.ListKubernetesPods(ctx, api.ListKubernetesPodsRequestObject{EnvId: a.EnvironmentID,
					Params: api.ListKubernetesPodsParams{Namespace: optString(a.Namespace)}})
			}),
		readOnly(toolDef{name: "k8s_get_pod_logs", title: "Pod-Logs", perm: auth.PermContainerLogs,
			description: "Letzte Zeilen des Logs eines Containers in einem Pod; mit previous das Log der abgestürzten Instanz davor.",
			schema: objSchema(map[string]any{"environmentId": envProp, "namespace": strProp("Namespace des Pods"), "pod": strProp("Name des Pods"),
				"container": strProp("Container (Standard: der erste)"), "tail": intProp("Anzahl Zeilen (Standard 200)", 1, 2000),
				"previous": boolProp("Log der vorherigen, abgestürzten Instanz")}, "environmentId", "namespace", "pod")},
			func(_ context.Context, a *kubeLogArgs) error {
				return errors.Join(requireArg("environmentId", a.EnvironmentID), requireArg("namespace", a.Namespace), requireArg("pod", a.Pod))
			},
			func(ctx context.Context, h *handlers, a *kubeLogArgs) (any, error) {
				c, e, err := h.kubeClient(ctx, auth.PermContainerLogs, a.EnvironmentID)
				if err != nil {
					return nil, err
				}
				tail := int64(a.Tail)
				if tail <= 0 || tail > 2000 {
					tail = 200
				}
				container := a.Container
				if container == "" {
					p, err := c.Pod(ctx, a.Namespace, a.Pod)
					if err != nil {
						return nil, kubeError(err, e.DockerHost)
					}
					if len(p.Spec.Containers) > 0 {
						container = p.Spec.Containers[0].Name
					}
				}
				logs, err := c.Logs(ctx, a.Namespace, a.Pod, container, tail, a.Previous)
				if err != nil {
					return nil, kubeError(err, e.DockerHost)
				}
				return map[string]any{"pod": a.Pod, "container": container, "previous": a.Previous, "log": logs}, nil
			}),
		readOnly(toolDef{name: "k8s_list_services", title: "Kubernetes-Services und Ingresses", perm: auth.PermContainerRead,
			description: "Services (Typ, Cluster-IP, Ports) und Ingresses (Hosts, Pfade, Ziel-Service).", schema: listSchema},
			listCheck,
			func(ctx context.Context, h *handlers, a *kubeListArgs) (any, error) {
				return h.ListKubernetesServices(ctx, api.ListKubernetesServicesRequestObject{EnvId: a.EnvironmentID,
					Params: api.ListKubernetesServicesParams{Namespace: optString(a.Namespace)}})
			}),
		readOnly(toolDef{name: "k8s_list_nodes", title: "Kubernetes-Nodes", perm: auth.PermContainerRead,
			description: "Nodes des Clusters mit Bereitschaft, Rollen, Version, CPU, Speicher und Zahl der Pods.",
			schema:      objSchema(map[string]any{"environmentId": envProp}, "environmentId")},
			func(_ context.Context, a *envArgs) error { return requireArg("environmentId", a.EnvironmentID) },
			func(ctx context.Context, h *handlers, a *envArgs) (any, error) {
				return h.ListKubernetesNodes(ctx, api.ListKubernetesNodesRequestObject{EnvId: a.EnvironmentID})
			}),
		tool(toolDef{name: "k8s_restart_workload", title: "Workload neu starten", category: catChange, perm: auth.PermContainerRestart,
			description: "Startet die Pods eines Workloads nacheinander neu (wie kubectl rollout restart). Läuft erst nach Freigabe.",
			schema:      objSchema(withReason(workloadProps()), "environmentId", "namespace", "kind", "name")},
			func(ctx context.Context, h *handlers, a *kubeWorkloadArgs) (toolPrep, error) {
				if err := a.check(); err != nil {
					return toolPrep{}, err
				}
				if _, _, err := h.kubeClient(ctx, auth.PermContainerRestart, a.EnvironmentID); err != nil {
					return toolPrep{}, err
				}
				return toolPrep{envID: a.EnvironmentID, summary: fmt.Sprintf("%s %s/%s auf %s neu starten", a.Kind, a.Namespace, a.Name,
					h.envName(ctx, a.EnvironmentID))}, nil
			},
			func(ctx context.Context, h *handlers, a *kubeWorkloadArgs) (any, error) {
				if _, err := h.RestartKubernetesWorkload(ctx, api.RestartKubernetesWorkloadRequestObject{EnvId: a.EnvironmentID, Namespace: a.Namespace,
					Kind: api.KubernetesWorkloadKind(a.Kind), Name: a.Name}); err != nil {
					return nil, err
				}
				return map[string]any{"workload": a.Kind + "/" + a.Name, "status": "Neustart läuft"}, nil
			}),
		tool(toolDef{name: "k8s_scale_workload", title: "Workload skalieren", category: catChange, perm: auth.PermStackDeploy,
			description: "Setzt die Zahl der Replicas eines Deployments oder StatefulSets. Läuft erst nach Freigabe.",
			schema: objSchema(withReason(func() map[string]any {
				p := workloadProps()
				p["replicas"] = intProp("Gewünschte Zahl der Replicas", 0, 1000)
				return p
			}()), "environmentId", "namespace", "kind", "name", "replicas")},
			func(ctx context.Context, h *handlers, a *kubeWorkloadArgs) (toolPrep, error) {
				if err := a.check(); err != nil {
					return toolPrep{}, err
				}
				if a.Replicas == nil || *a.Replicas < 0 || *a.Replicas > 1000 {
					return toolPrep{}, badRequest("replicas muss zwischen 0 und 1000 liegen")
				}
				c, e, err := h.kubeClient(ctx, auth.PermStackDeploy, a.EnvironmentID)
				if err != nil {
					return toolPrep{}, err
				}
				w, err := c.Workload(ctx, a.Namespace, a.Kind, a.Name)
				if err != nil {
					return toolPrep{}, kubeError(err, e.DockerHost)
				}
				return toolPrep{envID: a.EnvironmentID, summary: fmt.Sprintf("%s %s/%s auf %s von %d auf %d Replicas skalieren", a.Kind, a.Namespace, a.Name,
					e.Name, w.Desired, *a.Replicas)}, nil
			},
			func(ctx context.Context, h *handlers, a *kubeWorkloadArgs) (any, error) {
				if a.Replicas == nil {
					return nil, badRequest("replicas fehlt")
				}
				return h.ScaleKubernetesWorkload(ctx, api.ScaleKubernetesWorkloadRequestObject{EnvId: a.EnvironmentID, Namespace: a.Namespace,
					Kind: api.KubernetesWorkloadKind(a.Kind), Name: a.Name, Body: &api.ScaleKubernetesWorkloadJSONRequestBody{Replicas: *a.Replicas}})
			}),
		tool(toolDef{name: "k8s_apply_manifest", title: "Kubernetes-Manifest anwenden", category: catChange, perm: auth.PermStackDeploy,
			description: "Wendet ein YAML-Manifest server-seitig an (Feldverwalter con10er). Vorher läuft ein Dry-Run im Cluster; der Plan zeigt den Diff. Läuft erst nach Freigabe.",
			schema: objSchema(withReason(map[string]any{"environmentId": envProp, "namespace": strProp("Namespace für Objekte ohne metadata.namespace"),
				"manifest": strProp("Ein oder mehrere YAML-Dokumente"), "wait": boolProp("Auf den Rollout warten (höchstens 2 Minuten)")}),
				"environmentId", "manifest")},
			func(ctx context.Context, h *handlers, a *kubeManifestArgs) (toolPrep, error) {
				if err := errors.Join(requireArg("environmentId", a.EnvironmentID), requireArg("manifest", a.Manifest)); err != nil {
					return toolPrep{}, err
				}
				c, e, err := h.kubeClient(ctx, auth.PermStackDeploy, a.EnvironmentID)
				if err != nil {
					return toolPrep{}, err
				}
				changes, err := c.Apply(ctx, a.Manifest, a.Namespace, true)
				if err != nil {
					res, ferr := manifestFailure(err, e.DockerHost, nil)
					if ferr != nil {
						return toolPrep{}, ferr
					}
					return toolPrep{}, badRequest("Dry-Run fehlgeschlagen: " + deref(res.Message))
				}
				var diff strings.Builder
				for _, ch := range changes {
					if ch.Action == kube.ActionUnchanged {
						continue
					}
					label := ch.Kind + " " + ch.Name
					diff.WriteString(assistant.UnifiedDiff(label+" (live)", label+" (neu)", ch.Before, ch.After))
				}
				return toolPrep{envID: a.EnvironmentID, actions: max(len(changes), 1), diff: diff.String(),
					summary: fmt.Sprintf("Manifest auf %s anwenden: %s", e.Name, kube.SummaryLine(changes))}, nil
			},
			func(ctx context.Context, h *handlers, a *kubeManifestArgs) (any, error) {
				return h.ApplyKubernetesManifest(ctx, api.ApplyKubernetesManifestRequestObject{EnvId: a.EnvironmentID,
					Body: &api.ApplyKubernetesManifestJSONRequestBody{Manifest: a.Manifest, Namespace: optString(a.Namespace), Wait: ptr(a.Wait)}})
			}),
	}
}

func optString(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}
