package server

// OAuth 2.1 authorization server for the MCP endpoint (0.4.1), following
// the MCP authorization specification (protocol revision 2026-07-28): the
// MCP server publishes Protected Resource Metadata (RFC 9728), the
// authorization server metadata follows RFC 8414, clients identify
// themselves with Client ID Metadata Documents, PKCE with S256 is
// mandatory, tokens are bound to the resource <public URL>/mcp (RFC 8707)
// and refresh tokens rotate. A grant always works through an API token of
// a service account with the role Assistant: same rights, same approvals.

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/time/rate"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/oauth"
	"github.com/callmetechie/con10er/internal/store"
)

const (
	oauthAccessTTL  = time.Hour
	oauthRefreshTTL = 30 * 24 * time.Hour
	oauthCodeTTL    = 2 * time.Minute
	oauthRequestTTL = 10 * time.Minute
	// oauthCookie binds a pending request to the browser that started it.
	oauthCookie = "c10_oauth"
)

type oauthState struct {
	fetcher *oauth.Fetcher
	mu      sync.Mutex
	lim     map[string]*tokenLimiter
}

func (h *handlers) initOAuth() {
	d := &netguard.Dialer{Policy: h.opts.OAuthPolicy, Resolver: h.opts.OAuthResolver, Timeout: 5 * time.Second}
	hc := d.Client(8 * time.Second)
	if h.opts.OAuthRootCAs != nil {
		if t, ok := hc.Transport.(*http.Transport); ok {
			t.TLSClientConfig = &tls.Config{RootCAs: h.opts.OAuthRootCAs, MinVersion: tls.VersionTLS12}
		}
	}
	h.oauth = &oauthState{fetcher: &oauth.Fetcher{HTTP: hc}, lim: map[string]*tokenLimiter{}}
	if h.opts.Store == nil {
		return
	}
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-h.bg.Done():
				return
			case <-t.C:
			}
			if err := h.opts.Store.CleanupOAuth(h.bg, time.Now().UTC()); err != nil && h.bg.Err() == nil {
				h.log.ErrorContext(h.bg, "oauth cleanup", "error", err)
			}
			h.assistantHousekeeping(h.bg, time.Now().UTC())
		}
	}()
}

// allowOAuth limits requests per client IP and endpoint (perMin per minute).
func (h *handlers) allowOAuth(kind, ip string, perMin int) bool {
	s := h.oauth
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if len(s.lim) > 2000 {
		for k, v := range s.lim {
			if now.Sub(v.seen) > 10*time.Minute {
				delete(s.lim, k)
			}
		}
	}
	key := kind + ":" + ip
	tl := s.lim[key]
	if tl == nil {
		tl = &tokenLimiter{l: rate.NewLimiter(rate.Limit(float64(perMin)/60), min(perMin, 20))}
		s.lim[key] = tl
	}
	tl.seen = now
	return tl.l.Allow()
}

func (h *handlers) oauthIssuer(ctx context.Context) string { return h.publicURL(ctx) }

// mcpResource is the canonical URI of the MCP server (RFC 8707 audience).
func (h *handlers) mcpResource(ctx context.Context) string {
	return oauth.CanonicalResource(h.publicURL(ctx) + "/mcp")
}

func (h *handlers) resourceMetadataURL(ctx context.Context) string {
	return h.publicURL(ctx) + "/.well-known/oauth-protected-resource/mcp"
}

// mcpChallenge is the WWW-Authenticate value of 401 answers from /mcp.
func (h *handlers) mcpChallenge(ctx context.Context, errCode string) string {
	v := `Bearer realm="con10er", resource_metadata="` + h.resourceMetadataURL(ctx) + `", scope="` + oauth.Scope + `"`
	if errCode != "" {
		v += `, error="` + errCode + `"`
	}
	return v
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// allowCORS lets browser-based clients read the metadata and use the token
// endpoint. Nothing here relies on cookies.
func allowCORS(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, MCP-Protocol-Version")
		w.Header().Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	return false
}

// oauthResourceMetadata serves the Protected Resource Metadata (RFC 9728).
func (h *handlers) oauthResourceMetadata(w http.ResponseWriter, r *http.Request) {
	if allowCORS(w, r) {
		return
	}
	ctx := r.Context()
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 h.mcpResource(ctx),
		"authorization_servers":    []string{h.oauthIssuer(ctx)},
		"scopes_supported":         []string{oauth.Scope},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "CON10ER",
		"resource_documentation":   h.publicURL(ctx) + "/handbook/mcp/einrichten",
	})
}

// oauthServerMetadata serves the Authorization Server Metadata (RFC 8414).
func (h *handlers) oauthServerMetadata(w http.ResponseWriter, r *http.Request) {
	if allowCORS(w, r) {
		return
	}
	ctx := r.Context()
	iss := h.oauthIssuer(ctx)
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         iss,
		"authorization_endpoint":                         iss + "/oauth/authorize",
		"token_endpoint":                                 iss + "/oauth/token",
		"revocation_endpoint":                            iss + "/oauth/revoke",
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"scopes_supported":                               []string{oauth.Scope, oauth.OfflineAccess},
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
		"service_documentation":                          iss + "/handbook/mcp/einrichten",
	})
}

// oauthErrorPage sends the browser to the consent page with an error
// instead of to the client: used whenever the client or its redirect URI
// cannot be trusted (RFC 6749 4.1.2.1, draft CIMD 6.1).
func oauthErrorPage(w http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(w, r, "/oauth/consent?error="+url.QueryEscape(code), http.StatusFound)
}

// clientRedirect builds the redirect to the client with params, state and
// iss (RFC 9207).
func clientRedirect(redirectURI string, params url.Values, state, iss string) string {
	u, err := url.Parse(redirectURI)
	if err != nil {
		return ""
	}
	q := u.Query()
	for k, v := range params {
		q[k] = v
	}
	if state != "" {
		q.Set("state", state)
	}
	q.Set("iss", iss)
	u.RawQuery = q.Encode()
	return u.String()
}

// clientLookup fetches the client metadata and remembers it for the list
// of connected clients. code is the error code of the consent page.
func (h *handlers) clientLookup(ctx context.Context, clientID string) (*oauth.Client, string) {
	c, err := h.oauth.fetcher.Get(ctx, clientID)
	switch {
	case errors.Is(err, oauth.ErrInvalidClientID):
		return nil, "invalid_client_id"
	case errors.Is(err, oauth.ErrTransient):
		h.log.InfoContext(ctx, "client metadata unreachable", "client", clientID, "error", err)
		return nil, "client_unreachable"
	case err != nil:
		h.log.InfoContext(ctx, "client metadata refused", "client", clientID, "error", err)
		return nil, "client_invalid"
	}
	if h.opts.Store != nil {
		if err := h.opts.Store.UpsertOAuthClient(ctx, store.OAuthClient{ClientID: c.ClientID, Name: c.Name, URI: c.URI, Logo: c.Logo,
			RedirectURIs: c.RedirectURIs, FetchedAt: c.FetchedAt}); err != nil {
			h.log.ErrorContext(ctx, "store client metadata", "error", err)
		}
	}
	return c, ""
}

// oauthAuthorize is the authorization endpoint. It checks the client and
// the request, stores it and hands over to the consent page of the web
// interface, which uses the normal sign-in of CON10ER.
func (h *handlers) oauthAuthorize(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ri := reqFrom(ctx)
	if h.opts.Store == nil {
		http.Error(w, "not available", http.StatusServiceUnavailable)
		return
	}
	if !h.allowOAuth("authorize", ri.meta.IP, 30) {
		oauthErrorPage(w, r, "rate_limited")
		return
	}
	q := r.URL.Query()
	for _, k := range []string{"client_id", "redirect_uri", "response_type", "state", "code_challenge", "code_challenge_method", "resource", "scope"} {
		if len(q[k]) > 1 {
			oauthErrorPage(w, r, "invalid_request")
			return
		}
	}
	iss := h.oauthIssuer(ctx)
	clientID := q.Get("client_id")
	if _, err := oauth.ParseClientID(clientID); err != nil || clientID == iss || strings.HasPrefix(clientID, iss+"/") {
		oauthErrorPage(w, r, "invalid_client_id")
		return
	}
	c, code := h.clientLookup(ctx, clientID)
	if c == nil {
		oauthErrorPage(w, r, code)
		return
	}
	redirectURI := q.Get("redirect_uri")
	if redirectURI == "" && len(c.RedirectURIs) == 1 && !oauth.OnlyLoopback(c.RedirectURIs) {
		redirectURI = c.RedirectURIs[0] // OAuth 2.1 4.1.1: optional with a single registered URI
	}
	if redirectURI == "" || !oauth.MatchRedirect(c.RedirectURIs, redirectURI) {
		oauthErrorPage(w, r, "invalid_redirect_uri")
		return
	}
	// From here on, errors go back to the client.
	state := q.Get("state")
	fail := func(code, desc string) {
		// redirectURI matched a registered URI of the client (MatchRedirect).
		http.Redirect(w, r, clientRedirect(redirectURI, url.Values{"error": {code}, "error_description": {desc}}, state, iss), //nolint:gosec // G710: see above
			http.StatusFound)
	}
	switch {
	case q.Get("response_type") != "code":
		fail("unsupported_response_type", "only response_type=code is supported")
		return
	case q.Get("code_challenge_method") != "S256" || !oauth.ValidChallenge(q.Get("code_challenge")):
		fail("invalid_request", "PKCE with code_challenge_method=S256 is required")
		return
	case len(state) > 1024 || len(q.Get("scope")) > 1024:
		fail("invalid_request", "state or scope too long")
		return
	}
	resource := h.mcpResource(ctx)
	if v := q.Get("resource"); v != "" {
		if rv := oauth.CanonicalResource(v); rv != resource && rv != oauth.CanonicalResource(iss) {
			fail("invalid_target", "this server only issues tokens for "+resource)
			return
		}
	}
	browser := oauth.NewSecret("")
	now := time.Now().UTC()
	req := store.OAuthRequest{ID: uuid.NewString(), BrowserHash: oauth.Hash(browser), ClientID: c.ClientID, RedirectURI: redirectURI,
		State: state, CodeChallenge: q.Get("code_challenge"), Scope: oauth.GrantedScope(q.Get("scope")), Resource: resource,
		CreatedAt: now, ExpiresAt: now.Add(oauthRequestTTL)}
	if err := h.opts.Store.CreateOAuthRequest(ctx, req); err != nil {
		h.log.ErrorContext(ctx, "store oauth request", "error", err)
		oauthErrorPage(w, r, "server_error")
		return
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure follows CON10ER_COOKIE_SECURE like the session cookie
		Name: oauthCookie, Value: browser, Path: "/api/v1/oauth/requests/" + req.ID, HttpOnly: true, Secure: ri.secure,
		SameSite: http.SameSiteLaxMode, MaxAge: int(oauthRequestTTL / time.Second)})
	http.Redirect(w, r, "/oauth/consent?request="+url.QueryEscape(req.ID), http.StatusFound)
}

var errOAuthRequestGone = errStatus(http.StatusNotFound, "oauth_request_gone",
	"Die Anfrage ist abgelaufen, wurde schon beantwortet oder gehört zu einem anderen Browser. Starte die Verbindung im Client neu.")

// pendingOAuthRequest returns a request that is still open and belongs to
// this browser.
func (h *handlers) pendingOAuthRequest(ctx context.Context, id string) (store.OAuthRequest, error) {
	req, err := h.opts.Store.GetOAuthRequest(ctx, id)
	if isStoreNotFound(err) {
		return store.OAuthRequest{}, errOAuthRequestGone
	}
	if err != nil {
		return store.OAuthRequest{}, err
	}
	if !time.Now().Before(req.ExpiresAt) {
		return store.OAuthRequest{}, errOAuthRequestGone
	}
	ri := reqFrom(ctx)
	if ri.r == nil {
		return store.OAuthRequest{}, errOAuthRequestGone
	}
	ck, err := ri.r.Cookie(oauthCookie)
	if err != nil || subtle.ConstantTimeCompare([]byte(oauth.Hash(ck.Value)), []byte(req.BrowserHash)) != 1 {
		return store.OAuthRequest{}, errOAuthRequestGone
	}
	return req, nil
}

func clearOAuthCookie(ctx context.Context, id string) {
	ri := reqFrom(ctx)
	if ri.w == nil {
		return
	}
	http.SetCookie(ri.w, &http.Cookie{ //nolint:gosec // G124: see oauthAuthorize
		Name: oauthCookie, Value: "", Path: "/api/v1/oauth/requests/" + id, HttpOnly: true, Secure: ri.secure,
		SameSite: http.SameSiteLaxMode, MaxAge: -1})
}

func redirectHost(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u
	}
	return p.Host
}

func toClientInfo(clientID, name, uri, logo string) api.OAuthClientInfo {
	c := oauth.Client{ClientID: clientID}
	out := api.OAuthClientInfo{ClientId: clientID, Host: c.Host(), Name: name, Uri: nonEmpty(uri), Logo: nonEmpty(logo)}
	if out.Name == "" {
		out.Name = out.Host
	}
	return out
}

// assistantAccounts lists the usable service accounts with the role Assistant.
func (h *handlers) assistantAccounts(ctx context.Context) ([]api.User, error) {
	list, err := h.opts.Store.ListUsers(ctx, store.UserKindService)
	if err != nil {
		return nil, err
	}
	out := []api.User{}
	for _, u := range list {
		if u.Role == auth.RoleAssistant && !u.Disabled {
			out = append(out, toAPIUser(u))
		}
	}
	return out, nil
}

func (h *handlers) GetOAuthRequest(ctx context.Context, req api.GetOAuthRequestRequestObject) (api.GetOAuthRequestResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	r, err := h.pendingOAuthRequest(ctx, req.RequestId)
	if err != nil {
		return nil, err
	}
	c, code := h.clientLookup(ctx, r.ClientID)
	if c == nil {
		return nil, errStatus(http.StatusBadGateway, code, "Die Beschreibung des Clients ist nicht mehr abrufbar oder ungültig")
	}
	canConsent := p.Grants.Has(auth.PermTokenManage) && !p.Grants.MFASetupRequired
	out := api.OAuthConsentRequest{Id: r.ID, Client: toClientInfo(c.ClientID, c.Name, c.URI, c.Logo), RedirectUri: r.RedirectURI,
		RedirectHost: redirectHost(r.RedirectURI), LoopbackOnly: oauth.OnlyLoopback([]string{r.RedirectURI}), ExpiresAt: r.ExpiresAt,
		AssistantEnabled: h.assistantEnabled(ctx), CanConsent: canConsent, ServiceAccounts: []api.User{},
		SignedInAs: p.User.Username, AccessTokenMinutes: int(oauthAccessTTL / time.Minute), RefreshDays: int(oauthRefreshTTL / (24 * time.Hour))}
	if canConsent {
		if out.ServiceAccounts, err = h.assistantAccounts(ctx); err != nil {
			return nil, err
		}
	}
	if cfg, err := h.assistantConfig(ctx); err == nil {
		out.Access = api.AssistantAccess(cfg.access())
	}
	out.AutoAccount = h.autoAccountName(ctx, p, store.AssistantAccountOAuth, c.ClientID, c.Name)
	if t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), p.Grants.Tenant()); err == nil {
		out.TenantName = nonEmpty(t.Name)
	}
	return api.GetOAuthRequest200JSONResponse(out), nil
}

func (h *handlers) ApproveOAuthRequest(ctx context.Context, req api.ApproveOAuthRequestRequestObject) (api.ApproveOAuthRequestResponseObject, error) {
	p, err := require(ctx, auth.PermTokenManage)
	if err != nil {
		return nil, err
	}
	if p.Token != nil {
		return nil, errSessionRequired
	}
	r, err := h.pendingOAuthRequest(ctx, req.RequestId)
	if err != nil {
		return nil, err
	}
	if !h.assistantEnabled(ctx) {
		return nil, errStatus(http.StatusServiceUnavailable, "assistant_disabled", "Der KI-Assistent ist per Not-Aus abgeschaltet")
	}
	b := req.Body
	var sa store.User
	switch name := strings.TrimSpace(deref(b.NewServiceAccountName)); {
	case name != "":
		if err := h.checkRoleGrant(ctx, p.Grants, auth.RoleAssistant); err != nil {
			return nil, err
		}
		u, err := h.opts.Auth.CreateServiceAccount(ctx, name, "", auth.RoleAssistant)
		if err != nil {
			if errors.Is(err, store.ErrConflict) {
				return nil, errStatus(http.StatusConflict, "conflict", "Dieser Name ist bereits vergeben")
			}
			if msg, ok := validationMessage(err); ok {
				return nil, badRequest(msg)
			}
			return nil, err
		}
		h.audit(ctx, auditEntry{Action: "service_account.create", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
			Outcome: outcomeSuccess, Details: map[string]any{"role": u.Role, "oauthClient": r.ClientID}})
		sa = u
	case deref(b.ServiceAccountId) != "":
		u, err := h.serviceAccount(ctx, deref(b.ServiceAccountId))
		if err != nil {
			return nil, err
		}
		if u.Role != auth.RoleAssistant || u.Disabled {
			return nil, badRequest("Nur aktive Dienstkonten mit der Rolle Assistent können einem Client zugeordnet werden")
		}
		sa = u
	default:
		// The usual way: the account of this client, created on first use.
		name := redirectHost(r.ClientID)
		if c, _ := h.clientLookup(ctx, r.ClientID); c != nil {
			name = c.Name
		}
		u, err := h.ensureAssistantAccount(ctx, p, store.AssistantAccountOAuth, r.ClientID, name)
		if err != nil {
			return nil, err
		}
		sa = u
	}
	if r, err = h.opts.Store.TakeOAuthRequest(ctx, r.ID); err != nil {
		if isStoreNotFound(err) {
			return nil, errOAuthRequestGone
		}
		return nil, err
	}
	clearOAuthCookie(ctx, r.ID)
	tenant := p.Grants.Tenant()
	if tenant == "" {
		tenant = sa.TenantID
	}
	raw := oauth.NewSecret(oauth.CodePrefix)
	now := time.Now().UTC()
	if err := h.opts.Store.CreateOAuthCode(ctx, store.OAuthCode{CodeHash: oauth.Hash(raw), ClientID: r.ClientID, RedirectURI: r.RedirectURI,
		CodeChallenge: r.CodeChallenge, Scope: r.Scope, Resource: r.Resource, UserID: sa.ID, TenantID: tenant, ApprovedBy: p.User.Username,
		CreatedAt: now, ExpiresAt: now.Add(oauthCodeTTL)}); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "oauth.consent", ResourceType: "oauth_client", ResourceID: r.ClientID, ResourceName: redirectHost(r.ClientID),
		Outcome: outcomeSuccess, Details: map[string]any{"serviceAccount": sa.Username, "redirectHost": redirectHost(r.RedirectURI), "scope": r.Scope}})
	return api.ApproveOAuthRequest200JSONResponse{RedirectUrl: clientRedirect(r.RedirectURI, url.Values{"code": {raw}}, r.State, h.oauthIssuer(ctx))}, nil
}

func (h *handlers) DenyOAuthRequest(ctx context.Context, req api.DenyOAuthRequestRequestObject) (api.DenyOAuthRequestResponseObject, error) {
	if _, err := requireSession(ctx); err != nil {
		return nil, err
	}
	r, err := h.pendingOAuthRequest(ctx, req.RequestId)
	if err != nil {
		return nil, err
	}
	if r, err = h.opts.Store.TakeOAuthRequest(ctx, r.ID); err != nil {
		if isStoreNotFound(err) {
			return nil, errOAuthRequestGone
		}
		return nil, err
	}
	clearOAuthCookie(ctx, r.ID)
	h.audit(ctx, auditEntry{Action: "oauth.deny", ResourceType: "oauth_client", ResourceID: r.ClientID, ResourceName: redirectHost(r.ClientID),
		Outcome: outcomeSuccess, Details: map[string]any{"redirectHost": redirectHost(r.RedirectURI)}})
	return api.DenyOAuthRequest200JSONResponse{RedirectUrl: clientRedirect(r.RedirectURI,
		url.Values{"error": {"access_denied"}, "error_description": {"the user refused the request"}}, r.State, h.oauthIssuer(ctx))}, nil
}

func toAPIGrant(g store.OAuthGrant) api.OAuthGrant {
	return api.OAuthGrant{Id: g.ID, Client: toClientInfo(g.ClientID, g.ClientName, g.ClientURI, g.ClientLogo), ServiceAccountId: g.UserID,
		ServiceAccountName: g.UserName, ApprovedBy: g.ApprovedBy, RedirectHost: redirectHost(g.RedirectURI), CreatedAt: g.CreatedAt,
		LastUsedAt: g.LastUsedAt, LastUsedIp: nonEmpty(g.LastUsedIP), ExpiresAt: g.ExpiresAt}
}

func (h *handlers) ListOAuthGrants(ctx context.Context, _ api.ListOAuthGrantsRequestObject) (api.ListOAuthGrantsResponseObject, error) {
	if _, err := require(ctx, auth.PermTokenManage); err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListOAuthGrants(ctx)
	if err != nil {
		return nil, err
	}
	out := make(api.ListOAuthGrants200JSONResponse, 0, len(list))
	for _, g := range list {
		out = append(out, toAPIGrant(g))
	}
	return out, nil
}

func (h *handlers) RevokeOAuthGrant(ctx context.Context, req api.RevokeOAuthGrantRequestObject) (api.RevokeOAuthGrantResponseObject, error) {
	if _, err := require(ctx, auth.PermTokenManage); err != nil {
		return nil, err
	}
	g, err := h.opts.Store.GetOAuthGrant(ctx, req.GrantId)
	if err == nil {
		err = h.opts.Store.DeleteOAuthGrant(ctx, g.ID)
	}
	if isStoreNotFound(err) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Verbundener Client nicht gefunden")
	}
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "oauth.revoke", ResourceType: "oauth_client", ResourceID: g.ClientID, ResourceName: redirectHost(g.ClientID),
		Outcome: outcomeSuccess, Details: map[string]any{"serviceAccount": g.UserName, "grantId": g.ID, "tokenId": g.APITokenID}})
	return api.RevokeOAuthGrant204Response{}, nil
}

// Token endpoint (OAuth 2.1 section 3.2).

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

func oauthFail(w http.ResponseWriter, status int, code, desc string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
}

func (h *handlers) oauthToken(w http.ResponseWriter, r *http.Request) {
	if allowCORS(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	ctx := r.Context()
	if h.opts.Store == nil || h.opts.Auth == nil {
		oauthFail(w, http.StatusServiceUnavailable, "temporarily_unavailable", "not available")
		return
	}
	if !h.allowOAuth("token", reqFrom(ctx).meta.IP, 60) {
		w.Header().Set("Retry-After", "10")
		oauthFail(w, http.StatusTooManyRequests, "temporarily_unavailable", "rate limit exceeded")
		return
	}
	ct, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	if !strings.EqualFold(strings.TrimSpace(ct), "application/x-www-form-urlencoded") {
		oauthFail(w, http.StatusBadRequest, "invalid_request", "use application/x-www-form-urlencoded")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		oauthFail(w, http.StatusBadRequest, "invalid_request", "malformed body")
		return
	}
	f := r.PostForm
	for k, v := range f {
		if len(v) > 1 {
			oauthFail(w, http.StatusBadRequest, "invalid_request", "parameter "+k+" repeated")
			return
		}
	}
	// Public clients only: client authentication is an error (CIMD 5).
	if r.Header.Get("Authorization") != "" || f.Get("client_secret") != "" || f.Get("client_assertion") != "" {
		oauthFail(w, http.StatusUnauthorized, "invalid_client", "this server supports only public clients (token_endpoint_auth_method none)")
		return
	}
	if f.Get("client_id") == "" {
		oauthFail(w, http.StatusUnauthorized, "invalid_client", "client_id missing")
		return
	}
	if !h.assistantEnabled(ctx) {
		w.Header().Set("Retry-After", "60")
		oauthFail(w, http.StatusServiceUnavailable, "temporarily_unavailable", "the assistant is switched off (kill switch)")
		return
	}
	if v := f.Get("resource"); v != "" && oauth.CanonicalResource(v) != h.mcpResource(ctx) &&
		oauth.CanonicalResource(v) != oauth.CanonicalResource(h.oauthIssuer(ctx)) {
		oauthFail(w, http.StatusBadRequest, "invalid_target", "this server only issues tokens for "+h.mcpResource(ctx))
		return
	}
	switch f.Get("grant_type") {
	case "authorization_code":
		h.exchangeCode(w, r, f)
	case "refresh_token":
		h.refreshGrant(w, r, f)
	default:
		oauthFail(w, http.StatusBadRequest, "unsupported_grant_type", "use authorization_code or refresh_token")
	}
}

// oauthActor puts the service account and API token of a grant into ctx,
// so audit entries name them like an API token request.
func oauthActor(ctx context.Context, u store.User, tok store.APIToken, clientID string) context.Context {
	return context.WithValue(ctx, ctxPrincipal, &principal{User: u, Token: &tok, OAuthClient: clientID})
}

// grantAccount loads the API token and service account of a grant and
// checks that they are still usable.
func (h *handlers) grantAccount(ctx context.Context, tokenID string) (store.User, store.APIToken, bool) {
	ctx = store.Unscoped(ctx)
	tok, err := h.opts.Store.GetAPIToken(ctx, tokenID)
	if err != nil || (tok.ExpiresAt != nil && !time.Now().Before(*tok.ExpiresAt)) {
		return store.User{}, store.APIToken{}, false
	}
	u, err := h.opts.Store.GetUser(ctx, tok.UserID)
	if err != nil || u.Disabled || u.Kind != store.UserKindService {
		return store.User{}, store.APIToken{}, false
	}
	return u, tok, true
}

func (h *handlers) newTokenPair(now time.Time) (access, refresh string, toks []store.OAuthToken) {
	access, refresh = oauth.NewSecret(oauth.AccessPrefix), oauth.NewSecret(oauth.RefreshPrefix)
	toks = []store.OAuthToken{
		{TokenHash: oauth.Hash(access), Kind: store.OAuthAccess, CreatedAt: now, ExpiresAt: now.Add(oauthAccessTTL)},
		{TokenHash: oauth.Hash(refresh), Kind: store.OAuthRefresh, CreatedAt: now, ExpiresAt: now.Add(oauthRefreshTTL)},
	}
	return access, refresh, toks
}

func tokenName(clientName, host string) string {
	n := "OAuth: " + clientName
	if clientName == "" || clientName == host {
		n = "OAuth: " + host
	} else if host != "" {
		n += " (" + host + ")"
	}
	if utf8.RuneCountInString(n) > 64 {
		n = string([]rune(n)[:63]) + "…"
	}
	return n
}

func (h *handlers) exchangeCode(w http.ResponseWriter, r *http.Request, f url.Values) {
	ctx := r.Context()
	now := time.Now().UTC()
	hash := oauth.Hash(f.Get("code"))
	c, err := h.opts.Store.RedeemOAuthCode(ctx, hash, now)
	switch {
	case errors.Is(err, store.ErrOAuthReuse):
		h.audit(ctx, auditEntry{Action: "oauth.code_reuse", ResourceType: "oauth_client", ResourceID: c.ClientID,
			ResourceName: redirectHost(c.ClientID), Outcome: outcomeDenied, Details: map[string]any{"grantId": c.GrantID}})
		oauthFail(w, http.StatusBadRequest, "invalid_grant", "authorization code already used; the tokens issued for it are revoked")
		return
	case isStoreNotFound(err):
		oauthFail(w, http.StatusBadRequest, "invalid_grant", "unknown authorization code")
		return
	case err != nil:
		h.log.ErrorContext(ctx, "redeem code", "error", err)
		oauthFail(w, http.StatusInternalServerError, "server_error", "internal error")
		return
	}
	switch {
	case !now.Before(c.ExpiresAt):
		oauthFail(w, http.StatusBadRequest, "invalid_grant", "authorization code expired")
		return
	case f.Get("client_id") != c.ClientID:
		oauthFail(w, http.StatusBadRequest, "invalid_grant", "authorization code was issued to another client")
		return
	case f.Get("redirect_uri") != "" && f.Get("redirect_uri") != c.RedirectURI: // optional in OAuth 2.1 (10.2)
		oauthFail(w, http.StatusBadRequest, "invalid_grant", "redirect_uri does not match the authorization request")
		return
	case !oauth.VerifyPKCE(f.Get("code_verifier"), c.CodeChallenge):
		oauthFail(w, http.StatusBadRequest, "invalid_grant", "code_verifier does not match the code_challenge")
		return
	}
	u, err := h.opts.Store.GetUser(store.Unscoped(ctx), c.UserID)
	if err != nil || u.Disabled || u.Kind != store.UserKindService {
		oauthFail(w, http.StatusBadRequest, "invalid_grant", "the service account is no longer usable")
		return
	}
	host := redirectHost(c.ClientID)
	clientName := host
	if cl, code := h.clientLookup(ctx, c.ClientID); cl != nil {
		clientName = cl.Name
	} else if code != "client_unreachable" {
		oauthFail(w, http.StatusUnauthorized, "invalid_client", "the client metadata document is no longer valid")
		return
	}
	exp := now.Add(oauthRefreshTTL)
	tok := store.APIToken{ID: uuid.NewString(), UserID: u.ID, Name: tokenName(clientName, host), Prefix: oauth.AccessPrefix + "oauth",
		TokenHash: oauth.Hash(oauth.NewSecret("unused_")), ExpiresAt: &exp, CreatedAt: now, CreatedBy: c.ApprovedBy, TenantID: c.TenantID,
		OwnerName: u.Username, OwnerKind: u.Kind}
	g := store.OAuthGrant{ID: uuid.NewString(), TenantID: c.TenantID, APITokenID: tok.ID, UserID: u.ID, ClientID: c.ClientID,
		ClientName: clientName, RedirectURI: c.RedirectURI, Scope: c.Scope, Resource: c.Resource, ApprovedBy: c.ApprovedBy,
		CreatedAt: now, ExpiresAt: exp}
	access, refresh, toks := h.newTokenPair(now)
	for i := range toks {
		toks[i].GrantID = g.ID
	}
	if err := h.opts.Store.CreateOAuthGrant(ctx, tok, g, hash, toks); err != nil {
		h.log.ErrorContext(ctx, "create oauth grant", "error", err)
		oauthFail(w, http.StatusInternalServerError, "server_error", "internal error")
		return
	}
	actx := oauthActor(ctx, u, tok, c.ClientID)
	h.audit(actx, auditEntry{Action: "oauth.token.issue", ResourceType: "oauth_client", ResourceID: c.ClientID, ResourceName: host,
		Outcome: outcomeSuccess, Details: map[string]any{"grantId": g.ID, "approvedBy": c.ApprovedBy}})
	writeJSON(w, http.StatusOK, tokenResponse{AccessToken: access, TokenType: "Bearer", ExpiresIn: int(oauthAccessTTL / time.Second),
		RefreshToken: refresh, Scope: c.Scope})
}

func (h *handlers) refreshGrant(w http.ResponseWriter, r *http.Request, f url.Values) {
	ctx := r.Context()
	now := time.Now().UTC()
	hash := oauth.Hash(f.Get("refresh_token"))
	t, g, err := h.opts.Store.LookupOAuthToken(ctx, hash)
	if err != nil || t.Kind != store.OAuthRefresh {
		if err != nil && !isStoreNotFound(err) {
			h.log.ErrorContext(ctx, "lookup refresh token", "error", err)
			oauthFail(w, http.StatusInternalServerError, "server_error", "internal error")
			return
		}
		oauthFail(w, http.StatusBadRequest, "invalid_grant", "unknown or revoked refresh token")
		return
	}
	if f.Get("client_id") != g.ClientID {
		oauthFail(w, http.StatusBadRequest, "invalid_grant", "refresh token was issued to another client")
		return
	}
	if !now.Before(t.ExpiresAt) || !now.Before(g.ExpiresAt) {
		oauthFail(w, http.StatusBadRequest, "invalid_grant", "refresh token expired")
		return
	}
	if s := f.Get("scope"); s != "" && !slices.Contains(strings.Fields(g.Scope), oauth.Scope) {
		oauthFail(w, http.StatusBadRequest, "invalid_scope", "scope exceeds the grant")
		return
	}
	u, tok, ok := h.grantAccount(ctx, g.APITokenID)
	actx := ctx
	if ok {
		actx = oauthActor(ctx, u, tok, g.ClientID)
	}
	access, refresh, toks := h.newTokenPair(now)
	err = h.opts.Store.RotateOAuthRefresh(ctx, hash, now, now.Add(oauthRefreshTTL), toks)
	switch {
	case errors.Is(err, store.ErrOAuthReuse):
		h.audit(actx, auditEntry{Action: "oauth.refresh_reuse", ResourceType: "oauth_client", ResourceID: g.ClientID,
			ResourceName: redirectHost(g.ClientID), Outcome: outcomeDenied, Details: map[string]any{"grantId": g.ID,
				"serviceAccount": g.UserName, "reason": "refresh token reused: grant revoked"}})
		oauthFail(w, http.StatusBadRequest, "invalid_grant", "refresh token already used; all tokens of this grant are revoked")
		return
	case isStoreNotFound(err):
		oauthFail(w, http.StatusBadRequest, "invalid_grant", "unknown or revoked refresh token")
		return
	case err != nil:
		h.log.ErrorContext(ctx, "rotate refresh token", "error", err)
		oauthFail(w, http.StatusInternalServerError, "server_error", "internal error")
		return
	}
	if !ok {
		// The account was disabled or the token deleted: end the grant.
		_ = h.opts.Store.RevokeOAuthGrant(ctx, g.ID)
		oauthFail(w, http.StatusBadRequest, "invalid_grant", "the service account is no longer usable")
		return
	}
	writeJSON(w, http.StatusOK, tokenResponse{AccessToken: access, TokenType: "Bearer", ExpiresIn: int(oauthAccessTTL / time.Second),
		RefreshToken: refresh, Scope: g.Scope})
}

// oauthRevoke is the revocation endpoint (RFC 7009). Revoking a refresh
// token ends the whole grant.
func (h *handlers) oauthRevoke(w http.ResponseWriter, r *http.Request) {
	if allowCORS(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	if h.opts.Store == nil {
		oauthFail(w, http.StatusServiceUnavailable, "temporarily_unavailable", "not available")
		return
	}
	if !h.allowOAuth("token", reqFrom(ctx).meta.IP, 60) {
		oauthFail(w, http.StatusTooManyRequests, "temporarily_unavailable", "rate limit exceeded")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		oauthFail(w, http.StatusBadRequest, "invalid_request", "malformed body")
		return
	}
	raw := r.PostForm.Get("token")
	if raw == "" {
		oauthFail(w, http.StatusBadRequest, "invalid_request", "token missing")
		return
	}
	t, g, err := h.opts.Store.LookupOAuthToken(ctx, oauth.Hash(raw))
	if err == nil && (r.PostForm.Get("client_id") == "" || r.PostForm.Get("client_id") == g.ClientID) {
		if t.Kind == store.OAuthRefresh {
			if err := h.opts.Store.RevokeOAuthGrant(ctx, g.ID); err == nil {
				actx := ctx
				if u, tok, ok := h.grantAccount(ctx, g.APITokenID); ok {
					actx = oauthActor(ctx, u, tok, g.ClientID)
				}
				h.audit(actx, auditEntry{Action: "oauth.revoke", ResourceType: "oauth_client", ResourceID: g.ClientID,
					ResourceName: redirectHost(g.ClientID), Outcome: outcomeSuccess, Details: map[string]any{"grantId": g.ID, "by": "client"}})
			}
		} else {
			_ = h.opts.Store.DeleteOAuthToken(ctx, t.TokenHash)
		}
	}
	w.WriteHeader(http.StatusOK)
}

// authenticateOAuth resolves an OAuth access token for /mcp: not expired,
// issued for this MCP server (audience), grant and API token still valid.
func (h *handlers) authenticateOAuth(ctx context.Context, raw, ip string) (store.User, store.APIToken, store.OAuthGrant, error) {
	t, g, err := h.opts.Store.LookupOAuthToken(ctx, oauth.Hash(raw))
	if isStoreNotFound(err) {
		return store.User{}, store.APIToken{}, store.OAuthGrant{}, auth.ErrInvalidToken
	}
	if err != nil {
		return store.User{}, store.APIToken{}, store.OAuthGrant{}, err
	}
	now := time.Now().UTC()
	if t.Kind != store.OAuthAccess || !now.Before(t.ExpiresAt) || oauth.CanonicalResource(g.Resource) != h.mcpResource(ctx) {
		return store.User{}, store.APIToken{}, store.OAuthGrant{}, auth.ErrInvalidToken
	}
	u, tok, ok := h.grantAccount(ctx, g.APITokenID)
	if !ok {
		return store.User{}, store.APIToken{}, store.OAuthGrant{}, auth.ErrInvalidToken
	}
	if g.LastUsedAt == nil || now.Sub(*g.LastUsedAt) > time.Minute || g.LastUsedIP != ip {
		_ = h.opts.Store.TouchOAuthGrant(ctx, g.ID, now, ip)
		_ = h.opts.Store.TouchAPIToken(ctx, tok.ID, now, ip)
	}
	return u, tok, g, nil
}
