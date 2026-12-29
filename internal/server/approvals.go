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

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// Notification events of the approval system.
const (
	eventApprovalRequested = "approval.requested"
	eventApprovalDecided   = "approval.decided"
	eventApprovalExecuted  = "approval.executed"
	eventApprovalFailed    = "approval.failed"
)

// Step states.
const (
	stepPending   = "pending"
	stepRunning   = "running"
	stepSucceeded = "succeeded"
	stepFailed    = "failed"
	stepSkipped   = "skipped"
)

// maxPlanSteps bounds the steps of one plan.
const maxPlanSteps = 20

// planStep is one stored step of a plan.
type planStep struct {
	Tool          string          `json:"tool"`
	Arguments     json.RawMessage `json:"arguments"`
	Summary       string          `json:"summary"`
	Category      string          `json:"category"`
	Permissions   []string        `json:"permissions"`
	EnvironmentID string          `json:"environmentId,omitempty"`
	Diff          string          `json:"diff,omitempty"`
	Status        string          `json:"status"`
	Result        json.RawMessage `json:"result,omitempty"`
	Error         string          `json:"error,omitempty"`
	// Number is the position in the plan as proposed (1-based); it stays
	// when open steps are split off into a new request.
	Number int `json:"number,omitempty"`
	// Auto marks steps inserted by the rules (backup, verify); Bound is
	// the Number of the step they belong to.
	Auto  string `json:"auto,omitempty"`
	Bound int    `json:"bound,omitempty"`
	// Actions count against the daily limit of the assistant.
	Actions int `json:"actions,omitempty"`
	// Ref identifies the step for later steps that use its result.
	Ref string `json:"ref,omitempty"`
	// Details are facts for the people who decide (route, target …).
	Details []planDetail `json:"details,omitempty"`
}

func (s planStep) actions() int {
	if s.Tool == toolHumanStep {
		return 0
	}
	return max(s.Actions, 1)
}

func planActions(steps []planStep) int {
	n := 0
	for _, s := range steps {
		n += s.actions()
	}
	return n
}

// lowRiskTools change something but touch no running service (they add a
// backup, a scan or an image).
var lowRiskTools = map[string]bool{"backup_run": true, "scan_image": true, "image_pull": true, toolAssistantBackup: true,
	toolStackVerify: true}

// stepRisk rates a plan step for the people who decide: critical tools are
// high, tools that leave running services alone low, the others medium.
// Tools can set their own risk (e.g. critical for a restore, human for a
// step a person does).
func (h *handlers) stepRisk(tool, category string) api.PlanStepRisk {
	if t, ok := h.toolByName(tool); ok && t.risk != "" {
		return t.risk
	}
	return stepRisk(tool, category)
}

func stepRisk(tool, category string) api.PlanStepRisk {
	switch {
	case category == catCritical:
		return api.PlanStepRiskHigh
	case category == catRead || lowRiskTools[tool]:
		return api.PlanStepRiskLow
	default:
		return api.PlanStepRiskMedium
	}
}

type stepInput struct {
	tool string
	args json.RawMessage
}

type planInput struct {
	title, reason              string
	connection, conversationID string
	steps                      []stepInput
	// suggestion receives the plan instead of storing it: the vendor's
	// assistant in a remote support with "Nur ansehen" (0.8.0).
	suggestion *planSuggestion
}

func levelRank(c string) int {
	switch c {
	case catCritical:
		return 2
	case catChange:
		return 1
	}
	return 0
}

// actorKind classifies who asks: the assistant (MCP, chat, service account
// with role assistant), another service account or a person.
func (h *handlers) actorKind(ctx context.Context, p *principal) string {
	if a, ok := assistantFrom(ctx); ok && a.Assistant {
		return "assistant"
	}
	if p.User.Kind == store.UserKindService {
		if h.isAssistantAccount(ctx, p.User) {
			return "assistant"
		}
		return "service"
	}
	return "user"
}

// proposePlan validates a plan for p and stores it as a pending approval
// request. Every step is checked against p's permissions now and again when
// it runs.
func (h *handlers) proposePlan(ctx context.Context, p *principal, in planInput) (api.ApprovalRequest, error) {
	kind := h.actorKind(ctx, p)
	if kind == "assistant" && !h.assistantEnabled(ctx) {
		return api.ApprovalRequest{}, errAssistantDisabled
	}
	title := strings.TrimSpace(in.title)
	if title == "" || len(title) > 200 {
		return api.ApprovalRequest{}, badRequest("Titel: 1 bis 200 Zeichen")
	}
	if len(in.steps) == 0 || len(in.steps) > maxPlanSteps {
		return api.ApprovalRequest{}, badRequest(fmt.Sprintf("Ein Plan hat 1 bis %d Schritte", maxPlanSteps))
	}
	if len(in.reason) > 4000 {
		return api.ApprovalRequest{}, badRequest("Begründung: höchstens 4000 Zeichen")
	}
	cfg, err := h.assistantConfig(ctx)
	if err != nil {
		return api.ApprovalRequest{}, err
	}
	ctx, ps := withPlanState(ctx)
	// Composite tools become several steps (domains_apply, M26).
	var expanded []stepInput
	for i, s := range in.steps {
		var parts []stepInput
		var err error
		switch s.tool {
		case toolDomainsApply:
			parts, err = h.expandDomainsApply(ctx, s.args)
		case toolGithubPR:
			parts, err = h.expandGithubPR(ctx, s.args)
		case toolAppPublish:
			parts, err = h.expandAppPublish(ctx, s.args, len(expanded))
		default:
			expanded = append(expanded, s)
			continue
		}
		if err != nil {
			var he *httpError
			if errors.As(err, &he) {
				return api.ApprovalRequest{}, &httpError{Status: he.Status, Code: he.Code,
					Message: fmt.Sprintf("Schritt %d (%s): %s", i+1, s.tool, he.Message)}
			}
			return api.ApprovalRequest{}, err
		}
		expanded = append(expanded, parts...)
	}
	if len(expanded) > maxPlanSteps {
		return api.ApprovalRequest{}, badRequest(fmt.Sprintf("Ein Plan hat 1 bis %d Schritte", maxPlanSteps))
	}
	in.steps = expanded
	steps := make([]planStep, 0, len(in.steps))
	human, _ := h.toolByName(toolHumanStep)
	humanStep := func(a humanArgs, bound int) (planStep, error) {
		raw, _ := json.Marshal(a)
		pos := ps.pos
		ps.pos = 0 // inserted steps cannot be referenced by position
		prep, err := human.prepare(ctx, h, raw)
		ps.pos = pos
		if err != nil {
			return planStep{}, err
		}
		norm, _ := json.Marshal(prep.args)
		return planStep{Tool: toolHumanStep, Arguments: norm, Summary: prep.summary, Category: catChange,
			Permissions: slices.Clone(prep.perms), EnvironmentID: prep.envID, Status: stepPending, Auto: autoHuman, Bound: bound}, nil
	}
	for i, s := range in.steps {
		t, ok := h.toolByName(s.tool)
		if isAssistantVaultDelete(s.tool) {
			if vendorView(p) != nil {
				return api.ApprovalRequest{}, errRemoteVaultDelete
			}
			if kind == "assistant" {
				return api.ApprovalRequest{}, errAssistantVaultDelete
			}
		}
		if !ok || t.name == toolAssistantBackup || t.name == toolProposePlan {
			return api.ApprovalRequest{}, badRequest(fmt.Sprintf("Schritt %d: unbekanntes Werkzeug %q", i+1, s.tool))
		}
		if t.category == catRead {
			return api.ApprovalRequest{}, badRequest(fmt.Sprintf("Schritt %d: %s liest nur und braucht keine Freigabe", i+1, s.tool))
		}
		args := s.args
		if len(args) == 0 || string(args) == "null" {
			args = json.RawMessage("{}")
		}
		ps.pos = i + 1
		ref := uuid.NewString()[:8]
		prep, err := t.prepare(ctx, h, args)
		if err != nil {
			var he *httpError
			if errors.As(err, &he) {
				return api.ApprovalRequest{}, &httpError{Status: he.Status, Code: he.Code,
					Message: fmt.Sprintf("Schritt %d (%s): %s", i+1, s.tool, he.Message)}
			}
			return api.ApprovalRequest{}, err
		}
		norm, err := json.Marshal(prep.args)
		if err != nil {
			return api.ApprovalRequest{}, err
		}
		perms := []string{t.perm}
		for _, extra := range prep.perms {
			if !slices.Contains(perms, extra) {
				perms = append(perms, extra)
			}
		}
		for _, ha := range prep.humanBefore {
			st, err := humanStep(ha, i+1)
			if err != nil {
				return api.ApprovalRequest{}, err
			}
			steps = append(steps, st)
		}
		steps = append(steps, planStep{Tool: t.name, Arguments: norm, Summary: prep.summary, Category: t.category,
			Permissions: perms, EnvironmentID: prep.envID, Diff: truncate(h.redact(ctx, prep.diff), 64<<10), Status: stepPending,
			Number: i + 1, Actions: max(prep.actions, 1), Ref: ref, Details: prep.details})
		ps.stepRefs[i+1] = ref
		for _, ha := range prep.humanAfter {
			st, err := humanStep(ha, i+1)
			if err != nil {
				return api.ApprovalRequest{}, err
			}
			steps = append(steps, st)
		}
	}
	vendor := vendorView(p)
	if kind == "assistant" {
		rules, err := h.assistantRules(ctx)
		if err != nil {
			return api.ApprovalRequest{}, err
		}
		// Added steps stand behind the proposed ones and may refer to all.
		ps.pos = len(in.steps) + 1
		if steps, err = h.insertSafetySteps(ctx, rules, steps); err != nil {
			var he *httpError
			if errors.As(err, &he) {
				return api.ApprovalRequest{}, &httpError{Status: he.Status, Code: he.Code, Message: "Sicherheitsnetz: " + he.Message}
			}
			return api.ApprovalRequest{}, err
		}
		used, _, err := h.usageToday(ctx)
		if err != nil {
			return api.ApprovalRequest{}, err
		}
		if need := planActions(steps); vendor == nil && used+need > rules.DailyLimit {
			h.audit(ctx, auditEntry{Action: "approval.request", ResourceType: "approval", ResourceName: title, Outcome: outcomeDenied,
				Details: map[string]any{"reason": "daily_limit", "used": used, "limit": rules.DailyLimit, "need": need}})
			h.limitReached(ctx, used, rules.DailyLimit, "Neuer Plan abgelehnt: "+title)
			return api.ApprovalRequest{}, errDailyLimit(used, rules.DailyLimit, need)
		}
	}
	renumber(steps)
	resolveRefMarks(steps)
	if in.suggestion != nil {
		*in.suggestion = h.suggestionOf(title, strings.TrimSpace(in.reason), steps)
		return api.ApprovalRequest{}, nil
	}
	level, envs := planLevel(steps)
	required := 1
	conn := in.connection
	if conn == "" {
		conn = connAPI
	}
	fourEyes, rule := h.planFourEyes(ctx, kind, level, cfg, steps)
	if vendor != nil {
		// The support person decides the plans of their assistant; four eyes
		// are for the customer's own people (0.8.0).
		fourEyes, rule = false, ""
	}
	expiry := time.Duration(cfg.ExpiryMinutes) * time.Minute
	if fourEyes {
		required = fourEyesRequired(kind, conn)
		if rule != store.RuleAssistantCritical {
			if ar, ok := h.fourEyesRuleAny(ctx, rule, first(envs)); ok {
				expiry = time.Duration(ar.ExpiryMinutes) * time.Minute
			}
		}
	}
	planJSON, _ := json.Marshal(steps)
	envJSON, _ := json.Marshal(envs)
	now := time.Now().UTC()
	r := store.ApprovalRequest{ID: uuid.NewString(), RequestedByID: p.User.ID, RequestedBy: p.User.Username, ActorKind: kind,
		Connection: conn, ConversationID: in.conversationID, Title: title, Reason: strings.TrimSpace(in.reason),
		Plan: string(planJSON), Environments: string(envJSON), Level: level, Required: required, Status: store.ApprovalPending,
		CreatedAt: now, ExpiresAt: now.Add(expiry), FourEyes: fourEyes, Rule: rule}
	if p.Token != nil {
		r.TokenID = p.Token.ID
	}
	if vendor != nil {
		// The person of record is who granted the remote support; only the
		// support person's view sees the request.
		creator, err := h.grantCreator(ctx, *vendor)
		if err != nil {
			return api.ApprovalRequest{}, errStatus(http.StatusConflict, "remote_ended", "Die Freigabe des Fernsupports gilt nicht mehr")
		}
		r.RequestedByID, r.ViewSessionID, r.Required = creator, vendor.ID, 1
		r.TenantID = vendor.WorkTenant()
	}
	if h.mayRunAlone(ctx, r, steps) {
		r.Autonomous, r.ScheduleMode = true, string(api.ApprovalScheduleChoiceModeImmediate)
	}
	if err := h.opts.Store.CreateApproval(ctx, r); err != nil {
		return api.ApprovalRequest{}, err
	}
	tools := make([]string, 0, len(steps))
	for _, s := range steps {
		tools = append(tools, s.Tool)
	}
	h.audit(ctx, auditEntry{Action: "approval.request", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
		EnvironmentID: first(envs), Outcome: outcomeSuccess, Details: map[string]any{"tools": tools, "level": level,
			"required": required, "expiresAt": r.ExpiresAt, "connection": r.Connection, "actorKind": kind, "fourEyes": fourEyes, "rule": rule,
			"autonomous": r.Autonomous}})
	if r.Autonomous {
		if r, err = h.runAlone(ctx, r); err != nil {
			return api.ApprovalRequest{}, err
		}
		return h.toAPIApproval(ctx, p, r)
	}
	var body strings.Builder
	how := "eine Freigabe"
	switch {
	case fourEyes && required > 1:
		how = "Vier-Augen-Prinzip, zwei Personen"
	case fourEyes:
		how = "Vier-Augen-Prinzip"
	case required > 1:
		how = "zwei Freigaben"
	}
	fmt.Fprintf(&body, "%s beantragt (%s, %s):\n", r.RequestedBy, kind, how)
	for i, s := range steps {
		fmt.Fprintf(&body, "%d. %s\n", i+1, plainText(s.Summary))
	}
	if r.Reason != "" {
		fmt.Fprintf(&body, "Begründung: %s\n", truncate(r.Reason, 500))
	}
	fmt.Fprintf(&body, "Läuft ab: %s", r.ExpiresAt.Format(time.RFC3339))
	h.notify(ctx, first(envs), message{event: eventApprovalRequested, severity: sevWarning,
		title: "Freigabe nötig: " + r.Title, body: body.String(), link: "/approvals/" + r.ID})
	return h.toAPIApproval(ctx, p, r)
}

// renumber gives the steps their positions (1-based) and points automatic
// steps at the new position of the step they belong to.
func renumber(steps []planStep) {
	pos := map[int]int{}
	for i := range steps {
		if steps[i].Auto == "" {
			pos[steps[i].Number] = i + 1
		}
	}
	for i := range steps {
		if steps[i].Auto != "" {
			steps[i].Bound = pos[steps[i].Bound]
		}
		steps[i].Number = i + 1
	}
}

// planLevel returns the highest category and the environments of steps.
func planLevel(steps []planStep) (string, []string) {
	level := catChange
	envs := []string{}
	for _, s := range steps {
		if levelRank(s.Category) > levelRank(level) {
			level = s.Category
		}
		if s.EnvironmentID != "" && !slices.Contains(envs, s.EnvironmentID) {
			envs = append(envs, s.EnvironmentID)
		}
	}
	return level, envs
}

// plainText removes the inline markup (**bold**, `code`) of step summaries
// for channels that show plain text.
func plainText(s string) string {
	return strings.NewReplacer("**", "", "`", "").Replace(s)
}

func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func decodePlan(r store.ApprovalRequest) []planStep {
	var steps []planStep
	_ = json.Unmarshal([]byte(r.Plan), &steps)
	for i := range steps {
		if steps[i].Number == 0 {
			steps[i].Number = i + 1 // plans from before M13
		}
	}
	return steps
}

// canDecide tells whether p may approve or reject r now, and if not, why.
// selfChat allows the requester to decide their own chat plans (setting selfApproveChat).
func canDecide(ctx context.Context, p *principal, r store.ApprovalRequest, steps []planStep, decisions []store.ApprovalDecision, selfChat bool) (bool, string) {
	switch {
	case r.Status != store.ApprovalPending || !time.Now().Before(r.ExpiresAt):
		return false, "not_pending"
	case r.ViewSessionID != "":
		// A plan of the vendor's assistant: its support person decides it,
		// in their view with "Ändern erlauben" (0.8.0).
		if v := vendorView(p); v == nil || v.ID != r.ViewSessionID || v.Mode != store.ViewModeWrite {
			return false, "forbidden"
		}
		if slices.ContainsFunc(decisions, func(d store.ApprovalDecision) bool { return d.UserID == p.User.ID }) {
			return false, "already_decided"
		}
		return true, ""
	case p.User.Kind == store.UserKindService:
		return false, "service_account"
	case p.Token != nil:
		return false, "session_required"
	case r.RequestedByID == p.User.ID && (r.FourEyes || !selfChat || r.Connection != "chat"):
		return false, "own_request"
	case r.FourEyes && !p.User.CanApprove:
		return false, "not_approver"
	case slices.ContainsFunc(decisions, func(d store.ApprovalDecision) bool { return d.UserID == p.User.ID }):
		return false, "already_decided"
	}
	if a, ok := assistantFrom(ctx); ok && a.Assistant {
		return false, "service_account"
	}
	if !holdsStepPerms(p, steps) {
		return false, "forbidden"
	}
	return true, ""
}

// canManageApprovals reports whether p manages the requests of others in
// its tenant: assistant:manage (platform) or approval:manage (tenant).
func canManageApprovals(p *principal) bool {
	return p.Grants.Has(auth.PermAssistantManage) || p.Grants.Has(auth.PermApprovalManage)
}

// ownsApproval reports whether p asked for r: the requester, or for a plan
// of the vendor's assistant its support person (0.8.0).
func ownsApproval(p *principal, r store.ApprovalRequest) bool {
	if r.ViewSessionID != "" {
		v := vendorView(p)
		return v != nil && v.ID == r.ViewSessionID
	}
	return r.RequestedByID == p.User.ID
}

// visibleApproval reports whether p may see r. The plans of the vendor's
// assistant are seen only in the support person's view (0.8.0).
func visibleApproval(p *principal, r store.ApprovalRequest) bool {
	if r.ViewSessionID != "" {
		v := vendorView(p)
		return v != nil && v.ID == r.ViewSessionID
	}
	return r.RequestedByID == p.User.ID || p.Grants.HasAnyEnv(auth.PermApprovalDecide) || canManageApprovals(p)
}

func (h *handlers) toAPIApproval(ctx context.Context, p *principal, r store.ApprovalRequest) (api.ApprovalRequest, error) {
	decisions, err := h.opts.Store.ListApprovalDecisions(ctx, r.ID)
	if err != nil {
		return api.ApprovalRequest{}, err
	}
	steps := decodePlan(r)
	status := r.Status
	if status == store.ApprovalPending && !time.Now().Before(r.ExpiresAt) {
		status = store.ApprovalExpired // the expiry loop records it soon
	}
	out := api.ApprovalRequest{Id: r.ID, Title: r.Title, Reason: r.Reason, Status: api.ApprovalStatus(status),
		Level: api.ApprovalLevel(r.Level), RequiredApprovals: r.Required, RequestedBy: r.RequestedBy,
		ActorKind: api.ApprovalRequestActorKind(r.ActorKind), Connection: api.ApprovalRequestConnection(r.Connection),
		ConversationId: nonEmpty(r.ConversationID), CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, DecidedAt: r.DecidedAt,
		ExecutedAt: r.ExecutedAt, Error: nonEmpty(r.Error), Steps: make([]api.PlanStep, 0, len(steps)),
		Decisions: make([]api.ApprovalDecision, 0, len(decisions))}
	names := map[string]string{}
	stacks := stackNames{}
	for _, s := range steps {
		st := api.PlanStep{Tool: s.Tool, Summary: s.Summary, Category: api.ToolCategory(s.Category), Permissions: s.Permissions,
			EnvironmentId: nonEmpty(s.EnvironmentID), Diff: nonEmpty(s.Diff), Status: api.PlanStepStatus(s.Status), Error: nonEmpty(s.Error),
			Arguments: map[string]any{}, Risk: ptr(h.stepRisk(s.Tool, s.Category)), Number: ptr(s.Number), Actions: ptr(s.actions())}
		st.Vault = h.stepVault(s)
		st.Target = h.stepTarget(ctx, stacks, s)
		st.Secret = h.stepSecret(ctx, p, s)
		if name := h.stepConfirmName(ctx, stacks, r, s); name != "" {
			st.ConfirmName = ptr(name)
		}
		if len(s.Details) > 0 {
			ds := make([]api.PlanStepDetail, 0, len(s.Details))
			for _, d := range s.Details {
				ds = append(ds, api.PlanStepDetail{Label: d.Label, Value: d.Value})
			}
			st.Details = &ds
		}
		if s.Tool == toolHumanStep {
			st.Human = toAPIHuman(ctx, p, r, s)
			if recs := h.humanDNSRecords(ctx, s); recs != nil {
				st.Human.DnsRecords = &recs
			}
		}
		if s.Auto != "" {
			st.Auto = ptr(api.PlanStepAuto(s.Auto))
			if b := positionOf(steps, s.Bound); b > 0 {
				st.BoundTo = ptr(b)
			}
		}
		st.Permissions = slices.DeleteFunc(slices.Clone(st.Permissions), func(p string) bool { return p == "" })
		if st.Permissions == nil {
			st.Permissions = []string{}
		}
		_ = json.Unmarshal(s.Arguments, &st.Arguments)
		redactArgs(st.Arguments)
		if len(s.Result) > 0 && s.Tool != toolHumanStep {
			var res any
			if json.Unmarshal(s.Result, &res) == nil {
				st.Result = res
			}
		}
		if s.EnvironmentID != "" {
			if _, ok := names[s.EnvironmentID]; !ok {
				names[s.EnvironmentID] = h.envName(ctx, s.EnvironmentID)
			}
			st.EnvironmentName = ptr(names[s.EnvironmentID])
		}
		out.Steps = append(out.Steps, st)
	}
	for _, d := range decisions {
		out.Decisions = append(out.Decisions, api.ApprovalDecision{Username: d.Username, Decision: api.ApprovalDecisionDecision(d.Decision),
			Comment: nonEmpty(d.Comment), At: d.At})
		if d.Decision == "approve" {
			out.ApprovalCount++
		}
	}
	ok, why := canDecide(ctx, p, r, steps, decisions, h.selfApproveChat(ctx))
	out.CanDecide = ok
	if !ok {
		out.CannotDecideReason = ptr(why)
	}
	out.FourEyes, out.Rule = ptr(r.FourEyes), nonEmpty(r.Rule)
	if r.Autonomous {
		out.Autonomous = ptr(true)
	}
	out.Undo = h.planUndo(ctx, r, steps)
	if status == store.ApprovalApproved && h.pauseRequested(r.ID) {
		out.PauseRequested = ptr(true)
	}
	out.ContinuationId = nonEmpty(h.continuationOf(ctx, r))
	if by := approverNames(decisions); len(by) > 0 {
		out.ApprovedBy = ptr(strings.Join(by, ", "))
	}
	if v := h.approvalVault(ctx, steps); len(v) > 0 {
		out.Vault = &v
	}
	out.CanCancel = status == store.ApprovalPending && (ownsApproval(p, r) || canManageApprovals(p))
	out.Actions = ptr(planActions(steps))
	if r.ScheduleMode != "" {
		out.ScheduleMode = ptr(api.ApprovalRequestScheduleMode(r.ScheduleMode))
	}
	out.ScheduledAt, out.RunUntil, out.WindowId = r.ScheduledAt, r.RunUntil, nonEmpty(r.WindowID)
	out.ParentId, out.JobId = nonEmpty(r.ParentID), nonEmpty(r.JobID)
	if r.WindowID != "" {
		if w, err := h.opts.Store.GetMaintenanceWindow(ctx, r.WindowID); err == nil {
			out.WindowName = ptr(w.Name)
		}
	}
	if r.Selection != "" && status == store.ApprovalPending {
		sel := []int{}
		for _, i := range decodeSelection(r, len(steps)) {
			sel = append(sel, i+1)
		}
		out.SelectedSteps = &sel
	}
	if status == store.ApprovalScheduled {
		m := canManageScheduled(ctx, p, r, steps)
		out.CanCancel, out.CanReschedule = m, ptr(m)
	}
	if status == store.ApprovalPending || status == store.ApprovalScheduled {
		_, envs := planLevel(steps)
		sc, err := h.scheduleContextFor(ctx, envs)
		if err != nil {
			return api.ApprovalRequest{}, err
		}
		opts := sc.options(r.ActorKind == "assistant")
		out.ScheduleOptions = &opts
	}
	return out, nil
}

func (h *handlers) loadApproval(ctx context.Context, id string) (*principal, store.ApprovalRequest, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, store.ApprovalRequest{}, err
	}
	r, err := h.opts.Store.GetApproval(ctx, id)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, r, errStatus(http.StatusNotFound, "not_found", "Freigabe-Anfrage nicht gefunden")
		}
		return nil, r, err
	}
	if !visibleApproval(p, r) {
		return nil, r, errStatus(http.StatusNotFound, "not_found", "Freigabe-Anfrage nicht gefunden")
	}
	return p, r, nil
}

func (h *handlers) ListApprovals(ctx context.Context, req api.ListApprovalsRequestObject) (api.ListApprovalsResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	f := store.ApprovalFilter{Limit: 200}
	if l := deref(req.Params.Limit); l > 0 && l <= 500 {
		f.Limit = l
	}
	switch s := deref(req.Params.Status); s {
	case "":
	case "open":
		f.Statuses = []string{store.ApprovalPending, store.ApprovalScheduled, store.ApprovalApproved, store.ApprovalWaiting}
	default:
		f.Statuses = []string{string(s)}
	}
	if deref(req.Params.Mine) {
		f.RequestedByID = p.User.ID
	}
	list, err := h.opts.Store.ListApprovals(ctx, f)
	if err != nil {
		return nil, err
	}
	out := make(api.ListApprovals200JSONResponse, 0, len(list))
	for _, r := range list {
		if !visibleApproval(p, r) {
			continue
		}
		a, err := h.toAPIApproval(ctx, p, r)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func (h *handlers) CreateApproval(ctx context.Context, req api.CreateApprovalRequestObject) (api.CreateApprovalResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	in := planInput{title: req.Body.Title, reason: deref(req.Body.Reason), connection: connAPI}
	for _, s := range req.Body.Steps {
		args := json.RawMessage("{}")
		if s.Arguments != nil {
			b, err := json.Marshal(*s.Arguments)
			if err != nil {
				return nil, badRequest("arguments")
			}
			args = b
		}
		in.steps = append(in.steps, stepInput{tool: s.Tool, args: args})
	}
	if h.actorKind(ctx, p) == "assistant" {
		ctx = withAssistant(ctx, assistantCtx{Assistant: true, Connection: connAPI})
	}
	a, err := h.proposePlan(ctx, p, in)
	if err != nil {
		return nil, err
	}
	return api.CreateApproval201JSONResponse(a), nil
}

func (h *handlers) GetApproval(ctx context.Context, req api.GetApprovalRequestObject) (api.GetApprovalResponseObject, error) {
	p, r, err := h.loadApproval(ctx, req.ApprovalId)
	if err != nil {
		return nil, err
	}
	a, err := h.toAPIApproval(ctx, p, r)
	if err != nil {
		return nil, err
	}
	return api.GetApproval200JSONResponse(a), nil
}

func (h *handlers) GetApprovalSummary(ctx context.Context, _ api.GetApprovalSummaryRequestObject) (api.GetApprovalSummaryResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListApprovals(ctx, store.ApprovalFilter{Statuses: []string{store.ApprovalPending}, Limit: 500})
	if err != nil {
		return nil, err
	}
	out := api.ApprovalSummary{AssistantEnabled: h.assistantEnabled(ctx)}
	scheduled, err := h.opts.Store.ListApprovals(ctx, store.ApprovalFilter{Statuses: []string{store.ApprovalScheduled}, Limit: 500})
	if err != nil {
		return nil, err
	}
	n := 0
	for _, r := range scheduled {
		if visibleApproval(p, r) {
			n++
		}
	}
	out.Scheduled = ptr(n)
	selfChat := h.selfApproveChat(ctx)
	for _, r := range list {
		if !time.Now().Before(r.ExpiresAt) || !visibleApproval(p, r) && r.ViewSessionID != "" {
			continue
		}
		if r.RequestedByID == p.User.ID {
			out.MyPending++
			if !selfChat || r.Connection != "chat" {
				continue
			}
		}
		if !p.Grants.HasAnyEnv(auth.PermApprovalDecide) {
			continue
		}
		decisions, err := h.opts.Store.ListApprovalDecisions(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		if ok, _ := canDecide(ctx, p, r, decodePlan(r), decisions, selfChat); ok {
			out.PendingForMe++
		}
	}
	return api.GetApprovalSummary200JSONResponse(out), nil
}

var decideErrors = map[string]error{
	"not_pending":      errStatus(http.StatusConflict, "not_pending", "Die Anfrage ist nicht mehr offen"),
	"service_account":  errStatus(http.StatusForbidden, "service_account", "Dienstkonten und der Assistent können nichts freigeben"),
	"session_required": errSessionRequired,
	"own_request":      errStatus(http.StatusForbidden, "own_request", "Eigene Anfragen kann niemand selbst freigeben"),
	"already_decided":  errStatus(http.StatusConflict, "already_decided", "Du hast über diese Anfrage schon entschieden"),
	"not_approver": errStatus(http.StatusForbidden, "not_approver",
		"Vier-Augen-Anträge geben nur Personen frei, die im Benutzerprofil dafür eingetragen sind"),
	"forbidden": errStatus(http.StatusForbidden, "forbidden",
		"Für die Entscheidung brauchst du approval:decide und die Rechte jedes Schritts in dessen Umgebung"),
}

func (h *handlers) decide(ctx context.Context, id string, approve bool, comment string, positions *[]int,
	choice *api.ApprovalScheduleChoice, confirmations []string, secrets []api.ApprovalSecretChoice,
) (api.ApprovalRequest, error) {
	p, r, err := h.loadApproval(ctx, id)
	if err != nil {
		return api.ApprovalRequest{}, err
	}
	comment = strings.TrimSpace(comment)
	if len(comment) > 2000 {
		return api.ApprovalRequest{}, badRequest("Kommentar: höchstens 2000 Zeichen")
	}
	h.approvalMu.Lock()
	defer h.approvalMu.Unlock()
	if r, err = h.opts.Store.GetApproval(ctx, id); err != nil {
		return api.ApprovalRequest{}, err
	}
	if r.Status == store.ApprovalPending && !time.Now().Before(r.ExpiresAt) {
		h.expireApproval(ctx, r)
		return api.ApprovalRequest{}, errStatus(http.StatusConflict, "expired", "Die Anfrage ist abgelaufen")
	}
	decisions, err := h.opts.Store.ListApprovalDecisions(ctx, r.ID)
	if err != nil {
		return api.ApprovalRequest{}, err
	}
	steps := decodePlan(r)
	action := "approval.approve"
	if !approve {
		action = "approval.reject"
	}
	entry := auditEntry{Action: action, ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
		EnvironmentID: first(stepEnvs(steps)), Details: map[string]any{"comment": comment, "requestedBy": r.RequestedBy}}
	if ok, why := canDecide(ctx, p, r, steps, decisions, h.selfApproveChat(ctx)); !ok {
		entry.Outcome, entry.Details["reason"] = outcomeDenied, why
		h.audit(ctx, entry)
		return api.ApprovalRequest{}, decideErrors[why]
	}
	if approve {
		if r, err = h.applySecretChoices(ctx, p, r, secrets); err != nil {
			return api.ApprovalRequest{}, err
		}
		steps = decodePlan(r)
		want := decodeSelection(r, len(steps))
		if r.ScheduleMode == "" && positions != nil {
			if want, err = selectionFrom(steps, positions); err != nil {
				return api.ApprovalRequest{}, err
			}
		}
		if err := h.checkConfirmations(ctx, r, steps, want, confirmations); err != nil {
			entry.Outcome, entry.Details["reason"] = outcomeDenied, "confirmation_required"
			h.audit(ctx, entry)
			return api.ApprovalRequest{}, err
		}
		if r, err = h.chooseSchedule(ctx, r, positions, choice); err != nil {
			return api.ApprovalRequest{}, err
		}
		entry.Details["mode"], entry.Details["steps"] = r.ScheduleMode, len(decodeSelection(r, len(steps)))
		if r.ScheduledAt != nil {
			entry.Details["scheduledAt"] = *r.ScheduledAt
		}
	}
	dec := store.ApprovalDecision{RequestID: r.ID, UserID: p.User.ID, Username: p.User.Username, Decision: "approve",
		Comment: comment, At: time.Now().UTC()}
	if !approve {
		dec.Decision = "reject"
	}
	if err := h.opts.Store.AddApprovalDecision(ctx, dec); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return api.ApprovalRequest{}, decideErrors["already_decided"]
		}
		return api.ApprovalRequest{}, err
	}
	approvals := 0
	for _, d := range append(decisions, dec) {
		if d.Decision == "approve" {
			approvals++
		}
	}
	entry.Outcome, entry.Details["approvals"], entry.Details["required"] = outcomeSuccess, approvals, r.Required
	h.audit(ctx, entry)
	now := time.Now().UTC()
	switch {
	case !approve:
		if ok, err := h.opts.Store.TransitionApproval(ctx, r.ID, store.ApprovalPending, store.ApprovalRejected, now, ""); err != nil {
			return api.ApprovalRequest{}, err
		} else if ok {
			h.notify(ctx, first(stepEnvs(steps)), message{event: eventApprovalDecided, severity: sevInfo,
				title: "Abgelehnt: " + r.Title, body: fmt.Sprintf("%s hat abgelehnt. %s", p.User.LoginName(), comment),
				link: "/approvals/" + r.ID})
			h.closeChildren(ctx, r.ID, "Abgebrochen: Der vorherige Teil des Plans wurde abgelehnt")
		}
	case approvals >= r.Required:
		if err := h.finalizeApproval(ctx, r, approverNames(append(decisions, dec))); err != nil {
			return api.ApprovalRequest{}, err
		}
	}
	r, err = h.opts.Store.GetApproval(ctx, r.ID)
	if err != nil {
		return api.ApprovalRequest{}, err
	}
	return h.toAPIApproval(ctx, p, r)
}

func stepEnvs(steps []planStep) []string {
	var out []string
	for _, s := range steps {
		if s.EnvironmentID != "" && !slices.Contains(out, s.EnvironmentID) {
			out = append(out, s.EnvironmentID)
		}
	}
	return out
}

func approverNames(ds []store.ApprovalDecision) []string {
	var out []string
	for _, d := range ds {
		if d.Decision == "approve" {
			out = append(out, d.Username)
		}
	}
	return out
}

func (h *handlers) ApproveApproval(ctx context.Context, req api.ApproveApprovalRequestObject) (api.ApproveApprovalResponseObject, error) {
	var comment string
	if req.Body != nil {
		comment = deref(req.Body.Comment)
	}
	var (
		positions     *[]int
		choice        *api.ApprovalScheduleChoice
		confirmations []string
		secrets       []api.ApprovalSecretChoice
	)
	if req.Body != nil {
		positions, choice = req.Body.Steps, req.Body.Schedule
		confirmations, secrets = deref(req.Body.Confirmations), deref(req.Body.Secrets)
	}
	a, err := h.decide(ctx, req.ApprovalId, true, comment, positions, choice, confirmations, secrets)
	if err != nil {
		return nil, err
	}
	return api.ApproveApproval200JSONResponse(a), nil
}

func (h *handlers) RejectApproval(ctx context.Context, req api.RejectApprovalRequestObject) (api.RejectApprovalResponseObject, error) {
	var comment string
	if req.Body != nil {
		comment = deref(req.Body.Comment)
	}
	a, err := h.decide(ctx, req.ApprovalId, false, comment, nil, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	return api.RejectApproval200JSONResponse(a), nil
}

func (h *handlers) CancelApproval(ctx context.Context, req api.CancelApprovalRequestObject) (api.CancelApprovalResponseObject, error) {
	p, r, err := h.loadApproval(ctx, req.ApprovalId)
	if err != nil {
		return nil, err
	}
	h.approvalMu.Lock()
	defer h.approvalMu.Unlock()
	if r, err = h.opts.Store.GetApproval(ctx, r.ID); err != nil {
		return nil, err
	}
	switch r.Status {
	case store.ApprovalWaiting:
		steps := decodePlan(r)
		w := waitingStep(steps)
		if !ownsApproval(p, r) && !canManageApprovals(p) && (w < 0 || !canCompleteHuman(ctx, p, r, steps[w])) {
			return nil, errForbidden
		}
		for j := range steps {
			if steps[j].Status == stepWaiting || steps[j].Status == stepPending {
				steps[j].Status = stepSkipped
			}
		}
		plan, _ := json.Marshal(steps)
		if err := h.opts.Store.SetApprovalPlan(ctx, r.ID, string(plan)); err != nil {
			return nil, err
		}
		if !h.closeRequest(ctx, r, store.ApprovalCancelled, "Abgebrochen von "+p.User.LoginName()) {
			return nil, decideErrors["not_pending"]
		}
	case store.ApprovalScheduled:
		if !canManageScheduled(ctx, p, r, decodePlan(r)) {
			return nil, errForbidden
		}
		if !h.closeRequest(ctx, r, store.ApprovalCancelled, "Abgebrochen von "+p.User.LoginName()) {
			return nil, decideErrors["not_pending"]
		}
	default:
		if !ownsApproval(p, r) && !canManageApprovals(p) {
			return nil, errForbidden
		}
		ok, err := h.opts.Store.TransitionApproval(ctx, r.ID, store.ApprovalPending, store.ApprovalCancelled, time.Now().UTC(),
			"Zurückgezogen von "+p.User.LoginName())
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, decideErrors["not_pending"]
		}
		h.audit(ctx, auditEntry{Action: "approval.cancel", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
			Outcome: outcomeSuccess})
		h.closeChildren(ctx, r.ID, "Abgebrochen: Der vorherige Teil des Plans wurde zurückgezogen")
	}
	r, err = h.opts.Store.GetApproval(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	a, err := h.toAPIApproval(ctx, p, r)
	if err != nil {
		return nil, err
	}
	return api.CancelApproval200JSONResponse(a), nil
}

// requesterPrincipal rebuilds the identity a plan runs with: the requester
// with the permissions they hold now – limited by the token they used, or
// for the chat by the assistant role.
func (h *handlers) requesterPrincipal(ctx context.Context, r store.ApprovalRequest) (*principal, error) {
	if r.ViewSessionID != "" {
		return h.vendorPlanPrincipal(ctx, r)
	}
	u, err := h.opts.Store.GetUser(store.Unscoped(ctx), r.RequestedByID)
	if err != nil {
		return nil, errStatus(http.StatusConflict, "requester_invalid", "Antragsteller nicht gefunden")
	}
	if u.Disabled {
		return nil, errStatus(http.StatusConflict, "requester_invalid", "Das Konto des Antragstellers ist gesperrt")
	}
	p := &principal{User: u}
	var restrict []string
	if r.TokenID != "" {
		tok, err := h.opts.Store.GetAPIToken(ctx, r.TokenID)
		if err != nil {
			return nil, errStatus(http.StatusConflict, "requester_invalid", "Das API-Token der Anfrage wurde inzwischen widerrufen")
		}
		if tok.ExpiresAt != nil && !time.Now().Before(*tok.ExpiresAt) {
			return nil, errStatus(http.StatusConflict, "requester_invalid", "Das API-Token der Anfrage ist abgelaufen")
		}
		p.Token, restrict = &tok, tok.Permissions
	}
	tenant := r.TenantID
	if tenant == "" {
		tenant = u.TenantID
	}
	g, err := h.opts.Auth.GrantsIn(ctx, u, restrict, tenant)
	if err != nil {
		return nil, err
	}
	if r.Connection == connChat {
		ag, err := h.assistantRoleGrantsFor(ctx, connChat)
		if err != nil {
			return nil, err
		}
		g = g.Intersect(ag)
	}
	if r.ActorKind == "assistant" || r.Connection == connChat || r.Connection == connMCP || h.isAssistantAccount(ctx, u) {
		if g, err = h.limitAssistant(ctx, g); err != nil {
			return nil, err
		}
	}
	p.Grants = g
	return p, nil
}

// executeDetails adds to the audit entry of a plan that it ran without
// approval, and for whom.
func executeDetails(r store.ApprovalRequest, d map[string]any) map[string]any {
	if r.Autonomous {
		d["autonomous"], d["onBehalfOf"] = true, r.RequestedBy
	}
	return d
}

// executePlan runs the steps of an approved request in order, each with
// the requester's current permissions (checked again by the handlers), and
// stops at the first failure.
func (h *handlers) executePlan(id string, scheduled bool) {
	ctx := withActor(h.bg, actor{Type: "system", Name: "approvals"})
	if scheduled {
		ctx = withActor(h.bg, actor{Type: "system", Name: "scheduler"})
	}
	r, err := h.opts.Store.GetApproval(ctx, id)
	if err != nil {
		h.log.ErrorContext(ctx, "load approved plan", "error", err, "approval", id)
		return
	}
	// The plan runs in the tenant it was requested in (M35).
	ctx = store.WithTenant(ctx, r.TenantID)
	acting := actingUser
	if r.ViewSessionID != "" {
		// A plan of the vendor's assistant: nothing about it reaches the
		// customer's people but the changes themselves (0.8.0).
		ctx, acting = withVendorPlan(ctx), actingRemoteSupport
	}
	steps := decodePlan(r)
	decisions, _ := h.opts.Store.ListApprovalDecisions(ctx, r.ID)
	save := func() {
		b, _ := json.Marshal(steps)
		if err := h.opts.Store.SetApprovalPlan(ctx, r.ID, string(b)); err != nil {
			h.log.ErrorContext(ctx, "store plan progress", "error", err, "approval", r.ID)
		}
	}
	fail := func(i int, msg string) {
		for j := i; j < len(steps); j++ {
			if steps[j].Status == stepPending {
				steps[j].Status = stepSkipped
			}
		}
		save()
		if _, err := h.opts.Store.TransitionApproval(ctx, r.ID, store.ApprovalApproved, store.ApprovalFailed, time.Now().UTC(), msg); err != nil {
			h.log.ErrorContext(ctx, "finish plan", "error", err)
		}
		h.audit(ctx, auditEntry{Action: "approval.execute", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
			EnvironmentID: first(stepEnvs(steps)), Outcome: outcomeFailure, Details: executeDetails(r, map[string]any{"error": msg, "step": i + 1})})
		h.planEnded(ctx, r, message{event: eventApprovalFailed, severity: sevError,
			title: "Plan fehlgeschlagen: " + r.Title, body: msg, link: "/approvals/" + r.ID})
		h.closeChildren(ctx, r.ID, "Abgebrochen: Der vorherige Teil des Plans ist fehlgeschlagen")
	}
	if held, msg := h.holdForLimit(ctx, r, steps); held {
		if msg != "" {
			fail(0, msg)
		}
		return
	}
	p, err := h.requesterPrincipal(ctx, r)
	if err != nil {
		fail(0, err.Error())
		return
	}
	pctx := context.WithValue(ctx, ctxPrincipal, p)
	if chatPlan(r) {
		pctx = context.WithValue(pctx, ctxChatPlan, true)
	}
	pctx = withAssistant(pctx, assistantCtx{Assistant: r.ActorKind == "assistant", Connection: r.Connection,
		Conversation: r.ConversationID, ApprovalID: r.ID, Approvers: approverNames(decisions), Scheduled: scheduled, FourEyes: r.FourEyes,
		Acting: acting, Autonomous: r.Autonomous})
	for i := range steps {
		if steps[i].Status == stepSucceeded {
			continue // done before the plan waited for a person
		}
		if r.ActorKind == "assistant" && !h.assistantEnabled(ctx) {
			fail(i, "Abgebrochen: Der KI-Assistent wurde per Not-Aus abgeschaltet")
			return
		}
		if r.ViewSessionID != "" && !h.vendorViewOpen(ctx, r.ViewSessionID) {
			fail(i, "Abgebrochen: Die Fernsupport-Sitzung wurde beendet")
			return
		}
		if steps[i].Tool == toolHumanStep {
			resolveHuman(steps, i)
			if h.humanDone(pctx, steps[i]) {
				steps[i].Status = stepSucceeded
				steps[i].Result, _ = json.Marshal(humanResult{CompletedBy: "CON10ER", CompletedAt: time.Now().UTC(), Automatic: true})
				save()
				continue
			}
			steps[i].Status = stepWaiting
			save()
			h.pauseForHuman(ctx, r, steps, i)
			return
		}
		t, ok := h.toolByName(steps[i].Tool)
		if !ok {
			steps[i].Status, steps[i].Error = stepFailed, "Unbekanntes Werkzeug"
			fail(i+1, fmt.Sprintf("Schritt %d: unbekanntes Werkzeug", i+1))
			return
		}
		steps[i].Status = stepRunning
		save()
		if r.ActorKind == "assistant" {
			h.chargeActions(ctx, steps[i].actions())
		}
		out, err := t.run(pctx, h, steps[i].Arguments)
		if err != nil {
			steps[i].Status, steps[i].Error = stepFailed, h.redact(ctx, toolError(err))
			fail(i+1, fmt.Sprintf("Schritt %d (%s): %s", i+1, steps[i].Tool, steps[i].Error))
			return
		}
		b, err := json.Marshal(out)
		if err == nil {
			s := h.redact(ctx, string(b))
			if len(s) > 32<<10 || !json.Valid([]byte(s)) {
				b, _ = json.Marshal(truncate(s, 32<<10))
				s = string(b)
			}
			steps[i].Result = json.RawMessage(s)
		}
		steps[i].Status = stepSucceeded
		save()
		if h.pauseRequested(r.ID) && pauseAt(steps, i) && h.stopAfter(ctx, r, steps, i) {
			return
		}
	}
	h.clearPause(r.ID)
	if _, err := h.opts.Store.TransitionApproval(ctx, r.ID, store.ApprovalApproved, store.ApprovalExecuted, time.Now().UTC(), ""); err != nil {
		h.log.ErrorContext(ctx, "finish plan", "error", err)
	}
	h.audit(ctx, auditEntry{Action: "approval.execute", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
		EnvironmentID: first(stepEnvs(steps)), Outcome: outcomeSuccess, Details: executeDetails(r, map[string]any{"steps": len(steps)})})
	title := "Plan ausgeführt: "
	if r.Autonomous {
		title = "Vom Assistenten ohne Nachfrage ausgeführt: "
	}
	h.planEnded(ctx, r, message{event: eventApprovalExecuted, severity: sevInfo,
		title: title + r.Title, body: fmt.Sprintf("%d Schritt(e) ausgeführt.", len(steps)), link: "/approvals/" + r.ID})
}

// expireApproval closes a pending request whose time ran out.
// Requests split off from it are closed too.
func (h *handlers) expireApproval(ctx context.Context, r store.ApprovalRequest) {
	ok, err := h.opts.Store.TransitionApproval(ctx, r.ID, store.ApprovalPending, store.ApprovalExpired, time.Now().UTC(),
		"Abgelaufen ohne ausreichende Freigabe")
	if err != nil || !ok {
		return
	}
	sctx := store.WithTenant(withActor(ctx, actor{Type: "system", Name: "approvals"}), r.TenantID)
	h.audit(sctx, auditEntry{Action: "approval.expire", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
		Outcome: outcomeSuccess})
	h.closeChildren(sctx, r.ID, "Abgebrochen: Der vorherige Teil des Plans ist abgelaufen")
}

// cancelAssistantApprovals cancels every pending request of the assistant
// (kill switch) and returns how many there were.
func (h *handlers) cancelAssistantApprovals(ctx context.Context) int {
	list, err := h.opts.Store.ListApprovals(ctx, store.ApprovalFilter{Statuses: []string{store.ApprovalPending, store.ApprovalScheduled,
		store.ApprovalWaiting}, ActorKind: "assistant"})
	if err != nil {
		h.log.ErrorContext(ctx, "list assistant approvals", "error", err)
		return 0
	}
	h.approvalMu.Lock()
	defer h.approvalMu.Unlock()
	n := 0
	for _, r := range list {
		if h.closeRequest(ctx, r, store.ApprovalCancelled, "Abgebrochen durch Not-Aus des KI-Assistenten") {
			n++
		}
	}
	return n
}

// startApprovals marks interrupted executions as failed and starts the
// loop that expires requests and removes old conversations.
func (h *handlers) startApprovals() {
	if h.opts.Store == nil {
		return
	}
	ctx := withActor(h.bg, actor{Type: "system", Name: "approvals"})
	if err := h.opts.Store.FailApprovingApprovals(ctx, time.Now().UTC()); err != nil {
		h.log.ErrorContext(ctx, "fail interrupted plans", "error", err)
	}
	tick := h.opts.ApprovalTick
	if tick <= 0 {
		tick = 30 * time.Second
	}
	go func() {
		t := time.NewTicker(tick)
		defer t.Stop()
		lastCleanup := time.Time{}
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			list, err := h.opts.Store.ListExpiredApprovals(ctx, time.Now().UTC())
			if err != nil {
				if ctx.Err() == nil {
					h.log.ErrorContext(ctx, "list expired approvals", "error", err)
				}
				continue
			}
			for _, r := range list {
				h.expireApproval(ctx, r)
			}
			if overdue, err := h.opts.Store.ListOverdueScheduledApprovals(ctx, time.Now().UTC()); err == nil {
				for _, r := range overdue {
					h.approvalMu.Lock()
					h.expireScheduled(ctx, r, "Verfallen: Der Plan konnte nicht bis zum Ende des Zeitfensters starten")
					h.approvalMu.Unlock()
				}
			}
			h.pollWaiting(ctx)
			if h.opts.AssistantRetention > 0 && time.Since(lastCleanup) > time.Hour {
				lastCleanup = time.Now()
				if n, err := h.opts.Store.DeleteConversationsBefore(ctx, time.Now().Add(-h.opts.AssistantRetention)); err != nil {
					h.log.ErrorContext(ctx, "delete old conversations", "error", err)
				} else if n > 0 {
					h.log.InfoContext(ctx, "deleted old assistant conversations", "count", n)
				}
			}
		}
	}()
}
