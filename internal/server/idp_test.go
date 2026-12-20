package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
	"github.com/pquerna/otp/totp"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/testutil/fakeidp"
	"github.com/callmetechie/con10er/internal/testutil/fakeldap"
)

type idpEnv struct {
	*env
	idp    *fakeidp.Provider
	idpSrv *httptest.Server
}

func newIDPEnv(t *testing.T, mod func(*Options)) *idpEnv {
	t.Helper()
	idp, err := fakeidp.New("con10er", "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(idp.Handler())
	t.Cleanup(srv.Close)
	idp.Issuer = srv.URL
	e := newEnvWith(t, func(o *Options) {
		o.IDPHTTPClient = srv.Client()
		if mod != nil {
			mod(o)
		}
	})
	return &idpEnv{env: e, idp: idp, idpSrv: srv}
}

func (e *idpEnv) createOIDC(t *testing.T, admin *cl, name string, jit bool) api.IdentityProvider {
	t.Helper()
	var p api.IdentityProvider
	body := api.IdentityProviderRequest{Name: name, Kind: api.IdentityProviderKindOidc, JitProvisioning: ptr(jit),
		Oidc: &api.OidcConfig{Issuer: e.idpSrv.URL, ClientId: "con10er"}, Secret: ptr("s3cret")}
	if jit {
		body.DefaultRole = ptr(auth.RoleViewer)
	}
	if code := admin.do("POST", "/identity-providers", body, &p); code != 201 {
		t.Fatalf("create provider: %d", code)
	}
	return p
}

// browserFlow starts an OIDC sign-in in the client's browser and follows
// the redirects through the provider. It returns the final redirect target
// within the web UI.
func (e *idpEnv) browserFlow(t *testing.T, c *cl, providerID, next string) *url.URL {
	t.Helper()
	start := e.srv.URL + "/api/v1/auth/oidc/" + providerID + "/start"
	if next != "" {
		start += "?next=" + url.QueryEscape(next)
	}
	return e.follow(t, c, start, nil)
}

// follow requests target and follows redirects into the API's OIDC
// endpoints and the provider. stopAtCallback, if set, receives the
// callback URL instead of following it.
func (e *idpEnv) follow(t *testing.T, c *cl, target string, stopAtCallback *string) *url.URL {
	t.Helper()
	idpHost := strings.TrimPrefix(e.idpSrv.URL, "https://")
	hc := &http.Client{Jar: c.h.Jar, Transport: e.idpSrv.Client().Transport, CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		if stopAtCallback != nil && strings.HasSuffix(req.URL.Path, "/callback") {
			*stopAtCallback = req.URL.String()
			return http.ErrUseLastResponse
		}
		if req.URL.Host == idpHost || strings.HasPrefix(req.URL.Path, "/api/v1/auth/oidc/") {
			return nil
		}
		return http.ErrUseLastResponse
	}}
	res, err := hc.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if stopAtCallback != nil && *stopAtCallback != "" {
		return nil
	}
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("flow ended with %d", res.StatusCode)
	}
	u, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func errorOf(u *url.URL) string {
	if u.Path != "/login" {
		return ""
	}
	return u.Query().Get("error")
}

func bindingsOf(t *testing.T, admin *cl, userID string) []api.RoleBinding {
	t.Helper()
	var list []api.RoleBinding
	if code := admin.do("GET", "/role-bindings?subjectType=user&subjectId="+userID, nil, &list); code != 200 {
		t.Fatalf("bindings: %d", code)
	}
	return list
}

func TestIDPAdmin(t *testing.T) {
	e := newIDPEnv(t, nil)
	admin := e.admin()
	viewer := e.userWithRole(admin, "vera", auth.RoleViewer)
	operator := e.userWithRole(admin, "otto", auth.RoleOperator)

	for _, c := range []*cl{viewer, operator} {
		if st, code := errCode(t, c, "GET", "/identity-providers", nil); st != 403 || code != "forbidden" {
			t.Fatalf("list without settings:manage: %d %s", st, code)
		}
		if st, _ := errCode(t, c, "GET", "/settings/auth", nil); st != 403 {
			t.Fatalf("settings without settings:manage: %d", st)
		}
	}
	anon := e.client()
	if st, _ := errCode(t, anon, "POST", "/identity-providers", api.IdentityProviderRequest{Name: "x", Kind: "oidc"}); st != 401 {
		t.Fatalf("anonymous create: %d", st)
	}

	// Validation.
	for name, body := range map[string]api.IdentityProviderRequest{
		"missing section": {Name: "a", Kind: api.IdentityProviderKindOidc},
		"wrong section":   {Name: "a", Kind: api.IdentityProviderKindLdap, Oidc: &api.OidcConfig{Issuer: "https://x", ClientId: "c"}},
		"http issuer":     {Name: "a", Kind: api.IdentityProviderKindOidc, Oidc: &api.OidcConfig{Issuer: "http://x", ClientId: "c"}},
		"jit no role":     {Name: "a", Kind: api.IdentityProviderKindOidc, JitProvisioning: ptr(true), Oidc: &api.OidcConfig{Issuer: "https://x", ClientId: "c"}},
		"ldap plaintext":  {Name: "a", Kind: api.IdentityProviderKindLdap, Ldap: &api.LdapConfig{Url: "ldap://dc", UserBaseDn: "dc=x"}},
		"bind no secret":  {Name: "a", Kind: api.IdentityProviderKindLdap, Ldap: &api.LdapConfig{Url: "ldaps://dc", UserBaseDn: "dc=x", BindDn: ptr("cn=svc,dc=x")}},
	} {
		if st, code := errCode(t, admin, "POST", "/identity-providers", body); st != 400 {
			t.Errorf("%s: %d %s", name, st, code)
		}
	}

	p := e.createOIDC(t, admin, "Keycloak", true)
	if !p.SecretSet || p.CallbackUrl == nil || !strings.HasSuffix(*p.CallbackUrl, "/api/v1/auth/oidc/"+p.Id+"/callback") || p.Oidc == nil {
		t.Fatalf("created: %+v", p)
	}
	raw := map[string]any{}
	admin.do("GET", "/identity-providers/"+p.Id, nil, &raw)
	if b, _ := json.Marshal(raw); strings.Contains(string(b), "s3cret") {
		t.Fatalf("secret returned: %s", b)
	}
	// Update without secret keeps it; clearSecret removes it.
	upd := api.IdentityProviderRequest{Name: "Keycloak", Kind: api.IdentityProviderKindOidc, JitProvisioning: ptr(true),
		Oidc: &api.OidcConfig{Issuer: e.idpSrv.URL, ClientId: "con10er"}}
	if code := admin.do("PUT", "/identity-providers/"+p.Id, upd, &p); code != 200 || !p.SecretSet {
		t.Fatalf("update keeps secret: %d %+v", code, p)
	}
	upd.Kind = api.IdentityProviderKindLdap
	if st, _ := errCode(t, admin, "PUT", "/identity-providers/"+p.Id, upd); st != 400 {
		t.Fatalf("kind change: %d", st)
	}
	if st, code := errCode(t, admin, "POST", "/identity-providers", api.IdentityProviderRequest{Name: "keycloak", Kind: api.IdentityProviderKindOidc,
		Oidc: &api.OidcConfig{Issuer: e.idpSrv.URL, ClientId: "c"}}); st != 409 || code != "conflict" {
		t.Fatalf("duplicate name: %d %s", st, code)
	}
	disabled := api.IdentityProviderRequest{Name: "Off", Kind: api.IdentityProviderKindOidc, Enabled: ptr(false),
		Oidc: &api.OidcConfig{Issuer: e.idpSrv.URL, ClientId: "c"}}
	var off api.IdentityProvider
	if code := admin.do("POST", "/identity-providers", disabled, &off); code != 201 {
		t.Fatalf("create disabled: %d", code)
	}
	var pub []api.LoginProvider
	if code := anon.do("GET", "/auth/providers", nil, &pub); code != 200 || len(pub) != 1 || pub[0].Id != p.Id || pub[0].Kind != "oidc" {
		t.Fatalf("public providers: %d %+v", code, pub)
	}
	var tr api.IdentityProviderTestResult
	if code := admin.do("POST", "/identity-providers/"+p.Id+"/test", api.IdentityProviderTestRequest{}, &tr); code != 200 || !tr.Ok {
		t.Fatalf("test: %d %+v", code, tr)
	}

	// Escalation: a settings manager cannot hand out rights they lack.
	if code := admin.do("POST", "/roles", api.CreateRoleRequest{Name: "idp-admin", Permissions: []string{auth.PermSettingsManage}}, nil); code != 201 {
		t.Fatalf("create role: %d", code)
	}
	// settings:manage is a platform permission (M35): a global binding.
	sm := e.userWithRole(admin, "sam", auth.RoleViewer)
	if code := admin.do("POST", "/role-bindings", api.CreateRoleBindingRequest{SubjectType: api.SubjectTypeUser, SubjectId: userID(t, admin, "sam"),
		Role: "idp-admin", Scope: ptr(api.CreateRoleBindingRequestScopeGlobal)}, nil); code != 201 {
		t.Fatalf("global binding: %d", code)
	}
	escalate := api.IdentityProviderRequest{Name: "Esc", Kind: api.IdentityProviderKindOidc, JitProvisioning: ptr(true),
		DefaultRole: ptr(auth.RoleAdministrator), Oidc: &api.OidcConfig{Issuer: e.idpSrv.URL, ClientId: "c"}}
	if st, code := errCode(t, sm, "POST", "/identity-providers", escalate); st != 403 || code != "escalation" {
		t.Fatalf("escalating default role: %d %s", st, code)
	}
	maps := api.ReplaceGroupMappingsRequest{Mappings: []api.GroupMappingInput{{ExternalGroup: "admins", Role: ptr(auth.RoleAdministrator)}}}
	if st, code := errCode(t, sm, "PUT", "/identity-providers/"+p.Id+"/group-mappings", maps); st != 403 || code != "escalation" {
		t.Fatalf("escalating mapping: %d %s", st, code)
	}
	for name, in := range map[string]api.GroupMappingInput{
		"no target":     {ExternalGroup: "x"},
		"env no role":   {ExternalGroup: "x", EnvironmentId: ptr(e.envID), LocalGroupId: ptr("g")},
		"unknown role":  {ExternalGroup: "x", Role: ptr("nope")},
		"unknown group": {ExternalGroup: "x", LocalGroupId: ptr("nope")},
		"unknown env":   {ExternalGroup: "x", Role: ptr(auth.RoleViewer), EnvironmentId: ptr("nope")},
	} {
		if st, _ := errCode(t, admin, "PUT", "/identity-providers/"+p.Id+"/group-mappings",
			api.ReplaceGroupMappingsRequest{Mappings: []api.GroupMappingInput{in}}); st != 400 {
			t.Errorf("mapping %s: %d", name, st)
		}
	}
	// A role used by a mapping cannot be deleted.
	if code := admin.do("PUT", "/identity-providers/"+p.Id+"/group-mappings", api.ReplaceGroupMappingsRequest{
		Mappings: []api.GroupMappingInput{{ExternalGroup: "x", Role: ptr("idp-admin")}}}, nil); code != 200 {
		t.Fatalf("mapping: %d", code)
	}
	if st, code := errCode(t, admin, "DELETE", "/roles/idp-admin", nil); st != 409 || code != "in_use" {
		t.Fatalf("delete mapped role: %d %s", st, code)
	}

	// Settings.
	var as api.AuthSettings
	if code := admin.do("GET", "/settings/auth", nil, &as); code != 200 || as.MfaPolicy != api.AuthSettingsMfaPolicyOff {
		t.Fatalf("settings: %d %+v", code, as)
	}
	if st, _ := errCode(t, admin, "PUT", "/settings/auth", map[string]string{"mfaPolicy": "sometimes"}); st != 400 {
		t.Fatalf("bad policy: %d", st)
	}

	// Manual links need user:manage and settings:manage.
	link := api.LinkIdentityRequest{ProviderId: p.Id, ExternalId: e.idpSrv.URL + "|sub-9"}
	var vera api.User
	for _, u := range listUsers(t, admin) {
		if u.Username == "vera" {
			vera = u
		}
	}
	if st, _ := errCode(t, sm, "POST", "/users/"+vera.Id+"/identities", link); st != 403 {
		t.Fatalf("link without user:manage: %d", st)
	}
	var ui api.UserIdentity
	if code := admin.do("POST", "/users/"+vera.Id+"/identities", link, &ui); code != 201 || ui.ProviderName != "Keycloak" {
		t.Fatalf("link: %d %+v", code, ui)
	}
	if st, _ := errCode(t, admin, "POST", "/users/"+vera.Id+"/identities", link); st != 409 {
		t.Fatalf("link twice: %d", st)
	}
	if st, _ := errCode(t, admin, "POST", "/users/"+vera.Id+"/identities", api.LinkIdentityRequest{ProviderId: p.Id, ExternalId: "no-pipe"}); st != 400 {
		t.Fatalf("bad oidc external id: %d", st)
	}
	for _, u := range listUsers(t, admin) {
		if u.Username == "vera" && (u.Identities == nil || len(*u.Identities) != 1 || (*u.Identities)[0].ProviderName != "Keycloak") {
			t.Fatalf("identities in user list: %+v", u)
		}
	}
	var ids []api.UserIdentity
	if code := admin.do("GET", "/users/"+vera.Id+"/identities", nil, &ids); code != 200 || len(ids) != 1 {
		t.Fatalf("identities: %d %+v", code, ids)
	}
	if code := admin.do("DELETE", "/users/"+vera.Id+"/identities/"+ids[0].Id, nil, nil); code != 204 {
		t.Fatalf("unlink: %d", code)
	}

	if code := admin.do("DELETE", "/identity-providers/"+off.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if st, _ := errCode(t, admin, "GET", "/identity-providers/"+off.Id, nil); st != 404 {
		t.Fatalf("deleted provider: %d", st)
	}
	if !auditHas(t, e.env, "idp.create") || !auditHas(t, e.env, "idp.delete") || !auditHas(t, e.env, "idp.mappings.update") {
		t.Fatal("idp actions not audited")
	}
}

type storeAudit = store.AuditEvent

func storeAuditFilter(prefix string) store.AuditFilter {
	return store.AuditFilter{Limit: 500, ActionPrefix: prefix}
}

func listUsers(t *testing.T, admin *cl) []api.User {
	t.Helper()
	var users []api.User
	if code := admin.do("GET", "/users", nil, &users); code != 200 {
		t.Fatalf("users: %d", code)
	}
	return users
}

func auditHas(t *testing.T, e *env, action string) bool {
	t.Helper()
	page, err := e.db.ListAudit(t.Context(), storeAuditFilter(action))
	if err != nil {
		t.Fatal(err)
	}
	return len(page) > 0
}

func TestOIDCLoginAndGroupSync(t *testing.T) {
	e := newIDPEnv(t, nil)
	admin := e.admin()
	p := e.createOIDC(t, admin, "Keycloak", true)
	var devs api.Group
	if code := admin.do("POST", "/groups", api.GroupRequest{Name: "Devs"}, &devs); code != 201 {
		t.Fatalf("group: %d", code)
	}
	maps := api.ReplaceGroupMappingsRequest{Mappings: []api.GroupMappingInput{
		{ExternalGroup: "ops*", Role: ptr(auth.RoleOperator)},
		{ExternalGroup: "devs", IgnoreCase: ptr(true), LocalGroupId: ptr(devs.Id)},
		{ExternalGroup: "devs", IgnoreCase: ptr(true), Role: ptr(auth.RoleDeployer), EnvironmentId: ptr(e.envID)},
	}}
	var stored []api.GroupMapping
	if code := admin.do("PUT", "/identity-providers/"+p.Id+"/group-mappings", maps, &stored); code != 200 || len(stored) != 3 ||
		deref(stored[1].LocalGroupName) != "Devs" || deref(stored[2].EnvironmentName) != "local" {
		t.Fatalf("mappings: %d %+v", code, stored)
	}

	e.idp.SetUser(fakeidp.User{Subject: "sub-1", Claims: map[string]any{"preferred_username": "alice", "email": "alice@example.com",
		"name": "Alice A.", "groups": []string{"ops-team", "DEVS"}}})
	alice := e.client()
	if to := e.browserFlow(t, alice, p.Id, "/stacks?x=1"); to.String() != "/stacks?x=1" {
		t.Fatalf("redirect: %s", to)
	}
	var me api.Me
	if code := alice.do("GET", "/auth/me", nil, &me); code != 200 || me.User.Username != "alice" || me.User.AuthSource != api.AuthSourceExternal ||
		me.User.Role != auth.RoleViewer || me.User.DisplayName != "Alice A." {
		t.Fatalf("me: %d %+v", code, me.User)
	}
	if !slices.Contains(me.Permissions, auth.PermContainerStart) {
		t.Fatalf("operator binding not effective: %v", me.Permissions)
	}
	source := "external:" + p.Id
	bs := bindingsOf(t, admin, me.User.Id)
	if len(bs) != 2 || bs[0].Source != source || bs[1].Source != source {
		t.Fatalf("synced bindings: %+v", bs)
	}
	var g api.Group
	admin.do("GET", "/groups/"+devs.Id, nil, &g)
	if len(g.Members) != 1 || g.Members[0].Source != source {
		t.Fatalf("synced membership: %+v", g.Members)
	}
	// No password: password sign-in is impossible.
	if st, code := errCode(t, e.client(), "POST", "/auth/login", api.LoginRequest{Username: ptr("alice"), Password: ""}); st != 401 || code != "invalid_credentials" {
		t.Fatalf("password login of external user: %d %s", st, code)
	}

	// Manual assignments survive the sync; synced ones follow the groups.
	if code := admin.do("POST", "/role-bindings", api.CreateRoleBindingRequest{SubjectType: api.SubjectTypeUser, SubjectId: me.User.Id,
		Role: auth.RoleAuditor}, nil); code != 201 {
		t.Fatalf("manual binding: %d", code)
	}
	e.idp.SetUser(fakeidp.User{Subject: "sub-1", Claims: map[string]any{"preferred_username": "alice2", "groups": []string{"devs"}}})
	if to := e.browserFlow(t, e.client(), p.Id, ""); to.String() != "/" {
		t.Fatalf("second login: %s", to)
	}
	bs = bindingsOf(t, admin, me.User.Id)
	roles := []string{}
	for _, b := range bs {
		roles = append(roles, b.Role+"/"+b.Source)
	}
	slices.Sort(roles)
	if !slices.Equal(roles, []string{auth.RoleAuditor + "/local", auth.RoleDeployer + "/" + source}) {
		t.Fatalf("bindings after resync: %v", roles)
	}
	e.idp.SetUser(fakeidp.User{Subject: "sub-1", Claims: map[string]any{"preferred_username": "alice", "groups": []string{}}})
	e.browserFlow(t, e.client(), p.Id, "")
	admin.do("GET", "/groups/"+devs.Id, nil, &g)
	if len(g.Members) != 0 {
		t.Fatalf("membership must be removed: %+v", g.Members)
	}
	if bs = bindingsOf(t, admin, me.User.Id); len(bs) != 1 || bs[0].Role != auth.RoleAuditor {
		t.Fatalf("only manual binding stays: %+v", bs)
	}
	var ids []api.UserIdentity
	admin.do("GET", "/users/"+me.User.Id+"/identities", nil, &ids)
	if len(ids) != 1 || ids[0].ExternalId != e.idpSrv.URL+"|sub-1" || ids[0].Username != "alice" || ids[0].LastLoginAt == nil {
		t.Fatalf("identity: %+v", ids)
	}
	if !auditHas(t, e.env, "groupsync.apply") {
		t.Fatal("group sync not audited")
	}
	ev, _ := e.db.ListAudit(t.Context(), storeAuditFilter("auth.login"))
	if !slices.ContainsFunc(ev, func(a storeAudit) bool {
		return strings.Contains(a.Details, `"method":"oidc"`) && a.Outcome == outcomeSuccess
	}) {
		t.Fatalf("oidc login not audited: %+v", ev)
	}

	// Username clash: never linked by name.
	if code := admin.do("POST", "/users", api.CreateUserRequest{Username: ptr("bob"), Password: ptr("user password 12"), Role: auth.RoleViewer}, nil); code != 201 {
		t.Fatalf("create bob: %d", code)
	}
	e.idp.SetUser(fakeidp.User{Subject: "sub-2", Claims: map[string]any{"preferred_username": "Bob", "email": "bob@example.com"}})
	if to := e.browserFlow(t, e.client(), p.Id, ""); errorOf(to) != "username_taken" {
		t.Fatalf("clash: %s", to)
	}
	// Provider refuses.
	e.idp.Deny()
	if to := e.browserFlow(t, e.client(), p.Id, ""); errorOf(to) != "idp_failed" {
		t.Fatalf("denied: %s", to)
	}
	// Open redirects are not followed.
	e.idp.SetUser(fakeidp.User{Subject: "sub-1", Claims: map[string]any{"preferred_username": "alice"}})
	if to := e.browserFlow(t, e.client(), p.Id, "//evil.example/x"); to.String() != "/" {
		t.Fatalf("open redirect: %s", to)
	}
}

func TestOIDCStateAndLinking(t *testing.T) {
	e := newIDPEnv(t, nil)
	admin := e.admin()
	p := e.createOIDC(t, admin, "SSO", false)
	e.idp.SetUser(fakeidp.User{Subject: "sub-7", Claims: map[string]any{"preferred_username": "carol"}})

	// Without JIT an unknown account is refused.
	if to := e.browserFlow(t, e.client(), p.Id, ""); errorOf(to) != "not_linked" {
		t.Fatalf("not linked: %s", to)
	}
	// State replay is rejected.
	c := e.client()
	var cb string
	e.follow(t, c, e.srv.URL+"/api/v1/auth/oidc/"+p.Id+"/start", &cb)
	if cb == "" {
		t.Fatal("no callback")
	}
	if to := e.follow(t, c, cb, nil); errorOf(to) != "not_linked" {
		t.Fatalf("first use: %s", to)
	}
	if to := e.follow(t, c, cb, nil); errorOf(to) != "state_invalid" {
		t.Fatalf("replayed state: %s", to)
	}
	// A state started in another browser is rejected.
	cb = ""
	e.follow(t, e.client(), e.srv.URL+"/api/v1/auth/oidc/"+p.Id+"/start", &cb)
	if to := e.follow(t, e.client(), cb, nil); errorOf(to) != "state_invalid" {
		t.Fatalf("foreign state: %s", to)
	}
	if to := e.follow(t, c, e.srv.URL+"/api/v1/auth/oidc/"+p.Id+"/callback?state=nope&code=x", nil); errorOf(to) != "state_invalid" {
		t.Fatalf("unknown state: %s", to)
	}
	if to := e.follow(t, c, e.srv.URL+"/api/v1/auth/oidc/missing/start", nil); errorOf(to) != "idp_unavailable" {
		t.Fatalf("unknown provider: %s", to)
	}

	// An administrator links a local account; the second factor still applies.
	if code := admin.do("POST", "/users", api.CreateUserRequest{Username: ptr("carol"), Password: ptr("user password 12"), Role: auth.RoleViewer}, nil); code != 201 {
		t.Fatal("create carol")
	}
	carol := e.client()
	if code := carol.do("POST", "/auth/login", api.LoginRequest{Username: ptr("carol"), Password: "user password 12"}, nil); code != 200 {
		t.Fatal("carol login")
	}
	var me api.Me
	carol.do("GET", "/auth/me", nil, &me)
	if code := admin.do("POST", "/users/"+me.User.Id+"/identities", api.LinkIdentityRequest{ProviderId: p.Id,
		ExternalId: e.idpSrv.URL + "|sub-7"}, nil); code != 201 {
		t.Fatalf("link: %d", code)
	}
	secret, _ := enableTOTP(t, carol)
	b := e.client()
	to := e.browserFlow(t, b, p.Id, "/hosts")
	if to.Path != "/login" || to.Query().Get("mfa") != "1" || to.Query().Get("next") != "/hosts" {
		t.Fatalf("mfa redirect: %s", to)
	}
	if code := b.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("signed in before second factor: %d", code)
	}
	var mr api.MfaRequired
	if code := b.do("GET", "/auth/login/pending", nil, &mr); code != 200 || !slices.Contains(mr.Methods, api.SecondFactorMethodTotp) {
		t.Fatalf("pending: %d %+v", code, mr)
	}
	code, _ := totp.GenerateCode(secret, time.Now())
	if st := b.do("POST", "/auth/login/mfa", api.SecondFactorRequest{Method: api.SecondFactorMethodTotp, Code: &code}, nil); st != 200 {
		t.Fatalf("complete: %d", st)
	}
	if st := b.do("GET", "/auth/me", nil, &me); st != 200 || me.User.Username != "carol" || me.User.AuthSource != api.AuthSourceLocal {
		t.Fatalf("me after mfa: %d %+v", st, me.User)
	}
	if st, c := errCode(t, e.client(), "GET", "/auth/login/pending", nil); st != 401 || c != "mfa_expired" {
		t.Fatalf("no pending: %d %s", st, c)
	}

	// A disabled account cannot sign in through the provider.
	if code := admin.do("PATCH", "/users/"+me.User.Id, api.UpdateUserRequest{Disabled: ptr(true)}, nil); code != 200 {
		t.Fatal("disable")
	}
	if to := e.browserFlow(t, e.client(), p.Id, ""); errorOf(to) != "account_disabled" {
		t.Fatalf("disabled: %s", to)
	}
}

func TestMFAPolicy(t *testing.T) {
	e := newIDPEnv(t, nil)
	admin := e.admin()
	p := e.createOIDC(t, admin, "SSO", true)
	e.idp.SetUser(fakeidp.User{Subject: "sub-1", Claims: map[string]any{"preferred_username": "dora"}})
	ext := e.client()
	e.browserFlow(t, ext, p.Id, "")
	local := e.userWithRole(admin, "lou", auth.RoleViewer)

	setupRequired := func(c *cl) bool {
		var me api.Me
		if code := c.do("GET", "/auth/me", nil, &me); code != 200 || me.Mfa == nil {
			t.Fatalf("me: %d", code)
		}
		return me.Mfa.SetupRequired
	}
	if setupRequired(ext) || setupRequired(local) {
		t.Fatal("no policy yet")
	}
	if st, code := errCode(t, admin, "PUT", "/settings/auth", api.AuthSettings{MfaPolicy: api.AuthSettingsMfaPolicyLocal}); st != 409 || code != "own_mfa_missing" {
		t.Fatalf("policy without own factor: %d %s", st, code)
	}
	enableTOTP(t, admin)
	if code := admin.do("PUT", "/settings/auth", api.AuthSettings{MfaPolicy: api.AuthSettingsMfaPolicyLocal}, nil); code != 200 {
		t.Fatal("set local")
	}
	if setupRequired(ext) || !setupRequired(local) {
		t.Fatal("policy local")
	}
	if st, code := errCode(t, local, "GET", "/environments", nil); st != 403 || code != "mfa_setup_required" {
		t.Fatalf("local user must set up 2FA: %d %s", st, code)
	}
	if code := admin.do("PUT", "/settings/auth", api.AuthSettings{MfaPolicy: api.AuthSettingsMfaPolicyAll}, nil); code != 200 {
		t.Fatal("set all")
	}
	if !setupRequired(ext) || !setupRequired(local) {
		t.Fatal("policy all")
	}
	if !auditHas(t, e.env, "settings.auth.update") {
		t.Fatal("not audited")
	}
}

func TestIDPPrivateNetworkBlocked(t *testing.T) {
	// Default policy, real client: the provider on 127.0.0.1 is refused.
	idp, err := fakeidp.New("c", "s")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(idp.Handler())
	t.Cleanup(srv.Close)
	idp.Issuer = srv.URL
	e := newEnv(t)
	admin := e.admin()
	var p api.IdentityProvider
	if code := admin.do("POST", "/identity-providers", api.IdentityProviderRequest{Name: "lab", Kind: api.IdentityProviderKindOidc,
		Oidc: &api.OidcConfig{Issuer: srv.URL, ClientId: "c", AllowInsecureHttp: ptr(true)}}, &p); code != 201 {
		t.Fatalf("create: %d", code)
	}
	var tr api.IdentityProviderTestResult
	if code := admin.do("POST", "/identity-providers/"+p.Id+"/test", nil, &tr); code != 200 || tr.Ok || !strings.Contains(deref(tr.Error), "blocked") {
		t.Fatalf("private OIDC: %d %+v", code, tr)
	}
	l, err := fakeldap.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	if code := admin.do("POST", "/identity-providers", api.IdentityProviderRequest{Name: "dir", Kind: api.IdentityProviderKindLdap,
		Ldap: &api.LdapConfig{Url: l.URL(), AllowPlaintext: ptr(true), UserBaseDn: "dc=example,dc=org"}}, &p); code != 201 {
		t.Fatalf("create ldap: %d", code)
	}
	if code := admin.do("POST", "/identity-providers/"+p.Id+"/test", nil, &tr); code != 200 || tr.Ok || !strings.Contains(deref(tr.Error), "blocked") {
		t.Fatalf("private LDAP: %d %+v", code, tr)
	}
	// Browser flow: discovery is refused, the user lands on the login page.
	ie := &idpEnv{env: e, idp: idp, idpSrv: srv}
	var oidcP api.IdentityProvider
	admin.do("POST", "/identity-providers", api.IdentityProviderRequest{Name: "lab2", Kind: api.IdentityProviderKindOidc,
		Oidc: &api.OidcConfig{Issuer: srv.URL, ClientId: "c", AllowInsecureHttp: ptr(true)}}, &oidcP)
	if to := ie.follow(t, e.client(), e.srv.URL+"/api/v1/auth/oidc/"+oidcP.Id+"/start", nil); errorOf(to) != "idp_unavailable" {
		t.Fatalf("blocked flow: %s", to)
	}
	_ = netguard.ErrBlocked
}

const (
	ldapBase  = "ou=people,dc=example,dc=org"
	ldapSvc   = "cn=svc,dc=example,dc=org"
	ldapAlice = "uid=alice,ou=people,dc=example,dc=org"
)

func newLDAP(t *testing.T) *fakeldap.Server {
	t.Helper()
	s, err := fakeldap.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	s.SetPassword(ldapSvc, "svcpw")
	s.SetPassword(ldapAlice, "alicepw")
	s.SetResult(ldapBase, "(&(objectClass=person)(uid=alice))",
		ldap.NewEntry(ldapAlice, map[string][]string{"uid": {"alice"}, "mail": {"alice@example.org"}, "cn": {"Alice"},
			"memberOf": {"cn=Devs,ou=groups,dc=example,dc=org"}}))
	return s
}

func TestLDAPLogin(t *testing.T) {
	dir := newLDAP(t)
	e := newEnvWith(t, func(o *Options) { o.IDPPolicy = netguard.Policy{AllowPrivate: true} })
	admin := e.admin()
	var p api.IdentityProvider
	body := api.IdentityProviderRequest{Name: "Directory", Kind: api.IdentityProviderKindLdap, JitProvisioning: ptr(true),
		DefaultRole: ptr(auth.RoleViewer), Secret: ptr("svcpw"),
		Ldap: &api.LdapConfig{Url: dir.URL(), AllowPlaintext: ptr(true), BindDn: ptr(ldapSvc), UserBaseDn: ldapBase, UseMemberOf: ptr(true)}}
	if code := admin.do("POST", "/identity-providers", body, &p); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if code := admin.do("PUT", "/identity-providers/"+p.Id+"/group-mappings", api.ReplaceGroupMappingsRequest{
		Mappings: []api.GroupMappingInput{{ExternalGroup: "devs", IgnoreCase: ptr(true), Role: ptr(auth.RoleDeployer)}}}, nil); code != 200 {
		t.Fatalf("mappings: %d", code)
	}
	var tr api.IdentityProviderTestResult
	if code := admin.do("POST", "/identity-providers/"+p.Id+"/test", api.IdentityProviderTestRequest{Username: ptr("alice"), Password: ptr("alicepw")}, &tr); code != 200 ||
		!tr.Ok || tr.Identity == nil || tr.Identity.ExternalId != ldapAlice || tr.Bindings == nil || len(*tr.Bindings) != 1 || (*tr.Bindings)[0].Role != auth.RoleDeployer {
		t.Fatalf("test with user: %d %+v", code, tr)
	}
	if users := listUsers(t, admin); len(users) != 1 {
		t.Fatalf("test must not create accounts: %+v", users)
	}

	path := "/auth/ldap/" + p.Id + "/login"
	anon := e.client()
	st1, c1 := errCode(t, anon, "POST", path, api.LoginRequest{Username: ptr("alice"), Password: "wrong"})
	st2, c2 := errCode(t, anon, "POST", path, api.LoginRequest{Username: ptr("mallory"), Password: "x"})
	if st1 != 401 || st2 != 401 || c1 != "invalid_credentials" || c1 != c2 {
		t.Fatalf("failures must look alike: %d %s / %d %s", st1, c1, st2, c2)
	}
	if st, _ := errCode(t, anon, "POST", "/auth/ldap/missing/login", api.LoginRequest{Username: ptr("alice"), Password: "alicepw"}); st != 404 {
		t.Fatalf("unknown provider: %d", st)
	}
	alice := e.client()
	var u api.User
	if code := alice.do("POST", path, api.LoginRequest{Username: ptr("alice"), Password: "alicepw"}, &u); code != 200 ||
		u.Username != "alice" || u.AuthSource != api.AuthSourceExternal {
		t.Fatalf("login: %d %+v", code, u)
	}
	bs := bindingsOf(t, admin, u.Id)
	if len(bs) != 1 || bs[0].Role != auth.RoleDeployer || bs[0].Source != "external:"+p.Id {
		t.Fatalf("synced: %+v", bs)
	}
	ev, _ := e.db.ListAudit(t.Context(), storeAuditFilter("auth.login"))
	if !slices.ContainsFunc(ev, func(a storeAudit) bool {
		return strings.Contains(a.Details, `"method":"ldap"`) && a.Outcome == outcomeSuccess
	}) {
		t.Fatal("ldap login not audited")
	}

	// Lockout of the linked account after repeated wrong directory passwords.
	locked := false
	for range 6 {
		st, code := errCode(t, e.client(), "POST", path, api.LoginRequest{Username: ptr("alice"), Password: "nope"})
		if st == 429 && code == "account_locked" {
			locked = true
			break
		}
	}
	if !locked {
		t.Fatal("no lockout")
	}
	if st, code := errCode(t, e.client(), "POST", path, api.LoginRequest{Username: ptr("alice"), Password: "alicepw"}); st != 429 || code != "account_locked" {
		t.Fatalf("locked account signed in: %d %s", st, code)
	}
}

func TestLDAPLoginMFA(t *testing.T) {
	dir := newLDAP(t)
	e := newEnvWith(t, func(o *Options) { o.IDPPolicy = netguard.Policy{AllowPrivate: true} })
	admin := e.admin()
	var p api.IdentityProvider
	if code := admin.do("POST", "/identity-providers", api.IdentityProviderRequest{Name: "AD", Kind: api.IdentityProviderKindLdap,
		JitProvisioning: ptr(true), DefaultRole: ptr(auth.RoleViewer), Secret: ptr("svcpw"),
		Ldap: &api.LdapConfig{Url: dir.URL(), AllowPlaintext: ptr(true), BindDn: ptr(ldapSvc), UserBaseDn: ldapBase}}, &p); code != 201 {
		t.Fatalf("create: %d", code)
	}
	path := "/auth/ldap/" + p.Id + "/login"
	alice := e.client()
	if code := alice.do("POST", path, api.LoginRequest{Username: ptr("alice"), Password: "alicepw"}, nil); code != 200 {
		t.Fatalf("login: %d", code)
	}
	secret, _ := enableTOTP(t, alice)
	c := e.client()
	var mr api.MfaRequired
	if code := c.do("POST", path, api.LoginRequest{Username: ptr("alice"), Password: "alicepw"}, &mr); code != 202 || !mr.MfaRequired {
		t.Fatalf("mfa required: %d %+v", code, mr)
	}
	code, _ := totp.GenerateCode(secret, time.Now())
	if st := c.do("POST", "/auth/login/mfa", api.SecondFactorRequest{Method: api.SecondFactorMethodTotp, Code: &code}, nil); st != 200 {
		t.Fatalf("complete: %d", st)
	}
	// Deleting the provider keeps the account but removes its link.
	if st := admin.do("DELETE", "/identity-providers/"+p.Id, nil, nil); st != 204 {
		t.Fatalf("delete: %d", st)
	}
	for _, u := range listUsers(t, admin) {
		if u.Username == "alice" && u.Identities != nil {
			t.Fatalf("link survived: %+v", u)
		}
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"": "/", "/": "/", "/stacks?x=1": "/stacks?x=1", "//evil": "/", "/\\evil": "/", "https://evil": "/",
		"stacks": "/", "/a\nb": "/", "javascript:alert(1)": "/",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}
