package server

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/netguard"
)

// cimdServer serves a Client ID Metadata Document over TLS.
type cimdServer struct {
	srv  *httptest.Server
	hits atomic.Int32
	doc  func(clientID string) map[string]any
}

const testRedirect = "https://claude.example/api/mcp/auth_callback"

func newCIMDServer(t *testing.T) *cimdServer {
	c := &cimdServer{}
	c.doc = func(clientID string) map[string]any {
		return map[string]any{"client_id": clientID, "client_name": "Test Client", "client_uri": "https://claude.example",
			"redirect_uris":              []string{testRedirect, "http://127.0.0.1/callback", "http://localhost/callback"},
			"grant_types":                []string{"authorization_code", "refresh_token"},
			"response_types":             []string{"code"},
			"token_endpoint_auth_method": "none"}
	}
	c.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(c.doc(c.srv.URL + r.URL.Path))
	}))
	t.Cleanup(c.srv.Close)
	return c
}

func (c *cimdServer) clientID() string { return c.srv.URL + "/oauth/client.json" }

// newOAuthEnv starts a server that may fetch documents from the test
// server on 127.0.0.1 (and nothing else on internal addresses).
func newOAuthEnv(t *testing.T, c *cimdServer, allow bool) *env {
	return newEnvWith(t, func(o *Options) {
		pool := x509.NewCertPool()
		pool.AddCert(c.srv.Certificate())
		o.OAuthRootCAs = pool
		if allow {
			o.OAuthPolicy = netguard.Policy{AllowHosts: []string{"127.0.0.1"}}
		}
	})
}

type pkce struct{ verifier, challenge string }

func newPKCE() pkce {
	v := strings.Repeat("v", 20) + "-verifier-0123456789abcdefghij"
	sum := sha256.Sum256([]byte(v))
	return pkce{v, base64.RawURLEncoding.EncodeToString(sum[:])}
}

// noFollow returns a copy of the client's HTTP client that does not follow
// redirects (same cookie jar).
func (c *cl) noFollow() *http.Client {
	hc := *c.h
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &hc
}

func (e *env) authorizeURL(clientID, redirect string, p pkce, extra url.Values) string {
	q := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect}, "state": {"st-1"},
		"code_challenge": {p.challenge}, "code_challenge_method": {"S256"}, "resource": {e.srv.URL + "/mcp"}, "scope": {"mcp"}}
	for k, v := range extra {
		q[k] = v
	}
	return e.srv.URL + "/oauth/authorize?" + q.Encode()
}

// authorize runs /oauth/authorize in the browser of c and returns where it
// sends the browser.
func (e *env) authorize(c *cl, u string) *url.URL {
	e.t.Helper()
	res, err := c.noFollow().Get(u)
	if err != nil {
		e.t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusFound {
		e.t.Fatalf("authorize: %d", res.StatusCode)
	}
	loc, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		e.t.Fatal(err)
	}
	return loc
}

type tokenReply struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
}

func (e *env) tokenRequest(form url.Values) (int, tokenReply) {
	e.t.Helper()
	res, err := http.PostForm(e.srv.URL+"/oauth/token", form)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var out tokenReply
	data, _ := io.ReadAll(res.Body)
	_ = json.Unmarshal(data, &out)
	if res.Header.Get("Cache-Control") != "no-store" {
		e.t.Errorf("token response without no-store")
	}
	return res.StatusCode, out
}

// consent runs authorize → consent → code for the admin and returns the
// code.
func (e *env) consent(admin *cl, clientID string, p pkce, body api.OAuthApproveRequest) string {
	e.t.Helper()
	loc := e.authorize(admin, e.authorizeURL(clientID, testRedirect, p, nil))
	id := loc.Query().Get("request")
	if loc.Path != "/oauth/consent" || id == "" {
		e.t.Fatalf("authorize location: %s", loc)
	}
	var out api.OAuthRedirect
	if code := admin.do("POST", "/oauth/requests/"+id+"/approve", body, &out); code != 200 {
		e.t.Fatalf("approve: %d", code)
	}
	ru, _ := url.Parse(out.RedirectUrl)
	if ru.Host != "claude.example" || ru.Query().Get("state") != "st-1" || ru.Query().Get("iss") != e.srv.URL || ru.Query().Get("code") == "" {
		e.t.Fatalf("redirect: %s", out.RedirectUrl)
	}
	return ru.Query().Get("code")
}

func (e *env) exchange(clientID, code string, p pkce) tokenReply {
	e.t.Helper()
	status, tr := e.tokenRequest(url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID},
		"code_verifier": {p.verifier}, "resource": {e.srv.URL + "/mcp"}}) // redirect_uri is optional in OAuth 2.1
	if status != 200 || tr.TokenType != "Bearer" || !strings.HasPrefix(tr.AccessToken, "c10o_") || !strings.HasPrefix(tr.RefreshToken, "c10r_") ||
		tr.ExpiresIn != 3600 {
		e.t.Fatalf("token: %d %+v", status, tr)
	}
	return tr
}

func TestOAuthMetadata(t *testing.T) {
	c := newCIMDServer(t)
	e := newOAuthEnv(t, c, true)
	res, err := http.Post(e.srv.URL+"/mcp", "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	want := `resource_metadata="` + e.srv.URL + `/.well-known/oauth-protected-resource/mcp"`
	if res.StatusCode != 401 || !strings.Contains(res.Header.Get("WWW-Authenticate"), want) ||
		!strings.Contains(res.Header.Get("WWW-Authenticate"), `scope="mcp"`) {
		t.Fatalf("401: %d %q", res.StatusCode, res.Header.Get("WWW-Authenticate"))
	}
	get := func(path string, out any) {
		t.Helper()
		res, err := http.Get(e.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != 200 || res.Header.Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("%s: %d", path, res.StatusCode)
		}
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource"} {
		var prm struct {
			Resource             string   `json:"resource"`
			AuthorizationServers []string `json:"authorization_servers"`
			Scopes               []string `json:"scopes_supported"`
		}
		get(p, &prm)
		if prm.Resource != e.srv.URL+"/mcp" || len(prm.AuthorizationServers) != 1 || prm.AuthorizationServers[0] != e.srv.URL ||
			len(prm.Scopes) != 1 || prm.Scopes[0] != "mcp" {
			t.Fatalf("%s: %+v", p, prm)
		}
	}
	var as map[string]any
	get("/.well-known/oauth-authorization-server", &as)
	if as["issuer"] != e.srv.URL || as["authorization_endpoint"] != e.srv.URL+"/oauth/authorize" ||
		as["token_endpoint"] != e.srv.URL+"/oauth/token" || as["client_id_metadata_document_supported"] != true ||
		as["authorization_response_iss_parameter_supported"] != true {
		t.Fatalf("as metadata: %v", as)
	}
	for k, v := range map[string]string{"code_challenge_methods_supported": "S256", "token_endpoint_auth_methods_supported": "none"} {
		l, _ := as[k].([]any)
		if len(l) != 1 || l[0] != v {
			t.Fatalf("%s: %v", k, as[k])
		}
	}
}

func TestOAuthFlow(t *testing.T) {
	c := newCIMDServer(t)
	e := newOAuthEnv(t, c, true)
	admin := e.admin()
	clientID := c.clientID()
	p := newPKCE()

	// Authorization request → consent page of this browser.
	loc := e.authorize(admin, e.authorizeURL(clientID, testRedirect, p, nil))
	id := loc.Query().Get("request")
	var req api.OAuthConsentRequest
	if code := admin.do("GET", "/oauth/requests/"+id, nil, &req); code != 200 || req.Client.Name != "Test Client" ||
		req.Client.Host != strings.TrimPrefix(c.srv.URL, "https://") || req.RedirectHost != "claude.example" || req.LoopbackOnly ||
		!req.CanConsent || !req.AssistantEnabled || req.AccessTokenMinutes != 60 || req.RefreshDays != 30 {
		t.Fatalf("request: %d %+v", code, req)
	}
	// Another browser (no cookie) cannot see or answer it.
	other := e.client()
	other.do("POST", "/auth/login", api.LoginRequest{Username: ptr("admin"), Password: "admin password 1"}, nil)
	if code := other.do("GET", "/oauth/requests/"+id, nil, nil); code != 404 {
		t.Fatalf("other browser: %d", code)
	}
	if code := other.do("POST", "/oauth/requests/"+id+"/approve", api.OAuthApproveRequest{NewServiceAccountName: ptr("x")}, nil); code != 404 {
		t.Fatalf("other browser approves: %d", code)
	}
	// Only accounts with the role Assistant.
	var op api.User
	admin.do("POST", "/service-accounts", api.CreateServiceAccountRequest{Name: "ops-bot", Role: auth.RoleOperator}, &op)
	if code := admin.do("POST", "/oauth/requests/"+id+"/approve", api.OAuthApproveRequest{ServiceAccountId: &op.Id}, nil); code != 400 {
		t.Fatalf("operator account: %d", code)
	}
	var out api.OAuthRedirect
	if code := admin.do("POST", "/oauth/requests/"+id+"/approve", api.OAuthApproveRequest{NewServiceAccountName: ptr("claude-ai")}, &out); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	if code := admin.do("POST", "/oauth/requests/"+id+"/approve", api.OAuthApproveRequest{NewServiceAccountName: ptr("claude-2")}, nil); code != 404 {
		t.Fatalf("second answer: %d", code)
	}
	ru, _ := url.Parse(out.RedirectUrl)
	code := ru.Query().Get("code")

	// Token request: wrong verifier, wrong redirect URI, then right.
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID}, "redirect_uri": {testRedirect},
		"code_verifier": {"x" + p.verifier}}
	if status, tr := e.tokenRequest(form); status != 400 || tr.Error != "invalid_grant" {
		t.Fatalf("wrong verifier: %d %+v", status, tr)
	}
	// The code is used up by the failed attempt (single use); a new flow.
	code = e.consent(admin, clientID, p, api.OAuthApproveRequest{ServiceAccountId: ptr(e.serviceAccountID(admin, "claude-ai"))})
	form.Set("code", code)
	form.Set("code_verifier", p.verifier)
	form.Set("redirect_uri", "https://claude.example/other")
	if status, tr := e.tokenRequest(form); status != 400 || tr.Error != "invalid_grant" {
		t.Fatalf("wrong redirect: %d %+v", status, tr)
	}
	code = e.consent(admin, clientID, p, api.OAuthApproveRequest{ServiceAccountId: ptr(e.serviceAccountID(admin, "claude-ai"))})
	form.Set("code", code)
	form.Set("redirect_uri", testRedirect)
	form.Set("resource", "https://elsewhere.example/mcp")
	if status, tr := e.tokenRequest(form); status != 400 || tr.Error != "invalid_target" {
		t.Fatalf("wrong resource: %d %+v", status, tr)
	}
	tr := e.exchange(clientID, code, p)
	if tr.Scope != "mcp" {
		t.Fatalf("scope %q", tr.Scope)
	}

	// The access token works like an API token of the service account.
	if code, r := e.mcpCall(tr.AccessToken, "tools/list", nil, 1); code != 200 || r.Error != nil {
		t.Fatalf("tools/list: %d %+v", code, r.Error)
	}
	res := e.mcpTool(tr.AccessToken, "container_restart", map[string]any{"environmentId": e.envID, "containerId": "x"})
	var created struct {
		ApprovalID string `json:"approvalId"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &created); err != nil || created.ApprovalID == "" {
		t.Fatalf("change needs approval: %+v", res)
	}
	var appr api.ApprovalRequest
	admin.do("GET", "/approvals/"+created.ApprovalID, nil, &appr)
	if appr.RequestedBy != "claude-ai" || appr.Status != api.ApprovalStatusPending {
		t.Fatalf("approval: %+v", appr)
	}
	// Not usable on the REST API (audience is /mcp).
	if code := e.withToken(tr.AccessToken).do("GET", "/environments", nil, nil); code != 401 {
		t.Fatalf("oauth token on REST API: %d", code)
	}
	var audit api.AuditPage
	admin.do("GET", "/audit?action=oauth.consent", nil, &audit)
	if len(audit.Items) != 3 {
		t.Fatalf("consent audit: %d", len(audit.Items))
	}
	admin.do("GET", "/audit?action=approval.request", nil, &audit)
	found := false
	for _, it := range audit.Items {
		if it.Details != nil && (*it.Details)["oauthClient"] == clientID {
			found = true
		}
	}
	if !found {
		t.Fatalf("approval audit without oauth client: %+v", audit.Items)
	}

	// Connected clients.
	var grants []api.OAuthGrant
	if code := admin.do("GET", "/oauth/grants", nil, &grants); code != 200 || len(grants) != 1 || grants[0].ServiceAccountName != "claude-ai" ||
		grants[0].ApprovedBy != "admin" || grants[0].LastUsedAt == nil || grants[0].Client.Name != "Test Client" {
		t.Fatalf("grants: %d %+v", code, grants)
	}

	// Refresh rotates; the old refresh token presented again revokes all.
	status, tr2 := e.tokenRequest(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tr.RefreshToken}, "client_id": {clientID}})
	if status != 200 || tr2.RefreshToken == tr.RefreshToken || tr2.AccessToken == "" {
		t.Fatalf("refresh: %d %+v", status, tr2)
	}
	if code, _ := e.mcpCall(tr2.AccessToken, "ping", nil, 1); code != 200 {
		t.Fatalf("new access token: %d", code)
	}
	if status, r := e.tokenRequest(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tr2.RefreshToken}, "client_id": {"https://evil.example/c"}}); status != 400 || r.Error != "invalid_grant" {
		t.Fatalf("refresh by another client: %d %+v", status, r)
	}
	if status, r := e.tokenRequest(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tr.RefreshToken}, "client_id": {clientID}}); status != 400 || r.Error != "invalid_grant" {
		t.Fatalf("reuse: %d %+v", status, r)
	}
	if code, _ := e.mcpCall(tr2.AccessToken, "ping", nil, 1); code != 401 {
		t.Fatalf("access token after reuse: %d", code)
	}
	if status, _ := e.tokenRequest(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tr2.RefreshToken}, "client_id": {clientID}}); status != 400 {
		t.Fatalf("refresh after reuse: %d", status)
	}
	admin.do("GET", "/oauth/grants", nil, &grants)
	if len(grants) != 0 {
		t.Fatalf("grants after reuse: %+v", grants)
	}
	admin.do("GET", "/audit?action=oauth.refresh_reuse", nil, &audit)
	if len(audit.Items) != 1 {
		t.Fatalf("reuse audit: %+v", audit.Items)
	}

	// Code replay revokes the grant it produced.
	code = e.consent(admin, clientID, p, api.OAuthApproveRequest{ServiceAccountId: ptr(e.serviceAccountID(admin, "claude-ai"))})
	tr3 := e.exchange(clientID, code, p)
	if status, r := e.tokenRequest(url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID},
		"redirect_uri": {testRedirect}, "code_verifier": {p.verifier}}); status != 400 || r.Error != "invalid_grant" {
		t.Fatalf("code replay: %d %+v", status, r)
	}
	if code, _ := e.mcpCall(tr3.AccessToken, "ping", nil, 1); code != 401 {
		t.Fatalf("access token after code replay: %d", code)
	}
}

func (e *env) serviceAccountID(admin *cl, name string) string {
	var list []api.User
	admin.do("GET", "/service-accounts", nil, &list)
	for _, u := range list {
		if u.Username == name {
			return u.Id
		}
	}
	e.t.Fatalf("no service account %s", name)
	return ""
}

func TestOAuthRevokeAndKillSwitch(t *testing.T) {
	c := newCIMDServer(t)
	e := newOAuthEnv(t, c, true)
	admin := e.admin()
	clientID := c.clientID()
	p := newPKCE()
	tr := e.exchange(clientID, e.consent(admin, clientID, p, api.OAuthApproveRequest{NewServiceAccountName: ptr("claude")}), p)

	// Kill switch: MCP, token endpoint and consent are locked.
	admin.do("PUT", "/assistant/enabled", api.SetAssistantEnabledJSONRequestBody{Enabled: false}, nil)
	if code, _ := e.mcpCall(tr.AccessToken, "ping", nil, 1); code != 503 {
		t.Fatalf("mcp while off: %d", code)
	}
	if status, r := e.tokenRequest(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tr.RefreshToken}, "client_id": {clientID}}); status != 503 ||
		r.Error != "temporarily_unavailable" {
		t.Fatalf("refresh while off: %d %+v", status, r)
	}
	loc := e.authorize(admin, e.authorizeURL(clientID, testRedirect, p, nil))
	var req api.OAuthConsentRequest
	admin.do("GET", "/oauth/requests/"+loc.Query().Get("request"), nil, &req)
	if req.AssistantEnabled {
		t.Fatal("consent page does not show the kill switch")
	}
	if code := admin.do("POST", "/oauth/requests/"+req.Id+"/approve", api.OAuthApproveRequest{NewServiceAccountName: ptr("c2")}, nil); code != 503 {
		t.Fatalf("approve while off: %d", code)
	}
	var out api.OAuthRedirect
	if code := admin.do("POST", "/oauth/requests/"+req.Id+"/deny", nil, &out); code != 200 || !strings.Contains(out.RedirectUrl, "error=access_denied") {
		t.Fatalf("deny: %d %s", code, out.RedirectUrl)
	}
	admin.do("PUT", "/assistant/enabled", api.SetAssistantEnabledJSONRequestBody{Enabled: true}, nil)
	if code, _ := e.mcpCall(tr.AccessToken, "ping", nil, 1); code != 200 {
		t.Fatalf("mcp after enable: %d", code)
	}

	// Wrong audience: the grant was issued for another resource.
	if _, err := e.db.ExecContext(t.Context(), `UPDATE oauth_grants SET resource = 'https://other.example/mcp'`); err != nil {
		t.Fatal(err)
	}
	if code, _ := e.mcpCall(tr.AccessToken, "ping", nil, 1); code != 401 {
		t.Fatalf("wrong audience: %d", code)
	}
	if _, err := e.db.ExecContext(t.Context(), sqlFor(e.db, `UPDATE oauth_grants SET resource = ?`), e.srv.URL+"/mcp"); err != nil {
		t.Fatal(err)
	}

	// Revoke in the interface: everything stops.
	var grants []api.OAuthGrant
	admin.do("GET", "/oauth/grants", nil, &grants)
	if len(grants) != 1 {
		t.Fatalf("grants: %+v", grants)
	}
	viewer := e.userWithRole(admin, "viewer", auth.RoleViewer)
	if code := viewer.do("DELETE", "/oauth/grants/"+grants[0].Id, nil, nil); code != 403 {
		t.Fatalf("viewer revokes: %d", code)
	}
	if code := admin.do("DELETE", "/oauth/grants/"+grants[0].Id, nil, nil); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	if code, _ := e.mcpCall(tr.AccessToken, "ping", nil, 1); code != 401 {
		t.Fatalf("mcp after revoke: %d", code)
	}
	if status, r := e.tokenRequest(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tr.RefreshToken}, "client_id": {clientID}}); status != 400 ||
		r.Error != "invalid_grant" {
		t.Fatalf("refresh after revoke: %d %+v", status, r)
	}
	var toks []api.ApiToken
	admin.do("GET", "/service-accounts/"+grants[0].ServiceAccountId+"/tokens", nil, &toks)
	if len(toks) != 0 {
		t.Fatalf("api token of the grant left: %+v", toks)
	}
	var audit api.AuditPage
	admin.do("GET", "/audit?action=oauth.revoke", nil, &audit)
	if len(audit.Items) != 1 {
		t.Fatalf("revoke audit: %+v", audit.Items)
	}

	// Revocation endpoint (RFC 7009) with the refresh token ends the grant.
	tr = e.exchange(clientID, e.consent(admin, clientID, p, api.OAuthApproveRequest{ServiceAccountId: ptr(grants[0].ServiceAccountId)}), p)
	res, err := http.PostForm(e.srv.URL+"/oauth/revoke", url.Values{"token": {tr.RefreshToken}, "client_id": {clientID}})
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if code, _ := e.mcpCall(tr.AccessToken, "ping", nil, 1); res.StatusCode != 200 || code != 401 {
		t.Fatalf("revocation endpoint: %d, mcp %d", res.StatusCode, code)
	}

	// Revoking the API token of a grant (token list) ends the grant, too.
	tr = e.exchange(clientID, e.consent(admin, clientID, p, api.OAuthApproveRequest{ServiceAccountId: ptr(grants[0].ServiceAccountId)}), p)
	admin.do("GET", "/service-accounts/"+grants[0].ServiceAccountId+"/tokens", nil, &toks)
	if len(toks) != 1 || !strings.HasPrefix(toks[0].Name, "OAuth: Test Client") {
		t.Fatalf("api token of the grant: %+v", toks)
	}
	if code := admin.do("DELETE", "/api-tokens/"+toks[0].Id, nil, nil); code != 204 {
		t.Fatalf("revoke api token: %d", code)
	}
	if code, _ := e.mcpCall(tr.AccessToken, "ping", nil, 1); code != 401 {
		t.Fatalf("mcp after api token revoke: %d", code)
	}
	admin.do("GET", "/oauth/grants", nil, &grants)
	if len(grants) != 0 {
		t.Fatalf("grants after api token revoke: %+v", grants)
	}
}

func TestOAuthRequestErrors(t *testing.T) {
	c := newCIMDServer(t)
	e := newOAuthEnv(t, c, true)
	admin := e.admin()
	clientID := c.clientID()
	p := newPKCE()

	errorPage := func(u, want string) {
		t.Helper()
		loc := e.authorize(admin, u)
		if loc.Path != "/oauth/consent" || loc.Query().Get("error") != want || loc.Host != "" {
			t.Fatalf("%s: %s", want, loc)
		}
	}
	// Unknown redirect URI, bad client IDs: error page, never the client.
	errorPage(e.authorizeURL(clientID, "https://evil.example/cb", p, nil), "invalid_redirect_uri")
	errorPage(e.authorizeURL(clientID, "", p, nil), "invalid_redirect_uri")
	errorPage(e.authorizeURL("http://claude.example/client.json", testRedirect, p, nil), "invalid_client_id")
	errorPage(e.authorizeURL(c.srv.URL+"/", testRedirect, p, nil), "invalid_client_id")
	errorPage(e.authorizeURL(e.srv.URL+"/x", testRedirect, p, nil), "invalid_client_id")
	// The document names another client_id.
	c.doc = func(string) map[string]any {
		return map[string]any{"client_id": "https://other.example/c", "client_name": "X", "redirect_uris": []string{testRedirect}}
	}
	errorPage(e.authorizeURL(c.srv.URL+"/mismatch.json", testRedirect, p, nil), "client_invalid")
	// Confidential clients are not supported.
	c.doc = func(id string) map[string]any {
		return map[string]any{"client_id": id, "client_name": "X", "redirect_uris": []string{testRedirect},
			"token_endpoint_auth_methods_supported": []string{"private_key_jwt"}, "jwks_uri": "https://claude.example/jwks"}
	}
	errorPage(e.authorizeURL(c.srv.URL+"/jwt.json", testRedirect, p, nil), "client_invalid")
	c.doc = newCIMDServer(t).doc

	// With a trusted redirect URI, errors go back to the client.
	toClient := func(u, want string) {
		t.Helper()
		loc := e.authorize(admin, u)
		if loc.Host != "claude.example" || loc.Query().Get("error") != want || loc.Query().Get("state") != "st-1" || loc.Query().Get("iss") != e.srv.URL {
			t.Fatalf("%s: %s", want, loc)
		}
	}
	toClient(e.authorizeURL(clientID, testRedirect, p, url.Values{"code_challenge_method": {"plain"}}), "invalid_request")
	toClient(e.authorizeURL(clientID, testRedirect, p, url.Values{"code_challenge": {""}}), "invalid_request")
	toClient(e.authorizeURL(clientID, testRedirect, p, url.Values{"response_type": {"token"}}), "unsupported_response_type")
	toClient(e.authorizeURL(clientID, testRedirect, p, url.Values{"resource": {"https://other.example/mcp"}}), "invalid_target")

	// Loopback redirect URIs match with any port (RFC 8252); the consent page warns.
	loc := e.authorize(admin, e.authorizeURL(clientID, "http://127.0.0.1:43123/callback", p, nil))
	var req api.OAuthConsentRequest
	if code := admin.do("GET", "/oauth/requests/"+loc.Query().Get("request"), nil, &req); code != 200 || !req.LoopbackOnly ||
		req.RedirectHost != "127.0.0.1:43123" {
		t.Fatalf("loopback: %d %+v", code, req)
	}
	errorPage(e.authorizeURL(clientID, "http://127.0.0.1:43123/other", p, nil), "invalid_redirect_uri")
	errorPage(e.authorizeURL(clientID, "http://localhost.evil.example/callback", p, nil), "invalid_redirect_uri")

	// Users without token:manage see the request but cannot consent.
	op := e.userWithRole(admin, "op", auth.RoleOperator)
	loc = e.authorize(op, e.authorizeURL(clientID, testRedirect, p, nil))
	id := loc.Query().Get("request")
	if code := op.do("GET", "/oauth/requests/"+id, nil, &req); code != 200 || req.CanConsent || len(req.ServiceAccounts) != 0 {
		t.Fatalf("operator view: %d %+v", code, req)
	}
	if code := op.do("POST", "/oauth/requests/"+id+"/approve", api.OAuthApproveRequest{NewServiceAccountName: ptr("x")}, nil); code != 403 {
		t.Fatalf("operator approves: %d", code)
	}
	// Signed out: the API refuses, the page sends to the sign-in.
	anon := e.client()
	loc = e.authorize(anon, e.authorizeURL(clientID, testRedirect, p, nil))
	if code := anon.do("GET", "/oauth/requests/"+loc.Query().Get("request"), nil, nil); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
	// Client authentication is refused (public clients only).
	req2, _ := http.NewRequest("POST", e.srv.URL+"/oauth/token", strings.NewReader("grant_type=authorization_code&code=x&client_id="+url.QueryEscape(clientID)))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req2.SetBasicAuth("a", "b")
	res, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatalf("client secret: %d", res.StatusCode)
	}
	if status, r := e.tokenRequest(url.Values{"grant_type": {"password"}, "client_id": {clientID}}); status != 400 || r.Error != "unsupported_grant_type" {
		t.Fatalf("grant type: %d %+v", status, r)
	}
}

// TestOAuthSSRF: Client ID Metadata Documents on internal addresses are
// never fetched.
func TestOAuthSSRF(t *testing.T) {
	c := newCIMDServer(t)
	e := newOAuthEnv(t, c, false)
	admin := e.admin()
	p := newPKCE()
	for _, id := range []string{c.clientID(), "https://169.254.169.254/latest/meta-data.json", "https://[::1]:1/client.json",
		"https://10.0.0.1/client.json"} {
		loc := e.authorize(admin, e.authorizeURL(id, testRedirect, p, nil))
		if loc.Path != "/oauth/consent" || loc.Query().Get("error") != "client_invalid" {
			t.Fatalf("%s: %s", id, loc)
		}
	}
	if n := c.hits.Load(); n != 0 {
		t.Fatalf("internal client document fetched %d times", n)
	}
}
