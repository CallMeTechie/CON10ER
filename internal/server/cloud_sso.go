package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/groupsync"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/oidc"
	"github.com/callmetechie/con10er/internal/store"
)

// Sign-in with the company account (SSO of a CON10ER Cloud tenant): its
// administrators set up their own OpenID Connect providers. Such a provider
//
//   - signs in people of its tenant only, and new accounts belong to it;
//   - never links, changes or takes over an account by e-mail address;
//   - is reached through a client that only connects to public addresses,
//     because the customer chooses the URL and the operator's server calls it;
//   - is never listed publicly: that list would be the list of customers.
//
// Providers of the whole server (idp.go) are not affected.

const (
	// cloudMaxProviders is how many providers a tenant may have.
	cloudMaxProviders = 5
	// tenantIDPMaxBody is the largest answer read from a customer's provider.
	tenantIDPMaxBody = 1 << 20
	// tenantIDPMaxConfig is the largest configuration of a customer's provider.
	tenantIDPMaxConfig = 16 << 10
	// ssoUnavailable is the one answer to every sign-in by short name that
	// does not reach a provider. It must not tell whether the name exists.
	ssoUnavailable = "sso_unavailable"
)

var (
	errSSOEmailMissing = &loginFailure{"email_missing", http.StatusForbidden,
		"Der Anmeldeanbieter hat keine gültige E-Mail-Adresse übermittelt."}
	errSSOEmailTaken = &loginFailure{"email_taken", http.StatusConflict,
		"Die E-Mail-Adresse gehört bereits zu einem Konto. Ein Administrator muss die Konten verknüpfen."}
	errSSOReadOnly = &loginFailure{"tenant_read_only", http.StatusForbidden,
		"Der Arbeitsbereich ist nur noch lesbar; neue Konten entstehen nicht mehr."}
	errSSOPlatform = &loginFailure{"platform_account", http.StatusForbidden,
		"Konten mit Rechten auf dem ganzen Server melden sich nicht über den Anbieter eines Mandanten an."}
	errResponseTooLarge = errors.New("answer of the identity provider is too large")
)

// ---- network ----

// newTenantIDPClient is the HTTP client for the providers of tenants. The
// dialer checks the address it really connects to, for every request and
// redirect; its policy must stay the zero one (public addresses only).
func newTenantIDPClient(d *netguard.Dialer) *http.Client {
	return restrictIDPClient(d.Client(idpTimeout))
}

// restrictIDPClient limits c to https and to answers of tenantIDPMaxBody.
func restrictIDPClient(c *http.Client) *http.Client {
	base := c.Transport
	if t, ok := base.(*http.Transport); ok {
		t = t.Clone()
		t.MaxResponseHeaderBytes = 64 << 10
		base = t
	}
	out := *c
	out.Transport = httpsOnly{base}
	out.Timeout = idpTimeout
	out.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= netguard.MaxRedirects {
			return fmt.Errorf("stopped after %d redirects", netguard.MaxRedirects)
		}
		if req.URL.Scheme != "https" {
			return errors.New("redirect to an address without https")
		}
		return nil
	}
	return &out
}

type httpsOnly struct{ next http.RoundTripper }

func (t httpsOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" {
		return nil, errors.New("only https is allowed")
	}
	res, err := t.next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if res.ContentLength > tenantIDPMaxBody {
		_ = res.Body.Close()
		return nil, errResponseTooLarge
	}
	// Counts the unpacked bytes: the transport undoes gzip itself.
	res.Body = &cappedBody{ReadCloser: res.Body, left: tenantIDPMaxBody}
	return res, nil
}

// cappedBody fails once more than left bytes are read.
type cappedBody struct {
	io.ReadCloser
	left int64
}

func (b *cappedBody) Read(p []byte) (int, error) {
	if b.left < 0 {
		return 0, errResponseTooLarge
	}
	if int64(len(p)) > b.left+1 {
		p = p[:b.left+1]
	}
	n, err := b.ReadCloser.Read(p)
	b.left -= int64(n)
	if b.left < 0 {
		return 0, errResponseTooLarge
	}
	return n, err
}

func (h *handlers) tenantIDPClient() *http.Client {
	if h.opts.TenantIDPClient != nil {
		return h.opts.TenantIDPClient
	}
	return h.tenantIDP
}

// checkTenantIssuer refuses configurations a tenant may not have. Names are
// resolved and checked when connecting; this only gives early answers.
func checkTenantIssuer(c api.OidcConfig) error {
	if deref(c.AllowInsecureHttp) {
		return errInvalidConfig("Die Issuer-URL muss mit https:// beginnen")
	}
	u, err := netguard.ValidateURL(c.Issuer, "https")
	if err != nil {
		return errInvalidConfig("Die Issuer-URL muss eine gültige https-Adresse sein")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if a, err := netip.ParseAddr(host); err == nil {
		if (netguard.Policy{}).CheckAddr(host, a) != nil {
			return errInvalidConfig("Die Issuer-URL muss auf eine öffentliche Adresse zeigen")
		}
		return nil
	}
	if !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") {
		return errInvalidConfig("Die Issuer-URL muss auf eine öffentliche Adresse zeigen")
	}
	return nil
}

// tenantIDPProblem describes an error for the administrators of a tenant.
// It never says why an address is unreachable or what it answered:
// otherwise the test would show the operator's network and name service.
func tenantIDPProblem(err error) (api.IdentityProviderTestResultProblem, string) {
	var (
		mismatch *gooidc.IssuerMismatchError
		cert     *tls.CertificateVerificationError
		ue       *url.Error
	)
	switch {
	case errors.As(err, &mismatch):
		return api.IdentityProviderTestResultProblemIssuer, "Der Anbieter meldet eine andere Issuer-URL. Übernimm sie genau so, wie der Anbieter sie angibt."
	case errors.Is(err, netguard.ErrBlocked):
	case errors.As(err, &cert):
		return api.IdentityProviderTestResultProblemCertificate, "Das TLS-Zertifikat des Anbieters ist ungültig oder nicht öffentlich vertrauenswürdig."
	case errors.Is(err, errResponseTooLarge):
		return api.IdentityProviderTestResultProblemTooLarge, "Die Antwort des Anbieters ist zu groß."
	case errors.As(err, &ue), errors.Is(err, context.DeadlineExceeded):
	default:
		return api.IdentityProviderTestResultProblemInvalid, "Unter der Issuer-URL antwortet kein gültiger OpenID-Connect-Anbieter. Prüfe die Adresse."
	}
	return api.IdentityProviderTestResultProblemUnreachable, "Der Anbieter ist nicht erreichbar. Er muss über https unter einer öffentlichen Adresse erreichbar sein."
}

// tenantExchangeProblem names for the audit log of the tenant why the sign-in
// at its provider failed: its administrators cannot read the server's log.
func tenantExchangeProblem(err error) string {
	var re *oauth2.RetrieveError
	switch {
	case errors.As(err, &re):
		switch re.ErrorCode {
		case "invalid_client", "unauthorized_client":
			return "provider refused client ID or secret"
		case "invalid_grant", "redirect_uri_mismatch":
			return "provider refused the code (check the redirect URL)"
		}
		return "provider refused the token request"
	case errors.Is(err, oidc.ErrInvalidToken), errors.Is(err, oidc.ErrNoIDToken), errors.Is(err, oidc.ErrNonceMismatch):
		return "provider sent no valid ID token"
	}
	return "exchange failed"
}

// ---- administration ----

// requireTenantSSO admits administrators of the active cloud tenant: who
// sets up the sign-in decides about people and their roles. Both are
// permissions within the tenant.
func (h *handlers) requireTenantSSO(ctx context.Context) (*principal, store.CloudTenant, error) {
	pr, err := require(ctx, auth.PermUserManage)
	if err != nil {
		return nil, store.CloudTenant{}, err
	}
	if !pr.Grants.Has(auth.PermRoleManage) {
		return nil, store.CloudTenant{}, errForbidden
	}
	c, ok := h.activeCloud(ctx)
	if !ok || !h.opts.Cloud.Enabled {
		return nil, c, errNotCloud
	}
	return pr, c, nil
}

// tenantIDPFor loads a provider of the active cloud tenant; change also
// needs the plan feature.
func (h *handlers) tenantIDPFor(ctx context.Context, id string, change bool) (*principal, store.IdentityProvider, error) {
	pr, c, err := h.requireTenantSSO(ctx)
	if err != nil {
		return nil, store.IdentityProvider{}, err
	}
	p, err := h.opts.Store.GetTenantIdentityProvider(ctx, c.TenantID, id)
	if err != nil {
		return nil, p, idpNotFound(err)
	}
	if change {
		if err := h.requireTenantFeature(ctx, license.SSO); err != nil {
			return nil, p, err
		}
	}
	return pr, p, nil
}

func (h *handlers) GetCloudSso(ctx context.Context, _ api.GetCloudSsoRequestObject) (api.GetCloudSsoResponseObject, error) {
	_, c, err := h.requireTenantSSO(ctx)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListTenantIdentityProviders(ctx, c.TenantID)
	if err != nil {
		return nil, err
	}
	out := api.GetCloudSso200JSONResponse{Available: h.tenantFeature(ctx, license.SSO), Plan: api.CloudPlan(c.Plan), Slug: c.Slug,
		LoginUrl: h.publicURL(ctx) + "/sso/" + url.PathEscape(c.Slug), UpgradeUrl: h.cloudUpgradeURL(),
		MaxProviders: cloudMaxProviders, Providers: make([]api.IdentityProvider, 0, len(list))}
	for _, p := range list {
		out.Providers = append(out.Providers, h.toAPIIDP(ctx, p))
	}
	return out, nil
}

func (h *handlers) GetCloudSsoProvider(ctx context.Context, req api.GetCloudSsoProviderRequestObject) (api.GetCloudSsoProviderResponseObject, error) {
	_, p, err := h.tenantIDPFor(ctx, req.ProviderId, false)
	if err != nil {
		return nil, err
	}
	return api.GetCloudSsoProvider200JSONResponse(h.toAPIIDP(ctx, p)), nil
}

func (h *handlers) CreateCloudSsoProvider(ctx context.Context, req api.CreateCloudSsoProviderRequestObject) (api.CreateCloudSsoProviderResponseObject, error) {
	pr, c, err := h.requireTenantSSO(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.requireTenantFeature(ctx, license.SSO); err != nil {
		return nil, err
	}
	if req.Body.Kind != api.IdentityProviderKindOidc {
		return nil, errInvalidConfig("In CON10ER Cloud geht nur OpenID Connect (OIDC)")
	}
	defer h.cloudHoldLimits(ctx, c.TenantID)()
	list, err := h.opts.Store.ListTenantIdentityProviders(ctx, c.TenantID)
	if err != nil {
		return nil, err
	}
	if len(list) >= cloudMaxProviders {
		return nil, errStatus(http.StatusConflict, "too_many_providers", fmt.Sprintf("Höchstens %d Anbieter je Arbeitsbereich", cloudMaxProviders))
	}
	now := time.Now().UTC()
	p := store.IdentityProvider{ID: uuid.NewString(), TenantID: c.TenantID, Kind: store.IDPKindOIDC, Enabled: true,
		CreatedBy: pr.User.LoginName(), CreatedAt: now, UpdatedBy: pr.User.LoginName(), UpdatedAt: now}
	if err := h.applyIDPRequest(ctx, pr, &p, *req.Body); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateIdentityProvider(ctx, p); err != nil {
		return nil, idpConflict(err)
	}
	h.auditTenantIDP(ctx, "idp.create", p, outcomeSuccess, idpAuditDetails(p))
	return api.CreateCloudSsoProvider201JSONResponse(h.toAPIIDP(ctx, p)), nil
}

func (h *handlers) auditTenantIDP(ctx context.Context, action string, p store.IdentityProvider, outcome string, details map[string]any) {
	h.audit(ctx, auditEntry{Action: action, ResourceType: "identity_provider", ResourceID: p.ID, ResourceName: p.Name,
		TenantID: p.TenantID, Outcome: outcome, Details: details})
}

func (h *handlers) UpdateCloudSsoProvider(ctx context.Context, req api.UpdateCloudSsoProviderRequestObject) (api.UpdateCloudSsoProviderResponseObject, error) {
	pr, p, err := h.tenantIDPFor(ctx, req.ProviderId, true)
	if err != nil {
		return nil, err
	}
	if string(req.Body.Kind) != p.Kind {
		return nil, badRequest("Die Art eines Anmeldeanbieters lässt sich nicht ändern")
	}
	// Whoever changes where the sign-in goes decides who gets the mapped
	// roles: they must hold what those roles grant.
	maps, err := h.opts.Store.ListGroupMappings(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	for _, m := range maps {
		if err := h.checkMappingGrant(ctx, pr, p, m); err != nil {
			return nil, err
		}
	}
	if err := h.applyIDPRequest(ctx, pr, &p, *req.Body); err != nil {
		return nil, err
	}
	p.UpdatedBy, p.UpdatedAt = pr.User.LoginName(), time.Now().UTC()
	if err := h.opts.Store.UpdateIdentityProvider(ctx, p); err != nil {
		return nil, idpConflict(err)
	}
	h.oidcCache.Invalidate(p.ID)
	h.auditTenantIDP(ctx, "idp.update", p, outcomeSuccess, idpAuditDetails(p))
	return api.UpdateCloudSsoProvider200JSONResponse(h.toAPIIDP(ctx, p)), nil
}

// DeleteCloudSsoProvider also works without the plan feature.
func (h *handlers) DeleteCloudSsoProvider(ctx context.Context, req api.DeleteCloudSsoProviderRequestObject) (api.DeleteCloudSsoProviderResponseObject, error) {
	_, p, err := h.tenantIDPFor(ctx, req.ProviderId, false)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteIdentityProvider(ctx, p.ID, groupsync.ExternalSource(p.ID)); err != nil {
		return nil, idpNotFound(err)
	}
	h.oidcCache.Invalidate(p.ID)
	h.auditTenantIDP(ctx, "idp.delete", p, outcomeSuccess, map[string]any{"kind": p.Kind})
	return api.DeleteCloudSsoProvider204Response{}, nil
}

func (h *handlers) TestCloudSsoProvider(ctx context.Context, req api.TestCloudSsoProviderRequestObject) (api.TestCloudSsoProviderResponseObject, error) {
	_, p, err := h.tenantIDPFor(ctx, req.ProviderId, true)
	if err != nil {
		return nil, err
	}
	// Every test makes the server call an address of the customer.
	if !h.opts.Auth.AllowLogin("sso-test:" + p.TenantID) {
		return nil, errStatus(http.StatusTooManyRequests, "rate_limited", "Zu viele Tests. Bitte warte kurz.")
	}
	tctx, cancel := context.WithTimeout(ctx, 2*idpTimeout)
	defer cancel()
	h.oidcCache.Invalidate(p.ID)
	prov, err := h.oidcProvider(tctx, p)
	if err == nil {
		err = prov.CheckKeys(tctx)
	}
	if err != nil {
		h.log.WarnContext(ctx, "sign-in provider of a tenant failed the test", "tenant", p.TenantID, "provider", p.ID, "error", err)
		problem, msg := tenantIDPProblem(err)
		h.auditTenantIDP(ctx, "idp.test", p, outcomeFailure, map[string]any{"error": msg})
		return api.TestCloudSsoProvider200JSONResponse{Error: ptr(msg), Problem: ptr(problem)}, nil
	}
	h.auditTenantIDP(ctx, "idp.test", p, outcomeSuccess, nil)
	return api.TestCloudSsoProvider200JSONResponse{Ok: true, Message: ptr("Anbieter erreichbar; Endpunkte und Signaturschlüssel geprüft")}, nil
}

func (h *handlers) ListCloudSsoMappings(ctx context.Context, req api.ListCloudSsoMappingsRequestObject) (api.ListCloudSsoMappingsResponseObject, error) {
	_, p, err := h.tenantIDPFor(ctx, req.ProviderId, false)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListGroupMappings(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out, err := h.toAPIMappings(ctx, list)
	return api.ListCloudSsoMappings200JSONResponse(out), err
}

func (h *handlers) ReplaceCloudSsoMappings(ctx context.Context, req api.ReplaceCloudSsoMappingsRequestObject) (api.ReplaceCloudSsoMappingsResponseObject, error) {
	pr, p, err := h.tenantIDPFor(ctx, req.ProviderId, true)
	if err != nil {
		return nil, err
	}
	out, err := h.replaceMappings(ctx, pr, p, *req.Body)
	return api.ReplaceCloudSsoMappings200JSONResponse(out), err
}

// checkTenantLink decides whether an account may be linked to a provider of
// a tenant by hand: only people of the tenant, never accounts with rights
// on the whole server or more rights than the caller.
func (h *handlers) checkTenantLink(ctx context.Context, pr *principal, p store.IdentityProvider, u store.User, externalID string) error {
	if u.TenantID != p.TenantID {
		return errNotFound
	}
	if platform, err := h.hasGlobalBinding(ctx, u.ID); err != nil {
		return err
	} else if platform {
		return errEscalation
	}
	g, err := h.opts.Auth.GrantsIn(ctx, u, nil, p.TenantID)
	if err != nil {
		return err
	}
	if !pr.Grants.CoversIn(g.Global(), false) {
		return errEscalation
	}
	c, err := oidcConfigOf(p)
	if err != nil {
		return err
	}
	issuer, sub, _ := strings.Cut(externalID, "|")
	if strings.TrimSuffix(issuer, "/") != strings.TrimSuffix(c.Issuer, "/") || sub == "" {
		return badRequest("Die externe Kennung lautet <issuer>|<subject> mit der Issuer-URL dieses Anbieters")
	}
	return nil
}

func (h *handlers) hasGlobalBinding(ctx context.Context, userID string) (bool, error) {
	bs, err := h.opts.Store.BindingsForUser(store.Unscoped(ctx), userID)
	return slices.ContainsFunc(bs, func(b store.RoleBinding) bool { return b.Global }), err
}

// ---- sign-in ----

// tenantSSOReady reports whether people of a cloud tenant may use its
// providers now: CON10ER Cloud on, SSO in the plan and not suspended.
func (h *handlers) tenantSSOReady(ctx context.Context, tenantID string) bool {
	c, ok := h.cloudOf(ctx, tenantID)
	return ok && h.opts.Cloud.Enabled && cloudFeatures(c.Plan).Sso && c.State != store.CloudSuspended
}

// startFailed is the code for a sign-in that failed on this server.
func startFailed(unavailable string) string {
	if unavailable == ssoUnavailable {
		return ssoUnavailable
	}
	return "idp_failed"
}

// cloudSSOStart is the sign-in link of a cloud tenant (/sso/{slug}), also
// behind "Mit Firmenkonto anmelden". Unknown names and every other reason
// not to go to a provider get the same answer.
func (h *handlers) cloudSSOStart(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	if !h.opts.Auth.AllowLogin("sso:" + reqFrom(ctx).meta.IP) {
		loginRedirect(w, r, "rate_limited")
		return
	}
	p, ok := h.providerBySlug(ctx, strings.ToLower(chi.URLParam(r, "slug")))
	if !ok {
		loginRedirect(w, r, ssoUnavailable)
		return
	}
	h.startOIDC(w, r.WithContext(store.WithTenant(ctx, p.TenantID)), p, ssoUnavailable)
}

// providerBySlug returns the first active provider of a cloud tenant.
func (h *handlers) providerBySlug(ctx context.Context, slug string) (store.IdentityProvider, bool) {
	if !cloudSlugRE.MatchString(slug) {
		return store.IdentityProvider{}, false
	}
	ctx = store.Unscoped(ctx)
	c, err := h.opts.Store.GetCloudTenantBySlug(ctx, slug)
	if err != nil {
		if !isStoreNotFound(err) {
			h.log.ErrorContext(ctx, "load cloud tenant", "error", err)
		}
		c.TenantID = "-" // same queries as for a name that exists
	}
	ready := h.tenantSSOReady(ctx, c.TenantID)
	list, err := h.opts.Store.ListTenantIdentityProviders(ctx, c.TenantID)
	if err != nil {
		h.log.ErrorContext(ctx, "load identity providers", "error", err)
	}
	i := slices.IndexFunc(list, func(p store.IdentityProvider) bool { return p.Enabled && p.Kind == store.IDPKindOIDC })
	if !ready || i < 0 {
		return store.IdentityProvider{}, false
	}
	return list[i], true
}

// resolveTenantUser is resolveExternalUser for the provider of a cloud
// tenant. Its answers come from a server the customer controls: they are
// never trusted beyond the customer's own tenant.
func (h *handlers) resolveTenantUser(ctx context.Context, p store.IdentityProvider, ext *externalIdentity) (store.User, error) {
	ctx = store.WithTenant(ctx, p.TenantID)
	c, ok := h.cloudOf(ctx, p.TenantID)
	switch {
	case !ok || !h.opts.Cloud.Enabled:
		return store.User{}, errIDPUnavailable
	case c.State == store.CloudSuspended:
		return store.User{}, errSSOSuspended
	case !cloudFeatures(c.Plan).Sso:
		return store.User{}, errSSOPlanFeature
	}
	link, err := h.opts.Store.GetIdentityByExternal(ctx, p.ID, ext.externalID)
	var u store.User
	switch {
	case err == nil:
		// Scoped to the tenant: an account elsewhere is not found.
		u, err = h.opts.Store.GetUser(ctx, link.UserID)
		if isStoreNotFound(err) || (err == nil && u.TenantID != p.TenantID) {
			return store.User{}, errNotLinked
		}
		if err != nil {
			return u, err
		}
		if platform, err := h.hasGlobalBinding(ctx, u.ID); err != nil {
			return u, err
		} else if platform {
			return u, errSSOPlatform
		}
		if err := h.opts.Store.TouchIdentity(ctx, link.ID, truncate(ext.username, 256), truncate(ext.email, 256), time.Now().UTC()); err != nil {
			return u, err
		}
	case isStoreNotFound(err):
		if u, err = h.createTenantUser(ctx, p, c, ext); err != nil {
			return u, err
		}
	default:
		return u, err
	}
	if u.Disabled || u.Kind != store.UserKindUser {
		return u, errAccountDisabled
	}
	if err := h.syncGroups(ctx, p, u, ext.groups); err != nil {
		return u, err
	}
	return h.syncTenantEmail(ctx, u, ext.email), nil
}

// createTenantUser creates the account of a person signing in for the first
// time, in the tenant of the provider and within its plan.
func (h *handlers) createTenantUser(ctx context.Context, p store.IdentityProvider, c store.CloudTenant, ext *externalIdentity) (store.User, error) {
	var u store.User
	if !p.JITProvisioning || p.DefaultRole == "" {
		return u, errNotLinked
	}
	if c.State == store.CloudReadOnly {
		return u, errSSOReadOnly
	}
	email, err := normalizeEmail(ext.email)
	if err != nil || email == "" {
		return u, errSSOEmailMissing
	}
	// The address may be anyone's: an existing account is never linked, no
	// matter whether the provider calls the address verified.
	inUse, err := h.opts.Store.EmailInUse(store.Unscoped(ctx), email, "")
	if err != nil {
		return u, err
	}
	taken, err := h.opts.Store.UsernameTaken(store.Unscoped(ctx), email)
	if err != nil {
		return u, err
	}
	if inUse || taken {
		return u, errSSOEmailTaken
	}
	role, err := h.opts.Store.GetRole(ctx, p.DefaultRole)
	if isStoreNotFound(err) || (err == nil && role.TenantID != "" && role.TenantID != p.TenantID) {
		h.log.WarnContext(ctx, "default role of a tenant's sign-in provider is gone", "provider", p.ID, "role", p.DefaultRole)
		return u, errNotLinked
	}
	if err != nil {
		return u, err
	}
	username, err := h.opts.Auth.UsernameFor(ctx, email)
	if err != nil {
		return u, err
	}
	defer h.cloudHoldLimits(ctx, p.TenantID)()
	if err := h.cloudCheckUsers(ctx, p.TenantID); err != nil {
		var he *httpError
		if errors.As(err, &he) {
			return u, errSSOPlanLimit
		}
		return u, err
	}
	display := strings.TrimSpace(ext.name)
	if display == "" {
		display = email
	}
	now := time.Now().UTC()
	u = store.User{ID: uuid.NewString(), Username: username, DisplayName: truncate(display, 128), Role: p.DefaultRole, TenantID: p.TenantID,
		Kind: store.UserKindUser, AuthSource: store.AuthSourceExternal, CreatedAt: now, UpdatedAt: now}
	i := store.UserIdentity{ID: uuid.NewString(), UserID: u.ID, ProviderID: p.ID, ExternalID: ext.externalID,
		Username: truncate(ext.username, 256), Email: truncate(ext.email, 256), CreatedAt: now, LastLoginAt: &now}
	if err := h.opts.Store.CreateExternalUser(ctx, u, i); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return u, errSSOEmailTaken
		}
		return u, err
	}
	if err := h.opts.Store.SetUserEmail(ctx, u.ID, email, nil, "", now); err != nil {
		// Someone else took the address in between: no account without it.
		if derr := h.opts.Store.DeleteUser(ctx, u.ID); derr != nil {
			h.log.ErrorContext(ctx, "remove account after a failed sign-in", "user", u.ID, "error", derr)
		}
		if errors.Is(err, store.ErrConflict) {
			return u, errSSOEmailTaken
		}
		return u, err
	}
	u.Email = email
	h.audit(ctx, auditEntry{Action: "user.create", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(), TenantID: p.TenantID,
		Outcome: outcomeSuccess, Details: map[string]any{"role": u.Role, "source": "jit", "providerId": p.ID, "provider": p.Name,
			"externalId": ext.externalID}})
	h.confirmTenantEmail(ctx, u)
	return u, nil
}

// syncTenantEmail takes a new address from the provider of a tenant: only
// for accounts of the provider, only when it is free, and always as
// unconfirmed – the owner confirms it with the link in the mail.
func (h *handlers) syncTenantEmail(ctx context.Context, u store.User, email string) store.User {
	if u.AuthSource != store.AuthSourceExternal {
		return u
	}
	email, err := normalizeEmail(email)
	if err != nil || email == "" || strings.EqualFold(email, u.Email) {
		return u
	}
	if other, err := h.opts.Store.GetUserByUsername(store.Unscoped(ctx), email); !isStoreNotFound(err) && (err != nil || other.ID != u.ID) {
		return u
	}
	if err := h.opts.Store.SetUserEmail(ctx, u.ID, email, nil, "", time.Now().UTC()); err != nil {
		if !errors.Is(err, store.ErrConflict) {
			h.log.WarnContext(ctx, "take e-mail from identity provider", "error", err)
		}
		return u
	}
	u.Email, u.EmailVerifiedAt, u.PendingEmail = email, nil, ""
	h.confirmTenantEmail(ctx, u)
	return u
}

func (h *handlers) confirmTenantEmail(ctx context.Context, u store.User) {
	if !h.mailAvailable(ctx) || !h.opts.Auth.AllowLogin("sso-mail:"+u.TenantID) {
		return
	}
	if err := h.startVerification(ctx, u, u.Email, false); err != nil {
		h.log.WarnContext(ctx, "send confirmation of an address", "error", err)
	}
}
