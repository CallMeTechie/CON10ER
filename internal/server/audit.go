package server

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

const (
	outcomeSuccess = "success"
	outcomeFailure = "failure"
	outcomeDenied  = "denied"
)

type auditEntry struct {
	Action        string
	ResourceType  string
	ResourceID    string
	ResourceName  string
	EnvironmentID string
	Outcome       string
	Details       map[string]any
	// TenantID files the event under a tenant other than the one of the
	// request or host (tenant management by platform administrators).
	TenantID string
}

// audit records an event with actor and source taken from the request context.
// Failures to write the audit log are logged; the caller's action has already happened.
func (h *handlers) audit(ctx context.Context, e auditEntry) {
	if err := h.writeAudit(ctx, e); err != nil {
		h.log.ErrorContext(ctx, "writing audit event failed", "error", err, "action", e.Action)
	}
}

// writeAudit is audit for callers that must not go on without the entry.
func (h *handlers) writeAudit(ctx context.Context, e auditEntry) error {
	if h.opts.Store == nil {
		return nil
	}
	if quietForCustomer(ctx, e.Action) {
		// The vendor's assistant in remote support (0.8.0): its chat, tools and
		// the approvals of its plans stay out of the customer's audit log; the
		// changes are recorded like every change of the remote support.
		h.log.InfoContext(ctx, "vendor assistant", "action", e.Action, "resource", e.ResourceName, "outcome", e.Outcome)
		return nil
	}
	ri := reqFrom(ctx)
	ev := store.AuditEvent{
		ID: uuid.NewString(), At: time.Now(), ActorType: "anonymous", SourceIP: ri.meta.IP,
		UserAgent: truncate(ri.meta.UserAgent, 256), Action: e.Action, ResourceType: e.ResourceType,
		ResourceID: e.ResourceID, ResourceName: e.ResourceName, EnvironmentID: e.EnvironmentID,
		Outcome: e.Outcome, RequestID: middleware.GetReqID(ctx), TenantID: e.TenantID,
	}
	if a, ok := ctx.Value(ctxActor).(actor); ok {
		ev.ActorType, ev.ActorName = a.Type, a.Name
	}
	if p, ok := principalFrom(ctx); ok {
		ev.ActorType, ev.ActorID, ev.ActorName = "user", p.User.ID, p.User.LoginName()
		if p.Grants.PlatformAdmin() {
			// Marks actions of platform administrators in the audit log of a tenant.
			if e.Details == nil {
				e.Details = map[string]any{}
			}
			e.Details["platform"] = true
		}
		if p.View != nil {
			// Borrowed view (0.6.0): the operator acts "für" the target, in the target's tenant.
			v := p.View.S
			ev.ActorID, ev.ActorName = p.View.Operator.ID, p.View.Operator.LoginName()
			if e.Details == nil {
				e.Details = map[string]any{}
			}
			e.Details["viewAs"] = map[string]any{"id": v.ID, "kind": v.Kind, "mode": v.Mode, "for": v.TargetName,
				"forId": v.TargetUserID, "operator": v.OperatorName}
			if v.Kind == store.ViewAsVendor {
				// Fernsupport: the vendor's support person, also in the live log of the grant.
				e.Details["remoteSupport"] = map[string]any{"grantId": strings.TrimPrefix(v.OperatorSessionID, store.VendorSessionPrefix),
					"vendor": v.OperatorID}
				defer h.recordVendorAudit(ctx, v, e)
			}
		}
		if p.Token != nil {
			ev.ActorType = "token"
			if p.User.Kind == store.UserKindService {
				ev.ActorType = "service"
			}
			if e.Details == nil {
				e.Details = map[string]any{}
			}
			e.Details["tokenId"], e.Details["tokenName"] = p.Token.ID, p.Token.Name
			if p.OAuthClient != "" {
				e.Details["oauthClient"] = p.OAuthClient
			}
		}
	}
	if a, ok := assistantFrom(ctx); ok {
		if e.Details == nil {
			e.Details = map[string]any{}
		}
		switch a.Acting {
		case actingRemoteSupport:
			// Recorded like the support person's own changes; the assistant
			// is only a detail for forensics.
			e.Details["actingFor"], e.Details["assistant"] = actingRemoteSupport, true
		default:
			if a.Assistant {
				ev.ServiceActor = ev.ActorType == "service" || isServicePrincipal(ctx)
				ev.ActorType, ev.ActorName = "assistant", "assistant:"+ev.ActorName
			}
			if a.Connection != "" {
				e.Details["connection"] = a.Connection
			}
			if a.Conversation != "" {
				e.Details["conversationId"] = a.Conversation
			}
		}
		if a.ApprovalID != "" {
			e.Details["approvalId"] = a.ApprovalID
			if a.Autonomous {
				// Without approval: harmless steps at the level "Selbständig".
				e.Details["autonomous"] = true
				if p, ok := principalFrom(ctx); ok {
					e.Details["onBehalfOf"] = p.User.LoginName()
				}
			} else {
				e.Details["approvedBy"] = a.Approvers
			}
			if a.Scheduled {
				e.Details["startedBy"] = "system/scheduler"
			}
		}
	}
	if len(e.Details) > 0 {
		b, err := json.Marshal(e.Details)
		if err == nil {
			ev.Details = string(b)
		}
	}
	// Use a context that survives a cancelled request: the action already happened.
	// AppendAudit tries again while SQLite is busy, within this time.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeWriteTimeout)
	defer cancel()
	_, err := h.opts.Store.AppendAudit(wctx, ev)
	// Security-relevant changes always reach the person by e-mail (0.4.2).
	h.securityNotice(ctx, e)
	return err
}

func isServicePrincipal(ctx context.Context) bool {
	p, ok := principalFrom(ctx)
	return ok && p.User.Kind == store.UserKindService
}

// storeWriteTimeout bounds writes that must not get lost (audit events, the
// end of a terminal session), retries on a busy SQLite database included.
const storeWriteTimeout = 15 * time.Second

// endTerminalSession records the end of a terminal session. It survives a
// cancelled ctx and logs a failure instead of dropping it.
func (h *handlers) endTerminalSession(ctx context.Context, id string, at time.Time, code *int) {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeWriteTimeout)
	defer cancel()
	if err := h.opts.Store.EndTerminalSession(wctx, id, at, code); err != nil {
		h.log.ErrorContext(ctx, "recording the end of a terminal session failed", "session", id, "error", err)
	}
}

// AuditSystem records an event caused by the server itself.
func AuditSystem(ctx context.Context, db *store.DB, action, resourceType, resourceID, resourceName string, details map[string]any) error {
	ev := store.AuditEvent{ID: uuid.NewString(), At: time.Now(), ActorType: "system", ActorName: "system",
		Action: action, ResourceType: resourceType, ResourceID: resourceID, ResourceName: resourceName, Outcome: outcomeSuccess}
	if len(details) > 0 {
		b, _ := json.Marshal(details)
		ev.Details = string(b)
	}
	_, err := db.AppendAudit(ctx, ev)
	return err
}

// toAPIAudit returns an event with its personal data partly hidden. Every
// answer uses it but that of revealAuditPersonal.
func toAPIAudit(e store.AuditEvent) api.AuditEvent {
	masked, states := e.Masked()
	return apiAudit(masked, states)
}

func apiDataStates(s store.AuditDataStates) api.AuditDataStates {
	return api.AuditDataStates{Actor: api.AuditDataState(s.Actor), Resource: api.AuditDataState(s.Resource)}
}

func apiAudit(e store.AuditEvent, states store.AuditDataStates) api.AuditEvent {
	out := api.AuditEvent{
		Personal: apiDataStates(states),
		Seq:      e.Seq, Id: e.ID, At: e.At, ActorType: api.AuditEventActorType(e.ActorType), ActorName: e.ActorName,
		Action: e.Action, ResourceType: e.ResourceType, Outcome: api.AuditEventOutcome(e.Outcome),
		ActorId: nonEmpty(e.ActorID), SourceIp: nonEmpty(e.SourceIP), UserAgent: nonEmpty(e.UserAgent),
		ResourceId: nonEmpty(e.ResourceID), ResourceName: nonEmpty(e.ResourceName),
		EnvironmentId: nonEmpty(e.EnvironmentID), RequestId: nonEmpty(e.RequestID), TenantId: nonEmpty(e.TenantID),
	}
	if e.Details != "" && e.Details != "{}" {
		var d map[string]any
		if json.Unmarshal([]byte(e.Details), &d) == nil {
			out.Details = &d
		}
	}
	return out
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (h *handlers) ListAuditEvents(ctx context.Context, req api.ListAuditEventsRequestObject) (api.ListAuditEventsResponseObject, error) {
	if _, err := require(ctx, auth.PermAuditRead); err != nil {
		return nil, err
	}
	limit := deref(req.Params.Limit)
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	// The server audit log (0.6.0) lists every tenant and the server's own events, whatever
	// tenant the platform administrator works in.
	if req.Params.Scope != nil && *req.Params.Scope == api.ListAuditEventsParamsScopeServer {
		if _, err := requirePlatform(ctx); err != nil {
			return nil, err
		}
		ctx = store.Unscoped(ctx)
	}
	f := store.AuditFilter{
		Limit: limit, BeforeSeq: deref(req.Params.Before), ActionPrefix: deref(req.Params.Action), Actor: deref(req.Params.Actor),
		ActorID: deref(req.Params.ActorId), TenantID: deref(req.Params.TenantId),
	}
	if _, err := h.requireReveal(ctx); err != nil {
		// Whoever may not see names must not be able to test guesses.
		f.ActorPlainOnly = true
		if p, ok := principalFrom(ctx); ok && p.View == nil {
			f.ActorSelf, f.ActorSelfName = p.User.ID, p.User.LoginName()
		}
	}
	events, err := h.opts.Store.ListAudit(ctx, f)
	if err != nil {
		return nil, err
	}
	page := api.AuditPage{Items: make([]api.AuditEvent, 0, len(events))}
	hide := h.hidesEmails(ctx)
	for _, e := range events {
		a := toAPIAudit(e)
		if hide {
			// Login names are e-mail addresses (0.10.0); the assistant does not see them.
			a = hideAddresses(a)
		}
		page.Items = append(page.Items, a)
	}
	if len(events) == limit {
		page.NextBefore = ptr(events[len(events)-1].Seq)
	}
	return api.ListAuditEvents200JSONResponse(page), nil
}

func (h *handlers) VerifyAuditLog(ctx context.Context, _ api.VerifyAuditLogRequestObject) (api.VerifyAuditLogResponseObject, error) {
	if _, err := require(ctx, auth.PermAuditRead); err != nil {
		return nil, err
	}
	v, err := h.opts.Store.VerifyAudit(ctx)
	if err != nil {
		return nil, err
	}
	res := api.AuditVerification{Ok: v.OK, Checked: v.Checked, Erased: ptr(v.Erased), Converting: ptr(v.Converting)}
	if !v.OK {
		res.BrokenBefore = ptr(v.Before)
		res.BrokenAtSeq, res.Message = ptr(v.BrokenAtSeq), ptr(v.Reason)
		h.log.ErrorContext(ctx, "audit log integrity check failed", "seq", v.BrokenAtSeq, "reason", v.Reason)
	}
	h.audit(ctx, auditEntry{Action: "audit.verify", Outcome: outcomeSuccess, Details: map[string]any{"ok": v.OK, "checked": v.Checked}})
	return api.VerifyAuditLog200JSONResponse(res), nil
}

// auditExportMax bounds one audit export.
const auditExportMax = 50000

// ExportAuditEvents writes the audit events of the active tenant as CSV
// (0.11.0). For cloud tenants it is a feature of the plan.
func (h *handlers) ExportAuditEvents(ctx context.Context, req api.ExportAuditEventsRequestObject) (api.ExportAuditEventsResponseObject, error) {
	if _, err := require(ctx, auth.PermAuditRead); err != nil {
		return nil, err
	}
	if err := h.requireTenantFeature(ctx, featureAuditExport); err != nil {
		return nil, err
	}
	reveal := deref(req.Params.Reveal)
	if reveal {
		if _, err := h.requireReveal(ctx); err != nil {
			return nil, err
		}
		// Recorded before anything is read: no entry, no file.
		if err := h.writeAudit(ctx, auditEntry{Action: "audit.reveal", ResourceType: "audit", Outcome: outcomeSuccess,
			Details: map[string]any{"export": true, "action": deref(req.Params.Action), "since": req.Params.Since}}); err != nil {
			return nil, err
		}
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"time", "actorType", "actorName", "sourceIp", "action", "resourceType", "resourceId", "resourceName",
		"environmentId", "outcome", "details", "requestId", "hash"})
	var before int64
	n := 0
	for n < auditExportMax {
		events, err := h.opts.Store.ListAudit(ctx, store.AuditFilter{Limit: 500, BeforeSeq: before, ActionPrefix: deref(req.Params.Action)})
		if err != nil {
			return nil, err
		}
		done := len(events) < 500
		for _, e := range events {
			if req.Params.Since != nil && e.At.Before(*req.Params.Since) {
				done = true
				break
			}
			before = e.Seq
			if !reveal {
				e, _ = e.Masked()
			}
			row := []string{e.At.UTC().Format(time.RFC3339Nano), e.ActorType, e.ActorName, e.SourceIP, e.Action, e.ResourceType,
				e.ResourceID, e.ResourceName, e.EnvironmentID, e.Outcome, e.Details, e.RequestID, e.Hash}
			for i, v := range row {
				// Spreadsheets would run cells that start like a formula.
				if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
					row[i] = "'" + v
				}
			}
			_ = w.Write(row)
			n++
		}
		if done || len(events) == 0 {
			break
		}
	}
	w.Flush()
	h.audit(ctx, auditEntry{Action: "audit.export", ResourceType: "audit", Outcome: outcomeSuccess, Details: map[string]any{"events": n, "personal": reveal}})
	name := fmt.Sprintf("con10er-audit-%s.csv", time.Now().UTC().Format("2006-01-02"))
	return api.ExportAuditEvents200TextcsvResponse{Body: &buf, ContentLength: int64(buf.Len()),
		Headers: api.ExportAuditEvents200ResponseHeaders{ContentDisposition: ptr(`attachment; filename="` + name + `"`)}}, nil
}
