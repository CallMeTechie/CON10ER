package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/groupsync"
	"github.com/callmetechie/con10er/internal/ldapauth"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/oidc"
	"github.com/callmetechie/con10er/internal/store"
)

// OIDCCookie binds an OIDC sign-in to the browser that started it.
const OIDCCookie = "con10er_oidc"

// oidcStateTTL is how long an OIDC sign-in may take at the provider.
const oidcStateTTL = 10 * time.Minute

const challengeOIDC = "oidc"

// externalIdentity is an account as reported by a provider.
type externalIdentity struct {
	externalID string
	username   string
	email      string
	// emailVerified: the provider vouches for the address (OIDC
	// email_verified; directories always).
	emailVerified bool
	name          string
	groups        []string
}

func ldapIdentity(id *ldapauth.Identity) *externalIdentity {
	return &externalIdentity{externalID: id.DN, username: id.Username, email: id.Email, emailVerified: true, name: id.Name,
		groups: id.Groups}
}

func oidcIdentity(id *oidc.Identity) *externalIdentity {
	return &externalIdentity{externalID: id.Issuer + "|" + id.Subject, username: id.Username, email: id.Email,
		emailVerified: id.EmailVerified, name: id.Name, groups: id.Groups}
}

// loginFailure is a sign-in error with a code for the login page.
type loginFailure struct {
	code   string
	status int
	msg    string
}

func (e *loginFailure) Error() string { return e.msg }

var (
	errNotLinked = &loginFailure{"not_linked", http.StatusForbidden,
		"Für dieses Konto gibt es keinen Zugang. Bitte wende dich an einen Administrator."}
	errUsernameTaken = &loginFailure{"username_taken", http.StatusConflict,
		"Der Benutzername ist bereits an ein lokales Konto vergeben; ein Administrator muss die Konten verknüpfen."}
	errUsernameInvalid = &loginFailure{"username_taken", http.StatusConflict,
		"Der vom Anbieter gemeldete Benutzername ist hier nicht zulässig."}
	errAccountDisabled = &loginFailure{"account_disabled", http.StatusForbidden, "Das Konto ist deaktiviert."}
	// errLicenseSSO: without the licence value sso only administrators may
	// still sign in through OIDC or LDAP (to fix the licence).
	errLicenseSSO = &loginFailure{"license_required", http.StatusForbidden,
		"Die Anmeldung über OIDC und LDAP braucht eine Pro-Lizenz. Melde dich mit deinem lokalen Konto an oder wende dich an einen Administrator."}
	// CON10ER Cloud: the plan or the state of the person's tenant refuses the sign-in.
	errSSOPlanFeature = &loginFailure{"plan_feature", http.StatusForbidden,
		"Die Anmeldung über OIDC und LDAP gehört nicht zum Plan dieses Arbeitsbereichs. Melde dich mit E-Mail-Adresse und Passwort an."}
	errSSOPlanLimit = &loginFailure{"plan_limit", http.StatusForbidden,
		"Alle Benutzer des Plans sind belegt. Ein Administrator muss zuerst den Plan wechseln oder ein Konto entfernen."}
	errSSOSuspended   = &loginFailure{"tenant_suspended", http.StatusForbidden, errSuspended.Error()}
	errIDPUnavailable = &loginFailure{"idp_unavailable", http.StatusServiceUnavailable,
		"Der Anmeldeanbieter ist nicht erreichbar oder falsch eingerichtet."}
)

// desiredSync resolves the bindings and local groups a set of external
// groups maps to, skipping environments and groups that no longer exist.
func (h *handlers) desiredSync(ctx context.Context, providerID string, groups []string) (groupsync.Desired, error) {
	list, err := h.opts.Store.ListGroupMappings(ctx, providerID)
	if err != nil {
		return groupsync.Desired{}, err
	}
	maps := make([]groupsync.Mapping, 0, len(list))
	for _, m := range list {
		maps = append(maps, groupsync.Mapping{ExternalGroup: m.ExternalGroup, IgnoreCase: m.IgnoreCase, Role: m.Role,
			EnvironmentID: m.EnvironmentID, LocalGroup: m.LocalGroup})
	}
	bindings, localGroups := groupsync.Resolve(groups, maps)
	names, err := h.loadBindingNames(ctx)
	if err != nil {
		return groupsync.Desired{}, err
	}
	roles, err := h.opts.Store.ListRoles(ctx)
	if err != nil {
		return groupsync.Desired{}, err
	}
	var d groupsync.Desired
	for _, b := range bindings {
		if b.EnvironmentID != "" && names.envs[b.EnvironmentID] == "" {
			continue
		}
		if !slices.ContainsFunc(roles, func(r store.RoleDef) bool { return r.Name == b.Role }) {
			continue
		}
		d.Bindings = append(d.Bindings, b)
	}
	for _, g := range localGroups {
		if names.groups[g] != "" {
			d.Groups = append(d.Groups, g)
		}
	}
	return d, nil
}

// syncGroups applies the group mappings of a provider to a user. Only
// assignments created by this provider's sync are removed.
func (h *handlers) syncGroups(ctx context.Context, p store.IdentityProvider, u store.User, groups []string) error {
	desired, err := h.desiredSync(ctx, p.ID, groups)
	if err != nil {
		return err
	}
	bs, err := h.opts.Store.ListBindings(ctx, store.BindingFilter{SubjectType: store.SubjectUser, SubjectID: u.ID})
	if err != nil {
		return err
	}
	mem, err := h.opts.Store.UserMemberships(ctx, u.ID)
	if err != nil {
		return err
	}
	var cur groupsync.Current
	for _, b := range bs {
		cur.Bindings = append(cur.Bindings, groupsync.SourcedBinding{Binding: groupsync.Binding{Role: b.Role, EnvironmentID: b.EnvironmentID},
			Source: b.Source})
	}
	for _, m := range mem {
		cur.Groups = append(cur.Groups, groupsync.SourcedGroup{Group: m.GroupID, Source: m.Source})
	}
	source := groupsync.ExternalSource(p.ID)
	ch := groupsync.Diff(cur, desired, source)
	if ch.Empty() {
		return nil
	}
	now := time.Now().UTC()
	sc := store.SyncChanges{Source: source, AddGroups: ch.AddGroups, RemoveGroups: ch.RemoveGroups, At: now}
	for _, b := range ch.AddBindings {
		sc.AddBindings = append(sc.AddBindings, store.RoleBinding{ID: uuid.NewString(), Role: b.Role, EnvironmentID: b.EnvironmentID,
			CreatedAt: now, CreatedBy: "idp:" + p.Name})
	}
	for _, b := range ch.RemoveBindings {
		sc.RemoveBindings = append(sc.RemoveBindings, store.RoleBinding{Role: b.Role, EnvironmentID: b.EnvironmentID})
	}
	if err := h.opts.Store.ApplySync(ctx, u.ID, sc); err != nil {
		return err
	}
	names, _ := h.loadBindingNames(ctx)
	groupNames := func(ids []string) []string {
		out := []string{}
		for _, id := range ids {
			out = append(out, names.groups[id])
		}
		return out
	}
	h.audit(ctx, auditEntry{Action: "groupsync.apply", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeSuccess, Details: map[string]any{
			"providerId": p.ID, "provider": p.Name,
			"addBindings": ch.AddBindings, "removeBindings": ch.RemoveBindings,
			"addGroups": groupNames(ch.AddGroups), "removeGroups": groupNames(ch.RemoveGroups),
		}})
	return nil
}

// resolveExternalUser finds the account linked to ext or creates it (JIT),
// refreshes the link and applies the group mappings. Accounts are linked by
// provider and external ID only, never by username or e-mail address.
func (h *handlers) resolveExternalUser(ctx context.Context, p store.IdentityProvider, ext *externalIdentity) (store.User, error) {
	if p.TenantID != "" {
		return h.resolveTenantUser(ctx, p, ext)
	}
	now := time.Now().UTC()
	link, err := h.opts.Store.GetIdentityByExternal(ctx, p.ID, ext.externalID)
	var u store.User
	switch {
	case err == nil:
		u, err = h.opts.Store.GetUser(ctx, link.UserID)
		if err != nil {
			return u, err
		}
		if !h.ssoLoginAllowed(u.Role) {
			return u, errLicenseSSO
		}
		if err := h.cloudSSOAllowed(ctx, u); err != nil {
			return u, err
		}
		if err := h.opts.Store.TouchIdentity(ctx, link.ID, truncate(ext.username, 256), truncate(ext.email, 256), now); err != nil {
			return u, err
		}
	case isStoreNotFound(err):
		if !p.JITProvisioning || p.DefaultRole == "" {
			return u, errNotLinked
		}
		if !h.ssoLoginAllowed(p.DefaultRole) {
			return u, errLicenseSSO
		}
		if !auth.ValidUsername(ext.username) {
			return u, errUsernameInvalid
		}
		if _, err := h.opts.Store.GetUserByUsername(ctx, ext.username); err == nil {
			return u, errUsernameTaken
		} else if !isStoreNotFound(err) {
			return u, err
		}
		if _, err := h.opts.Store.GetRole(ctx, p.DefaultRole); err != nil {
			return u, err
		}
		// A new account counts like an invited one (CON10ER Cloud).
		tenant := tenantOfCtx(ctx)
		if err := h.cloudSSOAllowed(ctx, store.User{TenantID: tenant}); err != nil {
			return u, err
		}
		defer h.cloudHoldLimits(ctx, tenant)()
		if err := h.cloudCheckUsers(ctx, tenant); err != nil {
			var he *httpError
			if errors.As(err, &he) {
				return u, errSSOPlanLimit
			}
			return u, err
		}
		display := strings.TrimSpace(ext.name)
		if display == "" {
			display = ext.username
		}
		u = store.User{ID: uuid.NewString(), Username: ext.username, DisplayName: truncate(display, 128), Role: p.DefaultRole,
			Kind: store.UserKindUser, AuthSource: store.AuthSourceExternal, CreatedAt: now, UpdatedAt: now}
		i := store.UserIdentity{ID: uuid.NewString(), UserID: u.ID, ProviderID: p.ID, ExternalID: ext.externalID,
			Username: truncate(ext.username, 256), Email: truncate(ext.email, 256), CreatedAt: now, LastLoginAt: &now}
		if err := h.opts.Store.CreateExternalUser(ctx, u, i); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return u, errUsernameTaken
			}
			return u, err
		}
		h.audit(ctx, auditEntry{Action: "user.create", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
			Outcome: outcomeSuccess, Details: map[string]any{"role": u.Role, "source": "jit", "providerId": p.ID, "provider": p.Name,
				"externalId": ext.externalID}})
	default:
		return u, err
	}
	if u.Disabled || u.Kind != store.UserKindUser {
		return u, errAccountDisabled
	}
	if err := h.syncGroups(ctx, p, u, ext.groups); err != nil {
		return u, err
	}
	return h.syncExternalEmail(ctx, u, ext.email, ext.emailVerified), nil
}

// ssoLoginAllowed reports whether an account with the global role may sign
// in through OIDC or LDAP: always with the licence value sso, else only
// administrators, so nobody is locked out of fixing the licence.
func (h *handlers) ssoLoginAllowed(role string) bool {
	return h.licenseLimits().Has(license.SSO) || role == auth.RoleAdministrator
}

// cloudSSOAllowed refuses people of cloud tenants the sign-in through OIDC
// or LDAP when the plan does not include it or the tenant is suspended.
func (h *handlers) cloudSSOAllowed(ctx context.Context, u store.User) error {
	if err := h.cloudLoginRefused(ctx, u); err != nil {
		return errSSOSuspended
	}
	if c, ok := h.cloudOf(ctx, u.TenantID); ok && !cloudFeatures(c.Plan).Sso {
		return errSSOPlanFeature
	}
	return nil
}

// externalLoginFailed audits a failed external sign-in.
func (h *handlers) externalLoginFailed(ctx context.Context, p store.IdentityProvider, name, reason string) {
	h.externalRefused(ctx, p, name, "", reason)
}

// externalRefused is externalLoginFailed for a person the provider knows.
// Administrators of a tenant need the external ID to link the account.
func (h *handlers) externalRefused(ctx context.Context, p store.IdentityProvider, name, externalID, reason string) {
	d := map[string]any{"method": p.Kind, "providerId": p.ID, "provider": p.Name, "reason": reason}
	if p.TenantID != "" && externalID != "" {
		d["externalId"] = truncate(externalID, 1024)
	}
	h.audit(ctx, auditEntry{Action: "auth.login", ResourceType: "user", ResourceName: truncate(name, 64), TenantID: p.TenantID,
		Outcome: outcomeFailure, Details: d})
}

// externalSignedIn audits a successful external sign-in and sets the
// session cookie.
func (h *handlers) externalSignedIn(ctx context.Context, p store.IdentityProvider, u store.User, token string) {
	ri := reqFrom(ctx)
	actx := context.WithValue(ctx, ctxPrincipal, &principal{User: u})
	h.audit(actx, auditEntry{Action: "auth.login", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeSuccess, Details: map[string]any{"method": p.Kind, "providerId": p.ID, "provider": p.Name}})
	h.clearPendingCookie(ri)
	h.setCookie(ri, token)
	h.checkDevice(ctx, u)
}

func methodsOf(ms []string) []api.SecondFactorMethod {
	out := make([]api.SecondFactorMethod, 0, len(ms))
	for _, m := range ms {
		out = append(out, api.SecondFactorMethod(m))
	}
	return out
}

func (h *handlers) GetPendingLogin(ctx context.Context, _ api.GetPendingLoginRequestObject) (api.GetPendingLoginResponseObject, error) {
	ms, err := h.opts.Auth.PendingMethods(ctx, pendingToken(ctx))
	if err := h.loginError(ctx, err, ""); err != nil {
		return nil, err
	}
	return api.GetPendingLogin200JSONResponse{MfaRequired: true, Methods: methodsOf(ms)}, nil
}

func (h *handlers) LdapLogin(ctx context.Context, req api.LdapLoginRequestObject) (api.LdapLoginResponseObject, error) {
	ri := reqFrom(ctx)
	p, err := h.opts.Store.GetIdentityProvider(ctx, req.ProviderId)
	if isStoreNotFound(err) || (err == nil && (!p.Enabled || p.Kind != store.IDPKindLDAP)) {
		return nil, errIDPNotFound
	}
	if err != nil {
		return nil, err
	}
	if !h.opts.Auth.AllowLogin(ri.meta.IP) {
		return nil, h.loginError(ctx, auth.ErrRateLimited, "")
	}
	username := loginIdent(*req.Body)
	// The lockout belongs to the linked local account; it is checked before
	// the directory is asked, so a locked account cannot be probed.
	var linked *store.User
	if l, err := h.opts.Store.GetIdentityByUsername(ctx, p.ID, username); err == nil {
		if u, err := h.opts.Store.GetUser(ctx, l.UserID); err == nil {
			linked = &u
			if err := h.opts.Auth.CheckLocked(u); err != nil {
				return nil, h.loginError(ctx, err, truncate(username, 64))
			}
		}
	}
	a, err := h.ldapAuthenticator(p)
	if err != nil {
		h.log.ErrorContext(ctx, "ldap provider misconfigured", "provider", p.Name, "error", err)
		h.externalLoginFailed(ctx, p, username, "provider misconfigured")
		return nil, errStatus(errIDPUnavailable.status, errIDPUnavailable.code, errIDPUnavailable.msg)
	}
	lctx, cancel := context.WithTimeout(ctx, 2*idpTimeout)
	defer cancel()
	id, err := a.Authenticate(lctx, username, req.Body.Password)
	switch {
	case errors.Is(err, ldapauth.ErrInvalidCredentials) || errors.Is(err, ldapauth.ErrUserNotFound):
		if linked != nil {
			if err := h.opts.Auth.RecordFailure(ctx, linked); err != nil {
				return nil, err
			}
			if lerr := h.opts.Auth.CheckLocked(*linked); lerr != nil {
				var locked *auth.LockedError
				if errors.As(lerr, &locked) {
					h.lockoutEvent(ctx, linked.Username, locked.Until)
				}
			}
		}
		h.externalLoginFailed(ctx, p, username, "invalid credentials")
		return nil, errStatus(http.StatusUnauthorized, "invalid_credentials", "Benutzername oder Passwort ist falsch")
	case err != nil:
		h.log.WarnContext(ctx, "ldap sign-in failed", "provider", p.Name, "error", err)
		h.externalLoginFailed(ctx, p, username, "directory error")
		return nil, errStatus(errIDPUnavailable.status, errIDPUnavailable.code, errIDPUnavailable.msg)
	}
	u, err := h.resolveExternalUser(ctx, p, ldapIdentity(id))
	if err != nil {
		var lf *loginFailure
		if errors.As(err, &lf) {
			h.externalLoginFailed(ctx, p, username, lf.code)
			return nil, errStatus(lf.status, lf.code, lf.msg)
		}
		return nil, err
	}
	if err := h.opts.Auth.CheckLocked(u); err != nil {
		return nil, h.loginError(ctx, err, u.Username)
	}
	res, err := h.opts.Auth.FinishPrimary(ctx, u, ri.meta)
	if err != nil {
		return nil, err
	}
	if res.PendingToken != "" {
		h.setPendingCookie(ri, res.PendingToken)
		return api.LdapLogin202JSONResponse{MfaRequired: true, Methods: methodsOf(res.Methods)}, nil
	}
	h.externalSignedIn(ctx, p, res.User, res.SessionToken)
	return api.LdapLogin200JSONResponse(toAPIUser(res.User)), nil
}

// OIDC browser flow.

// oidcStateData is kept server-side between start and callback.
type oidcStateData struct {
	ProviderID string `json:"p"`
	Nonce      string `json:"n"`
	Verifier   string `json:"v"`
	Binding    string `json:"b"` // hash of the OIDCCookie value
	Next       string `json:"x"`
	// TenantID is the tenant of the provider ("" for one of the server).
	TenantID string `json:"t,omitempty"`
}

// safeNext accepts only local absolute paths as redirect target.
func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") ||
		strings.ContainsAny(next, "\\\r\n\t") || len(next) > 1024 {
		return "/"
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	return next
}

func loginRedirect(w http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(w, r, "/login?error="+url.QueryEscape(code), http.StatusSeeOther)
}

func (h *handlers) setOIDCCookie(ri *reqInfo, value string, maxAge int) {
	http.SetCookie(ri.w, &http.Cookie{ //nolint:gosec // G124: Secure follows CON10ER_COOKIE_SECURE as for the session cookie
		Name: cookieName(OIDCCookie, ri.secure), Value: value, Path: cookiePath("/api/v1/auth/oidc/", ri.secure), HttpOnly: true, Secure: ri.secure,
		// Lax: the cookie must accompany the top-level redirect back from the provider.
		SameSite: http.SameSiteLaxMode, MaxAge: maxAge,
	})
}

func (h *handlers) oidcStart(w http.ResponseWriter, r *http.Request) {
	p, ctx, err := h.loginProvider(r.Context(), chi.URLParam(r, "providerId"))
	if err != nil {
		if !isStoreNotFound(err) {
			h.log.ErrorContext(ctx, "load identity provider", "error", err)
		}
		loginRedirect(w, r, "idp_unavailable")
		return
	}
	if p.TenantID != "" && !h.opts.Auth.AllowLogin("sso:"+reqFrom(ctx).meta.IP) {
		loginRedirect(w, r, "rate_limited")
		return
	}
	h.startOIDC(w, r.WithContext(ctx), p, "idp_unavailable")
}

// loginProvider returns an enabled OIDC provider for a sign-in and the
// context to work in: for the provider of a tenant exactly that tenant.
// Providers of tenants that may not use them count as not found.
func (h *handlers) loginProvider(ctx context.Context, id string) (store.IdentityProvider, context.Context, error) {
	p, err := h.opts.Store.GetAnyIdentityProvider(ctx, id)
	if err != nil {
		return p, ctx, err
	}
	if !p.Enabled || p.Kind != store.IDPKindOIDC {
		return p, ctx, store.ErrNotFound
	}
	if p.TenantID == "" {
		return p, ctx, nil
	}
	if !h.tenantSSOReady(ctx, p.TenantID) {
		return p, ctx, store.ErrNotFound
	}
	return p, store.WithTenant(ctx, p.TenantID), nil
}

// startOIDC sends the browser to the provider; unavailable is the code for
// the login page when the provider cannot be reached.
func (h *handlers) startOIDC(w http.ResponseWriter, r *http.Request, p store.IdentityProvider, unavailable string) {
	ctx := r.Context()
	ri := reqFrom(ctx)
	ri.w = w
	prov, err := h.oidcProvider(ctx, p)
	if err != nil {
		h.log.WarnContext(ctx, "oidc discovery failed", "provider", p.Name, "error", err)
		h.externalLoginFailed(ctx, p, "", "discovery failed")
		loginRedirect(w, r, unavailable)
		return
	}
	st, err := oidc.NewState()
	if err != nil {
		loginRedirect(w, r, startFailed(unavailable))
		return
	}
	bind := randomCookieValue()
	data, _ := json.Marshal(oidcStateData{ProviderID: p.ID, TenantID: p.TenantID, Nonce: st.Nonce, Verifier: st.Verifier, Binding: auth.HashToken(bind),
		Next: safeNext(r.URL.Query().Get("next"))})
	if err := h.opts.Store.PutChallenge(ctx, store.Challenge{ID: auth.HashToken(st.State), Kind: challengeOIDC,
		Data: string(data), ExpiresAt: time.Now().UTC().Add(oidcStateTTL)}); err != nil {
		h.log.ErrorContext(ctx, "store oidc state", "error", err)
		loginRedirect(w, r, startFailed(unavailable))
		return
	}
	h.setOIDCCookie(ri, bind, int(oidcStateTTL/time.Second))
	// The target is the provider's discovered authorization endpoint, not request input.
	http.Redirect(w, r, prov.AuthURL(st.State, st.Nonce, st.Verifier), http.StatusFound) //nolint:gosec // G710: see above
}

func (h *handlers) oidcCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ri := reqFrom(ctx)
	ri.w = w
	providerID := chi.URLParam(r, "providerId")
	q := r.URL.Query()
	cookie, _ := r.Cookie(cookieName(OIDCCookie, ri.secure))
	if cookie != nil {
		h.setOIDCCookie(ri, "", -1)
	}
	// The state is single use: it is deleted before anything else happens.
	c, err := h.opts.Store.GetChallenge(ctx, auth.HashToken(q.Get("state")), challengeOIDC, time.Now().UTC())
	if err == nil {
		err = h.opts.Store.DeleteChallenge(ctx, c.ID)
	}
	var data oidcStateData
	if err == nil {
		err = json.Unmarshal([]byte(c.Data), &data)
	}
	if err != nil || q.Get("state") == "" || data.ProviderID != providerID || cookie == nil ||
		subtle.ConstantTimeCompare([]byte(auth.HashToken(cookie.Value)), []byte(data.Binding)) != 1 {
		h.audit(ctx, auditEntry{Action: "auth.login", ResourceType: "user", Outcome: outcomeDenied,
			Details: map[string]any{"method": "oidc", "providerId": truncate(providerID, 64), "reason": "invalid state"}})
		loginRedirect(w, r, "state_invalid")
		return
	}
	p, ctx, err := h.loginProvider(ctx, providerID)
	if err != nil || p.TenantID != data.TenantID {
		loginRedirect(w, r, "idp_unavailable")
		return
	}
	if e := q.Get("error"); e != "" {
		h.externalLoginFailed(ctx, p, "", "provider error: "+truncate(e, 64))
		loginRedirect(w, r, "idp_failed")
		return
	}
	if !h.opts.Auth.AllowLogin(ri.meta.IP) {
		loginRedirect(w, r, "rate_limited")
		return
	}
	prov, err := h.oidcProvider(ctx, p)
	if err != nil {
		h.log.WarnContext(ctx, "oidc discovery failed", "provider", p.Name, "error", err)
		h.externalLoginFailed(ctx, p, "", "discovery failed")
		loginRedirect(w, r, "idp_unavailable")
		return
	}
	xctx, cancel := context.WithTimeout(ctx, 2*idpTimeout)
	defer cancel()
	id, err := prov.Exchange(xctx, q.Get("code"), data.Verifier, data.Nonce)
	if err != nil {
		if errors.Is(err, oidc.ErrGroupNotAllowed) {
			h.externalLoginFailed(ctx, p, "", "not in an allowed group")
			loginRedirect(w, r, "group_denied")
			return
		}
		h.log.WarnContext(ctx, "oidc code exchange failed", "provider", p.Name, "error", err)
		reason := "exchange failed"
		if p.TenantID != "" {
			reason = tenantExchangeProblem(err)
		}
		h.externalLoginFailed(ctx, p, "", reason)
		loginRedirect(w, r, "idp_failed")
		return
	}
	u, err := h.resolveExternalUser(ctx, p, oidcIdentity(id))
	if err != nil {
		var lf *loginFailure
		if errors.As(err, &lf) {
			h.externalRefused(ctx, p, id.Username, id.Issuer+"|"+id.Subject, lf.code)
			loginRedirect(w, r, lf.code)
			return
		}
		h.log.ErrorContext(ctx, "oidc sign-in failed", "provider", p.Name, "error", err)
		loginRedirect(w, r, "idp_failed")
		return
	}
	if err := h.opts.Auth.CheckLocked(u); err != nil {
		_ = h.loginError(ctx, err, u.Username)
		loginRedirect(w, r, "account_locked")
		return
	}
	res, err := h.opts.Auth.FinishPrimary(ctx, u, ri.meta)
	if err != nil {
		h.log.ErrorContext(ctx, "oidc sign-in failed", "provider", p.Name, "error", err)
		loginRedirect(w, r, "idp_failed")
		return
	}
	if res.PendingToken != "" {
		h.setPendingCookie(ri, res.PendingToken)
		target := "/login?mfa=1"
		if data.Next != "/" {
			target += "&next=" + url.QueryEscape(data.Next)
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	h.externalSignedIn(ctx, p, res.User, res.SessionToken)
	http.Redirect(w, r, safeNext(data.Next), http.StatusSeeOther)
}
