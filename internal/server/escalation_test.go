package server

import (
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
)

// Managing accounts hands out only rights the caller holds: through roles,
// groups, passwords, addresses, invitations and tokens of service accounts.
func TestAccountManagementNeverEscalates(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	adminID := admin.me().User.Id
	e.newRole(admin, "personal", auth.PermUserManage, auth.PermTokenManage)
	hr := e.userWithRole(admin, "hr", "personal")
	e.userWithRole(admin, "peer", "personal")
	e.userWithRole(admin, "boss", auth.RoleAdministrator)
	ids := map[string]string{}
	var users []api.User
	hr.do("GET", "/users", nil, &users)
	for _, u := range users {
		ids[u.Username] = u.Id
	}
	want := func(what string, got, code int) {
		t.Helper()
		if got != code {
			t.Errorf("%s: %d, want %d", what, got, code)
		}
	}
	create := func(c *cl, name, role string) int {
		return c.do("POST", "/users", api.CreateUserRequest{Username: ptr(name), Password: ptr("user password 12"), Role: role}, nil)
	}
	want("create administrator", create(hr, "x1", auth.RoleAdministrator), 403)
	want("create viewer", create(hr, "x2", auth.RoleViewer), 403)
	want("create equal", create(hr, "x3", "personal"), 201)
	want("create unknown role", create(hr, "x4", "nope"), 400)
	want("raise a peer", hr.do("PATCH", "/users/"+ids["peer"], api.UpdateUserRequest{Role: ptr(auth.RoleAdministrator)}, nil), 403)
	want("rename a peer", hr.do("PATCH", "/users/"+ids["peer"], api.UpdateUserRequest{DisplayName: ptr("Peer")}, nil), 200)
	for _, who := range []string{ids["boss"], adminID} {
		want("password of an administrator", hr.do("PATCH", "/users/"+who, api.UpdateUserRequest{Password: ptr("neues passwort 12")}, nil), 403)
		want("address of an administrator", hr.do("PATCH", "/users/"+who, api.UpdateUserRequest{Email: ptr("x@example.org"), EmailVerified: ptr(true)}, nil), 403)
		want("second factor of an administrator", hr.do("PATCH", "/users/"+who, api.UpdateUserRequest{ResetMfa: ptr(true)}, nil), 403)
		want("invitation of an administrator", hr.do("POST", "/users/"+who+"/invitation", nil, nil), 403)
		want("delete an administrator", hr.do("DELETE", "/users/"+who, nil, nil), 403)
	}

	// Groups pass on the roles bound to them.
	var strong, plain api.Group
	admin.do("POST", "/groups", api.GroupRequest{Name: "admins"}, &strong)
	admin.do("POST", "/groups", api.GroupRequest{Name: "leute"}, &plain)
	e.bind(admin, api.SubjectTypeGroup, strong.Id, auth.RoleAdministrator, "")
	want("join a strong group", hr.do("PUT", "/groups/"+strong.Id+"/members/"+ids["peer"], nil, nil), 403)
	want("join a plain group", hr.do("PUT", "/groups/"+plain.Id+"/members/"+ids["peer"], nil, nil), 200)
	want("administrator adds", admin.do("PUT", "/groups/"+strong.Id+"/members/"+ids["peer"], nil, nil), 200)
	// Now the peer is stronger as well.
	want("password of a promoted peer", hr.do("PATCH", "/users/"+ids["peer"], api.UpdateUserRequest{Password: ptr("neues passwort 12")}, nil), 403)

	// Service accounts.
	var bot api.User
	want("service account", admin.do("POST", "/service-accounts", api.CreateServiceAccountRequest{Name: "bot", Role: auth.RoleAdministrator}, &bot), 201)
	want("token of a strong account", hr.do("POST", "/service-accounts/"+bot.Id+"/tokens", api.CreateTokenRequest{Name: "t"}, nil), 403)
	want("change a strong account", hr.do("PATCH", "/service-accounts/"+bot.Id, api.UpdateServiceAccountRequest{Disabled: ptr(true)}, nil), 403)
	want("token by the administrator", admin.do("POST", "/service-accounts/"+bot.Id+"/tokens", api.CreateTokenRequest{Name: "t"}, nil), 201)

	// Administrators of a tenant manage each other, but not the operator.
	boss := e.client()
	boss.do("POST", "/auth/login", api.LoginRequest{Username: ptr("boss"), Password: "user password 12"}, nil)
	want("tenant administrator creates one", create(boss, "x5", auth.RoleAdministrator), 201)
	want("tenant administrator resets the operator", boss.do("PATCH", "/users/"+adminID, api.UpdateUserRequest{Password: ptr("neues passwort 12")}, nil), 403)
	want("operator resets the tenant administrator", admin.do("PATCH", "/users/"+ids["boss"], api.UpdateUserRequest{Password: ptr("neues passwort 12")}, nil), 200)
}

// An account that may open a shell on a host stays manageable by administrators.
func TestAdministratorsManageHostShellAccounts(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	e.newRole(admin, "shell", auth.PermHostShell)
	c := e.userWithRole(admin, "ops", auth.RoleViewer)
	id := c.me().User.Id
	e.bind(admin, api.SubjectTypeUser, id, "shell", e.envID)
	if code := admin.do("PATCH", "/users/"+id, api.UpdateUserRequest{Password: ptr("neues passwort 12")}, nil); code != 200 {
		t.Fatalf("reset: %d", code)
	}
}
