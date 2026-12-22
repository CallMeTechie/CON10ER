package server

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/oidc"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/testutil/fakeidp"
)

// ssoTest is CON10ER Cloud with an OpenID provider and two tenants with
// their administrators.
type ssoTest struct {
	idpEnv
	cloud        *cloudTest
	op, shop     *cl // the operator and the shop
	mb           *mailbox
	acme, beta   api.CloudTenant
	jana, bertha *cl
}

func newSSOTest(t *testing.T) *ssoTest {
	t.Helper()
	idp, err := fakeidp.New("con10er", "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(idp.Handler())
	t.Cleanup(srv.Close)
	idp.Issuer = srv.URL
	c := newCloudTest(t, func(o *Options) {
		o.TenantIDPClient = restrictIDPClient(srv.Client())
		o.IDPHTTPClient = srv.Client()
	})
	e := &ssoTest{idpEnv: idpEnv{env: c.env, idp: idp, idpSrv: srv}, cloud: c, op: c.admin, shop: c.shop, mb: c.mb}
	a, b := cloudOrder("acme"), cloudOrder("beta")
	a.Plan, b.Plan = "team", "team"
	e.acme, e.jana = c.order(t, a)
	e.beta, e.bertha = c.order(t, b)
	return e
}

func (e *ssoTest) request(name string) api.IdentityProviderRequest {
	return api.IdentityProviderRequest{Name: name, Kind: api.IdentityProviderKindOidc, JitProvisioning: ptr(true), DefaultRole: ptr(auth.RoleViewer),
		Oidc: &api.OidcConfig{Issuer: e.idpSrv.URL, ClientId: "con10er"}, Secret: ptr("s3cret")}
}

// provider creates a provider; the issuer is an address of the test server,
// which the check for public addresses refuses, so it is written afterwards.
func (e *ssoTest) provider(t *testing.T, c *cl, name string) api.IdentityProvider {
	t.Helper()
	b := e.request(name)
	b.Oidc = &api.OidcConfig{Issuer: "https://idp.example.com", ClientId: "con10er"}
	var p api.IdentityProvider
	if st := c.do("POST", "/cloud/workspace/sso", b, &p); st != 201 {
		t.Fatalf("create provider: %d", st)
	}
	e.useTestIssuer(t, p.Id)
	return p
}

func (e *ssoTest) useTestIssuer(t *testing.T, id string) {
	t.Helper()
	p, err := e.db.GetAnyIdentityProvider(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	p.Config = strings.Replace(p.Config, "https://idp.example.com", e.idpSrv.URL, 1)
	if err := e.db.UpdateIdentityProvider(t.Context(), p); err != nil {
		t.Fatal(err)
	}
}

// person selects who signs in at the provider next.
func (e *ssoTest) person(sub, email string, verified bool, groups ...string) {
	e.idp.SetUser(fakeidp.User{Subject: sub, Claims: map[string]any{"preferred_username": sub, "email": email, "email_verified": verified,
		"name": "Person " + sub, "groups": groups}})
}

func (e *ssoTest) sso(t *testing.T, c *cl, slug string) *url.URL {
	t.Helper()
	return e.follow(t, c, e.srv.URL+"/sso/"+slug, nil)
}

func (e *ssoTest) byEmail(t *testing.T, email string) store.User {
	t.Helper()
	u, err := e.db.GetUserByEmail(t.Context(), email)
	if err != nil {
		t.Fatalf("account %s: %v", email, err)
	}
	return u
}

func TestTenantSSOFlow(t *testing.T) {
	e := newSSOTest(t)
	body := e.request("Firma")
	body.Oidc.Issuer = "https://idp.example.com"
	st, raw := e.jana.keyed("POST", "/cloud/workspace/sso", body, "")
	var first api.IdentityProvider
	if err := json.Unmarshal([]byte(raw), &first); err != nil || st != 201 || strings.Contains(raw, "s3cret") {
		t.Fatalf("create: %d %s", st, raw)
	}
	if st := e.jana.do("DELETE", "/cloud/workspace/sso/"+first.Id, nil, nil); st != 204 {
		t.Fatalf("delete: %d", st)
	}
	p := e.provider(t, e.jana, "Firma GmbH")
	if p.CallbackUrl == nil || !strings.HasSuffix(*p.CallbackUrl, "/api/v1/auth/oidc/"+p.Id+"/callback") || p.LoginUrl == nil || !p.SecretSet || p.LicenseLocked != nil {
		t.Fatalf("created: %+v", p)
	}
	for _, path := range []string{"/cloud/workspace/sso", "/cloud/workspace/sso/" + p.Id} {
		var got json.RawMessage
		if st := e.jana.do("GET", path, nil, &got); st != 200 || strings.Contains(string(got), "s3cret") {
			t.Fatalf("%s: %d %s", path, st, got)
		}
	}
	row, err := e.db.GetAnyIdentityProvider(t.Context(), p.Id)
	if err != nil || row.TenantID != e.acme.TenantId || len(row.Secrets) == 0 || strings.Contains(string(row.Secrets), "s3cret") || strings.Contains(row.Config, "s3cret") {
		t.Fatalf("stored: %+v %v", row, err)
	}
	var sso api.CloudSso
	if e.jana.do("GET", "/cloud/workspace/sso", nil, &sso); !sso.Available || sso.Slug != "acme" || !strings.HasSuffix(sso.LoginUrl, "/sso/acme") {
		t.Fatalf("settings: %+v", sso)
	}
	var tr api.IdentityProviderTestResult
	if st := e.jana.do("POST", "/cloud/workspace/sso/"+p.Id+"/test", nil, &tr); st != 200 || !tr.Ok {
		t.Fatalf("test: %d %+v", st, tr)
	}

	// Never listed publicly; the sign-in page only learns that it may ask.
	var pub []api.LoginProvider
	if st := e.client().do("GET", "/auth/providers", nil, &pub); st != 200 || len(pub) != 0 {
		t.Fatalf("public list: %d %+v", st, pub)
	}
	var status api.AuthStatus
	if e.client().do("GET", "/auth/status", nil, &status); !deref(status.CompanyLogin) {
		t.Fatalf("status: %+v", status)
	}

	// The new account belongs to the tenant, also from a browser that is
	// signed in elsewhere, and its address is unconfirmed whatever the provider says.
	e.person("nils", "nils@acme.example", true)
	browser := e.bertha
	if to := e.sso(t, browser, "acme"); to.Path != "/" {
		t.Fatalf("sign-in ended at %s", to)
	}
	var me api.Me
	if browser.do("GET", "/auth/me", nil, &me); me.Tenant == nil || me.Tenant.ActiveId != e.acme.TenantId || me.Tenant.PlatformAdmin {
		t.Fatalf("me: %+v", me.Tenant)
	}
	u := e.byEmail(t, "nils@acme.example")
	if u.TenantID != e.acme.TenantId || u.Role != auth.RoleViewer || u.EmailVerifiedAt != nil || u.AuthSource != store.AuthSourceExternal {
		t.Fatalf("account: %+v", u)
	}
	e.mb.wait(t, "nils@acme.example", 1)
	for _, a := range e.cloud.audits(t, "user.create") {
		if a.ResourceID == u.ID && a.TenantID != e.acme.TenantId {
			t.Errorf("audit entry in tenant %q", a.TenantID)
		}
	}
	for _, x := range listUsers(t, e.op) {
		if x.Id == u.ID && x.TenantId != nil && *x.TenantId != e.acme.TenantId {
			t.Errorf("listed elsewhere: %+v", x)
		}
	}
	// Again, through the link of the provider and to a page: the same account.
	at := time.Now()
	if err := e.db.SetUserEmail(t.Context(), u.ID, u.Email, &at, "", at); err != nil {
		t.Fatal(err)
	}
	if to := e.browserFlow(t, e.client(), p.Id, "/stacks"); to.Path != "/stacks" {
		t.Fatalf("second sign-in: %s", to)
	}
	if v := e.byEmail(t, "nils@acme.example"); v.ID != u.ID || v.EmailVerifiedAt == nil {
		t.Fatalf("second sign-in changed the account: %+v", v)
	}
	// Signing in with a password still works.
	e.cloud.signIn(t, "it@acme.example")
}

// An administrator role by SSO is one of the tenant, never of the server.
func TestTenantSSONoPlatformRights(t *testing.T) {
	e := newSSOTest(t)
	p := e.provider(t, e.jana, "Firma")
	b := e.request("Firma")
	b.DefaultRole, b.Oidc.Issuer = ptr(auth.RoleAdministrator), "https://idp.example.com"
	if st := e.jana.do("PUT", "/cloud/workspace/sso/"+p.Id, b, nil); st != 200 {
		t.Fatalf("update: %d", st)
	}
	e.useTestIssuer(t, p.Id)
	if st := e.jana.do("PUT", "/cloud/workspace/sso/"+p.Id+"/group-mappings", api.ReplaceGroupMappingsRequest{Mappings: []api.GroupMappingInput{
		{ExternalGroup: "*", Role: ptr(auth.RoleAdministrator)}}}, nil); st != 200 {
		t.Fatalf("mappings: %d", st)
	}
	e.person("boss", "boss@acme.example", true, "all")
	c := e.client()
	if to := e.sso(t, c, "acme"); to.Path != "/" {
		t.Fatalf("sign-in: %s", to)
	}
	var me api.Me
	if c.do("GET", "/auth/me", nil, &me); me.Tenant.PlatformAdmin || me.Tenant.ActiveId != e.acme.TenantId {
		t.Fatalf("me: %+v", me.Tenant)
	}
	for _, path := range []string{"/identity-providers", "/settings/auth", "/settings/system-email", "/cloud/tenants"} {
		if st := c.do("GET", path, nil, nil); st != 403 {
			t.Errorf("%s: %d", path, st)
		}
	}
	bs, err := e.db.BindingsForUser(store.Unscoped(t.Context()), e.byEmail(t, "boss@acme.example").ID)
	if err != nil || len(bs) == 0 {
		t.Fatalf("bindings: %v %v", bs, err)
	}
	for _, x := range bs {
		if x.Global || x.TenantID != e.acme.TenantId {
			t.Errorf("binding: %+v", x)
		}
	}
}

func TestTenantSSOSeparation(t *testing.T) {
	e := newSSOTest(t)
	p := e.provider(t, e.jana, "Firma")
	base := "/cloud/workspace/sso"
	good := e.request("Firma")
	good.Oidc.Issuer = "https://idp.example.com"
	maps := api.ReplaceGroupMappingsRequest{Mappings: []api.GroupMappingInput{}}
	calls := []struct {
		method, path string
		body         any
	}{{"GET", "", nil}, {"PUT", "", good}, {"POST", "/test", nil}, {"GET", "/group-mappings", nil}, {"PUT", "/group-mappings", maps}, {"DELETE", "", nil}}
	server := e.createOIDC(t, e.op, "Server", false)
	for _, c := range calls {
		if st, code := errCode(t, e.bertha, c.method, base+"/"+p.Id+c.path, c.body); st != 404 || code != "not_found" {
			t.Errorf("other tenant: %s %s = %d %s", c.method, c.path, st, code)
		}
		// Neither are they providers of the server, nor the other way round.
		if st, _ := errCode(t, e.op, c.method, "/identity-providers/"+p.Id+c.path, c.body); st != 404 {
			t.Errorf("operator: %s %s = %d", c.method, c.path, st)
		}
		if st, _ := errCode(t, e.jana, c.method, base+"/"+server.Id+c.path, c.body); st != 404 {
			t.Errorf("provider of the server: %s %s = %d", c.method, c.path, st)
		}
		if st, code := errCode(t, e.op, c.method, base+"/"+p.Id+c.path, c.body); st != 404 || code != "not_cloud" {
			t.Errorf("tenant of the operator: %s %s = %d %s", c.method, c.path, st, code)
		}
		if st, _ := errCode(t, e.client(), c.method, base+"/"+p.Id+c.path, c.body); st != 401 {
			t.Errorf("nobody: %s %s = %d", c.method, c.path, st)
		}
	}
	var list []api.IdentityProvider
	if e.op.do("GET", "/identity-providers", nil, &list); len(list) != 1 || list[0].Id != server.Id {
		t.Errorf("providers of the server: %+v", list)
	}
	if st, _ := errCode(t, e.jana, "GET", "/identity-providers", nil); st != 403 {
		t.Errorf("tenant administrator lists the providers of the server: %d", st)
	}
	// The same name in another tenant and on the server is free, twice in one is not.
	other := good
	if st := e.bertha.do("POST", base, other, nil); st != 201 {
		t.Errorf("same name in another tenant: %d", st)
	}
	other.Name = "FIRMA"
	if st, code := errCode(t, e.jana, "POST", base, other); st != 409 || code != "conflict" {
		t.Errorf("same name twice: %d %s", st, code)
	}
	// People without the rights of an administrator.
	if st := e.jana.do("POST", "/roles", api.CreateRoleRequest{Name: "acme-people", Permissions: []string{auth.PermUserManage}}, nil); st != 201 {
		t.Fatalf("role: %d", st)
	}
	for _, role := range []string{auth.RoleViewer, "acme-people"} {
		c := e.userWithRole(e.jana, "u-"+role, role)
		if st, _ := errCode(t, c, "GET", base, nil); st != 403 {
			t.Errorf("%s: %d", role, st)
		}
	}
	if st, _ := errCode(t, e.jana, "GET", "/identity-providers/"+p.Id, nil); st != 403 {
		t.Errorf("platform endpoint: %d", st)
	}
	for i := range cloudMaxProviders - 1 {
		other.Name = "P" + strings.Repeat("x", i+1)
		if st := e.jana.do("POST", base, other, nil); st != 201 {
			t.Fatalf("provider %d: %d", i, st)
		}
	}
	other.Name = "one too many"
	if st, code := errCode(t, e.jana, "POST", base, other); st != 409 || code != "too_many_providers" {
		t.Errorf("limit: %d %s", st, code)
	}
}

func TestTenantSSOConfigAndRoles(t *testing.T) {
	e := newSSOTest(t)
	base := "/cloud/workspace/sso"
	for name, mod := range map[string]func(b *api.IdentityProviderRequest){
		"http": func(b *api.IdentityProviderRequest) { b.Oidc.Issuer = "http://idp.example.com" },
		"http allowed": func(b *api.IdentityProviderRequest) {
			b.Oidc.Issuer = "http://idp.example.com"
			b.Oidc.AllowInsecureHttp = ptr(true)
		},
		"insecure flag":   func(b *api.IdentityProviderRequest) { b.Oidc.AllowInsecureHttp = ptr(true) },
		"loopback":        func(b *api.IdentityProviderRequest) { b.Oidc.Issuer = "https://127.0.0.1" },
		"private":         func(b *api.IdentityProviderRequest) { b.Oidc.Issuer = "https://10.0.0.5:8443/realms/x" },
		"cgnat":           func(b *api.IdentityProviderRequest) { b.Oidc.Issuer = "https://100.64.0.1" },
		"metadata":        func(b *api.IdentityProviderRequest) { b.Oidc.Issuer = "https://169.254.169.254" },
		"IPv6 loopback":   func(b *api.IdentityProviderRequest) { b.Oidc.Issuer = "https://[::1]" },
		"IPv6 private":    func(b *api.IdentityProviderRequest) { b.Oidc.Issuer = "https://[fd00::1]" },
		"mapped":          func(b *api.IdentityProviderRequest) { b.Oidc.Issuer = "https://[::ffff:10.0.0.1]" },
		"localhost":       func(b *api.IdentityProviderRequest) { b.Oidc.Issuer = "https://localhost" },
		"container name":  func(b *api.IdentityProviderRequest) { b.Oidc.Issuer = "https://postgres:5432" },
		"no default role": func(b *api.IdentityProviderRequest) { b.DefaultRole = nil },
		"unknown role":    func(b *api.IdentityProviderRequest) { b.DefaultRole = ptr("beta-role") },
		"LDAP": func(b *api.IdentityProviderRequest) {
			b.Kind, b.Oidc, b.Ldap = "ldap", nil, &api.LdapConfig{Url: "ldaps://x.example.com", UserBaseDn: "dc=x"}
		},
		"OIDC and LDAP": func(b *api.IdentityProviderRequest) {
			b.Ldap = &api.LdapConfig{Url: "ldaps://x.example.com", UserBaseDn: "dc=x"}
		},
		"oversized setting": func(b *api.IdentityProviderRequest) { b.Oidc.ClientId = strings.Repeat("x", tenantIDPMaxConfig) },
	} {
		if name == "unknown role" {
			if st := e.bertha.do("POST", "/roles", api.CreateRoleRequest{Name: "beta-role", Permissions: []string{auth.PermContainerLogs}}, nil); st != 201 {
				t.Fatalf("role: %d", st)
			}
		}
		b := e.request("X")
		b.Oidc = &api.OidcConfig{Issuer: "https://idp.example.com", ClientId: "con10er"}
		mod(&b)
		if st, code := errCode(t, e.jana, "POST", base, b); st != 400 {
			t.Errorf("%s: %d %s", name, st, code)
		}
	}

	p := e.provider(t, e.jana, "Firma")
	var betaGroup api.Group
	if st := e.bertha.do("POST", "/groups", api.GroupRequest{Name: "B"}, &betaGroup); st != 201 {
		t.Fatalf("group: %d", st)
	}
	for name, m := range map[string]api.GroupMappingInput{
		"host of the operator":  {ExternalGroup: "x", Role: ptr(auth.RoleViewer), EnvironmentId: ptr("env-local")},
		"role of another":       {ExternalGroup: "x", Role: ptr("beta-role")},
		"group of another":      {ExternalGroup: "x", LocalGroupId: ptr(betaGroup.Id)},
		"role of another, host": {ExternalGroup: "x", Role: ptr("beta-role"), EnvironmentId: ptr("env-local")},
	} {
		if st, code := errCode(t, e.jana, "PUT", base+"/"+p.Id+"/group-mappings", api.ReplaceGroupMappingsRequest{Mappings: []api.GroupMappingInput{m}}); st != 400 {
			t.Errorf("mapping to the %s: %d %s", name, st, code)
		}
	}

	// Someone with fewer rights cannot take over a provider that hands out more –
	// also not without touching the role.
	if st := e.jana.do("POST", "/roles", api.CreateRoleRequest{Name: "acme-helpdesk", Permissions: []string{auth.PermUserManage, auth.PermRoleManage}}, nil); st != 201 {
		t.Fatalf("role: %d", st)
	}
	weak := e.userWithRole(e.jana, "helpdesk", "acme-helpdesk")
	b := e.request("Firma")
	b.Oidc.Issuer = "https://idp.example.com"
	b.DefaultRole = ptr(auth.RoleAdministrator)
	if st, code := errCode(t, weak, "POST", base, b); st != 403 || code != "escalation" {
		t.Errorf("weak creates: %d %s", st, code)
	}
	if st := e.jana.do("PUT", base+"/"+p.Id, b, nil); st != 200 {
		t.Fatalf("administrator role: %d", st)
	}
	for _, role := range []*string{ptr(auth.RoleAdministrator), nil} {
		b.DefaultRole = role
		if st, code := errCode(t, weak, "PUT", base+"/"+p.Id, b); st != 403 || code != "escalation" {
			t.Errorf("weak saves with role %v: %d %s", role, st, code)
		}
	}
	// The same for the roles of the mappings.
	if st := e.jana.do("POST", "/roles", api.CreateRoleRequest{Name: "acme-empty", Permissions: []string{}}, nil); st != 201 {
		t.Fatalf("role: %d", st)
	}
	b.DefaultRole = ptr("acme-empty")
	if st := e.jana.do("PUT", base+"/"+p.Id, b, nil); st != 200 {
		t.Fatalf("empty role: %d", st)
	}
	if st := weak.do("PUT", base+"/"+p.Id, b, nil); st != 200 {
		t.Errorf("weak saves what they may hand out: %d", st)
	}
	if st := e.jana.do("PUT", base+"/"+p.Id+"/group-mappings", api.ReplaceGroupMappingsRequest{Mappings: []api.GroupMappingInput{
		{ExternalGroup: "it", Role: ptr(auth.RoleAdministrator)}}}, nil); st != 200 {
		t.Fatalf("mapping: %d", st)
	}
	if st, code := errCode(t, weak, "PUT", base+"/"+p.Id, b); st != 403 || code != "escalation" {
		t.Errorf("weak saves with mapped administrators: %d %s", st, code)
	}
	// A role in use cannot be deleted, nor widened by someone without the rights.
	if st, code := errCode(t, e.jana, "DELETE", "/roles/acme-empty", nil); st != 409 || code != "in_use" {
		t.Errorf("delete the default role: %d %s", st, code)
	}
	if st, _ := errCode(t, weak, "PATCH", "/roles/acme-empty", api.UpdateRoleRequest{Permissions: &[]string{auth.PermContainerExec}}); st != 403 {
		t.Errorf("weak widens the default role: %d", st)
	}
}

// The provider of a tenant claims addresses of others, "verified": nothing
// is signed in, linked or changed.
func TestTenantSSONoTakeover(t *testing.T) {
	e := newSSOTest(t)
	e.provider(t, e.jana, "Firma")
	if st := e.op.do("POST", "/users", api.CreateUserRequest{Email: ptr("root@operator.example"), Password: ptr("user password 12"),
		Role: auth.RoleAdministrator}, nil); st != 201 {
		t.Fatalf("operator account: %d", st)
	}
	victims := []string{"root@operator.example", "it@beta.example", "IT@Beta.example", "it@acme.example"}
	for i, email := range victims {
		before := e.byEmail(t, email)
		e.person("evil-"+string(rune('a'+i)), email, true)
		c := e.client()
		if to := e.sso(t, c, "acme"); errorOf(to) != "email_taken" {
			t.Errorf("%s: %s", email, to)
		}
		if st := c.do("GET", "/auth/me", nil, nil); st != 401 {
			t.Errorf("%s: signed in", email)
		}
		after := e.byEmail(t, email)
		if after.ID != before.ID || after.Email != before.Email || after.UpdatedAt != before.UpdatedAt || after.TenantID != before.TenantID {
			t.Errorf("%s changed: %+v -> %+v", email, before, after)
		}
		if ids, _ := e.db.ListIdentities(t.Context(), before.ID); len(ids) != 0 {
			t.Errorf("%s linked: %+v", email, ids)
		}
	}
	// The administrator sees who was refused – in their own log only.
	var refused int
	for _, a := range e.cloud.audits(t, "auth.login") {
		if !strings.Contains(a.Details, "email_taken") {
			continue
		}
		refused++
		if !strings.Contains(a.Details, e.idpSrv.URL+"|evil-") {
			t.Errorf("external ID missing: %s", a.Details)
		}
		if a.TenantID != e.acme.TenantId {
			t.Errorf("refusal in tenant %q", a.TenantID)
		}
	}
	if refused != len(victims) {
		t.Errorf("%d refusals recorded", refused)
	}

	// Later the provider reports the address of someone else for its own account.
	e.person("nils", "nils@acme.example", true)
	if to := e.sso(t, e.client(), "acme"); to.Path != "/" {
		t.Fatalf("sign-in: %s", to)
	}
	nils := e.byEmail(t, "nils@acme.example")
	e.person("nils", "it@beta.example", true)
	if to := e.sso(t, e.client(), "acme"); to.Path != "/" {
		t.Fatalf("sign-in with a taken address: %s", to)
	}
	if u := e.byEmail(t, "nils@acme.example"); u.ID != nils.ID {
		t.Errorf("address changed: %+v", u)
	}
	if u := e.byEmail(t, "it@beta.example"); u.ID == nils.ID || u.TenantID != e.beta.TenantId {
		t.Errorf("address taken over: %+v", u)
	}
	// A free one is taken, unconfirmed.
	e.person("nils", "nils.new@acme.example", true)
	e.sso(t, e.client(), "acme")
	if u := e.byEmail(t, "nils.new@acme.example"); u.ID != nils.ID || u.EmailVerifiedAt != nil {
		t.Errorf("new address: %+v", u)
	}

	// No address, no account.
	e.person("ghost", "", true)
	if to := e.sso(t, e.client(), "acme"); errorOf(to) != "email_missing" {
		t.Errorf("without address: %s", to)
	}
}

// Even a link in the database to an account elsewhere signs nobody in.
func TestTenantSSOForeignLink(t *testing.T) {
	e := newSSOTest(t)
	p := e.provider(t, e.jana, "Firma")
	link := func(userID, sub string) {
		if err := e.db.CreateIdentity(t.Context(), store.UserIdentity{ID: uuid.NewString(), UserID: userID, ProviderID: p.Id,
			ExternalID: e.idpSrv.URL + "|" + sub, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	link(e.byEmail(t, "it@beta.example").ID, "x")
	e.person("x", "x@acme.example", true)
	if to := e.sso(t, e.client(), "acme"); errorOf(to) != "not_linked" {
		t.Errorf("account of another tenant: %s", to)
	}
	// An account of the tenant with rights on the whole server.
	it := e.byEmail(t, "it@acme.example")
	link(it.ID, "y")
	if err := e.db.CreateBinding(store.Unscoped(t.Context()), store.RoleBinding{ID: "g", SubjectType: store.SubjectUser, SubjectID: it.ID,
		Role: auth.RoleAdministrator, CreatedAt: time.Now(), Global: true}); err != nil {
		t.Fatal(err)
	}
	e.person("y", "it@acme.example", true)
	if to := e.sso(t, e.client(), "acme"); errorOf(to) != "platform_account" {
		t.Errorf("platform account: %s", to)
	}
}

func TestTenantSSOManualLink(t *testing.T) {
	e := newSSOTest(t)
	p := e.provider(t, e.jana, "Firma")
	it, other := e.byEmail(t, "it@acme.example"), e.byEmail(t, "it@beta.example")
	good := api.LinkIdentityRequest{ProviderId: p.Id, ExternalId: e.idpSrv.URL + "|jana"}
	if st, _ := errCode(t, e.jana, "POST", "/users/"+other.ID+"/identities", good); st != 404 {
		t.Errorf("person of another tenant: %d", st)
	}
	if st, _ := errCode(t, e.bertha, "POST", "/users/"+other.ID+"/identities", good); st == 201 {
		t.Errorf("provider of another tenant: %d", st)
	}
	if st, _ := errCode(t, e.op, "POST", "/users/"+userID(t, e.op, "admin")+"/identities", good); st != 400 {
		t.Errorf("operator links to the provider of a tenant: %d", st)
	}
	if st, _ := errCode(t, e.jana, "POST", "/users/"+it.ID+"/identities", api.LinkIdentityRequest{ProviderId: p.Id, ExternalId: "https://other.example|jana"}); st != 400 {
		t.Errorf("other issuer: %d", st)
	}
	if st := e.jana.do("POST", "/roles", api.CreateRoleRequest{Name: "acme-helpdesk", Permissions: []string{auth.PermUserManage, auth.PermRoleManage}}, nil); st != 201 {
		t.Fatalf("role: %d", st)
	}
	weak := e.userWithRole(e.jana, "helpdesk", "acme-helpdesk")
	if st, code := errCode(t, weak, "POST", "/users/"+it.ID+"/identities", good); st != 403 || code != "escalation" {
		t.Errorf("weak links an administrator: %d %s", st, code)
	}
	if st := e.jana.do("POST", "/users/"+it.ID+"/identities", good, nil); st != 201 {
		t.Fatalf("link: %d", st)
	}
	e.person("jana", "changed@acme.example", true)
	c := e.client()
	if to := e.sso(t, c, "acme"); to.Path != "/" {
		t.Fatalf("sign-in: %s", to)
	}
	// A local account keeps its own address.
	if u := e.byEmail(t, "it@acme.example"); u.ID != it.ID {
		t.Errorf("account: %+v", u)
	}
}

func TestTenantSSOPlanAndState(t *testing.T) {
	e := newSSOTest(t)
	p := e.provider(t, e.jana, "Firma")
	path := "/cloud/workspace/sso"
	setPlan := func(plan string) { e.cloud.patch(t, e.acme.TenantId, map[string]any{"plan": plan}) }
	setPlan("start")
	var se api.Error
	b := e.request("Zwei")
	b.Oidc.Issuer = "https://idp.example.com"
	for _, c := range []struct {
		method, path string
		body         any
	}{{"POST", path, b}, {"PUT", path + "/" + p.Id, b}, {"POST", path + "/" + p.Id + "/test", nil},
		{"PUT", path + "/" + p.Id + "/group-mappings", api.ReplaceGroupMappingsRequest{Mappings: []api.GroupMappingInput{}}}} {
		if st := e.jana.do(c.method, c.path, c.body, &se); st != 403 || se.Code != "plan_feature" || deref(se.UpgradeUrl) == "" {
			t.Errorf("start plan: %s %s = %d %+v", c.method, c.path, st, se)
		}
	}
	var sso api.CloudSso
	if st := e.jana.do("GET", path, nil, &sso); st != 200 || sso.Available || len(sso.Providers) != 1 || sso.UpgradeUrl == "" {
		t.Errorf("settings without the feature: %d %+v", st, sso)
	}
	e.person("nils", "nils@acme.example", true)
	if to := e.sso(t, e.client(), "acme"); errorOf(to) != ssoUnavailable {
		t.Errorf("sign-in without the feature: %s", to)
	}
	if to := e.browserFlow(t, e.client(), p.Id, ""); errorOf(to) != "idp_unavailable" {
		t.Errorf("provider link without the feature: %s", to)
	}

	// The limit of the plan counts.
	setPlan("team")
	e.cloud.patch(t, e.acme.TenantId, map[string]any{"limits": map[string]int{"stacks": 3, "users": 1}})
	if to := e.sso(t, e.client(), "acme"); errorOf(to) != "plan_limit" {
		t.Errorf("full plan: %s", to)
	}
	e.cloud.patch(t, e.acme.TenantId, map[string]any{"limits": map[string]int{"stacks": 3, "users": 3}})

	setState := func(s string) { e.cloud.patch(t, e.acme.TenantId, map[string]any{"state": s}) }
	for i, s := range []string{"active", "past_due"} {
		setState(s)
		sub := "p" + s
		e.person(sub, sub+"@acme.example", true)
		if to := e.sso(t, e.client(), "acme"); to.Path != "/" {
			t.Errorf("%s (%d): %s", s, i, to)
		}
	}
	// Suspended between start and callback, and before the start.
	var cb string
	c := e.client()
	e.follow(t, c, e.srv.URL+"/sso/acme", &cb)
	setState("suspended")
	if to := e.follow(t, c, cb, nil); errorOf(to) == "" {
		t.Errorf("suspended during the sign-in: %s", to)
	}
	if to := e.sso(t, e.client(), "acme"); errorOf(to) != ssoUnavailable {
		t.Errorf("suspended: %s", to)
	}
	setState("read_only")
	e.cloud.patch(t, e.acme.TenantId, map[string]any{"limits": map[string]int{"stacks": 3, "users": 9}})
	if to := e.sso(t, e.client(), "acme"); to.Path != "/" {
		t.Errorf("read-only, existing account: %s", to)
	}
	e.person("late", "late@acme.example", true)
	if to := e.sso(t, e.client(), "acme"); errorOf(to) != "tenant_read_only" {
		t.Errorf("read-only, new account: %s", to)
	}
	if st, code := errCode(t, e.cloud.signIn(t, "it@acme.example"), "POST", path, b); st != 403 || code != "tenant_read_only" {
		t.Errorf("read-only: %d %s", st, code)
	}

	// Deleting the tenant removes its provider, links and accounts; the others stay.
	bp := e.provider(t, e.bertha, "Beta")
	if st := e.shop.do("DELETE", "/cloud/tenants/"+e.acme.TenantId, nil, nil); st != 204 {
		t.Fatalf("delete: %d", st)
	}
	if _, err := e.db.GetAnyIdentityProvider(t.Context(), p.Id); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("provider after deletion: %v", err)
	}
	if ids, _ := e.db.ListIdentities(t.Context(), ""); len(ids) != 0 {
		t.Errorf("links after deletion: %+v", ids)
	}
	if _, err := e.db.GetAnyIdentityProvider(t.Context(), bp.Id); err != nil {
		t.Errorf("provider of the other tenant: %v", err)
	}
	if to := e.sso(t, e.client(), "acme"); errorOf(to) != ssoUnavailable {
		t.Errorf("deleted: %s", to)
	}
}

func TestTenantSSOStateBound(t *testing.T) {
	e := newSSOTest(t)
	a, b := e.provider(t, e.jana, "Firma"), e.provider(t, e.bertha, "Firma")
	e.person("nils", "nils@acme.example", true)
	c := e.client()
	var cb string
	e.follow(t, c, e.srv.URL+"/sso/acme", &cb)
	if !strings.Contains(cb, a.Id) {
		t.Fatalf("callback %s", cb)
	}
	// The state of one provider at the callback of another tenant's.
	if to := e.follow(t, c, strings.Replace(cb, a.Id, b.Id, 1), nil); errorOf(to) != "state_invalid" {
		t.Errorf("state of another tenant: %s", to)
	}
	// It was used up by that.
	if to := e.follow(t, c, cb, nil); errorOf(to) != "state_invalid" {
		t.Errorf("used state: %s", to)
	}
	// In another browser.
	cb = ""
	e.follow(t, c, e.srv.URL+"/sso/acme", &cb)
	if to := e.follow(t, e.client(), cb, nil); errorOf(to) != "state_invalid" {
		t.Errorf("another browser: %s", to)
	}
	// The tenant recorded in the state must be the one of the provider.
	cb = ""
	e.follow(t, c, e.srv.URL+"/sso/acme", &cb)
	if _, err := e.db.ExecContext(t.Context(), `UPDATE auth_challenges SET data = replace(data, '`+e.acme.TenantId+`', '`+e.beta.TenantId+`')`); err != nil {
		t.Fatal(err)
	}
	if to := e.follow(t, c, cb, nil); errorOf(to) != "idp_unavailable" {
		t.Errorf("state with another tenant: %s", to)
	}
	if _, err := e.db.GetUserByEmail(t.Context(), "nils@acme.example"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an account was created: %v", err)
	}
}

func rawGet(t *testing.T, target string) (int, http.Header, string) {
	t.Helper()
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := hc.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	res.Header.Del("Date")
	res.Header.Del("X-Request-Id")
	return res.StatusCode, res.Header, string(b)
}

func TestTenantSSOSlugTellsNothing(t *testing.T) {
	e := newSSOTest(t)
	p := e.provider(t, e.bertha, "Aus")
	b := e.request("Aus")
	b.Enabled, b.Oidc.Issuer = ptr(false), "https://idp.example.com"
	if st := e.bertha.do("PUT", "/cloud/workspace/sso/"+p.Id, b, nil); st != 200 {
		t.Fatalf("switch off: %d", st)
	}
	// acme has no provider, beta one that is switched off, the others do not exist.
	var want string
	for i, slug := range []string{"nobody", "acme", "beta", "default", "A%2F..", "x"} {
		st, hd, body := rawGet(t, e.srv.URL+"/sso/"+slug)
		got := http.StatusText(st) + " " + body
		for k, v := range hd {
			_ = k
			got += strings.Join(v, ",")
		}
		if hd.Get("Location") != "/login?error=sso_unavailable" || len(hd.Values("Set-Cookie")) != 0 {
			t.Errorf("%s: %d %v", slug, st, hd)
		}
		if i == 0 {
			want = body
		} else if body != want {
			t.Errorf("%s answers differently: %q, want %q", slug, got, want)
		}
	}
	// Guessing is slow.
	limited := false
	for range 12 {
		if _, hd, _ := rawGet(t, e.srv.URL+"/sso/nobody"); hd.Get("Location") == "/login?error=rate_limited" {
			limited = true
		}
	}
	if !limited {
		t.Error("guessing short names is not limited")
	}
}

// An unreachable provider answers like an unknown short name.
func TestTenantSSOUnreachable(t *testing.T) {
	e := newSSOTest(t)
	e.provider(t, e.jana, "Firma")
	e.idpSrv.Close()
	if _, hd, _ := rawGet(t, e.srv.URL+"/sso/acme"); hd.Get("Location") != "/login?error=sso_unavailable" {
		t.Errorf("unreachable: %v", hd)
	}
}

// Without CON10ER Cloud nothing of it exists.
func TestTenantSSOCloudOff(t *testing.T) {
	e := newIDPEnv(t, nil)
	admin := e.admin()
	if _, hd, _ := rawGet(t, e.srv.URL+"/sso/acme"); strings.Contains(hd.Get("Location"), "sso_unavailable") {
		t.Error("/sso exists without CON10ER Cloud")
	}
	var st api.AuthStatus
	if e.client().do("GET", "/auth/status", nil, &st); deref(st.CompanyLogin) {
		t.Error("the sign-in page offers the company account")
	}
	if st, code := errCode(t, admin, "GET", "/cloud/workspace/sso", nil); st != 404 || code != "not_cloud" {
		t.Errorf("settings: %d %s", st, code)
	}
	now := time.Now()
	if err := e.db.CreateIdentityProvider(t.Context(), store.IdentityProvider{ID: "left", TenantID: "t1", Name: "x", Kind: "oidc", Enabled: true,
		Config: `{"issuer":"` + e.idpSrv.URL + `","clientId":"con10er"}`, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if to := e.browserFlow(t, e.client(), "left", ""); errorOf(to) != "idp_unavailable" {
		t.Errorf("left-over provider: %s", to)
	}
}

// ---- network ----

type mapResolver map[string]string

func (m mapResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if a, ok := m[host]; ok {
		return []netip.Addr{netip.MustParseAddr(a)}, nil
	}
	return nil, errors.New("no such host")
}

// The client of production refuses every address that is not public, with
// the address it would really connect to.
func TestTenantIDPClientBlocks(t *testing.T) {
	hit := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	t.Cleanup(srv.Close)
	_, port, _ := strings.Cut(strings.TrimPrefix(srv.URL, "https://"), ":")
	names := mapResolver{}
	for i, a := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "::1", "fe80::1", "fd00::1",
		"fd00:ec2::254", "::ffff:127.0.0.1", "64:ff9b::7f00:1"} {
		names["h"+string(rune('a'+i))+".example.com"] = a
	}
	c := newTenantIDPClient(&netguard.Dialer{Resolver: names, Timeout: time.Second})
	for host, a := range names {
		res, err := c.Get("https://" + host + ":" + port + "/.well-known/openid-configuration")
		if err == nil {
			_ = res.Body.Close()
		}
		if !errors.Is(err, netguard.ErrBlocked) {
			t.Errorf("%s: %v", a, err)
		}
		if _, err := oidc.New(t.Context(), oidc.Config{Issuer: "https://" + host + ":" + port, ClientID: "c", RedirectURL: "https://x.example/cb"}, c); !errors.Is(err, netguard.ErrBlocked) {
			t.Errorf("discovery at %s: %v", a, err)
		}
	}
	if res, err := c.Get("http://ha.example.com:" + port); err == nil {
		_ = res.Body.Close()
		t.Error("http is allowed")
	}
	if hit {
		t.Error("a blocked server was called")
	}
}

// The customer's server is public but points to an internal one: with every
// endpoint of the discovery document and with redirects.
func TestTenantIDPClientIndirect(t *testing.T) {
	hit := map[string]bool{}
	internal := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { hit[r.URL.Path] = true }))
	t.Cleanup(internal.Close)
	idp, err := fakeidp.New("c", "s")
	if err != nil {
		t.Fatal(err)
	}
	inner := idp.Handler()
	target := "" // which endpoint points inwards
	pub := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := strings.CutPrefix(target, "redirect:"); ok && r.URL.Path == name {
			http.Redirect(w, r, "https://internal.example.com:"+portOfURL(internal.URL)+"/hit", http.StatusTemporaryRedirect)
			return
		}
		if r.URL.Path != "/.well-known/openid-configuration" {
			if r.URL.Path == "/token" && target == "userinfo_endpoint" {
				// Ask for userinfo: an ID token without the usual claims.
				inner.ServeHTTP(w, r)
				return
			}
			inner.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		inner.ServeHTTP(rec, r)
		var doc map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &doc)
		if _, ok := doc[target]; ok {
			doc[target] = "https://internal.example.com:" + portOfURL(internal.URL) + "/" + target
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(doc)
	}))
	t.Cleanup(pub.Close)

	// 127.0.0.1 stands for the public address here; the internal one stays blocked.
	idp.Issuer = "https://idp.example.com:" + portOfURL(pub.URL)
	d := &netguard.Dialer{Policy: netguard.Policy{AllowHosts: []string{"idp.example.com"}},
		Resolver: mapResolver{"idp.example.com": "127.0.0.1", "internal.example.com": "127.0.0.1"}}
	base := d.Client(5 * time.Second)
	base.Transport.(*http.Transport).TLSClientConfig = pub.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	c := restrictIDPClient(base)
	cfg := oidc.Config{Issuer: idp.Issuer, ClientID: "c", ClientSecret: "s", RedirectURL: "https://app.example.com/cb"}
	idp.SetUser(fakeidp.User{Subject: "s1", Claims: map[string]any{}}) // no claims: userinfo is asked

	signIn := func() error {
		p, err := oidc.New(t.Context(), cfg, c)
		if err != nil {
			return err
		}
		st, _ := oidc.NewState()
		hc := &http.Client{Transport: base.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := hc.Get(p.AuthURL(st.State, st.Nonce, st.Verifier))
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		loc, _ := url.Parse(res.Header.Get("Location"))
		_, err = p.Exchange(t.Context(), loc.Query().Get("code"), st.Verifier, st.Nonce)
		return err
	}
	// The browser goes to the authorization endpoint, not the server.
	for _, target = range []string{"token_endpoint", "jwks_uri", "userinfo_endpoint", "redirect:/token", "redirect:/jwks", "redirect:/userinfo",
		"redirect:/.well-known/openid-configuration"} {
		if err := signIn(); err == nil || !strings.Contains(err.Error(), "blocked") {
			t.Errorf("%s: %v", target, err)
		}
	}
	target = "jwks_uri"
	p, err := oidc.New(t.Context(), cfg, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.CheckKeys(t.Context()); !errors.Is(err, netguard.ErrBlocked) {
		t.Errorf("connection test: %v", err)
	}
	if len(hit) != 0 {
		t.Errorf("the internal server was called: %v", hit)
	}
	target = ""
	if err := signIn(); err != nil && strings.Contains(err.Error(), "blocked") {
		t.Errorf("a clean provider is blocked: %v", err)
	}
}

func portOfURL(raw string) string { u, _ := url.Parse(raw); return u.Port() }

func TestTenantIDPClientLimits(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "plain") }))
	t.Cleanup(plain.Close)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/exact":
			_, _ = w.Write(make([]byte, tenantIDPMaxBody))
		case "/length":
			_, _ = w.Write(make([]byte, tenantIDPMaxBody+1))
		case "/chunked":
			for range 40 {
				_, _ = w.Write(make([]byte, 64<<10))
				w.(http.Flusher).Flush()
			}
		case "/gzip":
			w.Header().Set("Content-Encoding", "gzip")
			z := gzip.NewWriter(w)
			_, _ = z.Write(make([]byte, 20<<20))
			_ = z.Close()
		case "/http":
			http.Redirect(w, r, plain.URL, http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		}
	}))
	t.Cleanup(srv.Close)
	c := restrictIDPClient(srv.Client())
	if c.Timeout != idpTimeout || c.Timeout <= 0 {
		t.Errorf("timeout %s", c.Timeout)
	}
	get := func(path string) error {
		res, err := c.Get(srv.URL + path)
		if err != nil {
			return err
		}
		defer func() { _ = res.Body.Close() }()
		_, err = io.ReadAll(res.Body)
		return err
	}
	if err := get("/exact"); err != nil {
		t.Errorf("allowed size: %v", err)
	}
	for _, path := range []string{"/length", "/chunked", "/gzip"} {
		if err := get(path); !errors.Is(err, errResponseTooLarge) {
			t.Errorf("%s: %v", path, err)
		}
	}
	for _, path := range []string{"/http", "/loop"} {
		if err := get(path); err == nil {
			t.Errorf("%s was followed", path)
		}
	}
}

// The connection test does not tell the customer about the operator's
// network: refused, unknown and silent addresses look the same.
func TestTenantIDPProblemHidesNetwork(t *testing.T) {
	c := newTenantIDPClient(&netguard.Dialer{Timeout: time.Second, Resolver: mapResolver{"intern.example.com": "10.0.0.1"}})
	var got []string
	for _, host := range []string{"intern.example.com", "missing.example.com"} {
		_, err := oidc.New(t.Context(), oidc.Config{Issuer: "https://" + host, ClientID: "c", RedirectURL: "https://x.example/cb"}, c)
		if err == nil {
			t.Fatal("reached")
		}
		_, msg := tenantIDPProblem(err)
		got = append(got, msg)
	}
	_, msg := tenantIDPProblem(context.DeadlineExceeded)
	got = append(got, msg)
	for _, m := range got {
		if m != got[0] || strings.Contains(m, "10.") || strings.Contains(m, "blocked") {
			t.Errorf("message %q", m)
		}
	}
	// CON10ER_IDP_ALLOW_PRIVATE is for the providers of the server only.
	e := newCloudTest(t, func(o *Options) { o.IDPPolicy = netguard.Policy{AllowPrivate: true, AllowHosts: []string{"127.0.0.1"}} })
	b := cloudOrder("acme")
	b.Plan = "team"
	ct, jana := e.order(t, b)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the internal server was called") }))
	t.Cleanup(srv.Close)
	now := time.Now()
	if err := e.db.CreateIdentityProvider(t.Context(), store.IdentityProvider{ID: "p1", TenantID: ct.TenantId, Name: "x", Kind: "oidc", Enabled: true,
		Config: `{"issuer":"` + srv.URL + `","clientId":"c"}`, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	var tr api.IdentityProviderTestResult
	if st := jana.do("POST", "/cloud/workspace/sso/p1/test", nil, &tr); st != 200 || tr.Ok || deref(tr.Error) != got[0] {
		t.Errorf("test: %d %+v", st, tr)
	}
}

// TestTenantSSOProviderAnswers: a provider without a username claim (such as
// Google) works, and the tenant's audit log names a wrong client secret.
func TestTenantSSOProviderAnswers(t *testing.T) {
	e := newSSOTest(t)
	p := e.provider(t, e.jana, "Firma")
	e.idp.SetUser(fakeidp.User{Subject: "1234", Claims: map[string]any{"email": "mia@acme.example", "email_verified": true, "name": "Mia"}})
	if u := e.sso(t, e.client(), "acme"); u.Query().Get("error") != "" {
		t.Fatalf("without username claim: %s", u)
	}
	if u := e.byEmail(t, "mia@acme.example"); u.TenantID != e.acme.TenantId {
		t.Fatalf("account: %+v", u)
	}
	e.idp.ClientSecret = "changed"
	if u := e.sso(t, e.client(), "acme"); u.Query().Get("error") != "idp_failed" {
		t.Fatalf("wrong secret: %s", u)
	}
	found := false
	for _, a := range e.cloud.audits(t, "auth.login") {
		if strings.Contains(a.Details, "refused client ID or secret") && strings.Contains(a.Details, p.Id) {
			found = a.TenantID == e.acme.TenantId
		}
	}
	if !found {
		t.Error("the audit log of the tenant does not name the wrong secret")
	}
}
