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

// "Ansicht übernehmen" (0.6.0): an operator sees CON10ER for a limited time as
// the administrators of a tenant, as a certain user or as a provider.
//
// Isolation: a view is a separate, short-lived principal derived from the
// target. It is stored server-side and bound to the operator's own session:
// it only takes effect on requests that carry that session (never with an
// API token), ends when the session ends and expires on its own. Its
// permissions are the target's intersected with the operator's own in that
// tenant, without anything of the platform. In "Nur ansehen" every request
// that could change something is refused before it reaches a handler
// (viewRefusal); some things are refused in every view (secrets, the
// assistant, the operator's own account, decisions in someone else's name).
// Start, end, every page and every refused attempt are audited; the audit
// event belongs to the viewed tenant, so it appears in the server audit log
// and in the tenant's audit log, attributed to the operator "für" the target.

// viewCtx is attached to the principal while a session works in a borrowed view.
type viewCtx struct {
	S        store.ViewSession
	Operator store.User
}

const settingSupportAccess = "support_access"

// viewDurations are the durations the dialog and the rules offer, in minutes.
var viewDurations = []int{15, 30, 60, 240}

// viewExtendStep is what "+15 Min" adds.
const viewExtendStep = 15 * time.Minute

// defaultSupportRules: Fernsupport may be granted by operators; tenant
// administrators only when the operator allows it (0.6.0).
func defaultSupportRules() api.SupportAccessRules {
	return api.SupportAccessRules{MaxMinutes: 60, ReasonRequired: true, AllowChanges: true, NotifyUser: true, NotifyAdmins: true,
		VendorEnabled: true, VendorTenantAdmins: false}
}

// supportRules returns the rules of Server › Support-Zugänge.
func (h *handlers) supportRules(ctx context.Context) api.SupportAccessRules {
	r := defaultSupportRules()
	if h.opts.Store == nil {
		return r
	}
	raw, err := h.opts.Store.GetSetting(store.Unscoped(ctx), settingSupportAccess)
	if err != nil {
		return r
	}
	if json.Unmarshal([]byte(raw), &r) != nil || !slices.Contains(viewDurations, r.MaxMinutes) {
		return defaultSupportRules()
	}
	return r
}

func (h *handlers) GetSupportAccess(ctx context.Context, _ api.GetSupportAccessRequestObject) (api.GetSupportAccessResponseObject, error) {
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	return api.GetSupportAccess200JSONResponse(h.supportRules(ctx)), nil
}

func (h *handlers) UpdateSupportAccess(ctx context.Context, req api.UpdateSupportAccessRequestObject) (api.UpdateSupportAccessResponseObject, error) {
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	r := *req.Body
	if !slices.Contains(viewDurations, r.MaxMinutes) {
		return nil, badRequest("Längste Dauer: 15, 30, 60 oder 240 Minuten")
	}
	before := h.supportRules(ctx)
	b, _ := json.Marshal(r)
	if err := h.opts.Store.SetSetting(store.Unscoped(ctx), settingSupportAccess, string(b)); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "support.access.update", ResourceType: "settings", ResourceID: settingSupportAccess,
		Outcome: outcomeSuccess, Details: map[string]any{"from": before, "to": r}})
	if before.VendorEnabled && !r.VendorEnabled && h.rs != nil {
		// Switching Fernsupport off disconnects every grant at once.
		h.remoteOff(ctx)
		h.sweepGrants(ctx, false)
	}
	return api.UpdateSupportAccess200JSONResponse(r), nil
}

// ---- resolving a view on a request ----

// serveSession continues a request of a sign-in session: as the borrowed
// view when the session has an open one, else as the signed-in user.
func (h *handlers) serveSession(w http.ResponseWriter, r *http.Request, next http.Handler, u store.User, sess store.Session) {
	ctx := r.Context()
	v, err := h.opts.Store.OpenViewForSession(store.Unscoped(ctx), sess.ID)
	if err != nil {
		if !isStoreNotFound(err) {
			h.log.ErrorContext(ctx, "view lookup failed", "error", err)
			writeError(w, r, http.StatusInternalServerError, "internal", "internal server error")
			return
		}
		h.serveAs(w, r, next, &principal{User: u, Session: sess}, nil)
		return
	}
	if v.OperatorID != u.ID {
		h.serveAs(w, r, next, &principal{User: u, Session: sess}, nil)
		return
	}
	if !v.Active(time.Now()) {
		h.finishView(ctx, v, nil, "expired")
		h.serveAs(w, r, next, &principal{User: u, Session: sess}, nil)
		return
	}
	g, vu, err := h.viewGrants(ctx, v, u)
	if err != nil {
		// The target, the tenant or the operator's right is gone: the view ends.
		h.log.InfoContext(ctx, "borrowed view no longer valid", "view", v.ID, "error", err)
		h.finishView(ctx, v, nil, "invalid")
		h.serveAs(w, r, next, &principal{User: u, Session: sess}, nil)
		return
	}
	p := &principal{User: vu, Session: sess, Grants: g, View: &viewCtx{S: v, Operator: u}}
	vctx := store.WithTenant(context.WithValue(ctx, ctxPrincipal, p), g.Tenant())
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	if code, msg := viewRefusal(v, r.Method, path); code != "" {
		// Attempts to change something, open a terminal or download are recorded; reads the
		// interface makes on its own (e.g. the assistant's status) are only refused.
		if code == "view_read_only" || (r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions) {
			h.audit(vctx, auditEntry{Action: "viewas.blocked", ResourceType: "request", ResourceName: r.Method + " " + path,
				Outcome: outcomeDenied, Details: map[string]any{"method": r.Method, "path": path, "code": code}})
		}
		writeError(w, r, http.StatusForbidden, code, msg)
		return
	}
	next.ServeHTTP(h.trackViewConn(w, r, v), r.WithContext(vctx))
}

// viewGrants computes the permissions of a view: the target's, never more
// than the operator holds in that tenant, nothing of the platform. It fails
// when the target, the tenant or the operator's right to the view is gone.
func (h *handlers) viewGrants(ctx context.Context, v store.ViewSession, op store.User) (*auth.Grants, store.User, error) {
	if v.Kind == store.ViewAsVendor {
		return h.vendorViewGrants(ctx, v)
	}
	uctx := store.Unscoped(ctx)
	work := v.WorkTenant()
	t, err := h.opts.Store.GetTenant(uctx, work)
	if err != nil {
		return nil, store.User{}, err
	}
	og, err := h.opts.Auth.GrantsIn(uctx, op, nil, work)
	if err != nil {
		return nil, store.User{}, err
	}
	if err := h.viewAuthority(ctx, op, og, t, v.Kind); err != nil {
		return nil, store.User{}, err
	}
	if og.Tenant() != work {
		return nil, store.User{}, errors.New("operator cannot work in the tenant")
	}
	var tg *auth.Grants
	vu := op
	switch v.Kind {
	case store.ViewAsUser:
		tu, err := h.opts.Store.GetUser(uctx, v.TargetUserID)
		if err != nil {
			return nil, store.User{}, err
		}
		if tu.Disabled || tu.Kind != store.UserKindUser || homeTenant(tu) != work {
			return nil, store.User{}, errors.New("target user no longer fits")
		}
		if tg, err = h.opts.Auth.GrantsIn(uctx, tu, nil, work); err != nil {
			return nil, store.User{}, err
		}
		if tg.PlatformAdmin() || tg.Tenant() != work {
			return nil, store.User{}, errors.New("target user is an operator")
		}
		vu = tu
	default:
		if tg, err = h.opts.Auth.RoleGrantsIn(uctx, auth.RoleAdministrator, work); err != nil {
			return nil, store.User{}, err
		}
		vu.TenantID, vu.Role = work, auth.RoleAdministrator
	}
	return tg.Intersect(og).ForView(), vu, nil
}

func homeTenant(u store.User) string {
	if u.TenantID == "" {
		return store.DefaultTenantID
	}
	return u.TenantID
}

var errViewNotAllowed = errStatus(http.StatusForbidden, "forbidden", "Du darfst die Ansicht dieses Mandanten nicht übernehmen")

// viewAuthority checks that op (with grants og) may take over a view of
// kind in tenant t: platform administrators with support:viewas anywhere,
// provider administrators only in their own sub-tenants, when the rules allow it.
func (h *handlers) viewAuthority(ctx context.Context, op store.User, og *auth.Grants, t store.Tenant, kind string) error {
	if og.PlatformAdmin() && og.Has(auth.PermSupportViewAs) {
		return nil
	}
	if kind == store.ViewAsProvider || t.ParentID == "" || !h.supportRules(ctx).ProvidersMay {
		return errViewNotAllowed
	}
	prov, err := h.opts.Auth.ProviderOf(ctx, op)
	if err != nil {
		return err
	}
	if prov == "" || prov != t.ParentID {
		return errViewNotAllowed
	}
	return nil
}

// viewRefusal returns the error code and message for a request a borrowed
// view must not make ("" when it may).
func viewRefusal(v store.ViewSession, method, path string) (string, string) {
	const (
		blocked  = "view_blocked"
		readOnly = "view_read_only"
	)
	blockedMsg := "In einer übernommenen Ansicht nicht möglich. Beende die Ansicht, um das selbst zu tun."
	readOnlyMsg := "Nur ansehen: In dieser Ansicht ist nichts änderbar."
	safe := method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
	if v.Kind == store.ViewAsVendor {
		// Fernsupport: the vendor leaves notes, never extends the grant and never reaches the
		// support tools of the installation (bundle, rules, grants); Status & Diagnose may be read.
		switch {
		case path == "/view-sessions/current/note" && method == http.MethodPost:
			return "", ""
		case path == "/view-sessions/current/extend",
			strings.HasPrefix(path, "/remote-support"),
			strings.HasPrefix(path, "/support-access"),
			strings.HasPrefix(path, "/support/") && path != "/support/status":
			return blocked, blockedMsg
		case path == "/auth/me/tenant" && method == http.MethodPut:
			return "", ""
		// The vendor's assistant (0.8.0): its panel works in every vendor view
		// (reading only with "Nur ansehen"); its plans are decided by the
		// support person (the handlers allow only their own).
		case strings.HasPrefix(path, "/assistant/conversations"),
			(path == "/assistant/status" || path == "/assistant/activity") && safe:
			return "", ""
		case strings.HasPrefix(path, "/approvals/") && method == http.MethodPost && vendorDecision(path):
			if v.Mode != store.ViewModeWrite {
				return readOnly, readOnlyMsg
			}
			return "", ""
		}
	}
	// The view itself, sign-out and the own status always work.
	switch {
	case path == "/view-sessions/current" && (safe || method == http.MethodDelete),
		path == "/view-sessions/current/extend" && method == http.MethodPost,
		path == "/view-sessions/current/events" && method == http.MethodPost,
		path == "/view-sessions/current/explain" && safe,
		path == "/auth/logout" && method == http.MethodPost,
		(path == "/auth/me" || path == "/auth/status") && safe:
		return "", ""
	}
	// A provider view moves between the provider and its sub-tenants.
	if path == "/auth/me/tenant" && method == http.MethodPut && v.Kind == store.ViewAsProvider {
		return "", ""
	}
	// Never in a view: the operator's (or the person's) own account, sign-in flows, further
	// views, the assistant, decisions in someone else's name, secret values and the bundle.
	switch {
	case strings.HasPrefix(path, "/auth/"),
		strings.HasPrefix(path, "/view-sessions"),
		strings.HasPrefix(path, "/support-access") && !safe,
		strings.HasPrefix(path, "/remote-support") && !safe,
		strings.HasPrefix(path, "/assistant"),
		strings.HasPrefix(path, "/support/bundle"),
		strings.HasPrefix(path, "/approvals") && !safe,
		strings.HasSuffix(path, "/reveal"),
		strings.HasSuffix(path, "/tsig-key"):
		return blocked, blockedMsg
	}
	if v.Mode == store.ViewModeWrite {
		return "", ""
	}
	// Nur ansehen: nothing that changes state, no terminals, no downloads.
	switch {
	case !safe:
		return readOnly, readOnlyMsg
	case strings.HasSuffix(path, "/exec"), strings.HasSuffix(path, "/host-shell"),
		strings.HasSuffix(path, "/files/download"):
		return readOnly, readOnlyMsg
	}
	return "", ""
}

// vendorDecision reports whether path decides or steers an approval
// (approve, reject, pause, undo, cancel).
func vendorDecision(path string) bool {
	parts := strings.Split(strings.TrimPrefix(path, "/approvals/"), "/")
	return len(parts) == 2 && parts[0] != "" && slices.Contains([]string{"approve", "reject", "pause", "undo", "cancel"}, parts[1])
}

// finishView ends a view once and records it; ender is who ended it (nil: the server).
func (h *handlers) finishView(ctx context.Context, v store.ViewSession, ender *store.User, reason string) bool {
	by := "system"
	if ender != nil {
		by = ender.ID
	}
	now := time.Now().UTC()
	wctx, cancel := context.WithTimeout(context.WithoutCancel(store.Unscoped(ctx)), storeWriteTimeout)
	defer cancel()
	ok, err := h.opts.Store.EndViewSession(wctx, v.ID, now, reason, by)
	if err != nil {
		h.log.ErrorContext(ctx, "ending a borrowed view failed", "view", v.ID, "error", err)
		return false
	}
	if !ok {
		return false
	}
	v.EndedAt, v.EndReason, v.EndedBy = &now, reason, by
	actx := withActor(wctx, actor{Type: "system", Name: "system"})
	if ender != nil {
		actx = context.WithValue(wctx, ctxPrincipal, &principal{User: *ender})
	}
	h.audit(actx, auditEntry{Action: "viewas.end", ResourceType: viewResourceType(v), ResourceID: viewResourceID(v),
		ResourceName: v.TargetName, Outcome: outcomeSuccess, TenantID: v.TenantID, Details: map[string]any{
			"viewId": v.ID, "kind": v.Kind, "mode": v.Mode, "reason": reason, "operator": v.OperatorName, "operatorId": v.OperatorID,
			"durationSeconds": int(now.Sub(v.StartedAt).Seconds())}})
	h.updateViewNotices(wctx, v)
	// Terminals and streams of the view end with it.
	closeViewConns(v.ID)
	if v.Kind == store.ViewAsVendor {
		h.vendorViewEnded(wctx, v, reason)
	}
	return true
}

func viewResourceType(v store.ViewSession) string {
	if v.Kind == store.ViewAsUser {
		return "user"
	}
	return "tenant"
}

func viewResourceID(v store.ViewSession) string {
	if v.Kind == store.ViewAsUser {
		return v.TargetUserID
	}
	return v.TenantID
}

// sweepViews ends views that expired or whose operator session is gone.
func (h *handlers) sweepViews(ctx context.Context) {
	if h.opts.Store == nil {
		return
	}
	uctx := store.Unscoped(ctx)
	now := time.Now()
	open, err := h.opts.Store.OpenViewSessions(uctx)
	if err != nil {
		return
	}
	orphans, err := h.opts.Store.OrphanedViewSessions(uctx)
	if err != nil {
		return
	}
	gone := map[string]bool{}
	for _, v := range orphans {
		gone[v.ID] = true
	}
	for _, v := range open {
		reason := ""
		switch {
		case gone[v.ID]:
			reason = "session_ended"
		case !v.Active(now):
			reason = "expired"
		default:
			continue
		}
		h.finishView(ctx, v, nil, reason)
	}
}

func (h *handlers) startViewSweeper() {
	if h.opts.Store == nil {
		return
	}
	ctx := h.bg
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			h.sweepViews(ctx)
		}
	}()
}

// ---- API ----

func (h *handlers) GetViewTargets(ctx context.Context, req api.GetViewTargetsRequestObject) (api.GetViewTargetsResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if p.View != nil {
		return nil, errViewActive
	}
	uctx := store.Unscoped(ctx)
	t, err := h.opts.Store.GetTenant(uctx, req.Params.TenantId)
	if err != nil {
		return nil, tenantNotFound(err)
	}
	if err := h.viewAuthority(ctx, p.User, p.Grants, t, store.ViewAsUser); err != nil {
		return nil, err
	}
	users, err := h.tenantUsers(store.WithTenant(uctx, t.ID), t.ID)
	if err != nil {
		return nil, err
	}
	people := make([]api.TenantUser, 0, len(users))
	for _, u := range users {
		if u.Kind == api.UserKindUser && u.Id != p.User.ID {
			people = append(people, u)
		}
	}
	confirm := "password"
	if has, err := h.opts.Auth.HasSecondFactor(ctx, p.User); err == nil && has {
		confirm = "mfa"
	}
	admins, err := h.tenantAdminUsers(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(admins))
	for _, a := range admins {
		names = append(names, displayName(a))
	}
	return api.GetViewTargets200JSONResponse{TenantId: t.ID, TenantName: t.Name, Provider: t.Provider && p.Grants.PlatformAdmin(),
		Users: people, Admins: names, Rules: h.supportRules(ctx), WriteConfirm: api.ViewTargetsWriteConfirm(confirm)}, nil
}

var errViewActive = errStatus(http.StatusConflict, "view_active", "Du bist schon in einer übernommenen Ansicht. Beende sie zuerst.")

func (h *handlers) StartViewSession(ctx context.Context, req api.StartViewSessionRequestObject) (api.StartViewSessionResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if p.View != nil {
		return nil, errViewActive
	}
	if p.Grants.MFASetupRequired {
		return nil, errMFASetupRequired
	}
	b := req.Body
	uctx := store.Unscoped(ctx)
	t, err := h.opts.Store.GetTenant(uctx, strings.TrimSpace(b.TenantId))
	if err != nil {
		return nil, tenantNotFound(err)
	}
	kind := string(b.Kind)
	if kind != store.ViewAsUser && kind != store.ViewAsTenant && kind != store.ViewAsProvider {
		return nil, badRequest("Art: user, tenant oder provider")
	}
	deny := func(reason string, err error) error {
		h.audit(ctx, auditEntry{Action: "viewas.start", ResourceType: "tenant", ResourceID: t.ID, ResourceName: t.Name,
			Outcome: outcomeDenied, TenantID: t.ID, Details: map[string]any{"kind": kind, "reason": reason}})
		return err
	}
	if err := h.viewAuthority(ctx, p.User, p.Grants, t, kind); err != nil {
		return nil, deny("not_allowed", err)
	}
	rules := h.supportRules(ctx)
	if kind == store.ViewAsProvider && !t.Provider {
		return nil, badRequest("Dieser Mandant ist kein Provider")
	}
	reason := strings.TrimSpace(b.Reason)
	if rules.ReasonRequired && reason == "" {
		return nil, errStatus(http.StatusBadRequest, "reason_required", "Bitte gib einen Grund an, z. B. die Ticket-Nummer")
	}
	if len([]rune(reason)) > 500 {
		return nil, badRequest("Grund: höchstens 500 Zeichen")
	}
	if !slices.Contains(viewDurations, b.Minutes) || b.Minutes > rules.MaxMinutes {
		return nil, badRequest(fmt.Sprintf("Dauer: 15 bis %d Minuten (Server › Support-Zugänge)", rules.MaxMinutes))
	}
	mode := string(b.Mode)
	if mode != store.ViewModeRead && mode != store.ViewModeWrite {
		return nil, badRequest("Modus: read oder write")
	}
	now := time.Now().UTC()
	var confirmed *time.Time
	if mode == store.ViewModeWrite {
		if !rules.AllowChanges {
			return nil, deny("changes_off", errStatus(http.StatusForbidden, "view_changes_off",
				"„Ändern erlauben“ ist unter Server › Support-Zugänge ausgeschaltet"))
		}
		if err := h.confirmViewChanges(ctx, p, deref(b.Password)); err != nil {
			return nil, err
		}
		confirmed = &now
	}
	v := store.ViewSession{ID: uuid.NewString(), OperatorID: p.User.ID, OperatorName: displayName(p.User), OperatorSessionID: p.Session.ID,
		Kind: kind, TenantID: t.ID, TargetName: t.Name, Mode: mode, Reason: reason, NotifyUser: rules.NotifyUser,
		NotifyAdmins: rules.NotifyAdmins, StartedAt: now, ExpiresAt: now.Add(time.Duration(b.Minutes) * time.Minute), ConfirmedAt: confirmed}
	if kind == store.ViewAsUser {
		tu, err := h.opts.Store.GetUser(uctx, deref(b.UserId))
		if err != nil || homeTenant(tu) != t.ID || tu.Kind != store.UserKindUser {
			return nil, errStatus(http.StatusNotFound, "not_found", "Benutzer nicht gefunden")
		}
		if tu.ID == p.User.ID {
			return nil, badRequest("Deine eigene Ansicht hast du schon")
		}
		v.TargetUserID, v.TargetName = tu.ID, displayName(tu)
	}
	// The view must work before it is stored (target and permissions).
	if _, _, err := h.viewGrants(ctx, v, p.User); err != nil {
		return nil, deny("target", errStatus(http.StatusConflict, "view_target",
			"Diese Ansicht lässt sich nicht übernehmen (z. B. ein Betreiber-Konto oder ein gesperrtes Konto)"))
	}
	if err := h.opts.Store.CreateViewSession(uctx, v); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errViewActive
		}
		return nil, err
	}
	notified := h.notifyView(ctx, v)
	h.audit(ctx, auditEntry{Action: "viewas.start", ResourceType: viewResourceType(v), ResourceID: viewResourceID(v),
		ResourceName: v.TargetName, Outcome: outcomeSuccess, TenantID: t.ID, Details: map[string]any{
			"viewId": v.ID, "kind": kind, "mode": mode, "reason": reason, "minutes": b.Minutes, "tenant": t.Name,
			"notified": notified, "confirmed": confirmed != nil}})
	out := h.toAPIView(ctx, v)
	out.Notified = &notified
	return api.StartViewSession201JSONResponse(out), nil
}

// confirmViewChanges demands a new confirmation for "Ändern erlauben": a
// recent second factor, or the password when none is set up.
func (h *handlers) confirmViewChanges(ctx context.Context, p *principal, password string) error {
	return h.confirmWithPassword(ctx, p, password, "viewas.confirm", "Bitte bestätige „Ändern erlauben“ mit deinem Passwort")
}

// confirmWithPassword demands a recent second factor, or the password when
// none is set up; a wrong password is audited as action.
func (h *handlers) confirmWithPassword(ctx context.Context, p *principal, password, action, ask string) error {
	has, err := h.opts.Auth.HasSecondFactor(ctx, p.User)
	if err != nil {
		return err
	}
	if has {
		if !h.opts.Auth.MFAFresh(p.Session, StepUpWindow) {
			return errStepUpRequired
		}
		return nil
	}
	if password == "" {
		return errStatus(http.StatusForbidden, "password_required", ask)
	}
	if err := h.opts.Auth.CheckPassword(ctx, p.User, password); err != nil {
		if errors.Is(err, auth.ErrRateLimited) {
			return errRateLimited
		}
		h.audit(ctx, auditEntry{Action: action, ResourceType: "user", ResourceID: p.User.ID, ResourceName: p.User.LoginName(),
			Outcome: outcomeFailure})
		return errStatus(http.StatusBadRequest, "invalid_password", "Das Passwort ist falsch")
	}
	return nil
}

func (h *handlers) toAPIView(ctx context.Context, v store.ViewSession) api.ViewSession {
	uctx := store.Unscoped(ctx)
	out := api.ViewSession{Id: v.ID, OperatorId: v.OperatorID, OperatorName: v.OperatorName, Kind: api.ViewSessionKind(v.Kind),
		TenantId: v.TenantID, TargetName: v.TargetName, Mode: api.ViewSessionMode(v.Mode), Reason: v.Reason, StartedAt: v.StartedAt,
		ExpiresAt: v.ExpiresAt, ConfirmedAt: v.ConfirmedAt, EndedAt: v.EndedAt, EndReason: nonEmpty(v.EndReason),
		TargetUserId: nonEmpty(v.TargetUserID), MaxMinutes: h.supportRules(ctx).MaxMinutes}
	if t, err := h.opts.Store.GetTenant(uctx, v.TenantID); err == nil {
		out.TenantName = t.Name
	}
	if v.ActiveTenantID != "" && v.ActiveTenantID != v.TenantID {
		out.ActiveTenantId = ptr(v.ActiveTenantID)
		if t, err := h.opts.Store.GetTenant(uctx, v.ActiveTenantID); err == nil {
			out.ActiveTenantName = ptr(t.Name)
		}
	}
	if v.Kind == store.ViewAsUser {
		if u, err := h.opts.Store.GetUser(uctx, v.TargetUserID); err == nil {
			out.TargetRole = ptr(u.Role)
		}
	}
	if v.Kind == store.ViewAsVendor {
		rem := &api.ViewRemote{Customer: v.TargetName, RelayHost: h.relayHost(), VendorName: v.OperatorName, Tenants: []api.ViewExplainEnv{}}
		for _, t := range h.grantTenants(ctx, v) {
			rem.Tenants = append(rem.Tenants, api.ViewExplainEnv{Id: t.ID, Name: t.Name})
		}
		out.Remote = rem
		out.MaxMinutes = int(time.Until(v.ExpiresAt).Minutes())
	}
	return out
}

func (h *handlers) ListViewSessions(ctx context.Context, _ api.ListViewSessionsRequestObject) (api.ListViewSessionsResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	platform := p.Grants.PlatformAdmin() && p.Grants.Has(auth.PermSupportViewAs)
	prov := ""
	if !platform {
		if prov, err = h.opts.Auth.ProviderOf(ctx, p.User); err != nil {
			return nil, err
		}
		if prov == "" {
			return nil, errForbidden
		}
	}
	h.sweepViews(ctx)
	uctx := store.Unscoped(ctx)
	open, err := h.opts.Store.OpenViewSessions(uctx)
	if err != nil {
		return nil, err
	}
	out := api.ListViewSessions200JSONResponse{}
	now := time.Now()
	for _, v := range open {
		if !v.Active(now) {
			continue
		}
		if !platform && v.OperatorID != p.User.ID {
			if t, err := h.opts.Store.GetTenant(uctx, v.TenantID); err != nil || t.ParentID != prov {
				continue
			}
		}
		out = append(out, h.toAPIView(ctx, v))
	}
	return out, nil
}

func (h *handlers) GetCurrentViewSession(ctx context.Context, _ api.GetCurrentViewSessionRequestObject) (api.GetCurrentViewSessionResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if p.View == nil {
		return nil, errStatus(http.StatusNotFound, "not_found", "Keine übernommene Ansicht")
	}
	return api.GetCurrentViewSession200JSONResponse(h.toAPIView(ctx, p.View.S)), nil
}

func (h *handlers) EndCurrentViewSession(ctx context.Context, _ api.EndCurrentViewSessionRequestObject) (api.EndCurrentViewSessionResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if p.View == nil {
		return api.EndCurrentViewSession204Response{}, nil
	}
	h.finishView(ctx, p.View.S, &p.View.Operator, "ended")
	return api.EndCurrentViewSession204Response{}, nil
}

func (h *handlers) EndViewSession(ctx context.Context, req api.EndViewSessionRequestObject) (api.EndViewSessionResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	v, err := h.opts.Store.GetViewSession(uctx, req.ViewId)
	if err != nil {
		return nil, errStatus(http.StatusNotFound, "not_found", "Ansicht nicht gefunden")
	}
	if (!p.Grants.PlatformAdmin() || !p.Grants.Has(auth.PermSupportViewAs)) && v.OperatorID != p.User.ID {
		prov, err := h.opts.Auth.ProviderOf(ctx, p.User)
		if err != nil {
			return nil, err
		}
		t, terr := h.opts.Store.GetTenant(uctx, v.TenantID)
		if prov == "" || terr != nil || t.ParentID != prov {
			return nil, errStatus(http.StatusNotFound, "not_found", "Ansicht nicht gefunden")
		}
	}
	if v.EndedAt == nil {
		reason := "ended"
		if v.OperatorID != p.User.ID {
			reason = "ended_by_other"
		}
		h.finishView(ctx, v, &p.User, reason)
	}
	return api.EndViewSession204Response{}, nil
}

func (h *handlers) ExtendCurrentViewSession(ctx context.Context, _ api.ExtendCurrentViewSessionRequestObject) (api.ExtendCurrentViewSessionResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if p.View == nil {
		return nil, errStatus(http.StatusNotFound, "not_found", "Keine übernommene Ansicht")
	}
	v := p.View.S
	now := time.Now().UTC()
	maxEnd := now.Add(time.Duration(h.supportRules(ctx).MaxMinutes) * time.Minute)
	next := v.ExpiresAt.Add(viewExtendStep)
	if next.After(maxEnd) {
		next = maxEnd
	}
	if !next.After(v.ExpiresAt) {
		return nil, errStatus(http.StatusConflict, "view_max_duration", "Die längste Dauer der Ansicht ist erreicht")
	}
	if err := h.opts.Store.ExtendViewSession(store.Unscoped(ctx), v.ID, next); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "viewas.extend", ResourceType: viewResourceType(v), ResourceID: viewResourceID(v),
		ResourceName: v.TargetName, Outcome: outcomeSuccess, Details: map[string]any{"from": v.ExpiresAt, "to": next}})
	v.ExpiresAt = next
	return api.ExtendCurrentViewSession200JSONResponse(h.toAPIView(ctx, v)), nil
}

func (h *handlers) RecordViewEvent(ctx context.Context, req api.RecordViewEventRequestObject) (api.RecordViewEventResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if p.View == nil {
		return nil, errStatus(http.StatusNotFound, "not_found", "Keine übernommene Ansicht")
	}
	b := req.Body
	path := truncate(strings.TrimSpace(b.Path), 300)
	if !strings.HasPrefix(path, "/") {
		return nil, badRequest("Pfad beginnt mit /")
	}
	action := "viewas.page"
	if b.Kind == api.ViewEventKindTool {
		action = "viewas.tool"
	}
	h.audit(ctx, auditEntry{Action: action, ResourceType: "page", ResourceName: path, Outcome: outcomeSuccess,
		Details: map[string]any{"path": path, "title": truncate(deref(b.Title), 200)}})
	return api.RecordViewEvent204Response{}, nil
}

// ---- notices ----

// tenantAdminUsers returns the people who administer a tenant.
func (h *handlers) tenantAdminUsers(ctx context.Context, tenant string) ([]store.User, error) {
	uctx := store.Unscoped(ctx)
	users, err := h.opts.Store.ListUsers(uctx, store.UserKindUser)
	if err != nil {
		return nil, err
	}
	bindings, err := h.opts.Store.ListBindings(uctx, store.BindingFilter{SubjectType: store.SubjectUser, Role: auth.RoleAdministrator})
	if err != nil {
		return nil, err
	}
	var out []store.User
	for _, u := range users {
		if !u.Disabled && tenantAdmin(u, tenant, bindings) {
			out = append(out, u)
		}
	}
	return out, nil
}

func viewNoticeData(v store.ViewSession) string {
	d := map[string]any{"viewId": v.ID, "kind": v.Kind, "mode": v.Mode, "reason": v.Reason, "operator": v.OperatorName,
		"target": v.TargetName, "startedAt": v.StartedAt, "expiresAt": v.ExpiresAt}
	if v.EndedAt != nil {
		d["endedAt"] = *v.EndedAt
	}
	b, _ := json.Marshal(d)
	return string(b)
}

// notifyView tells the affected people about a new view: in their Eingang
// and by e-mail. Which people is a server rule; tenants cannot switch it off.
func (h *handlers) notifyView(ctx context.Context, v store.ViewSession) []string {
	uctx := store.Unscoped(ctx)
	people := map[string]store.User{}
	if v.NotifyUser && v.Kind == store.ViewAsUser {
		if u, err := h.opts.Store.GetUser(uctx, v.TargetUserID); err == nil {
			people[u.ID] = u
		}
	}
	if v.NotifyAdmins {
		admins, err := h.tenantAdminUsers(ctx, v.TenantID)
		if err == nil {
			for _, u := range admins {
				if u.ID != v.OperatorID {
					people[u.ID] = u
				}
			}
		}
	}
	names := []string{}
	data := viewNoticeData(v)
	for _, u := range people {
		n := store.UserNotice{ID: uuid.NewString(), UserID: u.ID, TenantID: v.TenantID, Kind: store.NoticeViewAs, RefID: v.ID,
			Data: data, CreatedAt: v.StartedAt}
		if err := h.opts.Store.CreateUserNotice(uctx, n); err != nil {
			h.log.WarnContext(ctx, "storing a view notice failed", "error", err)
			continue
		}
		names = append(names, displayName(u))
		if u.EmailVerified() {
			lang := mailLang(u.Locale)
			h.mailLater(ctx, u.Email, viewNoticeMail(lang, displayName(u), v, u.ID == v.TargetUserID, u.Timezone, h.link(ctx, "/")))
		}
	}
	slices.Sort(names)
	return names
}

// updateViewNotices records the end of a view in its notices.
func (h *handlers) updateViewNotices(ctx context.Context, v store.ViewSession) {
	if err := h.opts.Store.UpdateNoticeData(store.Unscoped(ctx), v.ID, viewNoticeData(v)); err != nil {
		h.log.WarnContext(ctx, "updating view notices failed", "error", err)
	}
}

func viewNoticeMail(lang, name string, v store.ViewSession, own bool, tz, link string) mailContent {
	whose := tr(lang, "die Ansicht von "+v.TargetName, "the view of "+v.TargetName)
	if own {
		whose = tr(lang, "deine Ansicht", "your view")
	}
	what := tr(lang, "Er kann nur ansehen, nichts ändern.", "They can only look, not change anything.")
	if v.Mode == store.ViewModeWrite {
		what = tr(lang, "Er darf mit deinen Rechten auch ändern; jede Änderung steht im Audit-Log.",
			"They may also change things with the same permissions; every change is in the audit log.")
	}
	facts := [][2]string{
		{tr(lang, "Wer", "Who"), tr(lang, "Betreiber-Support ("+v.OperatorName+")", "Operator support ("+v.OperatorName+")")},
		{tr(lang, "Beginn", "Start"), mailTime(v.StartedAt, lang, tz)},
		{tr(lang, "Endet spätestens", "Ends at the latest"), mailTime(v.ExpiresAt, lang, tz)},
	}
	if v.Reason != "" {
		facts = append(facts, [2]string{tr(lang, "Grund", "Reason"), v.Reason})
	}
	return mailContent{Lang: lang, Event: "viewas.start", Link: link, Facts: facts,
		Button:  tr(lang, "CON10ER öffnen", "Open CON10ER"),
		Subject: tr(lang, "Der Betreiber-Support sieht "+whose, "Operator support is viewing "+whose),
		Heading: tr(lang, "Ansicht übernommen", "View taken over"),
		Paras: []string{
			tr(lang, "Hallo "+name+",", "Hello "+name+","),
			tr(lang, "der Betreiber-Support hat "+whose+" in CON10ER geöffnet.", "operator support opened "+whose+" in CON10ER.") + " " + what,
		},
		Note: tr(lang, "Diesen Hinweis legt der Betreiber fest; er lässt sich nicht abbestellen.",
			"The operator sets this notice; it cannot be switched off."),
	}
}

func (h *handlers) ListMyNotices(ctx context.Context, _ api.ListMyNoticesRequestObject) (api.ListMyNoticesResponseObject, error) {
	p, err := requireAccount(ctx)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListUserNotices(store.Unscoped(ctx), p.User.ID, 20)
	if err != nil {
		return nil, err
	}
	out := api.ListMyNotices200JSONResponse{}
	for _, n := range list {
		var d map[string]any
		if json.Unmarshal([]byte(n.Data), &d) != nil {
			d = map[string]any{}
		}
		out = append(out, api.UserNotice{Id: n.ID, Kind: api.UserNoticeKind(n.Kind), CreatedAt: n.CreatedAt, ReadAt: n.ReadAt, Data: d})
	}
	return out, nil
}

func (h *handlers) MarkMyNoticesRead(ctx context.Context, _ api.MarkMyNoticesReadRequestObject) (api.MarkMyNoticesReadResponseObject, error) {
	p, err := requireAccount(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.MarkUserNoticesRead(store.Unscoped(ctx), p.User.ID, time.Now().UTC()); err != nil {
		return nil, err
	}
	return api.MarkMyNoticesRead204Response{}, nil
}

// ---- "Warum sieht sie das?" ----

func (h *handlers) ExplainViewPermissions(ctx context.Context, req api.ExplainViewPermissionsRequestObject) (api.ExplainViewPermissionsResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if p.View == nil {
		return nil, errStatus(http.StatusNotFound, "not_found", "Keine übernommene Ansicht")
	}
	v := p.View.S
	uctx := store.Unscoped(ctx)
	work := v.WorkTenant()
	set, err := h.opts.Auth.RoleSet(uctx)
	if err != nil {
		return nil, err
	}
	envs, err := h.opts.Store.ListEnvironments(store.WithTenant(uctx, work))
	if err != nil {
		return nil, err
	}
	envName := map[string]string{}
	for _, e := range envs {
		envName[e.ID] = e.Name
	}
	out := api.ViewExplanation{Name: v.TargetName, Role: auth.RoleAdministrator, Groups: []string{}, Environments: []api.ViewExplainEnv{},
		Permissions: []api.ViewExplainPermission{}}
	// The real grants of the target (the view itself may hold fewer: never more than the operator).
	var tg *auth.Grants
	type source struct {
		role, label, env string
	}
	var sources []source
	if v.Kind == store.ViewAsUser {
		tu, err := h.opts.Store.GetUser(uctx, v.TargetUserID)
		if err != nil {
			return nil, err
		}
		out.Role = tu.Role
		if tg, err = h.opts.Auth.GrantsIn(uctx, tu, nil, work); err != nil {
			return nil, err
		}
		sources = append(sources, source{role: tu.Role, label: "role=" + tu.Role})
		groups, err := h.opts.Store.ListUserGroups(uctx, tu.ID)
		if err != nil {
			return nil, err
		}
		gname := map[string]string{}
		for _, g := range groups {
			gname[g.ID] = g.Name
			out.Groups = append(out.Groups, g.Name)
		}
		bs, err := h.opts.Store.BindingsForUser(uctx, tu.ID)
		if err != nil {
			return nil, err
		}
		for _, b := range bs {
			if b.Global || (b.TenantID != work && b.EnvironmentID == "") || (b.EnvironmentID != "" && envName[b.EnvironmentID] == "") {
				continue
			}
			label := "role=" + b.Role
			if b.SubjectType == store.SubjectGroup {
				label = "group=" + gname[b.SubjectID] + ";" + label
			}
			if b.EnvironmentID != "" {
				label += ";host=" + envName[b.EnvironmentID]
			}
			sources = append(sources, source{role: b.Role, label: label, env: b.EnvironmentID})
		}
	} else {
		if tg, err = h.opts.Auth.RoleGrantsIn(uctx, auth.RoleAdministrator, work); err != nil {
			return nil, err
		}
		sources = append(sources, source{role: auth.RoleAdministrator, label: "role=" + auth.RoleAdministrator})
	}
	for _, e := range envs {
		if tg.HasEnv(auth.PermEnvironmentRead, e.ID) {
			out.Environments = append(out.Environments, api.ViewExplainEnv{Id: e.ID, Name: e.Name})
		}
	}
	for _, perm := range req.Params.Perm {
		if !auth.KnownPermission(perm) || len(out.Permissions) >= 20 {
			continue
		}
		ep := api.ViewExplainPermission{Permission: perm, Global: tg.Has(perm), Environments: []api.ViewExplainEnv{},
			Missing: []api.ViewExplainEnv{}, Sources: []string{}}
		for _, e := range envs {
			ref := api.ViewExplainEnv{Id: e.ID, Name: e.Name}
			switch {
			case tg.Has(perm):
			case tg.HasEnv(perm, e.ID):
				ep.Environments = append(ep.Environments, ref)
			default:
				ep.Missing = append(ep.Missing, ref)
			}
		}
		for _, s := range sources {
			if slices.Contains(set[s.role].Permissions, perm) && !slices.Contains(ep.Sources, s.label) {
				ep.Sources = append(ep.Sources, s.label)
			}
		}
		out.Permissions = append(out.Permissions, ep)
	}
	if admins, err := h.tenantAdminUsers(ctx, work); err == nil {
		names := make([]string, 0, len(admins))
		for _, a := range admins {
			names = append(names, displayName(a))
		}
		out.Admins = &names
	}
	h.audit(ctx, auditEntry{Action: "viewas.tool", ResourceType: "page", ResourceName: "explain", Outcome: outcomeSuccess,
		Details: map[string]any{"tool": "explain", "permissions": req.Params.Perm}})
	return api.ExplainViewPermissions200JSONResponse(out), nil
}
