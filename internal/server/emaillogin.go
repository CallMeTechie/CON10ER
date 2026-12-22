package server

import (
	"context"
	"net/http"
	"net/mail"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// Sign-in with the e-mail address (0.10.0): the address in force is the
// login name. Old usernames still sign in during a transition (see
// auth.Service.UsernameLoginUntil); invitations set the first password.

const inviteTTL = 7 * 24 * time.Hour

// loginState holds what the user list needs to tell how each account signs in.
type loginState struct {
	since   time.Time
	now     time.Time
	shared  map[string]string    // user ID → folded address shared with another account
	invites map[string]time.Time // user ID → expiry of the open invitation
}

// loginInfo collects the sign-in state of all accounts.
func (h *handlers) loginInfo(ctx context.Context) (loginState, error) {
	uctx := store.Unscoped(ctx)
	st := loginState{now: time.Now().UTC()}
	var err error
	if st.since, err = h.opts.Store.EmailLoginSince(uctx); err != nil {
		return st, err
	}
	if st.shared, err = h.opts.Store.DuplicateEmails(uctx); err != nil {
		return st, err
	}
	if st.invites, err = h.opts.Store.OpenEmailTokens(uctx, store.EmailTokenInvite); err != nil {
		return st, err
	}
	return st, nil
}

// apply fills the sign-in fields of a.
func (st loginState) apply(a api.User, u store.User) api.User {
	if u.Kind != store.UserKindUser || u.AuthSource == store.AuthSourceExternal {
		return a
	}
	_, shared := st.shared[u.ID]
	a.EmailShared = ptr(shared)
	usernameLogin := false
	switch {
	case u.Email == "" || shared:
		usernameLogin = true
	case !st.since.IsZero() && (u.CreatedAt.Before(st.since) || !strings.Contains(u.Username, "@")):
		end := st.since.Add(auth.UsernameLoginWindow)
		if st.now.Before(end) {
			usernameLogin = true
			a.UsernameLoginUntil = &end
		}
	}
	a.UsernameLogin = ptr(usernameLogin)
	if u.Email == "" || shared {
		a.LoginName = ptr(u.Username)
	}
	if exp, ok := st.invites[u.ID]; ok && u.PasswordHash == "" {
		a.InviteExpiresAt = &exp
	}
	return a
}

// withLoginInfo fills the sign-in fields of one account.
func (h *handlers) withLoginInfo(ctx context.Context, a api.User, u store.User) api.User {
	st, err := h.loginInfo(ctx)
	if err != nil {
		h.log.WarnContext(ctx, "sign-in state", "error", err)
		return a
	}
	return st.apply(a, u)
}

// sendInvite mails u a link to set the first password; the link also
// confirms the address.
func (h *handlers) sendInvite(ctx context.Context, u store.User) error {
	from := ""
	if p, ok := principalFrom(ctx); ok {
		from = p.User.DisplayName
	}
	return h.sendInviteMail(ctx, u, func(link string) mailContent {
		return inviteMail(mailLang(u.Locale), u.DisplayName, u.Email, from, link)
	})
}

// sendCloudInvite is sendInvite for the first person of a workspace in
// CON10ER Cloud: nobody invited them, they ordered it.
func (h *handlers) sendCloudInvite(ctx context.Context, u store.User) error {
	return h.sendInviteMail(ctx, u, func(link string) mailContent {
		return cloudInviteMail(mailLang(u.Locale), u.DisplayName, u.Email, link)
	})
}

func (h *handlers) sendInviteMail(ctx context.Context, u store.User, content func(link string) mailContent) error {
	if u.Email == "" {
		return badRequest("Eine Einladung braucht eine E-Mail-Adresse")
	}
	if !h.mailAvailable(ctx) {
		return errMailUnavailable
	}
	raw, hash := auth.NewEmailToken()
	now := time.Now().UTC()
	if err := h.opts.Store.ReplaceEmailToken(store.Unscoped(ctx), store.EmailToken{ID: uuid.NewString(), UserID: u.ID,
		Purpose: store.EmailTokenInvite, TokenHash: hash, Email: u.Email, CreatedAt: now, ExpiresAt: now.Add(inviteTTL)}); err != nil {
		return err
	}
	h.mailLater(ctx, u.Email, content(h.link(ctx, "/reset-password?invite=1&token="+raw)))
	return nil
}

func (h *handlers) ResendUserInvitation(ctx context.Context, req api.ResendUserInvitationRequestObject) (api.ResendUserInvitationResponseObject, error) {
	p, err := require(ctx, auth.PermUserManage)
	if err != nil {
		return nil, err
	}
	ctx, u, err := h.managedUser(ctx, p, req.UserId)
	if isStoreNotFound(err) || (err == nil && u.Kind != store.UserKindUser) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := h.checkAccountCovered(ctx, p, u); err != nil {
		return nil, err
	}
	switch {
	case u.AuthSource == store.AuthSourceExternal:
		return nil, errEmailManaged
	case u.PasswordHash != "":
		return nil, errStatus(http.StatusConflict, "password_set", "Das Konto hat schon ein Passwort; „Passwort vergessen?“ hilft beim Zurücksetzen")
	case u.Email == "":
		return nil, badRequest("Trage zuerst eine E-Mail-Adresse ein")
	}
	if !h.prof.allow("invite:"+u.ID, 5*time.Minute, 3) {
		return nil, errStatus(http.StatusTooManyRequests, "rate_limited", "Bitte warte ein paar Minuten, bevor du die Einladung erneut sendest")
	}
	if err := h.sendInvite(ctx, u); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "user.invite.resend", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeSuccess, Details: map[string]any{"email": u.Email}})
	return api.ResendUserInvitation204Response{}, nil
}

// acceptInvite sets the first password of an invited account and confirms
// its address. The token is already used up.
func (h *handlers) acceptInvite(ctx context.Context, t store.EmailToken, password string) error {
	uctx := store.Unscoped(ctx)
	u, err := h.opts.Store.GetUser(uctx, t.UserID)
	if err != nil || u.Disabled || u.Kind != store.UserKindUser || u.AuthSource == store.AuthSourceExternal {
		return errInvalidLink
	}
	if err := h.opts.Auth.SetPassword(uctx, u, "", password); err != nil {
		if msg, ok := validationMessage(err); ok {
			return badRequest(msg)
		}
		return err
	}
	now := time.Now().UTC()
	details := map[string]any{}
	if u.Email != "" && strings.EqualFold(u.Email, t.Email) && u.EmailVerifiedAt == nil {
		if err := h.opts.Store.SetUserEmail(uctx, u.ID, u.Email, &now, u.PendingEmail, now); err != nil {
			return err
		}
		details["emailVerified"] = true
	}
	_ = h.opts.Store.DeleteEmailTokens(uctx, u.ID, store.EmailTokenInvite)
	actx := context.WithValue(ctx, ctxPrincipal, &principal{User: u})
	h.audit(actx, auditEntry{Action: "user.invite.accept", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeSuccess, TenantID: u.TenantID, Details: details})
	return nil
}

// ---- report and one-time notice ----

func noticeKey(userID string) string { return store.SettingEmailLoginNotice + ".dismissed." + userID }

func (h *handlers) GetEmailLoginReport(ctx context.Context, _ api.GetEmailLoginReportRequestObject) (api.GetEmailLoginReportResponseObject, error) {
	p, err := require(ctx, auth.PermUserManage)
	if err != nil {
		return nil, err
	}
	lctx := ctx
	if p.Grants.PlatformAdmin() {
		lctx = store.Unscoped(ctx)
	}
	users, err := h.opts.Store.ListUsers(lctx, store.UserKindUser)
	if err != nil {
		return nil, err
	}
	st, err := h.loginInfo(ctx)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	if p.Grants.PlatformAdmin() {
		if ts, err := h.opts.Store.ListTenants(store.Unscoped(ctx)); err == nil {
			for _, t := range ts {
				names[t.ID] = t.Name
			}
		}
	}
	out := api.EmailLoginReport{WithoutEmail: []api.EmailLoginAccount{}, Shared: []api.EmailLoginAccount{}}
	if !st.since.IsZero() {
		end := st.since.Add(auth.UsernameLoginWindow)
		out.Since, out.UsernameUntil = &st.since, &end
	}
	hide := h.hidesEmails(ctx)
	for _, u := range users {
		if u.AuthSource == store.AuthSourceExternal {
			out.External++
			continue
		}
		out.Total++
		acc := api.EmailLoginAccount{Id: u.ID, DisplayName: u.DisplayName, Username: u.Username,
			TenantId: nonEmpty(u.TenantID), TenantName: nonEmpty(names[u.TenantID])}
		if !hide {
			acc.Email = nonEmpty(u.Email)
		}
		_, shared := st.shared[u.ID]
		switch {
		case u.Email == "":
			out.WithoutEmail = append(out.WithoutEmail, acc)
		case shared:
			out.Shared = append(out.Shared, acc)
		default:
			out.Ready++
		}
	}
	sort.SliceStable(out.Shared, func(i, j int) bool {
		return store.FoldEmail(deref(out.Shared[i].Email)) < store.FoldEmail(deref(out.Shared[j].Email))
	})
	if p.Grants.PlatformAdmin() && p.View == nil && p.Token == nil {
		pending, _, err := h.opts.Store.LookupSetting(ctx, store.SettingEmailLoginNotice)
		if err != nil {
			return nil, err
		}
		_, dismissed, err := h.opts.Store.LookupSetting(ctx, noticeKey(p.User.ID))
		if err != nil {
			return nil, err
		}
		out.Notice = pending == "pending" && !dismissed
	}
	return api.GetEmailLoginReport200JSONResponse(out), nil
}

func (h *handlers) DismissEmailLoginNotice(ctx context.Context, _ api.DismissEmailLoginNoticeRequestObject) (api.DismissEmailLoginNoticeResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.SetSetting(ctx, noticeKey(p.User.ID), time.Now().UTC().Format(time.RFC3339)); err != nil {
		return nil, err
	}
	return api.DismissEmailLoginNotice204Response{}, nil
}

// ---- the AI assistant does not see addresses ----

const hiddenEmail = "[E-Mail]"

// looksLikeEmail reports whether s is an e-mail address.
func looksLikeEmail(s string) bool {
	if !strings.Contains(s, "@") {
		return false
	}
	_, err := mail.ParseAddress(s)
	return err == nil
}

// hideAddresses replaces e-mail addresses in an audit event for callers
// that must not see them (the AI assistant).
func hideAddresses(e api.AuditEvent) api.AuditEvent {
	if looksLikeEmail(e.ActorName) {
		e.ActorName = hiddenEmail
	}
	if e.ResourceName != nil && looksLikeEmail(*e.ResourceName) {
		e.ResourceName = ptr(hiddenEmail)
	}
	if e.Details != nil {
		d := hideInValue(*e.Details).(map[string]any)
		e.Details = &d
	}
	return e
}

func hideInValue(v any) any {
	switch x := v.(type) {
	case string:
		if looksLikeEmail(x) {
			return hiddenEmail
		}
		return x
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = hideInValue(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = hideInValue(val)
		}
		return out
	}
	return v
}

// ---- "Das war ich nicht" ----

const revertTTL = 7 * 24 * time.Hour

// revertLink returns a link for the address in force of u that undoes a
// change of the address ("" when it cannot be made).
func (h *handlers) revertLink(ctx context.Context, u store.User) string {
	return h.revertLinkFor(ctx, u, u.Email)
}

// revertLinkFor returns a link that restores old as the address of u.
func (h *handlers) revertLinkFor(ctx context.Context, u store.User, old string) string {
	if old == "" {
		return ""
	}
	raw, hash := auth.NewEmailToken()
	now := time.Now().UTC()
	if err := h.opts.Store.ReplaceEmailToken(store.Unscoped(ctx), store.EmailToken{ID: uuid.NewString(), UserID: u.ID,
		Purpose: store.EmailTokenRevert, TokenHash: hash, Email: old, CreatedAt: now, ExpiresAt: now.Add(revertTTL)}); err != nil {
		h.log.WarnContext(ctx, "store revert token", "error", err)
		return ""
	}
	return h.link(ctx, "/confirm-email?revert=1&token="+raw)
}

func (h *handlers) RevertEmailChange(ctx context.Context, req api.RevertEmailChangeRequestObject) (api.RevertEmailChangeResponseObject, error) {
	if !h.prof.allow("link-ip:"+reqFrom(ctx).meta.IP, 30*time.Second, 10) {
		return nil, errStatus(http.StatusTooManyRequests, "rate_limited", "Zu viele Versuche, bitte kurz warten")
	}
	uctx := store.Unscoped(ctx)
	now := time.Now().UTC()
	t, err := h.opts.Store.ConsumeEmailToken(uctx, auth.HashToken(strings.TrimSpace(req.Body.Token)), store.EmailTokenRevert, now)
	if isStoreNotFound(err) {
		h.audit(ctx, auditEntry{Action: "user.email.revert", ResourceType: "user", Outcome: outcomeFailure,
			Details: map[string]any{"reason": "invalid token"}})
		return nil, errInvalidLink
	}
	if err != nil {
		return nil, err
	}
	u, err := h.opts.Store.GetUser(uctx, t.UserID)
	if err != nil || u.AuthSource == store.AuthSourceExternal {
		return nil, errInvalidLink
	}
	details := map[string]any{}
	if u.PendingEmail != "" {
		details["dropped"] = u.PendingEmail
	}
	if !strings.EqualFold(u.Email, t.Email) {
		if inUse, err := h.opts.Store.EmailInUse(uctx, t.Email, u.ID); err != nil {
			return nil, err
		} else if inUse {
			return nil, errEmailTaken
		}
		details["from"] = u.Email
	}
	if err := h.opts.Store.SetUserEmail(uctx, u.ID, t.Email, &now, "", now); err != nil {
		if isStoreConflict(err) {
			return nil, errEmailTaken
		}
		return nil, err
	}
	_ = h.opts.Store.DeleteEmailTokens(uctx, u.ID, store.EmailTokenVerify)
	_ = h.opts.Store.DeleteEmailTokens(uctx, u.ID, store.EmailTokenRevert)
	if err := h.opts.Store.DeleteUserSessions(uctx, u.ID, ""); err != nil {
		return nil, err
	}
	details["email"], details["sessionsEnded"] = t.Email, true
	actx := context.WithValue(ctx, ctxPrincipal, &principal{User: u})
	h.audit(actx, auditEntry{Action: "user.email.revert", ResourceType: "user", ResourceID: u.ID, ResourceName: t.Email,
		Outcome: outcomeSuccess, TenantID: u.TenantID, Details: details})
	return api.RevertEmailChange200JSONResponse{Email: t.Email}, nil
}
