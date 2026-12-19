package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/scanmods"
	"github.com/callmetechie/con10er/internal/store"
)

// Deploy checks of the modules (0.9.0): before a deploy the configuration
// check and the secret scan of compose.yaml and .env run on the content
// being deployed, if the tenant has the module. The deploy policy decides
// per rule (show, warn, block) like for image findings; exceptions with
// reason and end date take findings out. When the quota of the licence is
// used up the deploy goes on with the marker "nicht geprüft" (or is
// blocked when the policy requires a check).

// moduleDeployCheck is the outcome of the module checks of a deploy.
type moduleDeployCheck struct {
	decision  string // allow, warn, block
	blocked   []scanmods.Gated
	warned    int
	unchecked []string // modules that could not check
	lines     []string // for the log of the operation
}

// deployModuleChecks runs the module checks for a deploy of content.
func (h *handlers) deployModuleChecks(ctx context.Context, s store.Stack, e store.Environment, pol store.ScanPolicy, composeText, envText string,
) moduleDeployCheck {
	out := moduleDeployCheck{decision: "allow"}
	if h.opts.Store == nil {
		return out
	}
	tenant := envTenant(e)
	exceptions, _ := h.opts.Store.ListScanExceptions(store.Unscoped(ctx))
	now := time.Now()
	noPolicy := pol.ID == ""
	for _, module := range []string{scanmods.Config, scanmods.Secrets} {
		sc := moduleScanCtx{tenant: tenant, module: module, source: scanmods.SourceDeploy, envID: e.ID, targetID: s.ID, targetName: s.Name}
		d, usageID, err := h.admitModuleScan(ctx, sc, actorName(ctx))
		if err != nil {
			h.log.WarnContext(ctx, "module gate", "module", module, "error", err)
			continue
		}
		if d.Unchecked {
			out.unchecked = append(out.unchecked, module)
			out.lines = append(out.lines, scanmods.Name(module)+": nicht geprüft – "+d.Message)
			h.recordUncheckedRun(ctx, e, s, module)
			continue
		}
		if !d.Allowed {
			continue // module not available for this tenant
		}
		var findings []scanmods.Finding
		if module == scanmods.Config {
			c, _, _ := h.engine(ctx, e.ID)
			fs, err := h.checkStackConfig(ctx, c, s, &[2]string{composeText, envText})
			if err != nil {
				out.lines = append(out.lines, scanmods.Name(module)+": "+err.Error())
				continue
			}
			findings = fs
		} else {
			findings = scanmods.ScanStackFiles(s.Name, composeText, envText)
		}
		r := h.storeDeployRun(ctx, e, s, module, findings)
		if usageID != "" && r != "" {
			_ = h.opts.Store.SetModuleUsageRun(store.Unscoped(ctx), usageID, r)
		}
		exModule := store.ExceptionConfig
		if module == scanmods.Secrets {
			exModule = store.ExceptionSecrets
		}
		res := scanmods.Evaluate(findings, exModule, s.Name, exceptions, now, func(f scanmods.Finding) string {
			if noPolicy {
				return store.ScanActionShow
			}
			if module == scanmods.Config {
				return scanmods.ConfigAction(pol, f.RuleID)
			}
			if pol.SecretsAction == "" {
				return store.ScanActionWarn
			}
			return pol.SecretsAction
		})
		n := 0
		for _, it := range res.Items {
			if it.Excepted {
				continue
			}
			switch it.Action {
			case store.ScanActionBlock:
				out.blocked = append(out.blocked, it)
				n++
			case store.ScanActionWarn:
				out.warned++
				n++
			}
		}
		if res.Decision == "block" || (res.Decision == "warn" && out.decision == "allow") {
			out.decision = res.Decision
		}
		out.lines = append(out.lines, fmt.Sprintf("%s: %d Befunde, %d wirken auf das Deploy", scanmods.Name(module), len(findings), n))
	}
	return out
}

// storeDeployRun stores the result of a deploy check as module run.
func (h *handlers) storeDeployRun(ctx context.Context, e store.Environment, s store.Stack, module string, findings []scanmods.Finding) string {
	now := time.Now().UTC()
	r := store.ModuleRun{ID: uuid.NewString(), TenantID: envTenant(e), EnvironmentID: e.ID, Module: module, TargetKind: scanmods.TargetStack,
		TargetID: s.ID, TargetName: s.Name, Status: store.ScanSucceeded, Source: scanmods.SourceDeploy, Tool: "CON10ER", StartedAt: now,
		FinishedAt: &now, CreatedBy: actorName(ctx)}
	var counts scanmods.Counts
	for _, f := range findings {
		counts.Add(f.Severity)
	}
	b, _ := json.Marshal(map[string]any{"counts": counts})
	r.Summary = string(b)
	r.Critical, r.High, r.Medium, r.Low, r.Total = counts.Critical, counts.High, counts.Medium, counts.Low, counts.Total()
	uctx := store.Unscoped(ctx)
	if err := h.opts.Store.CreateModuleRun(uctx, store.ModuleRun{ID: r.ID, TenantID: r.TenantID, EnvironmentID: e.ID, Module: module,
		TargetKind: r.TargetKind, TargetID: s.ID, TargetName: s.Name, Status: store.ScanRunning, Source: r.Source, StartedAt: now, CreatedBy: r.CreatedBy}); err != nil {
		return ""
	}
	rows, _ := moduleRows(moduleResult{findings: findings})
	if err := h.opts.Store.FinishModuleRun(uctx, r, rows, nil); err != nil {
		return ""
	}
	return r.ID
}

func (h *handlers) recordUncheckedRun(ctx context.Context, e store.Environment, s store.Stack, module string) {
	now := time.Now().UTC()
	r := store.ModuleRun{ID: uuid.NewString(), TenantID: envTenant(e), EnvironmentID: e.ID, Module: module, TargetKind: scanmods.TargetStack,
		TargetID: s.ID, TargetName: s.Name, Status: store.ModuleRunUnchecked, Source: scanmods.SourceDeploy, StartedAt: now, FinishedAt: &now,
		Error: "nicht geprüft: Kontingent aufgebraucht", CreatedBy: actorName(ctx)}
	_ = h.opts.Store.CreateModuleRun(store.Unscoped(ctx), r)
}

// enforceModules decides a deploy on the module checks, like enforcePolicy.
func (h *handlers) enforceModules(ctx context.Context, s store.Stack, pol store.ScanPolicy, mc moduleDeployCheck, override string) error {
	if len(mc.unchecked) > 0 && pol.RequireCheck {
		h.audit(ctx, auditEntry{Action: "scan.policy.block", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
			EnvironmentID: s.EnvironmentID, Outcome: outcomeFailure, Details: map[string]any{"policy": policyName(pol, s.Name), "unchecked": mc.unchecked}})
		return errStatus(http.StatusConflict, "scan_unchecked", fmt.Sprintf("Deploy von %s blockiert: %s konnte nicht prüfen (Kontingent aufgebraucht) "+
			"und die Scan-Richtlinie (%s) lässt Deploys ohne Prüfung nicht zu.", s.Name, moduleNames(mc.unchecked), policyName(pol, s.Name)))
	}
	if mc.decision != "block" {
		return nil
	}
	var items []map[string]string
	var titles []string
	for _, it := range mc.blocked {
		if len(items) < 50 {
			items = append(items, map[string]string{"rule": it.RuleID, "service": it.Service, "title": it.Title})
		}
		t := it.Title
		if it.Service != "" {
			t += " (" + it.Service + ")"
		}
		if !slices.Contains(titles, t) {
			titles = append(titles, t)
		}
	}
	details := map[string]any{"policy": policyName(pol, s.Name), "moduleFindings": items}
	if override == "" {
		h.audit(ctx, auditEntry{Action: "scan.policy.block", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
			EnvironmentID: s.EnvironmentID, Outcome: outcomeFailure, Details: details})
		more := ""
		if len(titles) > 4 {
			more = fmt.Sprintf(" und %d weitere", len(titles)-4)
			titles = titles[:4]
		}
		return errStatus(http.StatusConflict, "scan_policy_blocked", fmt.Sprintf("Deploy von %s blockiert: Die Scan-Richtlinie (%s) verbietet %s%s. "+
			"Konfiguration ändern, Ausnahme mit Begründung anlegen oder mit Begründung übergehen.", s.Name, policyName(pol, s.Name),
			strings.Join(titles, ", "), more))
	}
	if !mayOverride(ctx, pol, s.EnvironmentID) {
		h.audit(ctx, auditEntry{Action: "scan.policy.override", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
			EnvironmentID: s.EnvironmentID, Outcome: "denied", Details: details})
		return errStatus(http.StatusForbidden, "forbidden", "Eine blockierte Scan-Richtlinie dürfen nur Administratoren übergehen (scan:override)")
	}
	details["reason"] = override
	h.audit(ctx, auditEntry{Action: "scan.policy.override", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess, Details: details})
	return nil
}

func moduleNames(ms []string) string {
	var out []string
	for _, m := range ms {
		out = append(out, scanmods.Name(m))
	}
	return strings.Join(out, " und ")
}
