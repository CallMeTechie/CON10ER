package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// Following the assistant's work (0.8.0): what a step changes (target,
// facts), typed confirmation of dangerous steps, other sources for secret
// values, stopping after a step and undoing a plan.

// toolStackSecretSet is the API tool that sets a stack secret.
const toolStackSecretSet = "stack_secret_set"

// deployResult is the result of stack_deploy: the operation plus the
// revision that was active before (for undo).
type deployResult struct {
	api.StackOperation
	PreviousRevision int64  `json:"previousRevision,omitempty"`
	NewRevision      int64  `json:"newRevision,omitempty"`
	StackID          string `json:"stackId,omitempty"`
	StackName        string `json:"stackName,omitempty"`
}

// planDetail is a fact of a step shown to the people who decide.
type planDetail struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// stepArgs reads the common arguments of a step.
type stepArgs struct {
	StackID       string `json:"stackId"`
	EnvironmentID string `json:"environmentId"`
	EnvID         string `json:"envId"`
	ContainerID   string `json:"containerId"`
	VolumeName    string `json:"volumeName"`
	Name          string `json:"name"`
	Domain        string `json:"domain"`
	EntryID       string `json:"entryId"`
	VaultEntryID  string `json:"vaultEntryId"`
	TargetVolume  string `json:"targetVolume"`
	SnapshotID    string `json:"snapshotId"`
}

func decodeStepArgs(s planStep) stepArgs {
	var a stepArgs
	_ = json.Unmarshal(s.Arguments, &a)
	if a.EnvironmentID == "" {
		a.EnvironmentID = a.EnvID
	}
	return a
}

// stackNames resolves stack names for one rendering of a plan.
type stackNames map[string]store.Stack

func (h *handlers) stackOf(ctx context.Context, cache stackNames, id string) (store.Stack, bool) {
	if s, ok := cache[id]; ok {
		return s, s.ID != ""
	}
	s, err := h.opts.Store.GetStack(ctx, id)
	if err != nil {
		cache[id] = store.Stack{}
		return s, false
	}
	cache[id] = s
	return s, true
}

// stepTarget names the object a step changes, for "Zeig mir" and the
// highlighting in the page.
func (h *handlers) stepTarget(ctx context.Context, cache stackNames, s planStep) *api.PlanStepTarget {
	a := decodeStepArgs(s)
	switch {
	case s.Tool == toolAppPublishVerify:
		return &api.PlanStepTarget{Kind: api.PlanStepTargetKindDomain, Id: a.Domain, Href: ptr("/domains"), Name: nonEmpty(a.Domain)}
	case strings.HasPrefix(s.Tool, "domains_") && a.StackID != "":
		t := &api.PlanStepTarget{Kind: api.PlanStepTargetKindDomain, Id: a.Domain, Href: ptr("/domains"), Name: nonEmpty(a.Domain)}
		if st, ok := h.stackOf(ctx, cache, a.StackID); ok {
			t.EnvironmentId = ptr(st.EnvironmentID)
		}
		if a.Domain == "" {
			t.Id = a.StackID
		}
		return t
	case a.StackID != "":
		t := &api.PlanStepTarget{Kind: api.PlanStepTargetKindStack, Id: a.StackID, Href: ptr("/stacks/" + url.PathEscape(a.StackID))}
		if st, ok := h.stackOf(ctx, cache, a.StackID); ok {
			t.Name, t.EnvironmentId = ptr(st.Name), ptr(st.EnvironmentID)
		}
		switch s.Tool {
		case toolStackSecretSet, "stack_secret_delete":
			t.Section = ptr("secrets")
			t.Href = ptr(*t.Href + "?tab=secrets")
		case "stack_delete":
			t.Href = ptr("/stacks")
		default:
			t.Section = ptr("compose")
		}
		return t
	case a.ContainerID != "" && a.EnvironmentID != "":
		return &api.PlanStepTarget{Kind: api.PlanStepTargetKindContainer, Id: a.ContainerID, EnvironmentId: ptr(a.EnvironmentID),
			Href: ptr("/containers/" + url.PathEscape(a.EnvironmentID) + "/" + url.PathEscape(a.ContainerID))}
	case a.VolumeName != "" && a.EnvironmentID != "":
		return &api.PlanStepTarget{Kind: api.PlanStepTargetKindVolume, Id: a.VolumeName, Name: ptr(a.VolumeName),
			EnvironmentId: ptr(a.EnvironmentID), Href: ptr("/volumes/" + url.PathEscape(a.EnvironmentID) + "/" + url.PathEscape(a.VolumeName))}
	case strings.HasPrefix(s.Tool, "vault_"):
		id := a.EntryID
		t := &api.PlanStepTarget{Kind: api.PlanStepTargetKindVault, Id: id, Href: ptr("/tresor")}
		if id == "" {
			t.Id = a.Name
		}
		if a.Name != "" {
			t.Name = ptr(a.Name)
		}
		return t
	}
	return nil
}

// dangerousTools need the typed name of what they remove (0.8.0).
var dangerousTools = map[string]bool{"stack_delete": true, "volume_remove": true, "backup_restore": true, "environment_delete": true}

// stepConfirmName returns the name a person types to run a dangerous step
// of the assistant ("" when the step needs no typed confirmation).
func (h *handlers) stepConfirmName(ctx context.Context, cache stackNames, r store.ApprovalRequest, s planStep) string {
	if r.ActorKind != "assistant" || !dangerousTools[s.Tool] {
		return ""
	}
	a := decodeStepArgs(s)
	switch s.Tool {
	case "stack_delete":
		if st, ok := h.stackOf(ctx, cache, a.StackID); ok {
			return st.Name
		}
		return a.StackID
	case "volume_remove":
		return a.VolumeName
	case "backup_restore":
		if a.TargetVolume != "" {
			return a.TargetVolume
		}
		return truncate(a.SnapshotID, 8)
	case "environment_delete":
		return h.envName(ctx, a.EnvironmentID)
	}
	return ""
}

var errConfirmationRequired = func(name string) error {
	return errStatus(http.StatusBadRequest, "confirmation_required",
		fmt.Sprintf("Gefährlicher Schritt: zum Bestätigen „%s“ eintippen", name))
}

// checkConfirmations makes sure the person typed the name of every
// dangerous step that runs.
func (h *handlers) checkConfirmations(ctx context.Context, r store.ApprovalRequest, steps []planStep, sel []int, typed []string) error {
	cache := stackNames{}
	for _, i := range sel {
		if i < 0 || i >= len(steps) {
			continue
		}
		name := h.stepConfirmName(ctx, cache, r, steps[i])
		if name == "" {
			continue
		}
		found := false
		for _, t := range typed {
			if strings.TrimSpace(t) == name {
				found = true
				break
			}
		}
		if !found {
			return errConfirmationRequired(name)
		}
	}
	return nil
}

// ---- secret steps ----

const (
	sealedOriginKey    = "$origin"
	originGenerated    = "generated"
	originInput        = "input"
	generateMarker     = "$generate"
	generatedSecretLen = 32
)

const secretAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

// generateSecretValue returns n random characters (letters and digits).
func generateSecretValue(n int) (string, error) {
	var b strings.Builder
	size := big.NewInt(int64(len(secretAlphabet)))
	for range n {
		i, err := rand.Int(rand.Reader, size)
		if err != nil {
			return "", err
		}
		b.WriteByte(secretAlphabet[i.Int64()])
	}
	return b.String(), nil
}

// sealedValue returns the sealed form of a secret argument.
func (h *handlers) sealedValue(v, origin string) (map[string]any, error) {
	if h.opts.Secrets == nil {
		return nil, errSecretsMissing
	}
	m := map[string]any{sealedArgKey: base64.StdEncoding.EncodeToString(h.opts.Secrets.Seal([]byte(v), sealedArgAAD))}
	if origin != "" {
		m[sealedOriginKey] = origin
	}
	return m, nil
}

// stepSecret describes where the value of a secret step comes from.
func (h *handlers) stepSecret(ctx context.Context, p *principal, s planStep) *api.PlanStepSecret {
	if s.Tool != toolStackSecretSet {
		return nil
	}
	var args map[string]any
	if json.Unmarshal(s.Arguments, &args) != nil {
		return nil
	}
	name, _ := args["name"].(string)
	out := &api.PlanStepSecret{Name: name}
	envID := s.EnvironmentID
	canRead := p != nil && (p.Grants.HasEnv(auth.PermStackSecretsRead, envID) || p.Grants.Has(auth.PermStackSecretsRead))
	switch v := args["value"].(type) {
	case map[string]any:
		out.Source = api.PlanStepSecretSourceValue
		if o, _ := v[sealedOriginKey].(string); o == originGenerated {
			out.Source = api.PlanStepSecretSourceGenerated
		}
		out.CanReveal = ptr(canRead)
	case string:
		if strings.HasPrefix(v, secretRefPrefix) {
			out.Source = api.PlanStepSecretSourceStep
			out.CanReveal = ptr(canRead)
		}
	}
	if id, _ := args["vaultEntryId"].(string); id != "" {
		out.Source, out.VaultEntryId, out.CanReveal = api.PlanStepSecretSourceVault, ptr(id), ptr(false)
		if e, err := h.opts.Store.GetVaultEntry(ctx, id); err == nil {
			out.VaultEntryName = ptr(e.Name)
		}
	}
	if out.Source == "" {
		return nil
	}
	return out
}

// applySecretChoices lets the first approver take the value of a secret
// step from elsewhere: a Tresor entry, a value CON10ER generates or a value
// they type. The plan is stored with the new arguments.
func (h *handlers) applySecretChoices(ctx context.Context, p *principal, r store.ApprovalRequest, choices []api.ApprovalSecretChoice) (store.ApprovalRequest, error) {
	if len(choices) == 0 {
		return r, nil
	}
	if r.ScheduleMode != "" {
		return r, errStatus(http.StatusConflict, "selection_differs", "Die Werte der Secrets wählt die erste Freigabe")
	}
	steps := decodePlan(r)
	var audited []map[string]any
	for _, c := range choices {
		i := c.Step - 1
		if i < 0 || i >= len(steps) || steps[i].Tool != toolStackSecretSet {
			return r, badRequest(fmt.Sprintf("Schritt %d setzt kein Secret", c.Step))
		}
		var args map[string]any
		if err := json.Unmarshal(steps[i].Arguments, &args); err != nil {
			return r, err
		}
		delete(args, "vaultEntryId")
		delete(args, "vaultField")
		delete(args, "value")
		switch c.Source {
		case api.ApprovalSecretChoiceSourceVault:
			id := strings.TrimSpace(deref(c.VaultEntryId))
			e, err := h.vaultEntry(ctx, id)
			if err != nil {
				return r, err
			}
			if e.AIAccess == store.VaultAIWrite {
				return r, errVaultWriteInStack
			}
			if !p.Grants.Has(auth.PermVaultManage) {
				return r, errStatus(http.StatusForbidden, "forbidden", "Tresor-Einträge in Stacks verwenden erfordert vault:manage")
			}
			args["vaultEntryId"] = e.ID
		case api.ApprovalSecretChoiceSourceGenerate:
			v, err := generateSecretValue(generatedSecretLen)
			if err != nil {
				return r, err
			}
			if args["value"], err = h.sealedValue(v, originGenerated); err != nil {
				return r, err
			}
		case api.ApprovalSecretChoiceSourceInput:
			v := deref(c.Value)
			if strings.TrimSpace(v) == "" || len(v) > 65536 {
				return r, badRequest(fmt.Sprintf("Schritt %d: Wert fehlt oder ist zu lang", c.Step))
			}
			var err error
			if args["value"], err = h.sealedValue(v, originInput); err != nil {
				return r, err
			}
		default:
			return r, badRequest("Quelle: vault, generate oder input")
		}
		b, _ := json.Marshal(args)
		steps[i].Arguments = b
		audited = append(audited, map[string]any{"step": c.Step, "source": string(c.Source), "secret": args["name"]})
	}
	plan, _ := json.Marshal(steps)
	if err := h.opts.Store.SetApprovalPlan(ctx, r.ID, string(plan)); err != nil {
		return r, err
	}
	h.audit(ctx, auditEntry{Action: "approval.secret.choose", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
		EnvironmentID: first(stepEnvs(steps)), Outcome: outcomeSuccess, Details: map[string]any{"choices": audited}})
	return h.opts.Store.GetApproval(ctx, r.ID)
}

// RevealApprovalSecret shows the sealed value of a secret step to a person
// who may read the stack's secrets.
func (h *handlers) RevealApprovalSecret(ctx context.Context, req api.RevealApprovalSecretRequestObject) (api.RevealApprovalSecretResponseObject, error) {
	p, r, err := h.loadApproval(ctx, req.ApprovalId)
	if err != nil {
		return nil, err
	}
	if p.Token != nil || p.User.Kind == store.UserKindService {
		return nil, errSessionRequired
	}
	if a, ok := assistantFrom(ctx); ok && a.Assistant {
		return nil, errForbidden
	}
	steps := decodePlan(r)
	i := req.Step - 1
	notRevealable := errStatus(http.StatusConflict, "not_revealable", "Dieser Schritt hat keinen Wert, der sich zeigen lässt")
	if i < 0 || i >= len(steps) || steps[i].Tool != toolStackSecretSet {
		return nil, notRevealable
	}
	s := steps[i]
	if !p.Grants.HasEnv(auth.PermStackSecretsRead, s.EnvironmentID) {
		return nil, errForbidden
	}
	var args map[string]any
	if err := json.Unmarshal(s.Arguments, &args); err != nil {
		return nil, err
	}
	if id, _ := args["vaultEntryId"].(string); id != "" {
		return nil, errStatus(http.StatusConflict, "not_revealable", "Werte aus dem Tresor lassen sich nicht anzeigen")
	}
	if _, ok := args["value"]; !ok {
		return nil, notRevealable
	}
	if err := h.openSecrets(ctx, args, []string{"value"}); err != nil {
		return nil, err
	}
	v, _ := args["value"].(string)
	name, _ := args["name"].(string)
	h.audit(ctx, auditEntry{Action: "approval.secret.reveal", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
		EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"step": req.Step, "secret": name}})
	return api.RevealApprovalSecret200JSONResponse{Name: name, Value: v}, nil
}

// ---- stop after a step ----

func (h *handlers) requestPause(id string) {
	h.assistant.mu.Lock()
	h.assistant.pauses[id] = true
	h.assistant.mu.Unlock()
}

func (h *handlers) pauseRequested(id string) bool {
	h.assistant.mu.Lock()
	defer h.assistant.mu.Unlock()
	return h.assistant.pauses[id]
}

func (h *handlers) clearPause(id string) {
	h.assistant.mu.Lock()
	delete(h.assistant.pauses, id)
	h.assistant.mu.Unlock()
}

// PauseApproval asks a running plan to stop after the current step.
func (h *handlers) PauseApproval(ctx context.Context, req api.PauseApprovalRequestObject) (api.PauseApprovalResponseObject, error) {
	p, r, err := h.loadApproval(ctx, req.ApprovalId)
	if err != nil {
		return nil, err
	}
	if p.Token != nil {
		return nil, errSessionRequired
	}
	if a, ok := assistantFrom(ctx); ok && a.Assistant {
		return nil, errForbidden
	}
	if !ownsApproval(p, r) && !canManageApprovals(p) {
		return nil, errForbidden
	}
	if r.Status != store.ApprovalApproved {
		return nil, errStatus(http.StatusConflict, "not_running", "Der Plan läuft gerade nicht")
	}
	h.requestPause(r.ID)
	h.audit(ctx, auditEntry{Action: "approval.pause", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
		Outcome: outcomeSuccess})
	a, err := h.toAPIApproval(ctx, p, r)
	if err != nil {
		return nil, err
	}
	return api.PauseApproval200JSONResponse(a), nil
}

// pauseAt reports whether the plan should stop after step i (a health
// check stays with its deploy).
func pauseAt(steps []planStep, i int) bool {
	if i+1 >= len(steps) {
		return false
	}
	next := steps[i+1]
	if next.Status != stepPending {
		return false
	}
	if next.Auto == autoVerify {
		if b := positionOf(steps, next.Bound); b > 0 && b <= i+1 {
			return false
		}
	}
	return true
}

// stopAfter ends a running plan after step i: the steps done stay with the
// request (executed), the others become a new pending request.
func (h *handlers) stopAfter(ctx context.Context, r store.ApprovalRequest, steps []planStep, i int) bool {
	h.clearPause(r.ID)
	done, rest := steps[:i+1], steps[i+1:]
	level, envs := planLevel(done)
	planJSON, _ := json.Marshal(done)
	envJSON, _ := json.Marshal(envs)
	restLevel, restEnvs := planLevel(rest)
	restPlan, _ := json.Marshal(rest)
	restEnvJSON, _ := json.Marshal(restEnvs)
	now := time.Now().UTC()
	required := 1
	if r.FourEyes {
		required = max(r.Required, 1)
	}
	expiry := 30 * time.Minute
	if cfg, err := h.assistantConfig(ctx); err == nil {
		expiry = time.Duration(cfg.ExpiryMinutes) * time.Minute
	}
	child := store.ApprovalRequest{ID: uuid.NewString(), RequestedByID: r.RequestedByID, RequestedBy: r.RequestedBy, ActorKind: r.ActorKind,
		Connection: r.Connection, TokenID: r.TokenID, ConversationID: r.ConversationID, Title: r.Title, Reason: r.Reason,
		Plan: string(restPlan), Environments: string(restEnvJSON), Level: restLevel, Required: required, Status: store.ApprovalPending,
		CreatedAt: now, ExpiresAt: now.Add(expiry), ParentID: r.ID, TenantID: r.TenantID, FourEyes: r.FourEyes, Rule: r.Rule,
		ViewSessionID: r.ViewSessionID}
	if err := h.opts.Store.SplitApproval(ctx, r.ID, string(planJSON), string(envJSON), level, &child); err != nil {
		h.log.ErrorContext(ctx, "stop plan after step", "error", err, "approval", r.ID)
		return false
	}
	if _, err := h.opts.Store.TransitionApproval(ctx, r.ID, store.ApprovalApproved, store.ApprovalExecuted, now, ""); err != nil {
		h.log.ErrorContext(ctx, "finish stopped plan", "error", err)
	}
	h.audit(ctx, auditEntry{Action: "approval.stopped", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
		EnvironmentID: first(envs), Outcome: outcomeSuccess, Details: map[string]any{"afterStep": i + 1, "openSteps": len(rest),
			"continuation": child.ID}})
	return true
}

// continuationOf returns the pending request split off when r was stopped.
func (h *handlers) continuationOf(ctx context.Context, r store.ApprovalRequest) string {
	if r.Status != store.ApprovalExecuted {
		return ""
	}
	list, err := h.opts.Store.ListApprovals(ctx, store.ApprovalFilter{ParentID: r.ID, Limit: 5})
	if err != nil || len(list) == 0 {
		return ""
	}
	return list[0].ID
}

// ---- undo ----

// undoable finds the stack deploy of an executed plan that undo returns
// to the revision before.
type undoTarget struct {
	step             int
	stack            store.Stack
	revision         int64
	previousRevision int64
	undone           bool
}

func (h *handlers) undoTargetOf(ctx context.Context, r store.ApprovalRequest, steps []planStep) (*undoTarget, string) {
	if r.Status != store.ApprovalExecuted {
		return nil, "not_executed"
	}
	var t *undoTarget
	for i, s := range steps {
		if s.Tool != "stack_deploy" || s.Status != stepSucceeded || len(s.Result) == 0 {
			continue
		}
		var res struct {
			NewRevision      int64  `json:"newRevision"`
			PreviousRevision int64  `json:"previousRevision"`
			UndoneBy         string `json:"undoneBy"`
		}
		if json.Unmarshal(s.Result, &res) != nil || res.NewRevision <= 0 || res.PreviousRevision <= 0 ||
			res.NewRevision == res.PreviousRevision {
			continue
		}
		if t != nil {
			return nil, "not_supported" // several deploys: plan anew
		}
		a := decodeStepArgs(s)
		st, err := h.opts.Store.GetStack(ctx, a.StackID)
		if err != nil {
			return nil, "not_supported"
		}
		t = &undoTarget{step: i, stack: st, revision: res.NewRevision, previousRevision: res.PreviousRevision, undone: res.UndoneBy != ""}
	}
	if t == nil {
		return nil, "not_supported"
	}
	if t.undone {
		return t, "done"
	}
	if t.stack.ActiveRevision == nil || *t.stack.ActiveRevision != t.revision {
		return t, "changed_since"
	}
	// A draft edited since the plan ran is a change of the same object too.
	if rev, err := h.opts.Store.GetStackRevision(ctx, t.stack.ID, t.revision); err == nil && rev.Compose != t.stack.DraftCompose {
		return t, "changed_since"
	}
	return t, ""
}

// planUndo describes whether the plan can be undone now.
func (h *handlers) planUndo(ctx context.Context, r store.ApprovalRequest, steps []planStep) *api.ApprovalUndo {
	if r.Status != store.ApprovalExecuted {
		return nil
	}
	t, why := h.undoTargetOf(ctx, r, steps)
	out := &api.ApprovalUndo{Available: why == ""}
	if why != "" {
		out.Reason = ptr(why)
	}
	if t != nil {
		out.Label = ptr(fmt.Sprintf("Revision %d", t.previousRevision))
		out.StackId, out.Revision = ptr(t.stack.ID), ptr(int(t.previousRevision))
	}
	return out
}

// UndoApproval deploys the revision before an executed plan again.
func (h *handlers) UndoApproval(ctx context.Context, req api.UndoApprovalRequestObject) (api.UndoApprovalResponseObject, error) {
	p, r, err := h.loadApproval(ctx, req.ApprovalId)
	if err != nil {
		return nil, err
	}
	if p.Token != nil || p.User.Kind == store.UserKindService {
		return nil, errSessionRequired
	}
	if a, ok := assistantFrom(ctx); ok && a.Assistant {
		return nil, errForbidden
	}
	h.approvalMu.Lock()
	defer h.approvalMu.Unlock()
	if r, err = h.opts.Store.GetApproval(ctx, r.ID); err != nil {
		return nil, err
	}
	steps := decodePlan(r)
	t, why := h.undoTargetOf(ctx, r, steps)
	switch why {
	case "":
	case "changed_since":
		return nil, errStatus(http.StatusConflict, "changed_since",
			"Seit dem Plan wurde der Stack noch einmal geändert – Rückgängig geht nicht mehr. Lass dir vom Assistenten einen neuen Plan machen.")
	case "done":
		return nil, errStatus(http.StatusConflict, "changed_since", "Der Plan wurde schon rückgängig gemacht")
	case "not_executed":
		return nil, errStatus(http.StatusConflict, "not_executed", "Der Plan ist nicht ausgeführt")
	default:
		return nil, errStatus(http.StatusConflict, "not_supported", "Diesen Plan kann CON10ER nicht mit einem Klick rückgängig machen")
	}
	res, err := h.DeployStack(ctx, api.DeployStackRequestObject{StackId: t.stack.ID, Body: &api.DeployStackJSONRequestBody{
		Revision: ptr(int(t.previousRevision)),
		Comment:  ptr(fmt.Sprintf("Rückgängig: Plan „%s“ (zurück auf Revision %d)", truncRunes(r.Title, 80), t.previousRevision))}})
	if err != nil {
		h.audit(ctx, auditEntry{Action: "approval.undo", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
			EnvironmentID: t.stack.EnvironmentID, Outcome: outcomeFailure, Details: map[string]any{"error": toolError(err)}})
		return nil, err
	}
	if _, ok := res.(api.DeployStack202JSONResponse); !ok {
		return nil, fmt.Errorf("unexpected deploy response %T", res)
	}
	var result map[string]any
	_ = json.Unmarshal(steps[t.step].Result, &result)
	if result == nil {
		result = map[string]any{}
	}
	result["undoneBy"], result["undoneAt"] = p.User.Username, time.Now().UTC()
	steps[t.step].Result, _ = json.Marshal(result)
	plan, _ := json.Marshal(steps)
	if err := h.opts.Store.SetApprovalPlan(ctx, r.ID, string(plan)); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "approval.undo", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
		EnvironmentID: t.stack.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"stack": t.stack.Name,
			"revision": t.revision, "backTo": t.previousRevision}})
	return api.UndoApproval200JSONResponse{Available: false, Reason: ptr("done"), Label: ptr(fmt.Sprintf("Revision %d", t.previousRevision)),
		StackId: ptr(t.stack.ID), Revision: ptr(int(t.previousRevision))}, nil
}
