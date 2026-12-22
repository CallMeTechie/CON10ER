package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/groupsync"
	"github.com/callmetechie/con10er/internal/ldapauth"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/oidc"
	"github.com/callmetechie/con10er/internal/store"
)

// Identity providers are managed with settings:manage: they decide who can
// sign in and, through group mappings, which roles people get. Mapped and
// default roles are additionally checked against the caller's own rights.
const permIDPManage = auth.PermSettingsManage

// idpSecretField is the name of the only secret of a provider: the OIDC
// client secret or the LDAP bind password.
const idpSecretField = "secret"

// idpAAD is the associated data of a provider's sealed secrets.
func idpAAD(id string) string { return "idp/" + id }

var (
	errIDPNotFound   = errStatus(http.StatusNotFound, "not_found", "Anmeldeanbieter nicht gefunden")
	errEscalation    = errStatus(http.StatusForbidden, "escalation", "Du kannst keine Berechtigungen vergeben, die du selbst nicht hast")
	errInvalidConfig = func(msg string) error { return errStatus(http.StatusBadRequest, "invalid_config", msg) }
)

// idpTimeout bounds outbound requests to identity providers.
const idpTimeout = 15 * time.Second

func (h *handlers) idpHTTPClient() *http.Client {
	if h.opts.IDPHTTPClient != nil {
		return h.opts.IDPHTTPClient
	}
	return h.idpClient
}

func idpNotFound(err error) error {
	if isStoreNotFound(err) {
		return errIDPNotFound
	}
	return err
}

func (h *handlers) idpSecret(p store.IdentityProvider) (string, error) {
	if len(p.Secrets) == 0 {
		return "", nil
	}
	if h.opts.Secrets == nil {
		return "", errors.New("secret key not configured")
	}
	b, err := h.opts.Secrets.Open(p.Secrets, idpAAD(p.ID))
	if err != nil {
		return "", fmt.Errorf("provider secret cannot be decrypted (wrong CON10ER_SECRET_KEY?): %w", err)
	}
	var m map[string]string
	if err := json.Unmarshal(b, &m); err != nil {
		return "", err
	}
	return m[idpSecretField], nil
}

// callbackURL is the OIDC redirect URL of a provider.
func (h *handlers) callbackURL(ctx context.Context, id string) string {
	return h.publicURL(ctx) + "/api/v1/auth/oidc/" + url.PathEscape(id) + "/callback"
}

func oidcConfigOf(p store.IdentityProvider) (api.OidcConfig, error) {
	var c api.OidcConfig
	err := json.Unmarshal([]byte(p.Config), &c)
	return c, err
}

func ldapConfigOf(p store.IdentityProvider) (api.LdapConfig, error) {
	var c api.LdapConfig
	err := json.Unmarshal([]byte(p.Config), &c)
	return c, err
}

func toOIDCConfig(c api.OidcConfig, secret, redirect string) oidc.Config {
	return oidc.Config{
		Issuer: strings.TrimSpace(c.Issuer), ClientID: strings.TrimSpace(c.ClientId), ClientSecret: secret, RedirectURL: redirect,
		Scopes: deref(c.Scopes), UsernameClaim: deref(c.UsernameClaim), EmailClaim: deref(c.EmailClaim),
		NameClaim: deref(c.NameClaim), GroupsClaim: deref(c.GroupsClaim), AllowedGroups: deref(c.AllowedGroups),
		AllowHTTP: deref(c.AllowInsecureHttp),
	}
}

func toLDAPConfig(c api.LdapConfig, secret string) ldapauth.Config {
	cfg := ldapauth.Config{
		URL: strings.TrimSpace(c.Url), StartTLS: deref(c.StartTls), AllowPlaintext: deref(c.AllowPlaintext),
		InsecureSkipVerify: deref(c.InsecureSkipVerify), RootCAs: deref(c.RootCas), BindDN: deref(c.BindDn), BindPassword: secret,
		UserBaseDN: c.UserBaseDn, UserFilter: deref(c.UserFilter), UsernameAttribute: deref(c.UsernameAttribute),
		EmailAttribute: deref(c.EmailAttribute), NameAttribute: deref(c.NameAttribute), GroupBaseDN: deref(c.GroupBaseDn),
		GroupFilter: deref(c.GroupFilter), GroupNameAttribute: deref(c.GroupNameAttribute), UseMemberOf: deref(c.UseMemberOf),
	}
	if c.TimeoutSeconds != nil && *c.TimeoutSeconds > 0 {
		cfg.Timeout = time.Duration(*c.TimeoutSeconds) * time.Second
	}
	return cfg
}

// oidcProvider returns the discovered provider (cached per ID).
func (h *handlers) oidcProvider(ctx context.Context, p store.IdentityProvider) (*oidc.Provider, error) {
	c, err := oidcConfigOf(p)
	if err != nil {
		return nil, err
	}
	secret, err := h.idpSecret(p)
	if err != nil {
		return nil, err
	}
	dctx, cancel := context.WithTimeout(ctx, idpTimeout)
	defer cancel()
	client, cfg := h.idpHTTPClient(), toOIDCConfig(c, secret, h.callbackURL(ctx, p.ID))
	if p.TenantID != "" {
		// The customer chose the address: never into the operator's network.
		client = h.tenantIDPClient()
		cfg.UsernameOptional = true // these accounts go by their e-mail address
	}
	return h.oidcCache.Get(dctx, p.ID, cfg, client)
}

// ldapAuthenticator builds an authenticator whose TCP connections are
// checked against the identity provider network policy.
func (h *handlers) ldapAuthenticator(p store.IdentityProvider) (*ldapauth.Authenticator, error) {
	c, err := ldapConfigOf(p)
	if err != nil {
		return nil, err
	}
	secret, err := h.idpSecret(p)
	if err != nil {
		return nil, err
	}
	cfg := toLDAPConfig(c, secret)
	host := ""
	if u, err := url.Parse(cfg.URL); err == nil {
		host = u.Hostname()
	}
	policy := h.opts.IDPPolicy
	nd := &net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
		ip, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		a, err := netip.ParseAddr(ip)
		if err != nil {
			return err
		}
		return policy.CheckAddr(host, a)
	}}
	opts := []ldapauth.Option{ldapauth.WithNetDialer(nd)}
	if h.opts.IDPLDAPDialer != nil {
		opts = []ldapauth.Option{ldapauth.WithDialer(h.opts.IDPLDAPDialer)}
	}
	return ldapauth.New(cfg, opts...)
}

func (h *handlers) toAPIIDP(ctx context.Context, p store.IdentityProvider) api.IdentityProvider {
	out := api.IdentityProvider{Id: p.ID, Name: p.Name, Kind: api.IdentityProviderKind(p.Kind), Enabled: p.Enabled,
		JitProvisioning: p.JITProvisioning, DefaultRole: nonEmpty(p.DefaultRole), SortOrder: p.SortOrder,
		SecretSet: slices.Contains(p.SecretFields, idpSecretField), CreatedAt: p.CreatedAt, CreatedBy: p.CreatedBy,
		UpdatedAt: p.UpdatedAt, UpdatedBy: nonEmpty(p.UpdatedBy)}
	if p.TenantID != "" {
		out.LoginUrl = ptr(h.publicURL(ctx) + "/api/v1/auth/oidc/" + url.PathEscape(p.ID) + "/start")
	} else if !h.licenseLimits().Has(license.SSO) {
		out.LicenseLocked = ptr(true)
	}
	switch p.Kind {
	case store.IDPKindOIDC:
		if c, err := oidcConfigOf(p); err == nil {
			out.Oidc = &c
		}
		out.CallbackUrl = ptr(h.callbackURL(ctx, p.ID))
	case store.IDPKindLDAP:
		if c, err := ldapConfigOf(p); err == nil {
			out.Ldap = &c
		}
	}
	return out
}

func (h *handlers) ListIdentityProviders(ctx context.Context, _ api.ListIdentityProvidersRequestObject) (api.ListIdentityProvidersResponseObject, error) {
	if _, err := require(ctx, permIDPManage); err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListIdentityProviders(ctx)
	if err != nil {
		return nil, err
	}
	out := make(api.ListIdentityProviders200JSONResponse, 0, len(list))
	for _, p := range list {
		out = append(out, h.toAPIIDP(ctx, p))
	}
	return out, nil
}

func (h *handlers) GetIdentityProvider(ctx context.Context, req api.GetIdentityProviderRequestObject) (api.GetIdentityProviderResponseObject, error) {
	if _, err := require(ctx, permIDPManage); err != nil {
		return nil, err
	}
	p, err := h.opts.Store.GetIdentityProvider(ctx, req.ProviderId)
	if err != nil {
		return nil, idpNotFound(err)
	}
	return api.GetIdentityProvider200JSONResponse(h.toAPIIDP(ctx, p)), nil
}

// checkGrantableRole refuses roles the caller could not bind globally.
func (h *handlers) checkGrantableRole(ctx context.Context, p *principal, role string) error {
	r, err := h.opts.Store.GetRole(ctx, role)
	if err != nil {
		if isStoreNotFound(err) {
			return badRequest("Unbekannte Rolle: " + truncate(role, 64))
		}
		return err
	}
	if slices.ContainsFunc(r.Permissions, func(perm string) bool { return auth.PermissionScope(perm) == auth.ScopeEnvironmentOnly }) {
		return errStatus(http.StatusBadRequest, "global_not_allowed", "Rollen mit host:shell können nur für einzelne Umgebungen gebunden werden")
	}
	if !p.Grants.CoversIn(r.Permissions, false) {
		return errEscalation
	}
	return nil
}

// applyIDPRequest validates the request and writes it into p, merging the
// secret with the stored one.
func (h *handlers) applyIDPRequest(ctx context.Context, pr *principal, p *store.IdentityProvider, b api.IdentityProviderRequest) error {
	if h.opts.Secrets == nil {
		return errSecretsMissing
	}
	name, err := validName(b.Name, "Der Name")
	if err != nil {
		return err
	}
	p.Name = name
	if b.Enabled != nil {
		p.Enabled = *b.Enabled
	}
	if b.SortOrder != nil {
		p.SortOrder = *b.SortOrder
	}
	if b.JitProvisioning != nil {
		p.JITProvisioning = *b.JitProvisioning
	}
	if b.DefaultRole != nil {
		role := strings.TrimSpace(*b.DefaultRole)
		// In a tenant the role is checked every time: whoever saves the
		// provider answers for it.
		if role != "" && (role != p.DefaultRole || p.TenantID != "") {
			if err := h.checkGrantableRole(ctx, pr, role); err != nil {
				return err
			}
		}
		p.DefaultRole = role
	}
	if p.TenantID != "" && b.DefaultRole == nil && p.DefaultRole != "" {
		if err := h.checkGrantableRole(ctx, pr, p.DefaultRole); err != nil {
			return err
		}
	}
	if p.JITProvisioning && p.DefaultRole == "" {
		return errInvalidConfig("Für die automatische Anlage von Konten ist eine Standardrolle nötig")
	}
	secret, err := h.idpSecret(*p)
	if err != nil {
		return err
	}
	if deref(b.ClearSecret) {
		secret = ""
	}
	if s := deref(b.Secret); s != "" {
		secret = s
	}
	switch p.Kind {
	case store.IDPKindOIDC:
		if b.Oidc == nil || b.Ldap != nil {
			return errInvalidConfig("Für OIDC ist der Abschnitt oidc nötig (und kein ldap)")
		}
		c := *b.Oidc
		c.Issuer, c.ClientId = strings.TrimSpace(c.Issuer), strings.TrimSpace(c.ClientId)
		if err := toOIDCConfig(c, secret, h.callbackURL(ctx, p.ID)).Validate(); err != nil {
			return errInvalidConfig(strings.TrimPrefix(err.Error(), "oidc: invalid configuration: "))
		}
		if p.TenantID != "" {
			if err := checkTenantIssuer(c); err != nil {
				return err
			}
		}
		raw, _ := json.Marshal(c)
		if p.TenantID != "" && len(raw) > tenantIDPMaxConfig {
			return errInvalidConfig("Die Einstellungen sind zu lang")
		}
		p.Config = string(raw)
	case store.IDPKindLDAP:
		if b.Ldap == nil || b.Oidc != nil {
			return errInvalidConfig("Für LDAP ist der Abschnitt ldap nötig (und kein oidc)")
		}
		c := *b.Ldap
		c.Url = strings.TrimSpace(c.Url)
		if c.TimeoutSeconds != nil && (*c.TimeoutSeconds < 1 || *c.TimeoutSeconds > 120) {
			return errInvalidConfig("Zeitlimit: 1 bis 120 Sekunden")
		}
		if err := toLDAPConfig(c, secret).Validate(); err != nil {
			return errInvalidConfig(strings.TrimPrefix(err.Error(), "ldap: invalid configuration: "))
		}
		raw, _ := json.Marshal(c)
		p.Config = string(raw)
	default:
		return badRequest("Unbekannte Art: " + truncate(p.Kind, 16))
	}
	p.SecretFields, p.Secrets = nil, nil
	if secret != "" {
		b, _ := json.Marshal(map[string]string{idpSecretField: secret})
		p.Secrets = h.opts.Secrets.Seal(b, idpAAD(p.ID))
		p.SecretFields = []string{idpSecretField}
	}
	return nil
}

func idpConflict(err error) error {
	if errors.Is(err, store.ErrConflict) {
		return errStatus(http.StatusConflict, "conflict", "Ein Anmeldeanbieter mit diesem Namen existiert bereits")
	}
	return idpNotFound(err)
}

func (h *handlers) CreateIdentityProvider(ctx context.Context, req api.CreateIdentityProviderRequestObject) (api.CreateIdentityProviderResponseObject, error) {
	pr, err := require(ctx, permIDPManage)
	if err != nil {
		return nil, err
	}
	if err := h.requireFeature(license.SSO); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	p := store.IdentityProvider{ID: uuid.NewString(), Kind: string(req.Body.Kind), Enabled: true,
		CreatedBy: pr.User.Username, CreatedAt: now, UpdatedBy: pr.User.Username, UpdatedAt: now}
	if err := h.applyIDPRequest(ctx, pr, &p, *req.Body); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateIdentityProvider(ctx, p); err != nil {
		return nil, idpConflict(err)
	}
	h.audit(ctx, auditEntry{Action: "idp.create", ResourceType: "identity_provider", ResourceID: p.ID, ResourceName: p.Name,
		Outcome: outcomeSuccess, Details: idpAuditDetails(p)})
	return api.CreateIdentityProvider201JSONResponse(h.toAPIIDP(ctx, p)), nil
}

func idpAuditDetails(p store.IdentityProvider) map[string]any {
	return map[string]any{"kind": p.Kind, "enabled": p.Enabled, "jitProvisioning": p.JITProvisioning,
		"defaultRole": p.DefaultRole, "secretSet": len(p.SecretFields) > 0, "config": json.RawMessage(p.Config)}
}

func (h *handlers) UpdateIdentityProvider(ctx context.Context, req api.UpdateIdentityProviderRequestObject) (api.UpdateIdentityProviderResponseObject, error) {
	pr, err := require(ctx, permIDPManage)
	if err != nil {
		return nil, err
	}
	if err := h.requireFeature(license.SSO); err != nil {
		return nil, err
	}
	p, err := h.opts.Store.GetIdentityProvider(ctx, req.ProviderId)
	if err != nil {
		return nil, idpNotFound(err)
	}
	if string(req.Body.Kind) != p.Kind {
		return nil, badRequest("Die Art eines Anmeldeanbieters lässt sich nicht ändern")
	}
	if err := h.applyIDPRequest(ctx, pr, &p, *req.Body); err != nil {
		return nil, err
	}
	p.UpdatedBy, p.UpdatedAt = pr.User.Username, time.Now().UTC()
	if err := h.opts.Store.UpdateIdentityProvider(ctx, p); err != nil {
		return nil, idpConflict(err)
	}
	h.oidcCache.Invalidate(p.ID)
	h.audit(ctx, auditEntry{Action: "idp.update", ResourceType: "identity_provider", ResourceID: p.ID, ResourceName: p.Name,
		Outcome: outcomeSuccess, Details: idpAuditDetails(p)})
	return api.UpdateIdentityProvider200JSONResponse(h.toAPIIDP(ctx, p)), nil
}

func (h *handlers) DeleteIdentityProvider(ctx context.Context, req api.DeleteIdentityProviderRequestObject) (api.DeleteIdentityProviderResponseObject, error) {
	if _, err := require(ctx, permIDPManage); err != nil {
		return nil, err
	}
	p, err := h.opts.Store.GetIdentityProvider(ctx, req.ProviderId)
	if err != nil {
		return nil, idpNotFound(err)
	}
	if err := h.opts.Store.DeleteIdentityProvider(ctx, p.ID, groupsync.ExternalSource(p.ID)); err != nil {
		return nil, idpNotFound(err)
	}
	h.oidcCache.Invalidate(p.ID)
	h.audit(ctx, auditEntry{Action: "idp.delete", ResourceType: "identity_provider", ResourceID: p.ID, ResourceName: p.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"kind": p.Kind}})
	return api.DeleteIdentityProvider204Response{}, nil
}

func (h *handlers) TestIdentityProvider(ctx context.Context, req api.TestIdentityProviderRequestObject) (api.TestIdentityProviderResponseObject, error) {
	if _, err := require(ctx, permIDPManage); err != nil {
		return nil, err
	}
	if err := h.requireFeature(license.SSO); err != nil {
		return nil, err
	}
	p, err := h.opts.Store.GetIdentityProvider(ctx, req.ProviderId)
	if err != nil {
		return nil, idpNotFound(err)
	}
	var body api.IdentityProviderTestRequest
	if req.Body != nil {
		body = *req.Body
	}
	res := api.IdentityProviderTestResult{}
	fail := func(err error) (api.TestIdentityProviderResponseObject, error) {
		res.Ok, res.Error = false, ptr(truncate(err.Error(), 1000))
		h.audit(ctx, auditEntry{Action: "idp.test", ResourceType: "identity_provider", ResourceID: p.ID, ResourceName: p.Name,
			Outcome: outcomeFailure, Details: map[string]any{"error": *res.Error, "username": truncate(deref(body.Username), 64)}})
		return api.TestIdentityProvider200JSONResponse(res), nil
	}
	tctx, cancel := context.WithTimeout(ctx, 2*idpTimeout)
	defer cancel()
	var ext *externalIdentity
	switch p.Kind {
	case store.IDPKindOIDC:
		h.oidcCache.Invalidate(p.ID)
		if _, err := h.oidcProvider(tctx, p); err != nil {
			return fail(err)
		}
		res.Message = ptr("Discovery erfolgreich; Endpunkte geprüft")
	case store.IDPKindLDAP:
		a, err := h.ldapAuthenticator(p)
		if err != nil {
			return fail(err)
		}
		if err := a.TestConnection(tctx); err != nil {
			return fail(err)
		}
		res.Message = ptr("Verbindung und Dienstkonto-Anmeldung erfolgreich")
		if u := strings.TrimSpace(deref(body.Username)); u != "" {
			id, err := a.Authenticate(tctx, u, deref(body.Password))
			if err != nil {
				return fail(err)
			}
			ext = ldapIdentity(id)
			res.Message = ptr("Verbindung und Anmeldung des Testbenutzers erfolgreich")
		}
	default:
		return fail(fmt.Errorf("unknown kind %q", p.Kind))
	}
	if ext != nil {
		res.Identity = &api.ExternalIdentity{ExternalId: ext.externalID, Username: ext.username, Email: nonEmpty(ext.email),
			Name: nonEmpty(ext.name), Groups: append([]string{}, ext.groups...)}
		desired, err := h.desiredSync(ctx, p.ID, ext.groups)
		if err != nil {
			return nil, err
		}
		names, err := h.loadBindingNames(ctx)
		if err != nil {
			return nil, err
		}
		bindings := []api.MappedBinding{}
		for _, b := range desired.Bindings {
			mb := api.MappedBinding{Role: b.Role}
			if b.EnvironmentID != "" {
				mb.EnvironmentId, mb.EnvironmentName = ptr(b.EnvironmentID), nonEmpty(names.envs[b.EnvironmentID])
			}
			bindings = append(bindings, mb)
		}
		groups := []string{}
		for _, g := range desired.Groups {
			groups = append(groups, names.groups[g])
		}
		res.Bindings, res.Groups = &bindings, &groups
	}
	res.Ok = true
	h.audit(ctx, auditEntry{Action: "idp.test", ResourceType: "identity_provider", ResourceID: p.ID, ResourceName: p.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"username": truncate(deref(body.Username), 64)}})
	return api.TestIdentityProvider200JSONResponse(res), nil
}

// Group mappings.

func (h *handlers) toAPIMappings(ctx context.Context, list []store.GroupMapping) (api.ListGroupMappings200JSONResponse, error) {
	names, err := h.loadBindingNames(ctx)
	if err != nil {
		return nil, err
	}
	out := make(api.ListGroupMappings200JSONResponse, 0, len(list))
	for _, m := range list {
		am := api.GroupMapping{Id: m.ID, ExternalGroup: m.ExternalGroup, IgnoreCase: m.IgnoreCase, Role: nonEmpty(m.Role)}
		if m.EnvironmentID != "" {
			am.EnvironmentId, am.EnvironmentName = ptr(m.EnvironmentID), nonEmpty(names.envs[m.EnvironmentID])
		}
		if m.LocalGroup != "" {
			am.LocalGroupId, am.LocalGroupName = ptr(m.LocalGroup), nonEmpty(names.groups[m.LocalGroup])
		}
		out = append(out, am)
	}
	return out, nil
}

func (h *handlers) ListGroupMappings(ctx context.Context, req api.ListGroupMappingsRequestObject) (api.ListGroupMappingsResponseObject, error) {
	if _, err := require(ctx, permIDPManage); err != nil {
		return nil, err
	}
	if _, err := h.opts.Store.GetIdentityProvider(ctx, req.ProviderId); err != nil {
		return nil, idpNotFound(err)
	}
	list, err := h.opts.Store.ListGroupMappings(ctx, req.ProviderId)
	if err != nil {
		return nil, err
	}
	return h.toAPIMappings(ctx, list)
}

func (h *handlers) ReplaceGroupMappings(ctx context.Context, req api.ReplaceGroupMappingsRequestObject) (api.ReplaceGroupMappingsResponseObject, error) {
	pr, err := require(ctx, permIDPManage)
	if err != nil {
		return nil, err
	}
	if err := h.requireFeature(license.SSO); err != nil {
		return nil, err
	}
	p, err := h.opts.Store.GetIdentityProvider(ctx, req.ProviderId)
	if err != nil {
		return nil, idpNotFound(err)
	}
	out, err := h.replaceMappings(ctx, pr, p, *req.Body)
	if err != nil {
		return nil, err
	}
	return api.ReplaceGroupMappings200JSONResponse(out), nil
}

// replaceMappings checks and stores the group mappings of a provider.
func (h *handlers) replaceMappings(ctx context.Context, pr *principal, p store.IdentityProvider, body api.ReplaceGroupMappingsRequest) (api.ListGroupMappings200JSONResponse, error) {
	if len(body.Mappings) > 200 {
		return nil, badRequest("Höchstens 200 Zuordnungen")
	}
	now := time.Now().UTC()
	list := make([]store.GroupMapping, 0, len(body.Mappings))
	for i, in := range body.Mappings {
		m := store.GroupMapping{ID: uuid.NewString(), ProviderID: p.ID, ExternalGroup: strings.TrimSpace(in.ExternalGroup),
			IgnoreCase: deref(in.IgnoreCase), Role: strings.TrimSpace(deref(in.Role)), EnvironmentID: strings.TrimSpace(deref(in.EnvironmentId)),
			LocalGroup: strings.TrimSpace(deref(in.LocalGroupId)), CreatedAt: now.Add(time.Duration(i) * time.Microsecond)}
		if len(m.ExternalGroup) > 256 {
			return nil, badRequest("Gruppenname oder Muster: höchstens 256 Zeichen")
		}
		gm := groupsync.Mapping{ExternalGroup: m.ExternalGroup, IgnoreCase: m.IgnoreCase, Role: m.Role,
			EnvironmentID: m.EnvironmentID, LocalGroup: m.LocalGroup}
		if err := gm.Validate(); err != nil {
			return nil, errInvalidConfig(fmt.Sprintf("Zuordnung %d: %s", i+1, strings.TrimPrefix(err.Error(), "groupsync: invalid mapping: ")))
		}
		if err := h.checkMappingGrant(ctx, pr, p, m); err != nil {
			return nil, err
		}
		if m.LocalGroup != "" {
			if _, err := h.opts.Store.GetGroup(ctx, m.LocalGroup); err != nil {
				if isStoreNotFound(err) {
					return nil, badRequest(fmt.Sprintf("Zuordnung %d: Gruppe nicht gefunden", i+1))
				}
				return nil, err
			}
			if err := h.checkGroupCovered(ctx, pr.Grants, m.LocalGroup); err != nil {
				return nil, err
			}
		}
		list = append(list, m)
	}
	if err := h.opts.Store.ReplaceGroupMappings(ctx, p.ID, list); err != nil {
		return nil, idpNotFound(err)
	}
	details := make([]map[string]any, 0, len(list))
	for _, m := range list {
		details = append(details, map[string]any{"externalGroup": m.ExternalGroup, "ignoreCase": m.IgnoreCase, "role": m.Role,
			"environmentId": m.EnvironmentID, "localGroup": m.LocalGroup})
	}
	h.audit(ctx, auditEntry{Action: "idp.mappings.update", ResourceType: "identity_provider", ResourceID: p.ID, ResourceName: p.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"mappings": details}})
	return h.toAPIMappings(ctx, list)
}

// checkMappingGrant applies the rules of role bindings to a mapping's role.
func (h *handlers) checkMappingGrant(ctx context.Context, pr *principal, p store.IdentityProvider, m store.GroupMapping) error {
	if m.Role == "" {
		return nil
	}
	if m.EnvironmentID == "" {
		return h.checkGrantableRole(ctx, pr, m.Role)
	}
	role, err := h.opts.Store.GetRole(ctx, m.Role)
	if err != nil {
		if isStoreNotFound(err) {
			return badRequest("Unbekannte Rolle: " + truncate(m.Role, 64))
		}
		return err
	}
	if _, err := h.opts.Store.GetEnvironment(ctx, m.EnvironmentID); err != nil {
		if isStoreNotFound(err) {
			return badRequest("Umgebung nicht gefunden")
		}
		return err
	}
	for _, perm := range role.Permissions {
		scope := auth.PermissionScope(perm)
		// Providers of a tenant: host:shell only by those who hold it themselves.
		if (scope == auth.ScopeEnvironment || (scope == auth.ScopeEnvironmentOnly && p.TenantID != "")) && !pr.Grants.HasEnv(perm, m.EnvironmentID) {
			return errEscalation
		}
	}
	return nil
}

// Settings.

func (h *handlers) GetAuthSettings(ctx context.Context, _ api.GetAuthSettingsRequestObject) (api.GetAuthSettingsResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	p, err := h.opts.Auth.MFAPolicy(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetAuthSettings200JSONResponse{MfaPolicy: api.AuthSettingsMfaPolicy(p)}, nil
}

func (h *handlers) UpdateAuthSettings(ctx context.Context, req api.UpdateAuthSettingsRequestObject) (api.UpdateAuthSettingsResponseObject, error) {
	pr, err := require(ctx, auth.PermSettingsManage)
	if err != nil {
		return nil, err
	}
	// Whoever turns the policy on must already comply, or they would lock
	// themselves out of the settings until they set up a second factor.
	if auth.PolicyRequiresMFA(string(req.Body.MfaPolicy), pr.User) {
		has, err := h.opts.Auth.HasSecondFactor(ctx, pr.User)
		if err != nil {
			return nil, err
		}
		if !has {
			return nil, errStatus(http.StatusConflict, "own_mfa_missing",
				"Richte zuerst für dein eigenes Konto einen zweiten Faktor ein")
		}
	}
	before, err := h.opts.Auth.MFAPolicy(ctx)
	if err != nil {
		return nil, err
	}
	next := string(req.Body.MfaPolicy)
	if err := h.opts.Auth.SetMFAPolicy(ctx, next); err != nil {
		if msg, ok := validationMessage(err); ok {
			return nil, badRequest(msg)
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "settings.auth.update", ResourceType: "settings", ResourceID: "auth", ResourceName: "auth",
		Outcome: outcomeSuccess, Details: map[string]any{"mfaPolicy": map[string]string{"from": before, "to": next}}})
	return api.UpdateAuthSettings200JSONResponse{MfaPolicy: api.AuthSettingsMfaPolicy(next)}, nil
}

// Public provider list.

func (h *handlers) ListLoginProviders(ctx context.Context, _ api.ListLoginProvidersRequestObject) (api.ListLoginProvidersResponseObject, error) {
	list, err := h.opts.Store.ListIdentityProviders(ctx)
	if err != nil {
		return nil, err
	}
	out := api.ListLoginProviders200JSONResponse{}
	for _, p := range list {
		if p.Enabled {
			out = append(out, api.LoginProvider{Id: p.ID, Name: p.Name, Kind: api.IdentityProviderKind(p.Kind)})
		}
	}
	return out, nil
}

// User identities.

func (h *handlers) idpIndex(ctx context.Context) (map[string]store.IdentityProvider, error) {
	list, err := h.opts.Store.ListAllIdentityProviders(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[string]store.IdentityProvider, len(list))
	for _, p := range list {
		m[p.ID] = p
	}
	return m, nil
}

func toAPIIdentity(i store.UserIdentity, p store.IdentityProvider) api.UserIdentity {
	return api.UserIdentity{Id: i.ID, ProviderId: i.ProviderID, ProviderName: p.Name, ProviderKind: api.IdentityProviderKind(p.Kind),
		ExternalId: i.ExternalID, Username: i.Username, Email: nonEmpty(i.Email), CreatedAt: i.CreatedAt, LastLoginAt: i.LastLoginAt}
}

func (h *handlers) personUser(ctx context.Context, id string) (store.User, error) {
	u, err := h.opts.Store.GetUser(ctx, id)
	if isStoreNotFound(err) || (err == nil && u.Kind != store.UserKindUser) {
		return u, errNotFound
	}
	return u, err
}

func (h *handlers) ListUserIdentities(ctx context.Context, req api.ListUserIdentitiesRequestObject) (api.ListUserIdentitiesResponseObject, error) {
	if _, err := require(ctx, auth.PermUserManage); err != nil {
		return nil, err
	}
	if _, err := h.personUser(ctx, req.UserId); err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListIdentities(ctx, req.UserId)
	if err != nil {
		return nil, err
	}
	idx, err := h.idpIndex(ctx)
	if err != nil {
		return nil, err
	}
	out := make(api.ListUserIdentities200JSONResponse, 0, len(list))
	for _, i := range list {
		out = append(out, toAPIIdentity(i, idx[i.ProviderID]))
	}
	return out, nil
}

func (h *handlers) LinkUserIdentity(ctx context.Context, req api.LinkUserIdentityRequestObject) (api.LinkUserIdentityResponseObject, error) {
	pr, err := require(ctx, auth.PermUserManage)
	if err != nil {
		return nil, err
	}
	// Providers of the server need settings:manage; those of a cloud tenant
	// belong to its administrators.
	tenantIDP := false
	var p store.IdentityProvider
	if c, ok := h.activeCloud(ctx); ok && h.opts.Cloud.Enabled {
		if p, err = h.opts.Store.GetTenantIdentityProvider(ctx, c.TenantID, req.Body.ProviderId); err == nil {
			tenantIDP = true
		} else if !isStoreNotFound(err) {
			return nil, err
		}
	}
	if (tenantIDP && !pr.Grants.Has(auth.PermRoleManage)) || (!tenantIDP && !pr.Grants.Has(auth.PermSettingsManage)) {
		return nil, errForbidden
	}
	u, err := h.personUser(ctx, req.UserId)
	if err != nil {
		return nil, err
	}
	if tenantIDP {
		err = h.checkTenantLink(ctx, pr, p, u, strings.TrimSpace(req.Body.ExternalId))
	} else {
		p, err = h.opts.Store.GetIdentityProvider(ctx, req.Body.ProviderId)
	}
	if err != nil {
		if isStoreNotFound(err) {
			return nil, badRequest("Anmeldeanbieter nicht gefunden")
		}
		return nil, err
	}
	if err := h.checkAccountCovered(ctx, pr, u); err != nil {
		return nil, err
	}
	ext := strings.TrimSpace(req.Body.ExternalId)
	if ext == "" || len(ext) > 1024 {
		return nil, badRequest("Die externe Kennung muss 1–1024 Zeichen lang sein")
	}
	if p.Kind == store.IDPKindOIDC && !strings.Contains(ext, "|") {
		return nil, badRequest("Für OIDC lautet die externe Kennung <issuer>|<subject>")
	}
	i := store.UserIdentity{ID: uuid.NewString(), UserID: u.ID, ProviderID: p.ID, ExternalID: ext, CreatedAt: time.Now().UTC()}
	if err := h.opts.Store.CreateIdentity(ctx, i); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Dieses externe Konto ist bereits verknüpft")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "user.identity.link", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeSuccess, Details: map[string]any{"providerId": p.ID, "provider": p.Name, "externalId": ext}})
	return api.LinkUserIdentity201JSONResponse(toAPIIdentity(i, p)), nil
}

func (h *handlers) UnlinkUserIdentity(ctx context.Context, req api.UnlinkUserIdentityRequestObject) (api.UnlinkUserIdentityResponseObject, error) {
	if _, err := require(ctx, auth.PermUserManage); err != nil {
		return nil, err
	}
	u, err := h.personUser(ctx, req.UserId)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListIdentities(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(x store.UserIdentity) bool { return x.ID == req.IdentityId })
	if i < 0 {
		return nil, errStatus(http.StatusNotFound, "not_found", "Verknüpfung nicht gefunden")
	}
	if err := h.opts.Store.DeleteIdentity(ctx, u.ID, req.IdentityId); err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Verknüpfung nicht gefunden")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "user.identity.unlink", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeSuccess, Details: map[string]any{"providerId": list[i].ProviderID, "externalId": list[i].ExternalID}})
	return api.UnlinkUserIdentity204Response{}, nil
}
