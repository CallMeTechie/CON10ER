package server

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/scanmods"
	"github.com/callmetechie/con10er/internal/store"
)

// Kubernetes check (scanner module "kubernetes"): read-only rules on the
// objects of a cluster, run with the access the environment already has
// (token or kubeconfig of CON10ER) – no new credentials, nothing installed
// in the cluster. A run is one module_scan job on the Kubernetes
// environment and counts as one scan of the quota, like every module. The
// fixes are suggestions: manifests (e.g. a default-deny NetworkPolicy) go
// through the manifest apply with its dry run, never automatically.

// settingK8sAfterApply maps environment IDs to "check after every apply".
const settingK8sAfterApply = "scanmods.k8s_after_apply"

// jobModules are the modules a module_scan job runs (the external scan
// checks domains and has no job).
func jobModules() []string {
	out := []string{}
	for _, m := range scanmods.Paid {
		if m != scanmods.External {
			out = append(out, m)
		}
	}
	return out
}

// clusterInfo is the summary of a cluster in a run.
type clusterInfo struct {
	Version    string         `json:"version,omitempty"`
	Nodes      int            `json:"nodes"`
	Namespaces int            `json:"namespaces"`
	Workloads  int            `json:"workloads"`
	Areas      map[string]int `json:"areas"`
}

// checkCluster runs the Kubernetes check on a cluster.
func (h *handlers) checkCluster(ctx context.Context, logf func(string, ...any), e store.Environment) (moduleResult, error) {
	res := moduleResult{tool: "CON10ER"}
	kc, err := h.kubeConnect(e)
	if err != nil {
		return res, fmt.Errorf("%s", errMessage(err))
	}
	logf("  Objekte des Clusters lesen …")
	snap, err := kc.ScanSnapshot(ctx)
	if err != nil {
		return res, kubeError(err, e.DockerHost)
	}
	info := &clusterInfo{Namespaces: len(snap.Namespaces), Workloads: len(snap.Workloads), Areas: map[string]int{}}
	if v, err := kc.ServerVersion(ctx); err == nil {
		info.Version, res.toolVersion = v.GitVersion, "Kubernetes "+v.GitVersion
	}
	if nodes, err := kc.Nodes(ctx, nil); err == nil {
		info.Nodes = len(nodes)
	}
	res.findings = scanmods.EvaluateK8s(snap)
	for _, a := range scanmods.K8sAreas {
		info.Areas[a] = 0
	}
	for _, f := range res.findings {
		info.Areas[f.Section]++
	}
	res.cluster, res.notes = info, snap.Notes
	logf("  %d Namespaces, %d Workloads gelesen", info.Namespaces, info.Workloads)
	return res, nil
}

func (h *handlers) k8sAfterApplyMap(ctx context.Context) map[string]bool {
	m := map[string]bool{}
	if v, err := h.opts.Store.GetSetting(store.Unscoped(ctx), settingK8sAfterApply); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &m)
	}
	return m
}

// k8sCheckAfterApply starts a Kubernetes check after a manifest apply when
// the cluster asks for it. A refusal of the gate (no booking, quota empty)
// is logged in the job; the apply itself is never held up.
func (h *handlers) k8sCheckAfterApply(ctx context.Context, e store.Environment) {
	if !h.k8sAfterApplyMap(ctx)[e.ID] {
		return
	}
	p, err := require(ctx, "")
	if err != nil {
		return
	}
	t := moduleScanTarget{Module: scanmods.Kubernetes, Cluster: true, Source: scanmods.SourceDeploy}
	if _, err := h.enqueueAs(ctx, p, moduleScanJob, e.ID, marshalTarget(t), 0, ""); err != nil {
		h.log.WarnContext(ctx, "kubernetes check after apply", "environment", e.ID, "error", err)
	}
}

func (h *handlers) ListKubernetesRules(ctx context.Context, _ api.ListKubernetesRulesRequestObject) (api.ListKubernetesRulesResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	out := api.ListKubernetesRules200JSONResponse{}
	for _, r := range scanmods.K8sRules {
		out = append(out, api.KubernetesRule{Id: r.ID, Area: api.KubernetesRuleArea(r.Area), Title: r.Title, Severity: api.ModuleSeverity(r.Severity),
			Why: r.Why, Fix: r.Fix})
	}
	return out, nil
}

func (h *handlers) kubeEnvFor(ctx context.Context, perm, envID string) (store.Environment, error) {
	if _, err := requireEnv(ctx, perm, envID); err != nil {
		return store.Environment{}, err
	}
	e, err := h.opts.Store.GetEnvironment(ctx, envID)
	if err != nil {
		return e, envNotFound(err)
	}
	if e.Kind != environmentKubernetes {
		return e, errStatus(409, "not_kubernetes", "Diese Umgebung ist kein Kubernetes-Cluster")
	}
	return e, nil
}

func (h *handlers) GetKubernetesCheckSettings(ctx context.Context, req api.GetKubernetesCheckSettingsRequestObject) (api.GetKubernetesCheckSettingsResponseObject, error) {
	e, err := h.kubeEnvFor(ctx, auth.PermScanRead, req.Params.EnvironmentId)
	if err != nil {
		return nil, err
	}
	return api.GetKubernetesCheckSettings200JSONResponse{EnvironmentId: e.ID, AfterApply: h.k8sAfterApplyMap(ctx)[e.ID]}, nil
}

var k8sSettingsMu = make(chan struct{}, 1)

func (h *handlers) SetKubernetesCheckSettings(ctx context.Context, req api.SetKubernetesCheckSettingsRequestObject) (api.SetKubernetesCheckSettingsResponseObject, error) {
	e, err := h.kubeEnvFor(ctx, auth.PermScanRun, req.Body.EnvironmentId)
	if err != nil {
		return nil, err
	}
	k8sSettingsMu <- struct{}{}
	defer func() { <-k8sSettingsMu }()
	m := h.k8sAfterApplyMap(ctx)
	before := m[e.ID]
	if req.Body.AfterApply {
		m[e.ID] = true
	} else {
		delete(m, e.ID)
	}
	b, _ := json.Marshal(m)
	if err := h.opts.Store.SetSetting(store.Unscoped(ctx), settingK8sAfterApply, string(b)); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "scan.kubernetes.settings", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name,
		EnvironmentID: e.ID, Outcome: outcomeSuccess, Details: map[string]any{"afterApply": req.Body.AfterApply, "previous": before}})
	return api.SetKubernetesCheckSettings200JSONResponse{EnvironmentId: e.ID, AfterApply: req.Body.AfterApply}, nil
}

// k8sFixSuggestion is what the assistant gets for a finding of the
// Kubernetes check: the manifest to apply (through k8s_apply_manifest, with
// approval) or the change of the object as YAML fragment.
func (h *handlers) k8sFixSuggestion(ctx context.Context, runID string, seq int) (map[string]any, error) {
	r, err := h.loadModuleRun(ctx, auth.PermScanRead, runID)
	if err != nil {
		return nil, err
	}
	if r.Module != scanmods.Kubernetes {
		return nil, badRequest("Die Prüfung ist keine Kubernetes-Prüfung")
	}
	list, _, err := h.opts.Store.ListModuleFindings(store.Unscoped(ctx), []string{r.ID}, store.ModuleFindingFilter{Limit: 100000})
	if err != nil {
		return nil, err
	}
	for _, sf := range list {
		if sf.Seq != seq {
			continue
		}
		f := moduleFindingOf(sf)
		out := map[string]any{"environmentId": r.EnvironmentID, "cluster": r.TargetName, "ruleId": f.RuleID, "title": f.Title,
			"severity": f.Severity, "object": f.Detail.Object, "why": f.Detail.Why, "fix": f.Detail.Fix, "checkedAt": r.StartedAt.Format(time.RFC3339)}
		switch {
		case f.Detail.Manifest != "":
			out["manifest"], out["manifestName"] = f.Detail.Manifest, f.Detail.ManifestName
			out["howToApply"] = "Mit k8s_apply_manifest vorschlagen (Probelauf, dann Freigabe durch einen Menschen); danach mit scan_k8s nachprüfen."
		case f.Detail.Patch != "":
			out["patch"] = f.Detail.Patch
			out["howToApply"] = "Die Änderung in das Manifest des Objekts übernehmen (Workload mit k8s_get_workload lesen, das Manifest kennt der Mensch) und " +
				"das ganze Manifest mit k8s_apply_manifest vorschlagen – nie nur den Ausschnitt."
		default:
			out["howToApply"] = "Keine automatische Korrektur – beschreibe die Änderung für einen Menschen."
		}
		if len(f.Detail.After) > 0 {
			out["before"], out["after"] = f.Detail.Before, f.Detail.After
		}
		return out, nil
	}
	return nil, errStatus(404, "not_found", "Befund nicht gefunden")
}
