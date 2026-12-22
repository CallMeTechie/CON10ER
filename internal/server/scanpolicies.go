package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/imageupdate"
	"github.com/callmetechie/con10er/internal/labels"
	"github.com/callmetechie/con10er/internal/scan"
	"github.com/callmetechie/con10er/internal/scanmods"
	"github.com/callmetechie/con10er/internal/scanpolicy"
	"github.com/callmetechie/con10er/internal/store"
)

// ---- policies ----

type policyUsage struct {
	stacks, envs int
	images       map[string]bool
}

func toAPIScanPolicy(p store.ScanPolicy, u policyUsage, stackName, envID, envName string) api.ScanPolicy {
	l := p.Label
	if l == nil {
		l = []string{}
	}
	return api.ScanPolicy{Id: p.ID, Scope: api.ScanPolicyScope(p.Scope), StackId: nonEmpty(p.StackID), StackName: nonEmpty(stackName),
		EnvironmentId: nonEmpty(envID), EnvironmentName: nonEmpty(envName), Label: l, Enabled: p.Enabled,
		CriticalFixed: api.ScanPolicyAction(p.CriticalFixed), CriticalUnfixed: api.ScanPolicyAction(p.CriticalUnfixed),
		HighFixed: api.ScanPolicyAction(p.HighFixed), HighThreshold: p.HighThreshold, RescanHours: p.RescanHours,
		AdminOverride: p.AdminOverride, ConfigActions: configActionsAPI(p.ConfigActions), SecretsAction: ptr(api.ScanPolicyAction(policySecretsAction(p))),
		RequireCheck: ptr(p.RequireCheck), AffectedStacks: u.stacks, AffectedImages: len(u.images), AffectedEnvironments: u.envs,
		CreatedBy: nonEmpty(p.CreatedBy), UpdatedAt: p.UpdatedAt, UpdatedBy: nonEmpty(p.UpdatedBy)}
}

func configActionsAPI(m map[string]string) *map[string]api.ScanPolicyAction {
	out := map[string]api.ScanPolicyAction{}
	for k, v := range m {
		out[k] = api.ScanPolicyAction(v)
	}
	return &out
}

func policySecretsAction(p store.ScanPolicy) string {
	if p.SecretsAction == "" {
		return store.ScanActionWarn
	}
	return p.SecretsAction
}

// policyOrder sorts policies for display: stack, label, default.
func policyOrder(a, b store.ScanPolicy) int {
	rank := map[string]int{store.ScanScopeStack: 0, store.ScanScopeLabel: 1, store.ScanScopeDefault: 2}
	if d := rank[a.Scope] - rank[b.Scope]; d != 0 {
		return d
	}
	return strings.Compare(strings.Join(a.Label, ","), strings.Join(b.Label, ","))
}

// describePolicies adds names and usage to policies; only stacks and hosts
// the caller may see are counted.
func (h *handlers) describePolicies(ctx context.Context, p *principal, list []store.ScanPolicy) ([]api.ScanPolicy, error) {
	envs, err := h.opts.Store.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	byEnv, err := h.hostLabelsOf(ctx)
	if err != nil {
		return nil, err
	}
	usage := map[string]*policyUsage{}
	for _, pol := range list {
		usage[pol.ID] = &policyUsage{images: map[string]bool{}}
	}
	envNames := map[string]string{}
	stackNames := map[string]store.Stack{}
	for _, e := range envs {
		envNames[e.ID] = e.Name
		if !p.Grants.HasEnv(auth.PermEnvironmentRead, e.ID) {
			continue
		}
		// Hosts: which label or default policy applies to stacks without an own policy.
		if pol, ok := scanpolicy.Select(list, "", byEnv[e.ID]); ok {
			usage[pol.ID].envs++
		}
		stacks, err := h.opts.Store.ListStacks(ctx, e.ID)
		if err != nil {
			return nil, err
		}
		var running map[string][]string
		canStacks := p.Grants.HasEnv(auth.PermStackRead, e.ID)
		if canStacks && len(stacks) > 0 {
			running = h.projectImages(ctx, e.ID)
		}
		for _, s := range stacks {
			stackNames[s.ID] = s
			if !canStacks {
				continue
			}
			pol, ok := scanpolicy.Select(list, s.ID, byEnv[e.ID])
			if !ok {
				continue
			}
			u := usage[pol.ID]
			u.stacks++
			for _, im := range running[s.Name] {
				u.images[e.ID+"/"+im] = true
			}
		}
	}
	out := make([]api.ScanPolicy, 0, len(list))
	for _, pol := range list {
		var sn, eid, en string
		if pol.Scope == store.ScanScopeStack {
			if s, ok := stackNames[pol.StackID]; ok {
				sn, eid, en = s.Name, s.EnvironmentID, envNames[s.EnvironmentID]
				usage[pol.ID].envs = 1
			}
		}
		out = append(out, toAPIScanPolicy(pol, *usage[pol.ID], sn, eid, en))
	}
	return out, nil
}

// projectImages returns the images of the running compose projects of a
// host, by project; empty if the host is not reachable.
func (h *handlers) projectImages(ctx context.Context, envID string) map[string][]string {
	cs, err := h.projectContainers(ctx, envID, "")
	if err != nil {
		return nil
	}
	out := map[string][]string{}
	for _, c := range cs {
		proj := c.Labels[docker.ComposeProjectLabel]
		if proj != "" && c.Image != "" && !slices.Contains(out[proj], c.Image) {
			out[proj] = append(out[proj], c.Image)
		}
	}
	return out
}

func (h *handlers) ListScanPolicies(ctx context.Context, _ api.ListScanPoliciesRequestObject) (api.ListScanPoliciesResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !p.Grants.HasAnyEnv(auth.PermScanRead) {
		return nil, errForbidden
	}
	list, err := h.opts.Store.ListScanPolicies(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(list, policyOrder)
	out, err := h.describePolicies(ctx, p, list)
	if err != nil {
		return nil, err
	}
	return api.ListScanPolicies200JSONResponse(out), nil
}

// applyPolicyInput validates the settings of in into pol.
func applyPolicyInput(pol *store.ScanPolicy, in api.ScanPolicyInput) error {
	for _, a := range []api.ScanPolicyAction{in.CriticalFixed, in.CriticalUnfixed, in.HighFixed} {
		if !scanpolicy.ValidAction(string(a)) {
			return badRequest("Aktion muss show, warn oder block sein")
		}
	}
	pol.CriticalFixed, pol.CriticalUnfixed, pol.HighFixed = string(in.CriticalFixed), string(in.CriticalUnfixed), string(in.HighFixed)
	pol.HighThreshold = 1
	if in.HighThreshold != nil {
		if *in.HighThreshold < 1 || *in.HighThreshold > 10000 {
			return badRequest("Schwelle für High: 1 bis 10000")
		}
		pol.HighThreshold = *in.HighThreshold
	}
	pol.RescanHours = 24
	if in.RescanHours != nil {
		if *in.RescanHours < 0 || *in.RescanHours > 720 {
			return badRequest("Neu scannen: 0 bis 720 Stunden")
		}
		pol.RescanHours = *in.RescanHours
	}
	pol.Enabled = in.Enabled == nil || *in.Enabled
	pol.AdminOverride = in.AdminOverride == nil || *in.AdminOverride
	if in.ConfigActions != nil {
		acts := map[string]string{}
		for rule, a := range *in.ConfigActions {
			if _, ok := scanmods.RuleByID(rule); !ok {
				return badRequest("Unbekannte Regel der Konfigurations-Prüfung: " + rule)
			}
			if !scanpolicy.ValidAction(string(a)) {
				return badRequest("Aktion muss show, warn oder block sein")
			}
			acts[rule] = string(a)
		}
		pol.ConfigActions = acts
	}
	if in.SecretsAction != nil {
		if !scanpolicy.ValidAction(string(*in.SecretsAction)) {
			return badRequest("Aktion muss show, warn oder block sein")
		}
		pol.SecretsAction = string(*in.SecretsAction)
	}
	if in.RequireCheck != nil {
		pol.RequireCheck = *in.RequireCheck
	}
	if pol.Scope == store.ScanScopeLabel {
		sel, err := labels.MustSelector(deref(in.Label))
		if err != nil {
			return badRequest("Label: " + err.Error())
		}
		terms := sel.Strings()
		for i := range terms {
			terms[i] = strings.ToLower(terms[i])
		}
		slices.Sort(terms)
		pol.Label = terms
	} else {
		pol.Label = nil
	}
	return nil
}

func policyDetails(p store.ScanPolicy) map[string]any {
	return map[string]any{"scope": p.Scope, "stackId": p.StackID, "label": p.Label, "enabled": p.Enabled, "criticalFixed": p.CriticalFixed,
		"criticalUnfixed": p.CriticalUnfixed, "highFixed": p.HighFixed, "highThreshold": p.HighThreshold, "rescanHours": p.RescanHours,
		"adminOverride": p.AdminOverride}
}

func policyName(p store.ScanPolicy, stackName string) string {
	switch p.Scope {
	case store.ScanScopeStack:
		return "Stack " + stackName
	case store.ScanScopeLabel:
		return strings.Join(p.Label, ", ")
	}
	return "Standard"
}

var errPolicyConflict = errStatus(http.StatusConflict, "conflict", "Für diesen Geltungsbereich gibt es schon eine Richtlinie")

func (h *handlers) CreateScanPolicy(ctx context.Context, req api.CreateScanPolicyRequestObject) (api.CreateScanPolicyResponseObject, error) {
	p, err := require(ctx, auth.PermScanPolicy)
	if err != nil {
		return nil, err
	}
	in := *req.Body
	now := time.Now()
	pol := store.ScanPolicy{ID: uuid.NewString(), CreatedBy: actorName(ctx), CreatedAt: now, UpdatedAt: now}
	stackName := ""
	switch deref(in.Scope) {
	case api.ScanPolicyScopeStack:
		pol.Scope = store.ScanScopeStack
		s, err := h.opts.Store.GetStack(ctx, deref(in.StackId))
		if err != nil {
			return nil, badRequest("stackId: Stack nicht gefunden")
		}
		pol.StackID, stackName = s.ID, s.Name
	case api.ScanPolicyScopeLabel:
		pol.Scope = store.ScanScopeLabel
	default:
		return nil, badRequest("scope: stack oder label (die Standard-Richtlinie gibt es schon)")
	}
	if err := applyPolicyInput(&pol, in); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateScanPolicy(ctx, pol); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errPolicyConflict
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "scan.policy.create", ResourceType: "scan_policy", ResourceID: pol.ID, ResourceName: policyName(pol, stackName),
		Outcome: outcomeSuccess, Details: policyDetails(pol)})
	out, err := h.describePolicies(ctx, p, []store.ScanPolicy{pol})
	if err != nil {
		return nil, err
	}
	return api.CreateScanPolicy201JSONResponse(out[0]), nil
}

func (h *handlers) UpdateScanPolicy(ctx context.Context, req api.UpdateScanPolicyRequestObject) (api.UpdateScanPolicyResponseObject, error) {
	p, err := require(ctx, auth.PermScanPolicy)
	if err != nil {
		return nil, err
	}
	pol, err := h.opts.Store.GetScanPolicy(ctx, req.PolicyId)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Richtlinie nicht gefunden")
		}
		return nil, err
	}
	old := pol
	if err := applyPolicyInput(&pol, *req.Body); err != nil {
		return nil, err
	}
	pol.UpdatedBy, pol.UpdatedAt = actorName(ctx), time.Now()
	if err := h.opts.Store.UpdateScanPolicy(ctx, pol); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errPolicyConflict
		}
		return nil, err
	}
	stackName := ""
	if s, err := h.opts.Store.GetStack(ctx, pol.StackID); err == nil {
		stackName = s.Name
	}
	d := policyDetails(pol)
	d["old"] = policyDetails(old)
	h.audit(ctx, auditEntry{Action: "scan.policy.update", ResourceType: "scan_policy", ResourceID: pol.ID, ResourceName: policyName(pol, stackName),
		Outcome: outcomeSuccess, Details: d})
	out, err := h.describePolicies(ctx, p, []store.ScanPolicy{pol})
	if err != nil {
		return nil, err
	}
	return api.UpdateScanPolicy200JSONResponse(out[0]), nil
}

func (h *handlers) DeleteScanPolicy(ctx context.Context, req api.DeleteScanPolicyRequestObject) (api.DeleteScanPolicyResponseObject, error) {
	if _, err := require(ctx, auth.PermScanPolicy); err != nil {
		return nil, err
	}
	pol, err := h.opts.Store.GetScanPolicy(ctx, req.PolicyId)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Richtlinie nicht gefunden")
		}
		return nil, err
	}
	if pol.Scope == store.ScanScopeDefault {
		return nil, errStatus(http.StatusConflict, "conflict", "Die Standard-Richtlinie kann nicht gelöscht werden")
	}
	if err := h.opts.Store.DeleteScanPolicy(ctx, pol.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "scan.policy.delete", ResourceType: "scan_policy", ResourceID: pol.ID, ResourceName: policyName(pol, ""),
		Outcome: outcomeSuccess, Details: policyDetails(pol)})
	return api.DeleteScanPolicy204Response{}, nil
}

// ---- exceptions ----

func toAPIScanException(x store.ScanException, now time.Time) api.ScanException {
	return api.ScanException{Id: x.ID, VulnId: x.VulnID, Image: x.Image, Package: nonEmpty(x.Package), Severity: nonEmpty(x.Severity),
		Reason: x.Reason, ExpiresAt: x.ExpiresAt, Expired: !scanpolicy.Active(x, now), CreatedBy: x.CreatedBy, CreatedAt: x.CreatedAt,
		UpdatedBy: nonEmpty(x.UpdatedBy), UpdatedAt: x.UpdatedAt, Module: ptr(api.ScanExceptionModule(exceptionModule(x.Module))),
		FalsePositive: ptr(x.FalsePositive)}
}

func exceptionModule(m string) string {
	if m == "" {
		return store.ExceptionImages
	}
	return m
}

func (h *handlers) ListScanExceptions(ctx context.Context, _ api.ListScanExceptionsRequestObject) (api.ListScanExceptionsResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !p.Grants.HasAnyEnv(auth.PermScanRead) {
		return nil, errForbidden
	}
	list, err := h.opts.Store.ListScanExceptions(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := api.ListScanExceptions200JSONResponse{}
	for _, x := range list {
		// Exceptions of a stack or host are only visible to those who may read its findings.
		if envID := h.exceptionEnv(ctx, x); envID != "" && (!p.Grants.AllowsEnv(envID) || !p.Grants.HasEnv(auth.PermScanRead, envID)) {
			continue
		} else if envID == "" && exceptionModule(x.Module) != store.ExceptionImages && !p.Grants.Has(auth.PermScanPolicy) {
			continue
		}
		out = append(out, toAPIScanException(x, now))
	}
	return out, nil
}

// exceptionEnv returns the host a module exception belongs to: config
// and secret exceptions of stacks name the stack ID, host exceptions the
// host ID ("" for image exceptions and secrets in images).
func (h *handlers) exceptionEnv(ctx context.Context, x store.ScanException) string {
	switch exceptionModule(x.Module) {
	case store.ExceptionConfig, store.ExceptionSecrets:
		if s, err := h.opts.Store.GetStack(store.Unscoped(ctx), x.Image); err == nil {
			return s.EnvironmentID
		}
	case store.ExceptionHost, store.ExceptionKubernetes:
		if e, err := h.opts.Store.GetEnvironment(store.Unscoped(ctx), x.Image); err == nil {
			return e.ID
		}
	}
	return ""
}

// mayManageException: CVE exceptions and exceptions without a host are
// platform settings (scan:policy); exceptions of a stack or host of the
// modules may also be set by whoever may scan that host (scan:run), e.g.
// the admin of a tenant.
func (h *handlers) mayManageException(ctx context.Context, x store.ScanException) error {
	p, err := require(ctx, "")
	if err != nil {
		return err
	}
	if p.Grants.Has(auth.PermScanPolicy) {
		return nil
	}
	if envID := h.exceptionEnv(ctx, x); envID != "" {
		_, err := requireEnv(ctx, auth.PermScanRun, envID)
		return err
	}
	return errForbidden
}

func (h *handlers) loadScanException(ctx context.Context, id string) (store.ScanException, error) {
	if _, err := require(ctx, ""); err != nil {
		return store.ScanException{}, err
	}
	x, err := h.opts.Store.GetScanException(ctx, id)
	if err != nil {
		if isStoreNotFound(err) {
			return x, errStatus(http.StatusNotFound, "not_found", "Ausnahme nicht gefunden")
		}
		return x, err
	}
	if err := h.mayManageException(ctx, x); err != nil {
		if exceptionModule(x.Module) != store.ExceptionImages && h.exceptionEnv(ctx, x) != "" {
			return x, errStatus(http.StatusNotFound, "not_found", "Ausnahme nicht gefunden")
		}
		return x, err
	}
	return x, nil
}

func applyExceptionInput(x *store.ScanException, in api.ScanExceptionInput, create bool) error {
	vuln := strings.TrimSpace(in.VulnId)
	image := strings.TrimSpace(in.Image)
	reason := strings.TrimSpace(in.Reason)
	module := store.ExceptionImages
	if in.Module != nil {
		module = string(*in.Module)
	}
	if create {
		switch module {
		case store.ExceptionImages, store.ExceptionConfig, store.ExceptionSecrets, store.ExceptionHost, store.ExceptionKubernetes:
		default:
			return badRequest("module: images, config, secrets, host oder kubernetes")
		}
	} else {
		module = exceptionModule(x.Module)
	}
	switch {
	case vuln == "" || len(vuln) > 100 || strings.ContainsAny(vuln, " \t\r\n"):
		return badRequest("CVE, Regel oder Kennung fehlt oder ist ungültig")
	case module == store.ExceptionImages && !validImageRef(image):
		return badRequest("Ungültige Image-Referenz")
	case module != store.ExceptionImages && (image == "" || len(image) > 512):
		return badRequest("Ziel (Stack, Image oder Host) fehlt")
	case deref(in.FalsePositive) && module != store.ExceptionSecrets:
		return badRequest("Als Fehlalarm lassen sich nur Secrets markieren")
	case reason == "":
		return badRequest("Begründung ist Pflicht")
	case in.ExpiresAt.IsZero():
		return badRequest("Ablaufdatum ist Pflicht")
	case create && !in.ExpiresAt.After(time.Now()):
		return badRequest("Das Ablaufdatum muss in der Zukunft liegen")
	case in.ExpiresAt.After(time.Now().AddDate(2, 0, 1)):
		return badRequest("Eine Ausnahme gilt höchstens zwei Jahre")
	}
	if create {
		x.VulnID, x.Image = strings.ToUpper(vuln), image
		if strings.HasPrefix(strings.ToUpper(vuln), "GHSA-") {
			x.VulnID = "GHSA-" + vuln[5:]
		}
		if module != store.ExceptionImages {
			x.VulnID = vuln
		}
		x.Module, x.FalsePositive = module, deref(in.FalsePositive)
		x.Severity = strings.ToUpper(strings.TrimSpace(deref(in.Severity)))
	}
	x.Package, x.Reason, x.ExpiresAt = strings.TrimSpace(deref(in.Package)), truncate(reason, 1000), in.ExpiresAt.UTC()
	return nil
}

func exceptionDetails(x store.ScanException) map[string]any {
	return map[string]any{"vulnId": x.VulnID, "image": x.Image, "package": x.Package, "reason": x.Reason, "expiresAt": x.ExpiresAt,
		"module": exceptionModule(x.Module), "falsePositive": x.FalsePositive}
}

func (h *handlers) CreateScanException(ctx context.Context, req api.CreateScanExceptionRequestObject) (api.CreateScanExceptionResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	now := time.Now()
	x := store.ScanException{ID: uuid.NewString(), CreatedBy: actorName(ctx), CreatedAt: now, UpdatedAt: now}
	if err := applyExceptionInput(&x, *req.Body, true); err != nil {
		return nil, err
	}
	if err := h.mayManageException(ctx, x); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateScanException(ctx, x); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "scan.exception.create", ResourceType: "scan_exception", ResourceID: x.ID, ResourceName: x.VulnID,
		Outcome: outcomeSuccess, Details: exceptionDetails(x)})
	return api.CreateScanException201JSONResponse(toAPIScanException(x, now)), nil
}

func (h *handlers) UpdateScanException(ctx context.Context, req api.UpdateScanExceptionRequestObject) (api.UpdateScanExceptionResponseObject, error) {
	x, err := h.loadScanException(ctx, req.ExceptionId)
	if err != nil {
		return nil, err
	}
	old := x
	if err := applyExceptionInput(&x, *req.Body, false); err != nil {
		return nil, err
	}
	x.UpdatedBy, x.UpdatedAt = actorName(ctx), time.Now()
	if err := h.opts.Store.UpdateScanException(ctx, x); err != nil {
		return nil, err
	}
	d := exceptionDetails(x)
	d["oldExpiresAt"], d["oldReason"] = old.ExpiresAt, old.Reason
	h.audit(ctx, auditEntry{Action: "scan.exception.update", ResourceType: "scan_exception", ResourceID: x.ID, ResourceName: x.VulnID,
		Outcome: outcomeSuccess, Details: d})
	return api.UpdateScanException200JSONResponse(toAPIScanException(x, time.Now())), nil
}

func (h *handlers) DeleteScanException(ctx context.Context, req api.DeleteScanExceptionRequestObject) (api.DeleteScanExceptionResponseObject, error) {
	x, err := h.loadScanException(ctx, req.ExceptionId)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteScanException(ctx, x.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "scan.exception.delete", ResourceType: "scan_exception", ResourceID: x.ID, ResourceName: x.VulnID,
		Outcome: outcomeSuccess, Details: exceptionDetails(x)})
	return api.DeleteScanException204Response{}, nil
}

// ---- evaluation ----

// composeImage returns the "image" of a service of "compose config" output.
func composeImage(raw json.RawMessage) string {
	var svc struct {
		Image string `json:"image"`
	}
	if json.Unmarshal(raw, &svc) != nil {
		return ""
	}
	return strings.TrimSpace(svc.Image)
}

// stackImages returns the images of the services of a compose project.
func (h *handlers) stackImages(ctx context.Context, p compose.Project) ([]serviceImage, error) {
	if h.opts.Compose == nil {
		return nil, errComposeMissing
	}
	services, err := h.opts.Compose.Services(ctx, p)
	if err != nil {
		return nil, errStatus(http.StatusUnprocessableEntity, "invalid_compose", "Die Compose-Datei kann nicht gelesen werden: "+truncate(err.Error(), 300))
	}
	return imagesOfServices(services), nil
}

func refsOf(images []serviceImage) []string {
	out := make([]string, 0, len(images))
	for _, im := range images {
		if !slices.Contains(out, im.Image) {
			out = append(out, im.Image)
		}
	}
	return out
}

// imageState is the scan state of one image of a stack.
type imageState struct {
	serviceImage
	run   *store.ScanRun
	fresh bool
}

// stackEvaluation is the outcome of the policy for a stack.
type stackEvaluation struct {
	policy store.ScanPolicy
	images []imageState
	result scanpolicy.Result
}

// needsScan reports whether an image has no result or one that is too old.
func (ev stackEvaluation) needsScan() bool {
	return slices.ContainsFunc(ev.images, func(i imageState) bool { return !i.fresh })
}

// staleImages lists the images that need a scan.
func (ev stackEvaluation) staleImages() []string {
	var out []string
	for _, i := range ev.images {
		if !i.fresh && !slices.Contains(out, i.Image) {
			out = append(out, i.Image)
		}
	}
	return out
}

// sameImage compares image references after normalizing them.
func sameImage(a, b string) bool {
	if a == b {
		return true
	}
	pa, err1 := imageupdate.ParseReference(a)
	pb, err2 := imageupdate.ParseReference(b)
	return err1 == nil && err2 == nil && pa.String() == pb.String()
}

// evaluateStack applies the policy of a stack to the newest scans of its images.
func (h *handlers) evaluateStack(ctx context.Context, s store.Stack, images []serviceImage, now time.Time) (stackEvaluation, error) {
	policies, err := h.opts.Store.ListScanPolicies(ctx)
	if err != nil {
		return stackEvaluation{}, err
	}
	if h.slotOf(s.EnvironmentID) != nil {
		policies = nil // no scans on shared hosts
	}
	hl, err := h.opts.Store.GetHostLabels(ctx, s.EnvironmentID)
	if err != nil {
		return stackEvaluation{}, err
	}
	pol, ok := scanpolicy.Select(policies, s.ID, hl.Labels)
	if !ok {
		// Every policy is switched off: nothing is shown, warned or blocked.
		pol = store.ScanPolicy{ID: "", Scope: store.ScanScopeDefault, CriticalFixed: store.ScanActionShow,
			CriticalUnfixed: store.ScanActionShow, HighFixed: store.ScanActionShow, HighThreshold: 1}
	}
	latest, err := h.opts.Store.LatestScans(ctx, s.EnvironmentID)
	if err != nil {
		return stackEvaluation{}, err
	}
	ev := stackEvaluation{policy: pol}
	var input []scanpolicy.Image
	for _, im := range images {
		st := imageState{serviceImage: im}
		for i := range latest {
			if sameImage(latest[i].ImageRef, im.Image) && (st.run == nil || latest[i].StartedAt.After(st.run.StartedAt)) {
				st.run = &latest[i]
			}
		}
		if st.run != nil {
			at := st.run.StartedAt
			if st.run.FinishedAt != nil {
				at = *st.run.FinishedAt
			}
			st.fresh = pol.RescanHours <= 0 || now.Sub(at) <= time.Duration(pol.RescanHours)*time.Hour
			findings, _, err := h.opts.Store.ListVulnerabilities(ctx, st.run.ID, store.FindingFilter{MinSeverityRank: scan.SeverityHigh.Rank(), Limit: 100000})
			if err != nil {
				return ev, err
			}
			in := scanpolicy.Image{Service: im.Service, Image: im.Image}
			for _, f := range findings {
				in.Findings = append(in.Findings, scanpolicy.Finding{VulnID: f.VulnID, Severity: f.Severity, PkgName: f.PkgName,
					InstalledVersion: f.InstalledVersion, FixedVersion: f.FixedVersion})
			}
			input = append(input, in)
		} else {
			st.fresh = pol.RescanHours <= 0
		}
		ev.images = append(ev.images, st)
	}
	exceptions, err := h.opts.Store.ListScanExceptions(ctx)
	if err != nil {
		return ev, err
	}
	ev.result = scanpolicy.Evaluate(pol, input, exceptions, now)
	return ev, nil
}

// blockedMessage summarizes a blocking result.
func blockedMessage(s store.Stack, ev stackEvaluation) string {
	var ids []string
	for _, it := range ev.result.Items {
		if it.Action == store.ScanActionBlock && !slices.Contains(ids, it.VulnID) {
			ids = append(ids, it.VulnID)
		}
	}
	more := ""
	if len(ids) > 5 {
		more = fmt.Sprintf(" und %d weitere", len(ids)-5)
		ids = ids[:5]
	}
	return fmt.Sprintf("Deploy von %s blockiert: Die Scan-Richtlinie (%s) verbietet Befunde wie %s%s. Ausnahme anlegen, Image aktualisieren "+
		"oder mit Begründung übergehen.", s.Name, policyName(ev.policy, s.Name), strings.Join(ids, ", "), more)
}

// mayOverride reports whether the caller may deploy despite a block.
func mayOverride(ctx context.Context, pol store.ScanPolicy, envID string) bool {
	if !pol.AdminOverride {
		return true
	}
	p, ok := principalFrom(ctx)
	return ok && p.Grants.HasEnv(auth.PermScanOverride, envID)
}

func blockedItems(ev stackEvaluation) []map[string]string {
	var out []map[string]string
	for _, it := range ev.result.Items {
		if it.Action == store.ScanActionBlock && len(out) < 50 {
			out = append(out, map[string]string{"vulnId": it.VulnID, "image": it.Image, "package": it.PkgName})
		}
	}
	return out
}

// enforcePolicy decides a deploy on the existing scan results. It returns
// an error for a block without an accepted override. The override reason is
// audited.
func (h *handlers) enforcePolicy(ctx context.Context, s store.Stack, ev stackEvaluation, override string) error {
	if ev.result.Decision != scanpolicy.Block {
		return nil
	}
	details := map[string]any{"policy": policyName(ev.policy, s.Name), "findings": blockedItems(ev)}
	if override == "" {
		h.audit(ctx, auditEntry{Action: "scan.policy.block", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
			EnvironmentID: s.EnvironmentID, Outcome: outcomeFailure, Details: details})
		return errStatus(http.StatusConflict, "scan_policy_blocked", blockedMessage(s, ev))
	}
	if !mayOverride(ctx, ev.policy, s.EnvironmentID) {
		h.audit(ctx, auditEntry{Action: "scan.policy.override", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
			EnvironmentID: s.EnvironmentID, Outcome: "denied", Details: details})
		return errStatus(http.StatusForbidden, "forbidden", "Eine blockierte Scan-Richtlinie dürfen nur Administratoren übergehen (scan:override)")
	}
	details["reason"] = override
	h.audit(ctx, auditEntry{Action: "scan.policy.override", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess, Details: details})
	return nil
}

// ensureImage pulls ref on a host if it is not there (with registry auth).
func (h *handlers) ensureImage(ctx context.Context, c *client.Client, envID, ref string) error {
	if _, err := c.ImageInspect(ctx, ref); err == nil {
		return nil
	} else if !docker.IsNotFound(err) {
		return errors.New(cleanDockerMessage(err))
	}
	pctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	rc, err := c.ImagePull(pctx, ref, client.ImagePullOptions{RegistryAuth: h.pullAuthFor(ctx, envID, ref)})
	if err != nil {
		return errors.New(cleanDockerMessage(err))
	}
	defer func() { _ = rc.Close() }()
	for msg, err := range docker.Progress(pctx, rc) {
		if err != nil {
			return err
		}
		if msg.Error != nil {
			return errors.New(msg.Error.Message)
		}
	}
	return nil
}

// rescanBeforeDeploy pulls and scans the images whose result is missing or
// too old, inside a deploy operation, and evaluates again.
func (h *handlers) rescanBeforeDeploy(ctx context.Context, log *liveOp, s store.Stack, images []serviceImage, ev stackEvaluation,
	jobID, by string,
) stackEvaluation {
	c, e, err := h.engine(ctx, s.EnvironmentID)
	if err != nil {
		_, _ = fmt.Fprintf(log, "Scan vor dem Deploy nicht möglich: %s\n", errMessage(err))
		return ev
	}
	scanner := h.scannerFor(ctx, "", e)
	for _, ref := range ev.staleImages() {
		_, _ = fmt.Fprintf(log, "$ Scan %s mit %s (letztes Ergebnis fehlt oder ist älter als %d h)\n", ref, scanner, ev.policy.RescanHours)
		if err := h.ensureImage(ctx, c, s.EnvironmentID, ref); err != nil {
			_, _ = fmt.Fprintf(log, "  Image kann nicht geladen werden: %s\n", err)
			continue
		}
		sr, err := h.scanImageAs(ctx, jobID, by, c, e, scanner, ref)
		if err != nil {
			_, _ = fmt.Fprintf(log, "  Scan fehlgeschlagen: %s\n", err)
			continue
		}
		_, _ = fmt.Fprintf(log, "  %d Befunde (%d kritisch, %d hoch, %d behebbar)\n", sr.Total, sr.Critical, sr.High, sr.Fixable)
	}
	next, err := h.evaluateStack(ctx, s, images, time.Now())
	if err != nil {
		_, _ = fmt.Fprintf(log, "Scan-Richtlinie kann nicht ausgewertet werden: %s\n", err)
		return ev
	}
	return next
}

// ---- API: check ----

func (h *handlers) toAPICheck(ctx context.Context, p *principal, s store.Stack, ev stackEvaluation) (api.ScanCheck, error) {
	pols, err := h.describePolicies(ctx, p, []store.ScanPolicy{ev.policy})
	if err != nil {
		return api.ScanCheck{}, err
	}
	out := api.ScanCheck{Decision: api.ScanCheckDecision(ev.result.Decision), Policy: pols[0], Images: []api.ScanCheckImage{},
		Items: []api.ScanCheckItem{}, Excepted: ev.result.Excepted, NeedsScan: ev.needsScan(), Suggestions: []api.ScanSuggestion{},
		OverrideNeedsPermission: ev.policy.AdminOverride, CanOverride: mayOverride(ctx, ev.policy, s.EnvironmentID)}
	for _, im := range ev.images {
		ci := api.ScanCheckImage{Service: im.Service, Image: im.Image, State: api.ScanCheckImageStateMissing}
		if im.run != nil {
			ci.State = api.ScanCheckImageStateStale
			if im.fresh {
				ci.State = api.ScanCheckImageStateFresh
			}
			at := im.run.StartedAt
			if im.run.FinishedAt != nil {
				at = *im.run.FinishedAt
			}
			ci.ScanId, ci.ScannedAt, ci.Scanner, ci.ScannerVersion = &im.run.ID, &at, &im.run.Scanner, nonEmpty(im.run.ScannerVersion)
		}
		out.Images = append(out.Images, ci)
	}
	for _, it := range ev.result.Items {
		out.Items = append(out.Items, api.ScanCheckItem{VulnId: it.VulnID, Severity: it.Severity, PkgName: it.PkgName,
			InstalledVersion: it.InstalledVersion, FixedVersion: nonEmpty(it.FixedVersion), Image: it.Image, Service: it.Service,
			Class: api.ScanCheckItemClass(it.Class), Action: api.ScanCheckItemAction(it.Action)})
	}
	return out, nil
}

// suggestions looks for newer images of the images with findings: a newer
// version tag in the registry, or a newer image under the same tag found by
// the image update check.
func (h *handlers) suggestions(ctx context.Context, s store.Stack, ev stackEvaluation) []api.ScanSuggestion {
	out := []api.ScanSuggestion{}
	var affected []serviceImage
	for _, it := range ev.result.Items {
		si := serviceImage{Service: it.Service, Image: it.Image}
		if !slices.Contains(affected, si) {
			affected = append(affected, si)
		}
	}
	if len(affected) == 0 {
		return out
	}
	checks, _ := h.opts.Store.ListImageUpdateChecks(ctx, s.EnvironmentID)
	for _, si := range affected[:min(len(affected), 5)] {
		ref, err := imageupdate.ParseReference(si.Image)
		if err != nil || ref.Digest != "" {
			continue
		}
		creds, ca := h.registryCredsFor(ctx, s.EnvironmentID, si.Image)
		tctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		tags, err := h.registryCheckerWithCA(ca).Tags(tctx, si.Image, creds)
		cancel()
		if err == nil {
			if t := imageupdate.NewerTag(ref.Tag, tags); t != "" {
				out = append(out, api.ScanSuggestion{Service: si.Service, Image: si.Image, Kind: api.ScanSuggestionKindNewerTag,
					NewImage: ptr(replaceTag(si.Image, t))})
				continue
			}
		}
		for _, c := range checks {
			if sameImage(c.ImageRef, si.Image) && c.Status == string(imageupdate.StatusUpdateAvailable) {
				out = append(out, api.ScanSuggestion{Service: si.Service, Image: si.Image, Kind: api.ScanSuggestionKindNewDigest})
				break
			}
		}
	}
	return out
}

// replaceTag swaps the tag of an image reference as written.
func replaceTag(image, tag string) string {
	slash := strings.LastIndex(image, "/")
	if i := strings.LastIndex(image, ":"); i > slash {
		return image[:i+1] + tag
	}
	return image + ":" + tag
}

func (h *handlers) CheckStackScanPolicy(ctx context.Context, req api.CheckStackScanPolicyRequestObject) (api.CheckStackScanPolicyResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	s, _, err := h.loadStack(ctx, auth.PermStackDeploy, req.StackId)
	if err != nil {
		return nil, err
	}
	body := api.ScanCheckRequest{}
	if req.Body != nil {
		body = *req.Body
	}
	proj, err := h.projectFor(ctx, s, body.Revision)
	if err != nil {
		return nil, err
	}
	images, err := h.stackImages(ctx, proj)
	if err != nil {
		return nil, err
	}
	ev, err := h.evaluateStack(ctx, s, images, time.Now())
	if err != nil {
		return nil, err
	}
	out, err := h.toAPICheck(ctx, p, s, ev)
	if err != nil {
		return nil, err
	}
	if deref(body.Scan) && ev.needsScan() {
		t := scanTarget{Images: ev.staleImages(), Pull: true}
		if len(t.Images) == 1 {
			t.Image, t.Images = t.Images[0], nil
		}
		j, err := h.enqueueJob(ctx, "scan", s.EnvironmentID, marshalTarget(t), 0, "")
		if err != nil {
			return nil, err
		}
		out.ScanJobId = &j.ID
	}
	if ev.result.Decision != scanpolicy.Allow {
		out.Suggestions = h.suggestions(ctx, s, ev)
	}
	return api.CheckStackScanPolicy200JSONResponse(out), nil
}

// projectFor returns the compose project of the draft or of a revision.
func (h *handlers) projectFor(ctx context.Context, s store.Stack, revision *int) (compose.Project, error) {
	sec, _, err := h.stackSecrets(ctx, s.ID)
	if err != nil {
		return compose.Project{}, err
	}
	p := h.project(ctx, s.EnvironmentID, compose.Project{Name: s.Name, Compose: s.DraftCompose, Env: s.DraftEnv, Secrets: sec})
	if revision != nil {
		r, err := h.opts.Store.GetStackRevision(ctx, s.ID, int64(*revision))
		if err != nil {
			return p, errStatus(http.StatusNotFound, "not_found", "Revision nicht gefunden")
		}
		p.Compose, p.Env = r.Compose, r.Env
	}
	return p, nil
}
