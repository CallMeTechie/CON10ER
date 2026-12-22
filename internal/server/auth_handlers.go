package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// errRateLimited answers checks of secrets within a session (current
// password, step-up second factor) that came too often.
var errRateLimited = errStatus(http.StatusTooManyRequests, "rate_limited", "Zu viele Versuche, bitte kurz warten")

// SessionCookie is the name of the session cookie.
const SessionCookie = "con10er_session"

// requestInfo stores the raw request, writer and client metadata in the context.
func (h *handlers) requestInfo(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secure := h.opts.CookieSecure == "true" || (h.opts.CookieSecure != "false" && isHTTPS(r, h.opts.TrustedProxies))
		ri := &reqInfo{w: w, r: r, secure: secure, meta: auth.ClientMeta{
			IP: clientIP(r, h.opts.TrustedProxies), UserAgent: r.UserAgent(),
		}}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxRequest, ri)))
	})
}

// authenticate resolves the API token or session cookie, if any. Handlers
// decide whether a principal is required. A request with an invalid bearer
// token is refused at once.
func (h *handlers) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.opts.Auth == nil {
			next.ServeHTTP(w, r)
			return
		}
		// Requests of the vendor's support arrive over the relay connection (Fernsupport, 0.6.0).
		if vl := vendorLinkFrom(r.Context()); vl != nil {
			h.serveVendor(w, r, next, vl)
			return
		}
		if authz := r.Header.Get("Authorization"); authz != "" {
			scheme, raw, _ := strings.Cut(authz, " ")
			if !strings.EqualFold(scheme, "Bearer") {
				writeError(w, r, http.StatusUnauthorized, "invalid_token", "Nur Bearer-Tokens werden unterstützt")
				return
			}
			u, tok, err := h.opts.Auth.AuthenticateToken(r.Context(), strings.TrimSpace(raw), reqFrom(r.Context()).meta.IP)
			if err != nil {
				if errors.Is(err, auth.ErrInvalidToken) {
					writeError(w, r, http.StatusUnauthorized, "invalid_token", "API-Token ungültig, abgelaufen oder widerrufen")
					return
				}
				h.log.ErrorContext(r.Context(), "token lookup failed", "error", err)
				writeError(w, r, http.StatusInternalServerError, "internal", "internal server error")
				return
			}
			if u.Kind == store.UserKindService && h.isAssistantAccount(r.Context(), u) {
				// The emergency stop of the token's tenant (0.6.0).
				tokTenant := tok.TenantID
				if tokTenant == "" {
					tokTenant = homeTenant(u)
				}
				if !h.assistantEnabled(store.WithTenant(r.Context(), tokTenant)) {
					writeError(w, r, http.StatusServiceUnavailable, "assistant_disabled", "Der KI-Assistent ist per Not-Aus abgeschaltet")
					return
				}
				// Assistant accounts change nothing directly over REST: every change is a plan
				// (POST /approvals) that a person approves; MCP tools create plans the same way.
				if !assistantRESTAllowed(r.Method, r.URL.Path) {
					writeError(w, r, http.StatusForbidden, "assistant_plan_required",
						"Assistent-Konten ändern nichts direkt: lege einen Plan an (POST /api/v1/approvals) oder nutze MCP")
					return
				}
			}
			h.serveAs(w, r, next, &principal{User: u, Token: &tok}, tok.Permissions)
			return
		}
		c, err := r.Cookie(SessionCookie)
		if err != nil || c.Value == "" {
			next.ServeHTTP(w, r)
			return
		}
		u, sess, err := h.opts.Auth.Authenticate(r.Context(), c.Value)
		if err != nil {
			if !errors.Is(err, auth.ErrNoSession) {
				h.log.ErrorContext(r.Context(), "session lookup failed", "error", err)
				writeError(w, r, http.StatusInternalServerError, "internal", "internal server error")
				return
			}
			h.clearCookie(w, reqFrom(r.Context()).secure)
			next.ServeHTTP(w, r)
			return
		}
		h.serveSession(w, r, next, u, sess)
	})
}

// serveAs computes the grants of p in its active tenant (M35) and
// continues with p as principal. The active tenant comes from the session
// (platform administrators switch it, "" is their platform view) or is the
// tenant an API token is bound to. The request context is scoped to that
// tenant, so the store only returns its rows.
func (h *handlers) serveAs(w http.ResponseWriter, r *http.Request, next http.Handler, p *principal, restrict []string) {
	want := p.Session.TenantID
	if p.Token != nil {
		want = p.Token.TenantID
	}
	g, err := h.opts.Auth.GrantsIn(r.Context(), p.User, restrict, want)
	if err == nil && p.Token != nil && h.isAssistantAccount(r.Context(), p.User) {
		g, err = h.limitAssistant(r.Context(), g)
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "permission lookup failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal", "internal server error")
		return
	}
	p.Grants = g
	if t := g.Tenant(); t != "" && !g.PlatformAdmin() {
		tn, err := h.opts.Store.GetTenant(r.Context(), t)
		if err == nil && tn.Status == store.TenantSuspended {
			writeError(w, r, http.StatusForbidden, "tenant_suspended", "Dieser Mandant ist gesperrt. Wende dich an den Betreiber.")
			return
		}
	}
	ctx := store.WithTenant(context.WithValue(r.Context(), ctxPrincipal, p), g.Tenant())
	next.ServeHTTP(w, r.WithContext(ctx))
}

func (h *handlers) setCookie(ri *reqInfo, token string) {
	if ri.w == nil {
		return
	}
	// Secure follows CON10ER_COOKIE_SECURE: plain-HTTP installations must still work.
	http.SetCookie(ri.w, &http.Cookie{ //nolint:gosec // G124: Secure is configurable, HttpOnly and SameSite are set

		Name: SessionCookie, Value: token, Path: "/", HttpOnly: true, Secure: ri.secure,
		SameSite: http.SameSiteLaxMode, MaxAge: int(h.opts.Auth.IdleTimeout() / time.Second),
	})
}

func (h *handlers) clearCookie(w http.ResponseWriter, secure bool) {
	if w == nil {
		return
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: see setCookie
		Name: SessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: secure,
		SameSite: http.SameSiteLaxMode, MaxAge: -1})
}

func toAPIUser(u store.User) api.User {
	out := api.User{
		Id: u.ID, Username: u.Username, DisplayName: u.DisplayName, Role: u.Role, Kind: api.UserKind(u.Kind),
		Disabled: u.Disabled, LastLoginAt: u.LastLoginAt, CreatedAt: u.CreatedAt, AuthSource: api.AuthSourceLocal,
		TenantId: nonEmpty(u.TenantID), CanApprove: ptr(u.CanApprove),
		Email: nonEmpty(u.Email), PendingEmail: nonEmpty(u.PendingEmail), Locale: nonEmpty(u.Locale), Timezone: nonEmpty(u.Timezone),
		AvatarAt: u.AvatarAt, LoginName: nonEmpty(u.LoginName()), PasswordChangeRequired: ptr(u.PasswordChangeRequired),
		PasswordSet: ptr(u.PasswordHash != "" && u.AuthSource != store.AuthSourceExternal),
	}
	if u.Email != "" {
		out.EmailVerified = ptr(u.EmailVerified())
	}
	if u.AuthSource == store.AuthSourceExternal {
		out.AuthSource = api.AuthSourceExternal
	}
	return out
}

// randomCookieValue returns a random value for short-lived cookies.
func randomCookieValue() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (h *handlers) GetAuthStatus(ctx context.Context, _ api.GetAuthStatusRequestObject) (api.GetAuthStatusResponseObject, error) {
	required, err := h.opts.Auth.SetupRequired(ctx)
	if err != nil {
		return nil, err
	}
	_, signedIn := principalFrom(ctx)
	return api.GetAuthStatus200JSONResponse{SetupRequired: required, Authenticated: signedIn,
		PasswordReset: ptr(!required && h.mailAvailable(ctx)), CompanyLogin: ptr(!required && h.opts.Cloud.Enabled)}, nil
}

func (h *handlers) Setup(ctx context.Context, req api.SetupRequestObject) (api.SetupResponseObject, error) {
	ri := reqFrom(ctx)
	b := req.Body
	email, err := normalizeEmail(deref(b.Email))
	if err != nil {
		return nil, err
	}
	if email == "" && strings.TrimSpace(deref(b.Username)) == "" {
		return nil, badRequest("Bitte gib deine E-Mail-Adresse an: damit meldest du dich an")
	}
	u, token, err := h.opts.Auth.SetupAccount(ctx, b.SetupToken, auth.NewAccount{Email: email, Username: deref(b.Username),
		DisplayName: deref(b.DisplayName), Password: b.Password}, ri.meta)
	switch {
	case errors.Is(err, auth.ErrSetupDone):
		return nil, errStatus(http.StatusConflict, "setup_done", err.Error())
	case errors.Is(err, auth.ErrBadSetupToken):
		h.audit(ctx, auditEntry{Action: "auth.setup", Outcome: outcomeDenied, Details: map[string]any{"reason": "bad setup token"}})
		return nil, errStatus(http.StatusForbidden, "bad_setup_token", err.Error())
	case err != nil:
		if msg, ok := validationMessage(err); ok {
			return nil, badRequest(msg)
		}
		return nil, err
	}
	ctx = context.WithValue(ctx, ctxPrincipal, &principal{User: u})
	h.audit(ctx, auditEntry{Action: "auth.setup", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(), Outcome: outcomeSuccess})
	h.setCookie(ri, token)
	return api.Setup201JSONResponse(toAPIUser(u)), nil
}

func (h *handlers) Login(ctx context.Context, req api.LoginRequestObject) (api.LoginResponseObject, error) {
	ri := reqFrom(ctx)
	login := loginIdent(*req.Body)
	res, err := h.opts.Auth.Login(ctx, login, req.Body.Password, ri.meta)
	// Audit and lockout events name the normalised login (lower case).
	if err := h.loginError(ctx, err, truncate(strings.ToLower(login), 64)); err != nil {
		return nil, err
	}
	u := res.User
	if err := h.refuseSuspendedLogin(ctx, u); err != nil {
		return nil, err
	}
	if res.PendingToken != "" {
		h.setPendingCookie(ri, res.PendingToken)
		methods := make([]api.SecondFactorMethod, 0, len(res.Methods))
		for _, m := range res.Methods {
			methods = append(methods, api.SecondFactorMethod(m))
		}
		return api.Login202JSONResponse{MfaRequired: true, Methods: methods}, nil
	}
	h.signedIn(ctx, u, res.SessionToken, "password")
	return api.Login200JSONResponse(toAPIUser(u)), nil
}

// refuseSuspendedLogin ends the session just created for a person of a
// suspended cloud tenant and refuses the sign-in.
func (h *handlers) refuseSuspendedLogin(ctx context.Context, u store.User) error {
	err := h.cloudLoginRefused(ctx, u)
	if err == nil {
		return nil
	}
	_ = h.opts.Store.DeleteUserSessions(store.Unscoped(ctx), u.ID, "")
	h.audit(ctx, auditEntry{Action: "auth.login", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeDenied, TenantID: u.TenantID, Details: map[string]any{"reason": "tenant suspended"}})
	return err
}

// loginError maps sign-in errors to responses and audits failures.
func (h *handlers) loginError(ctx context.Context, err error, name string) error {
	var locked *auth.LockedError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, auth.ErrInvalidCredentials):
		h.audit(ctx, auditEntry{Action: "auth.login", ResourceType: "user", ResourceName: name,
			Outcome: outcomeFailure, Details: map[string]any{"reason": "invalid credentials"}})
		// The same text whether or not the address exists.
		return errStatus(http.StatusUnauthorized, "invalid_credentials", "E-Mail-Adresse oder Passwort ist falsch")
	case errors.As(err, &locked):
		h.audit(ctx, auditEntry{Action: "auth.login", ResourceType: "user", ResourceName: name,
			Outcome: outcomeDenied, Details: map[string]any{"reason": "account locked"}})
		h.lockoutEvent(ctx, name, locked.Until)
		return errStatus(http.StatusTooManyRequests, "account_locked", "Konto vorübergehend gesperrt, bitte später erneut versuchen")
	case errors.Is(err, auth.ErrRateLimited):
		return errStatus(http.StatusTooManyRequests, "rate_limited", "Zu viele Anmeldeversuche, bitte kurz warten")
	case errors.Is(err, auth.ErrChallengeMissing):
		return errStatus(http.StatusUnauthorized, "mfa_expired", "Die Anmeldung ist abgelaufen, bitte erneut mit Passwort anmelden")
	case errors.Is(err, auth.ErrInvalidSecondFactor):
		h.audit(ctx, auditEntry{Action: "auth.login", ResourceType: "user", ResourceName: name,
			Outcome: outcomeFailure, Details: map[string]any{"reason": "invalid second factor"}})
		return errStatus(http.StatusUnauthorized, "invalid_second_factor", "Der zweite Faktor ist ungültig")
	case errors.Is(err, auth.ErrWebAuthnFailed):
		h.audit(ctx, auditEntry{Action: "auth.login", ResourceType: "user", ResourceName: name,
			Outcome: outcomeFailure, Details: map[string]any{"reason": "passkey rejected"}})
		return errStatus(http.StatusUnauthorized, "webauthn_failed", "Der Passkey wurde nicht akzeptiert")
	}
	return err
}

// signedIn audits a successful sign-in and sets the session cookie.
func (h *handlers) signedIn(ctx context.Context, u store.User, token, method string) {
	ri := reqFrom(ctx)
	ctx = context.WithValue(ctx, ctxPrincipal, &principal{User: u})
	h.audit(ctx, auditEntry{Action: "auth.login", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeSuccess, Details: map[string]any{"method": method}})
	h.clearPendingCookie(ri)
	h.setCookie(ri, token)
	h.checkDevice(ctx, u)
}

func (h *handlers) Logout(ctx context.Context, _ api.LogoutRequestObject) (api.LogoutResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	owner := p.User
	if p.View != nil {
		// Signing out in a borrowed view ends the view and the operator's own session.
		owner = p.View.Operator
		h.finishView(ctx, p.View.S, &owner, "signed_out")
		ctx = store.WithTenant(context.WithValue(ctx, ctxPrincipal, &principal{User: owner, Session: p.Session}), "")
	}
	if err := h.opts.Store.DeleteSession(ctx, owner.ID, p.Session.ID); err != nil && !isStoreNotFound(err) {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "auth.logout", ResourceType: "user", ResourceID: owner.ID, ResourceName: owner.LoginName(), Outcome: outcomeSuccess})
	ri := reqFrom(ctx)
	h.clearCookie(ri.w, ri.secure)
	return api.Logout204Response{}, nil
}

func (h *handlers) GetMe(ctx context.Context, _ api.GetMeRequestObject) (api.GetMeResponseObject, error) {
	p, err := requireAccount(ctx)
	if err != nil {
		return nil, err
	}
	me := api.Me{User: h.withLoginInfo(ctx, toAPIUser(p.User), p.User), Permissions: p.Grants.Global(), AuthMethod: ptr(api.MeAuthMethodSession)}
	if p.Token != nil {
		me.AuthMethod = ptr(api.MeAuthMethodToken)
	}
	if envs := p.Grants.Environments(); len(envs) > 0 {
		me.EnvironmentPermissions = &envs
	}
	// The vendor's support (Fernsupport) has no account on this server.
	if p.User.Kind == store.UserKindUser && (p.View == nil || p.View.S.Kind != store.ViewAsVendor) {
		has, err := h.opts.Auth.HasSecondFactor(ctx, p.User)
		if err != nil {
			return nil, err
		}
		me.Mfa = &api.MeMfa{Enabled: has, Required: p.Grants.RequireMFA, SetupRequired: p.Grants.MFASetupRequired,
			VerifiedAt: p.Session.MFAAt}
	}
	me.Tenant = h.meTenant(ctx, p)
	if p.View != nil {
		v := h.toAPIView(ctx, p.View.S)
		me.View = &v
	}
	return api.GetMe200JSONResponse(me), nil
}

func (h *handlers) ChangeOwnPassword(ctx context.Context, req api.ChangeOwnPasswordRequestObject) (api.ChangeOwnPasswordResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	err = h.opts.Auth.ChangePassword(ctx, p.User, p.Session.ID, req.Body.CurrentPassword, req.Body.NewPassword)
	switch {
	case errors.Is(err, auth.ErrRateLimited):
		return nil, errRateLimited
	case errors.Is(err, auth.ErrInvalidCredentials):
		h.audit(ctx, auditEntry{Action: "user.password.change", ResourceType: "user", ResourceID: p.User.ID, ResourceName: p.User.LoginName(), Outcome: outcomeFailure})
		return nil, errStatus(http.StatusBadRequest, "invalid_password", "Das aktuelle Passwort ist falsch")
	case err != nil:
		if msg, ok := validationMessage(err); ok {
			return nil, badRequest(msg)
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "user.password.change", ResourceType: "user", ResourceID: p.User.ID, ResourceName: p.User.LoginName(), Outcome: outcomeSuccess})
	return api.ChangeOwnPassword204Response{}, nil
}

func (h *handlers) ListOwnSessions(ctx context.Context, _ api.ListOwnSessionsRequestObject) (api.ListOwnSessionsResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListUserSessions(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	out := make(api.ListOwnSessions200JSONResponse, 0, len(list))
	for _, s := range list {
		out = append(out, api.Session{
			Id: s.ID, CreatedAt: s.CreatedAt, LastSeenAt: s.LastSeenAt, ExpiresAt: s.ExpiresAt,
			Ip: ptr(s.IP), UserAgent: ptr(s.UserAgent), Current: s.ID == p.Session.ID,
		})
	}
	return out, nil
}

func (h *handlers) RevokeOwnSession(ctx context.Context, req api.RevokeOwnSessionRequestObject) (api.RevokeOwnSessionResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteSession(ctx, p.User.ID, req.SessionId); err != nil {
		if isStoreNotFound(err) {
			return nil, errNotFound
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "auth.session.revoke", ResourceType: "session", ResourceID: req.SessionId, Outcome: outcomeSuccess})
	return api.RevokeOwnSession204Response{}, nil
}

// validationMessage returns a user-facing message for input validation errors.
func validationMessage(err error) (string, bool) {
	switch {
	case errors.Is(err, auth.ErrWeakPassword):
		return "Das Passwort muss mindestens 12 Zeichen lang sein", true
	case errors.Is(err, auth.ErrInvalidUsername):
		return "Der Benutzername darf 1–64 Zeichen haben: Buchstaben, Ziffern, Punkt, Bindestrich, Unterstrich oder @", true
	case errors.Is(err, auth.ErrEmailRequired):
		return "Bitte gib eine E-Mail-Adresse an: sie ist der Anmeldename", true
	case errors.Is(err, store.ErrConflict):
		return "Dieser Benutzername ist bereits vergeben", true
	}
	var pe *auth.PolicyError
	if errors.As(err, &pe) {
		return pe.Error(), true
	}
	return "", false
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// loginIdent returns the login name of a sign-in request: the e-mail
// address, or the old field username of earlier clients.
func loginIdent(b api.LoginRequest) string {
	if e := strings.TrimSpace(deref(b.Email)); e != "" {
		return e
	}
	return strings.TrimSpace(deref(b.Username))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// assistantRESTAllowed reports whether an assistant account may send this REST
// request: reads, and creating or withdrawing its own plans.
func assistantRESTAllowed(method, path string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	if !strings.HasPrefix(path, "/api/") {
		return true // /mcp and other non-REST endpoints have their own rules
	}
	if method == http.MethodPost && path == "/api/v1/approvals" {
		return true
	}
	// Live DNS checks only read (M28).
	if method == http.MethodPost && (path == "/api/v1/dns/lookups" ||
		strings.HasPrefix(path, "/api/v1/dns/zones/") && strings.HasSuffix(path, "/checks") && strings.Count(path, "/") == 6) {
		return true
	}
	// Domains of a stack: the handler only accepts "apply": "plan" from assistant accounts.
	if method == http.MethodPost && strings.HasPrefix(path, "/api/v1/stacks/") && strings.HasSuffix(path, "/domains") &&
		strings.Count(path, "/") == 5 {
		return true
	}
	if method == http.MethodPost && strings.HasPrefix(path, "/api/v1/approvals/") && strings.HasSuffix(path, "/cancel") &&
		strings.Count(path, "/") == 5 {
		return true
	}
	return false
}
