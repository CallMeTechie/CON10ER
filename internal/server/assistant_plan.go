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

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/assistant"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/store"
)

// Approval of single steps and execution at a later time. The first
// approver chooses the steps (a prefix of the plan: a step needs all
// earlier ones) and the time; when enough people approved, the chosen
// steps run (now or as a job at the chosen time, actor system/scheduler)
// and the other steps stay open as a new request.

// jobApprovalExecute runs a scheduled plan.
const jobApprovalExecute = "approval_execute"

type approvalJobTarget struct {
	ApprovalID string `json:"approvalId"`
}

// restExpiry is how long steps left open by a partial approval stay open
// after the approved part was due to run.
const restExpiry = 24 * time.Hour

var errInvalidSelection = func(msg string) error { return errStatus(http.StatusBadRequest, "invalid_selection", msg) }

// selectionFrom turns 1-based step positions into sorted 0-based indices
// (nil: all steps) and checks them: the selection is a prefix of the plan
// and a health check stays with the deploy it belongs to.
func selectionFrom(steps []planStep, positions *[]int) ([]int, error) {
	n := len(steps)
	if positions == nil {
		all := make([]int, n)
		for i := range all {
			all[i] = i
		}
		return all, nil
	}
	sel := make([]int, 0, len(*positions))
	for _, p := range *positions {
		if p < 1 || p > n {
			return nil, errInvalidSelection(fmt.Sprintf("Schritt %d gibt es nicht", p))
		}
		if !slices.Contains(sel, p-1) {
			sel = append(sel, p-1)
		}
	}
	slices.Sort(sel)
	if len(sel) == 0 {
		return nil, errInvalidSelection("Mindestens einen Schritt freigeben – oder ablehnen")
	}
	for i, idx := range sel {
		if idx != i {
			return nil, errInvalidSelection(fmt.Sprintf("Schritt %d braucht Schritt %d: Schritte bauen aufeinander auf", idx+1, i+1))
		}
	}
	if k := len(sel); k < n && steps[k].Auto == autoVerify {
		if b := positionOf(steps, steps[k].Bound); b > 0 && b <= k {
			return nil, errInvalidSelection(fmt.Sprintf("Schritt %d gehört zu Schritt %d und kann nicht abgewählt werden", k+1, b))
		}
	}
	return sel, nil
}

// positionOf returns the 1-based position of the step with Number num.
func positionOf(steps []planStep, num int) int {
	for i, s := range steps {
		if s.Number == num {
			return i + 1
		}
	}
	return 0
}

func decodeSelection(r store.ApprovalRequest, n int) []int {
	if r.Selection == "" {
		all := make([]int, n)
		for i := range all {
			all[i] = i
		}
		return all
	}
	var sel []int
	_ = json.Unmarshal([]byte(r.Selection), &sel)
	return sel
}

// holdsStepPerms reports whether p holds approval:decide and the
// permissions of every step in its environment.
func holdsStepPerms(p *principal, steps []planStep) bool {
	for _, s := range steps {
		has := func(perm string) bool {
			if s.EnvironmentID == "" {
				return p.Grants.Has(perm)
			}
			return p.Grants.HasEnv(perm, s.EnvironmentID)
		}
		if !has(auth.PermApprovalDecide) {
			return false
		}
		for _, perm := range s.Permissions {
			if perm != "" && !has(perm) {
				return false
			}
		}
	}
	return true
}

// canManageScheduled tells whether p may move or cancel a scheduled plan:
// the requester, assistant:manage, or a person who could decide it.
func canManageScheduled(ctx context.Context, p *principal, r store.ApprovalRequest, steps []planStep) bool {
	if r.ViewSessionID != "" {
		return ownsApproval(p, r)
	}
	if r.RequestedByID == p.User.ID || p.Grants.Has(auth.PermAssistantManage) {
		return true
	}
	if p.User.Kind == store.UserKindService || p.Token != nil {
		return false
	}
	if a, ok := assistantFrom(ctx); ok && a.Assistant {
		return false
	}
	return holdsStepPerms(p, steps)
}

// chooseSchedule records the steps and time chosen by the first approver
// (or checks that a later approver agrees) and returns the request with
// the stored choice.
func (h *handlers) chooseSchedule(ctx context.Context, r store.ApprovalRequest, positions *[]int, choice *api.ApprovalScheduleChoice) (store.ApprovalRequest, error) {
	steps := decodePlan(r)
	if r.ScheduleMode != "" {
		sel := decodeSelection(r, len(steps))
		if positions != nil {
			want, err := selectionFrom(steps, positions)
			if err != nil {
				return r, err
			}
			if !slices.Equal(want, sel) {
				return r, errStatus(http.StatusConflict, "selection_differs", "Die erste Freigabe galt für andere Schritte – entscheide über dieselben oder lehne ab")
			}
		}
		if choice != nil && (string(choice.Mode) != r.ScheduleMode || (choice.Mode == api.ApprovalScheduleChoiceModeWindow && deref(choice.WindowId) != r.WindowID) ||
			(choice.Mode == api.ApprovalScheduleChoiceModeAt && (choice.At == nil || r.ScheduledAt == nil || !choice.At.Equal(*r.ScheduledAt)))) {
			return r, errStatus(http.StatusConflict, "selection_differs", "Die erste Freigabe galt für einen anderen Zeitpunkt – entscheide über denselben oder lehne ab")
		}
		return r, nil
	}
	sel, err := selectionFrom(steps, positions)
	if err != nil {
		return r, err
	}
	chosen := make([]planStep, 0, len(sel))
	for _, i := range sel {
		chosen = append(chosen, steps[i])
	}
	level, envs := planLevel(chosen)
	sc, err := h.scheduleContextFor(ctx, envs)
	if err != nil {
		return r, err
	}
	rs, err := sc.resolve(choice, r.ActorKind == "assistant")
	if err != nil {
		return r, err
	}
	// Four eyes were decided when the request was made (rule and actor);
	// a schedule outside the usual window asks for a second person.
	required := 1
	if r.FourEyes {
		required = max(r.Required, 1)
	}
	if rs.needsSecond {
		required = 2
	}
	selJSON := ""
	if len(sel) < len(steps) || required > 1 {
		b, _ := json.Marshal(sel)
		selJSON = string(b)
	}
	if err := h.opts.Store.SetApprovalSchedule(ctx, r.ID, store.ApprovalSchedule{Mode: rs.mode, ScheduledAt: rs.scheduledAt,
		RunUntil: rs.runUntil, WindowID: rs.windowID, Selection: selJSON, Required: required, Level: level}); err != nil {
		return r, err
	}
	return h.opts.Store.GetApproval(ctx, r.ID)
}

// finalizeApproval runs or schedules the approved steps of r and leaves
// the other steps open as a new request. Called with approvalMu held.
func (h *handlers) finalizeApproval(ctx context.Context, r store.ApprovalRequest, approvers []string) error {
	steps := decodePlan(r)
	sel := decodeSelection(r, len(steps))
	now := time.Now().UTC()
	if r.ScheduleMode == "" {
		r.ScheduleMode = string(api.ApprovalScheduleChoiceModeImmediate)
	}
	// A window that has passed since the first approval moves to its next
	// occurrence; a chosen time that has passed cannot be kept.
	if r.RunUntil != nil && now.After(*r.RunUntil) {
		if r.ScheduleMode != string(api.ApprovalScheduleChoiceModeWindow) {
			return errInvalidSchedule("Der gewählte Zeitpunkt ist vorbei – lehne ab und lass neu planen")
		}
		chosen := make([]planStep, 0, len(sel))
		for _, i := range sel {
			chosen = append(chosen, steps[i])
		}
		_, envs := planLevel(chosen)
		sc, err := h.scheduleContextFor(ctx, envs)
		if err != nil {
			return err
		}
		rs, err := sc.resolve(&api.ApprovalScheduleChoice{Mode: api.ApprovalScheduleChoiceModeWindow, WindowId: ptr(r.WindowID)}, r.ActorKind == "assistant")
		if err != nil {
			return err
		}
		r.ScheduledAt, r.RunUntil = rs.scheduledAt, rs.runUntil
	}
	parentDone := true
	if r.ParentID != "" {
		if par, err := h.opts.Store.GetApproval(ctx, r.ParentID); err == nil && par.Status != store.ApprovalExecuted {
			parentDone = false
		}
	}
	runNow := r.ScheduleMode == string(api.ApprovalScheduleChoiceModeImmediate) && parentDone
	target := store.ApprovalScheduled
	if runNow {
		target = store.ApprovalApproved
	}
	ok, err := h.opts.Store.TransitionApproval(ctx, r.ID, store.ApprovalPending, target, now, "")
	if err != nil || !ok {
		return err
	}
	// Split off the steps that were not approved.
	if len(sel) < len(steps) {
		approved, rest := steps[:len(sel)], steps[len(sel):]
		level, envs := planLevel(approved)
		planJSON, _ := json.Marshal(approved)
		envJSON, _ := json.Marshal(envs)
		restLevel, restEnvs := planLevel(rest)
		required := 1
		if r.FourEyes {
			required = fourEyesRequired(r.ActorKind, r.Connection)
		}
		due := now
		if r.ScheduledAt != nil && r.ScheduledAt.After(due) {
			due = *r.ScheduledAt
		}
		restPlan, _ := json.Marshal(rest)
		restEnvJSON, _ := json.Marshal(restEnvs)
		child := store.ApprovalRequest{ID: uuid.NewString(), RequestedByID: r.RequestedByID, RequestedBy: r.RequestedBy, ActorKind: r.ActorKind,
			Connection: r.Connection, TokenID: r.TokenID, ConversationID: r.ConversationID, Title: r.Title, Reason: r.Reason,
			Plan: string(restPlan), Environments: string(restEnvJSON), Level: restLevel, Required: required, Status: store.ApprovalPending,
			CreatedAt: now, ExpiresAt: due.Add(restExpiry), ParentID: r.ID, TenantID: r.TenantID, FourEyes: r.FourEyes, Rule: r.Rule,
			ViewSessionID: r.ViewSessionID}
		if err := h.opts.Store.SplitApproval(ctx, r.ID, string(planJSON), string(envJSON), level, &child); err != nil {
			return err
		}
		h.audit(ctx, auditEntry{Action: "approval.split", ResourceType: "approval", ResourceID: child.ID, ResourceName: child.Title,
			EnvironmentID: first(restEnvs), Outcome: outcomeSuccess, Details: map[string]any{"parent": r.ID,
				"approvedSteps": len(approved), "openSteps": len(rest)}})
	}
	details := map[string]any{"approvedBy": approvers, "mode": r.ScheduleMode, "steps": len(sel)}
	if r.ScheduledAt != nil {
		details["scheduledAt"] = *r.ScheduledAt
	}
	if r.WindowID != "" {
		details["window"] = r.WindowID
	}
	_, envs := planLevel(steps)
	h.audit(ctx, auditEntry{Action: "approval.approved", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
		EnvironmentID: first(envs), Outcome: outcomeSuccess, Details: details})
	body := fmt.Sprintf("Freigegeben von %s; der Plan wird ausgeführt.", strings.Join(approvers, ", "))
	if !runNow {
		at := now
		if r.ScheduledAt != nil {
			at = *r.ScheduledAt
		}
		body = fmt.Sprintf("Freigegeben von %s; geplant für %s.", strings.Join(approvers, ", "), at.Format(time.RFC3339))
	}
	if !chatPlan(r) || !runNow || len(approvers) != 1 {
		// Whoever approves their own plan in the chat knows that they did.
		h.notify(ctx, first(envs), message{event: eventApprovalDecided, severity: sevInfo, title: "Freigegeben: " + r.Title, body: body,
			link: "/approvals/" + r.ID})
	}
	if runNow {
		id := r.ID
		h.loops.Add(1)
		go func() {
			defer h.loops.Done()
			h.executePlan(id, false)
		}()
		return nil
	}
	at := now
	if r.ScheduledAt != nil {
		at = *r.ScheduledAt
	}
	return h.enqueuePlanJob(ctx, r, at)
}

// enqueuePlanJob starts the job that runs a scheduled plan at time at.
func (h *handlers) enqueuePlanJob(ctx context.Context, r store.ApprovalRequest, at time.Time) error {
	if h.runner == nil {
		return errStatus(http.StatusServiceUnavailable, "jobs_disabled", "Hintergrund-Jobs sind abgeschaltet")
	}
	_, envs := planLevel(decodePlan(r))
	j, err := h.runner.Enqueue(ctx, jobs.Spec{Type: jobApprovalExecute, EnvironmentID: first(envs),
		Target: approvalJobTarget{ApprovalID: r.ID}, RunAfter: at, CreatedBy: "scheduler", ActorType: "system"})
	if err != nil {
		return err
	}
	return h.opts.Store.SetApprovalJob(ctx, r.ID, j.ID, r.ScheduledAt, r.RunUntil, r.WindowID, r.ScheduleMode)
}

// requeuePlan moves the job of a scheduled plan to a later time.
func (h *handlers) requeuePlan(ctx context.Context, r store.ApprovalRequest, at time.Time) error {
	if r.JobID != "" {
		if j, err := h.opts.Store.GetJob(ctx, r.JobID); err == nil && j.Status == store.JobQueued {
			_, _ = h.runner.Cancel(ctx, r.JobID)
		}
	}
	return h.enqueuePlanJob(ctx, r, at)
}

// runApprovalJob starts a scheduled plan when its time has come.
func (h *handlers) runApprovalJob(ctx context.Context, run *jobs.Run) (any, error) {
	var t approvalJobTarget
	if err := run.Target(&t); err != nil {
		return nil, jobs.Permanent(err)
	}
	ctx = withActor(ctx, actor{Type: "system", Name: "scheduler"})
	h.approvalMu.Lock()
	r, err := h.opts.Store.GetApproval(ctx, t.ApprovalID)
	if err != nil {
		h.approvalMu.Unlock()
		return nil, jobs.Permanent(fmt.Errorf("freigabe nicht gefunden: %w", err))
	}
	if r.Status != store.ApprovalScheduled || r.JobID != run.Job.ID {
		h.approvalMu.Unlock()
		return map[string]any{"skipped": true, "status": r.Status}, nil
	}
	now := time.Now().UTC()
	if r.RunUntil != nil && !now.Before(*r.RunUntil) {
		h.approvalMu.Unlock()
		h.expireScheduled(ctx, r, "Verfallen: Der Plan konnte nicht bis zum Ende des Zeitfensters starten")
		return map[string]any{"expired": true}, nil
	}
	if r.ParentID != "" {
		par, err := h.opts.Store.GetApproval(ctx, r.ParentID)
		switch {
		case err == nil && par.Status == store.ApprovalExecuted:
		case err == nil && (par.Status == store.ApprovalScheduled || par.Status == store.ApprovalApproved || par.Status == store.ApprovalPending):
			run.Logf("Wartet auf den vorherigen Teil des Plans (%s)", par.Status)
			err := h.requeuePlan(ctx, r, now.Add(time.Minute))
			h.approvalMu.Unlock()
			return map[string]any{"waiting": "parent"}, err
		default:
			h.approvalMu.Unlock()
			h.closeRequest(ctx, r, store.ApprovalCancelled, "Abgebrochen: Der vorherige Teil des Plans wurde nicht ausgeführt")
			return map[string]any{"cancelled": true}, nil
		}
	}
	ok, err := h.opts.Store.TransitionApproval(ctx, r.ID, store.ApprovalScheduled, store.ApprovalApproved, now, "")
	h.approvalMu.Unlock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return map[string]any{"skipped": true}, nil
	}
	run.Logf("Führe den freigegebenen Plan „%s“ aus", r.Title)
	h.executePlan(r.ID, true)
	r, _ = h.opts.Store.GetApproval(context.WithoutCancel(ctx), r.ID)
	res := map[string]any{"approvalId": r.ID, "status": r.Status}
	if r.Status == store.ApprovalFailed {
		return res, jobs.Permanent(fmt.Errorf("plan fehlgeschlagen: %s", r.Error))
	}
	return res, nil
}

// closeRequest ends a pending or scheduled request (cancelled or
// expired), stops its job, notifies and closes the requests that depend
// on it.
func (h *handlers) closeRequest(ctx context.Context, r store.ApprovalRequest, to, msg string) bool {
	ok, err := h.opts.Store.TransitionApproval(ctx, r.ID, r.Status, to, time.Now().UTC(), msg)
	if err != nil || !ok {
		return false
	}
	if r.Status == store.ApprovalScheduled && r.JobID != "" && h.runner != nil {
		if j, err := h.opts.Store.GetJob(ctx, r.JobID); err == nil && j.Status == store.JobQueued {
			_, _ = h.runner.Cancel(ctx, r.JobID)
		}
	}
	action := "approval.cancel"
	if to == store.ApprovalExpired {
		action = "approval.expire"
	}
	h.audit(ctx, auditEntry{Action: action, ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title, Outcome: outcomeSuccess,
		Details: map[string]any{"reason": msg, "previous": r.Status}})
	if r.Status == store.ApprovalScheduled {
		_, envs := planLevel(decodePlan(r))
		h.notify(ctx, first(envs), message{event: eventApprovalFailed, severity: sevWarning, title: "Geplanter Plan beendet: " + r.Title,
			body: msg, link: "/approvals/" + r.ID})
	}
	h.closeChildren(ctx, r.ID, "Abgebrochen: Der vorherige Teil des Plans wurde nicht ausgeführt")
	return true
}

// closeChildren cancels the open requests split off from parentID.
func (h *handlers) closeChildren(ctx context.Context, parentID, msg string) {
	list, err := h.opts.Store.ListApprovals(ctx, store.ApprovalFilter{ParentID: parentID,
		Statuses: []string{store.ApprovalPending, store.ApprovalScheduled}})
	if err != nil {
		return
	}
	for _, c := range list {
		h.closeRequest(ctx, c, store.ApprovalCancelled, msg)
	}
}

// expireScheduled closes a scheduled plan whose window has passed.
func (h *handlers) expireScheduled(ctx context.Context, r store.ApprovalRequest, msg string) {
	h.closeRequest(withActor(ctx, actor{Type: "system", Name: "scheduler"}), r, store.ApprovalExpired, msg)
}

// limitReached tells the admins that the assistant hit its daily limit
// (once per day and reason is enough: notifications are rate-limited by
// the channels).
func (h *handlers) limitReached(ctx context.Context, used, limit int, what string) {
	h.notify(ctx, "", message{event: eventAssistantLimit, severity: sevWarning,
		title: fmt.Sprintf("KI-Assistent: Tageslimit erreicht (%d von %d)", used, limit), body: what, link: "/settings/tenant/maintenance"})
}

// holdForLimit handles a plan of the assistant that would exceed the
// daily limit: it waits until the next day or fails, by the rules.
// Returns true when the plan must not run now.
func (h *handlers) holdForLimit(ctx context.Context, r store.ApprovalRequest, steps []planStep) (bool, string) {
	if r.ActorKind != "assistant" {
		return false, ""
	}
	rules, err := h.assistantRules(ctx)
	if err != nil {
		return true, "Regeln des Assistenten nicht lesbar"
	}
	used, _, err := h.usageToday(ctx)
	if err != nil {
		return true, "Tageszähler nicht lesbar"
	}
	need := 0
	for _, s := range steps {
		if s.Status == stepPending {
			need += s.actions()
		}
	}
	if used+need <= rules.DailyLimit {
		return false, ""
	}
	h.limitReached(ctx, used, rules.DailyLimit, fmt.Sprintf("Plan „%s“ braucht %d Aktionen.", r.Title, need))
	if rules.OnLimit == onLimitPause {
		next := assistant.NextMidnight(time.Now(), usageLocation()).UTC()
		if r.RunUntil == nil || next.Before(*r.RunUntil) {
			if ok, _ := h.opts.Store.TransitionApproval(ctx, r.ID, store.ApprovalApproved, store.ApprovalScheduled, time.Now(), ""); ok {
				r.Status, r.ScheduledAt = store.ApprovalScheduled, &next
				if r.ScheduleMode == "" {
					r.ScheduleMode = string(api.ApprovalScheduleChoiceModeImmediate)
				}
				if err := h.requeuePlan(ctx, r, next); err == nil {
					h.audit(ctx, auditEntry{Action: "approval.hold", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
						Outcome: outcomeSuccess, Details: map[string]any{"reason": "daily_limit", "used": used, "limit": rules.DailyLimit,
							"need": need, "until": next}})
					return true, ""
				}
			}
		}
	}
	return true, fmt.Sprintf("Tageslimit erreicht: %d von %d Aktionen verbraucht, der Plan braucht %d", used, rules.DailyLimit, need)
}

// RescheduleApproval moves a scheduled plan to another time.
func (h *handlers) RescheduleApproval(ctx context.Context, req api.RescheduleApprovalRequestObject) (api.RescheduleApprovalResponseObject, error) {
	p, r, err := h.loadApproval(ctx, req.ApprovalId)
	if err != nil {
		return nil, err
	}
	h.approvalMu.Lock()
	defer h.approvalMu.Unlock()
	if r, err = h.opts.Store.GetApproval(ctx, r.ID); err != nil {
		return nil, err
	}
	steps := decodePlan(r)
	if !canManageScheduled(ctx, p, r, steps) {
		return nil, errForbidden
	}
	if r.Status != store.ApprovalScheduled {
		return nil, errStatus(http.StatusConflict, "not_scheduled", "Nur geplante Pläne lassen sich verschieben")
	}
	_, envs := planLevel(steps)
	sc, err := h.scheduleContextFor(ctx, envs)
	if err != nil {
		return nil, err
	}
	rs, err := sc.resolve(req.Body, r.ActorKind == "assistant")
	if err != nil {
		return nil, err
	}
	decisions, err := h.opts.Store.ListApprovalDecisions(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	if rs.needsSecond && len(approverNames(decisions)) < 2 {
		return nil, errStatus(http.StatusConflict, "needs_second",
			"„Sofort“ außerhalb eines Wartungsfensters braucht eine zweite Freigabe – wähle ein Fenster")
	}
	r.ScheduleMode, r.ScheduledAt, r.RunUntil, r.WindowID = rs.mode, rs.scheduledAt, rs.runUntil, rs.windowID
	at := time.Now().UTC()
	if rs.scheduledAt != nil {
		at = *rs.scheduledAt
	}
	if err := h.requeuePlan(ctx, r, at); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "approval.reschedule", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
		EnvironmentID: first(envs), Outcome: outcomeSuccess, Details: map[string]any{"mode": rs.mode, "scheduledAt": at, "window": rs.windowID}})
	r, err = h.opts.Store.GetApproval(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	a, err := h.toAPIApproval(ctx, p, r)
	if err != nil {
		return nil, err
	}
	return api.RescheduleApproval200JSONResponse(a), nil
}
