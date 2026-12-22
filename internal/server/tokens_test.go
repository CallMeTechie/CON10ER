package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
)

// withToken returns a client that authenticates with an API token only.
func (e *env) withToken(secret string) *cl {
	return &cl{t: e.t, e: e, h: &http.Client{}, bearer: secret}
}

func TestAPITokens(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	var created api.ApiTokenCreated
	if code := admin.do("POST", "/auth/tokens", api.CreateTokenRequest{Name: "ci"}, &created); code != 201 ||
		!strings.HasPrefix(created.Secret, auth.TokenPrefix) || !strings.HasPrefix(created.Secret, created.Token.Prefix) {
		t.Fatalf("create token: %d %+v", code, created)
	}
	tok := e.withToken(created.Secret)
	me := tok.me()
	if me.AuthMethod == nil || *me.AuthMethod != api.MeAuthMethodToken || me.User.Username != "admin" {
		t.Fatalf("me via token: %+v", me)
	}
	if code := tok.do("GET", "/users", nil, nil); code != 200 {
		t.Fatalf("users via token: %d", code)
	}
	// Account endpoints need a session.
	if code := tok.do("POST", "/auth/tokens", api.CreateTokenRequest{Name: "more"}, nil); code != 403 {
		t.Fatalf("token creates token: %d", code)
	}
	if code := tok.do("PUT", "/auth/me/password", api.ChangePasswordRequest{CurrentPassword: "admin password 1", NewPassword: "another password"}, nil); code != 403 {
		t.Fatalf("token changes password: %d", code)
	}
	var list []api.ApiToken
	if code := tok.do("GET", "/auth/tokens", nil, &list); code != 200 || len(list) != 1 || list[0].LastUsedAt == nil {
		t.Fatalf("list tokens: %d %+v", code, list)
	}

	// Restricted token: intersection with the owner's rights.
	var restricted api.ApiTokenCreated
	admin.do("POST", "/auth/tokens", api.CreateTokenRequest{Name: "read", Permissions: &[]string{auth.PermEnvironmentRead}}, &restricted)
	rt := e.withToken(restricted.Secret)
	if code := rt.do("GET", "/environments", nil, nil); code != 200 {
		t.Fatalf("restricted read: %d", code)
	}
	if code := rt.do("GET", "/users", nil, nil); code != 403 {
		t.Fatalf("restricted users: %d", code)
	}
	if code := rt.do("GET", "/environments/"+e.envID+"/containers", nil, nil); code != 403 {
		t.Fatalf("restricted containers: %d", code)
	}
	if code := admin.do("POST", "/auth/tokens", api.CreateTokenRequest{Name: "x", Permissions: &[]string{"bogus"}}, nil); code != 400 {
		t.Fatalf("unknown permission: %d", code)
	}
	past := time.Now().Add(-time.Hour)
	if code := admin.do("POST", "/auth/tokens", api.CreateTokenRequest{Name: "x", ExpiresAt: &past}, nil); code != 400 {
		t.Fatalf("expiry in the past: %d", code)
	}

	// Expiry.
	soon := time.Now().Add(time.Hour)
	var exp api.ApiTokenCreated
	admin.do("POST", "/auth/tokens", api.CreateTokenRequest{Name: "short", ExpiresAt: &soon}, &exp)
	et := e.withToken(exp.Secret)
	if code := et.do("GET", "/auth/me", nil, nil); code != 200 {
		t.Fatalf("before expiry: %d", code)
	}
	if _, err := e.db.ExecContext(context.Background(), sqlFor(e.db, `UPDATE api_tokens SET expires_at = ? WHERE id = ?`),
		time.Now().Add(-time.Second).UnixMicro(), exp.Token.Id); err != nil {
		t.Fatal(err)
	}
	if code := et.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("after expiry: %d", code)
	}

	// Revocation and garbage.
	if code := admin.do("DELETE", "/auth/tokens/"+created.Token.Id, nil, nil); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	if code := tok.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("revoked token: %d", code)
	}
	if code := e.withToken("c10t_nonsense").do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("unknown token: %d", code)
	}
}

func TestServiceAccounts(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	op := e.userWithRole(admin, "op", auth.RoleOperator)
	if code := op.do("GET", "/service-accounts", nil, nil); code != 403 {
		t.Fatalf("operator lists service accounts: %d", code)
	}
	var sa api.User
	if code := admin.do("POST", "/service-accounts", api.CreateServiceAccountRequest{Name: "deploy-bot", Role: auth.RoleViewer}, &sa); code != 201 ||
		sa.Kind != api.UserKindService {
		t.Fatalf("create service account: %d %+v", code, sa)
	}
	if code := admin.do("POST", "/service-accounts", api.CreateServiceAccountRequest{Name: "deploy-bot", Role: auth.RoleViewer}, nil); code != 409 {
		t.Fatalf("duplicate: %d", code)
	}
	// No password login, and not listed as a user.
	if code := e.client().do("POST", "/auth/login", api.LoginRequest{Username: ptr("deploy-bot"), Password: ""}, nil); code != 401 {
		t.Fatalf("service account password login: %d", code)
	}
	var users []api.User
	admin.do("GET", "/users", nil, &users)
	for _, u := range users {
		if u.Id == sa.Id {
			t.Fatal("service account listed as user")
		}
	}
	if code := admin.do("GET", "/users/"+sa.Id, nil, nil); code != 404 {
		t.Fatalf("service account via /users: %d", code)
	}

	var created api.ApiTokenCreated
	if code := admin.do("POST", "/service-accounts/"+sa.Id+"/tokens", api.CreateTokenRequest{Name: "ci"}, &created); code != 201 ||
		created.Token.OwnerKind != api.UserKindService {
		t.Fatalf("token for service account: %d %+v", code, created)
	}
	bot := e.withToken(created.Secret)
	if code := bot.do("GET", "/environments", nil, nil); code != 200 {
		t.Fatalf("bot reads: %d", code)
	}
	if code := bot.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "x"}, nil); code != 403 {
		t.Fatalf("bot writes: %d", code)
	}
	// Bindings work for service accounts like for users.
	e.newRole(admin, "creator", auth.PermEnvironmentManage)
	// environment:manage is a platform permission (M35): it takes effect in a global binding.
	if code := admin.do("POST", "/role-bindings", api.CreateRoleBindingRequest{SubjectType: api.SubjectTypeUser, SubjectId: sa.Id,
		Role: "creator", Scope: ptr(api.CreateRoleBindingRequestScopeGlobal)}, nil); code != 201 {
		t.Fatalf("global binding: %d", code)
	}
	if code := bot.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "from-bot"}, nil); code != 201 {
		t.Fatalf("bot with binding: %d", code)
	}
	var page api.AuditPage
	admin.do("GET", "/audit?action=environment.create", nil, &page)
	if len(page.Items) != 1 || page.Items[0].ActorType != api.AuditEventActorTypeService || page.Items[0].ActorName != "deploy-bot" ||
		(*page.Items[0].Details)["tokenName"] != "ci" {
		t.Fatalf("audit actor: %+v", page.Items)
	}
	var all []api.ApiToken
	if code := admin.do("GET", "/api-tokens", nil, &all); code != 200 || len(all) != 1 || all[0].OwnerName != "deploy-bot" {
		t.Fatalf("all tokens: %d %+v", code, all)
	}

	// Disabled accounts cannot use their tokens.
	disabled := true
	if code := admin.do("PATCH", "/service-accounts/"+sa.Id, api.UpdateServiceAccountRequest{Disabled: &disabled}, nil); code != 200 {
		t.Fatalf("disable: %d", code)
	}
	if code := bot.do("GET", "/environments", nil, nil); code != 401 {
		t.Fatalf("disabled bot: %d", code)
	}

	// token:manage alone does not allow handing out more rights.
	e.newRole(admin, "tokenadmin", auth.PermTokenManage)
	ta := e.userWithRole(admin, "ta", "tokenadmin")
	if code := ta.do("POST", "/service-accounts", api.CreateServiceAccountRequest{Name: "evil", Role: auth.RoleAdministrator}, nil); code != 403 {
		t.Fatalf("escalation: %d", code)
	}
	if code := admin.do("DELETE", "/service-accounts/"+sa.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code := admin.do("GET", "/api-tokens", nil, &all); code != 200 || len(all) != 0 {
		t.Fatalf("tokens after delete: %+v", all)
	}
}
