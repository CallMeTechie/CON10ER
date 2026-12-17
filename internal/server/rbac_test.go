package server

import (
	"slices"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
)

// newRole creates a custom role through the API.
func (e *env) newRole(admin *cl, name string, perms ...string) {
	e.t.Helper()
	if code := admin.do("POST", "/roles", api.CreateRoleRequest{Name: name, Permissions: perms}, nil); code != 201 {
		e.t.Fatalf("create role %s: %d", name, code)
	}
}

func (e *env) bind(admin *cl, subjectType api.SubjectType, subjectID, role, envID string) api.RoleBinding {
	e.t.Helper()
	req := api.CreateRoleBindingRequest{SubjectType: subjectType, SubjectId: subjectID, Role: role}
	if envID != "" {
		req.EnvironmentId = &envID
	}
	var b api.RoleBinding
	if code := admin.do("POST", "/role-bindings", req, &b); code != 201 {
		e.t.Fatalf("bind %s to %s: %d", role, subjectID, code)
	}
	return b
}

func (c *cl) me() api.Me {
	c.t.Helper()
	var me api.Me
	if code := c.do("GET", "/auth/me", nil, &me); code != 200 {
		c.t.Fatalf("me: %d", code)
	}
	return me
}

func TestScopedBindings(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	var edge api.Environment
	if code := admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "edge"}, &edge); code != 201 {
		t.Fatalf("create env: %d", code)
	}
	e.newRole(admin, "basic")
	alice := e.userWithRole(admin, "alice", "basic")
	aliceID := alice.me().User.Id

	// Without bindings alice sees nothing.
	var envs []api.Environment
	if code := alice.do("GET", "/environments", nil, &envs); code != 200 || len(envs) != 0 {
		t.Fatalf("no bindings: %d %+v", code, envs)
	}
	if code := alice.do("GET", "/environments/"+e.envID+"/containers", nil, nil); code != 403 {
		t.Fatalf("containers without binding: %d", code)
	}

	b := e.bind(admin, api.SubjectTypeUser, aliceID, auth.RoleViewer, e.envID)
	if b.SubjectName != "alice" || b.EnvironmentName == nil || *b.EnvironmentName != "local" {
		t.Fatalf("binding: %+v", b)
	}
	if code := alice.do("GET", "/environments", nil, &envs); code != 200 || len(envs) != 1 || envs[0].Id != e.envID {
		t.Fatalf("scoped list: %d %+v", code, envs)
	}
	for path, want := range map[string]int{
		"/environments/" + e.envID + "/containers": 200,
		"/environments/" + e.envID:                 200,
		"/environments/" + e.envID + "/stacks":     200,
		"/environments/" + e.envID + "/images":     200,
		"/environments/" + edge.Id:                 403,
		"/environments/" + edge.Id + "/containers": 403,
		"/environments/" + edge.Id + "/stacks":     403,
		"/environments/" + edge.Id + "/stats":      403,
		"/users":                                   403,
		"/audit":                                   403,
	} {
		if code := alice.do("GET", path, nil, nil); code != want {
			t.Errorf("GET %s: %d, want %d", path, code, want)
		}
	}
	// Viewer cannot act, even in the bound environment.
	if code := alice.do("POST", "/environments/"+e.envID+"/containers/nope/actions/stop", nil, nil); code != 403 {
		t.Fatalf("stop as viewer: %d", code)
	}
	me := alice.me()
	envPerms := deref(me.EnvironmentPermissions)
	if len(me.Permissions) != 0 || !slices.Contains(envPerms[e.envID], auth.PermContainerLogs) {
		t.Fatalf("me: %+v", me)
	}

	// Removing the binding takes effect at once.
	if code := admin.do("DELETE", "/role-bindings/"+b.Id, nil, nil); code != 204 {
		t.Fatalf("delete binding: %d", code)
	}
	if code := alice.do("GET", "/environments/"+e.envID+"/containers", nil, nil); code != 403 {
		t.Fatalf("after unbinding: %d", code)
	}
	if code := admin.do("DELETE", "/role-bindings/"+b.Id, nil, nil); code != 404 {
		t.Fatalf("delete twice: %d", code)
	}
	// Deleting the environment removes its bindings.
	b2 := e.bind(admin, api.SubjectTypeUser, aliceID, auth.RoleViewer, edge.Id)
	if code := admin.do("DELETE", "/environments/"+edge.Id, nil, nil); code != 204 {
		t.Fatalf("delete env: %d", code)
	}
	var list []api.RoleBinding
	admin.do("GET", "/role-bindings?subjectId="+aliceID, nil, &list)
	if slices.ContainsFunc(list, func(x api.RoleBinding) bool { return x.Id == b2.Id }) {
		t.Fatal("binding of deleted environment survived")
	}
}

func TestCustomRoleAndGroups(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	var perms []api.PermissionInfo
	if code := admin.do("GET", "/permissions", nil, &perms); code != 200 ||
		!slices.ContainsFunc(perms, func(p api.PermissionInfo) bool {
			return p.Name == auth.PermHostShell && p.Scope == api.PermissionInfoScopeEnvironmentOnly
		}) {
		t.Fatalf("permissions: %d", code)
	}
	var roles []api.RoleDefinition
	admin.do("GET", "/roles", nil, &roles)
	for _, want := range []string{"administrator", "operator", "deployer", "viewer", "auditor", "assistant"} {
		if !slices.ContainsFunc(roles, func(r api.RoleDefinition) bool { return r.Name == want && r.Builtin }) {
			t.Fatalf("built-in role %s missing", want)
		}
	}

	if code := admin.do("POST", "/roles", api.CreateRoleRequest{Name: "Bad Name", Permissions: []string{}}, nil); code != 400 {
		t.Fatalf("bad role name: %d", code)
	}
	if code := admin.do("POST", "/roles", api.CreateRoleRequest{Name: "x", Permissions: []string{"nope:nope"}}, nil); code != 400 {
		t.Fatalf("unknown permission: %d", code)
	}
	e.newRole(admin, "restarter", auth.PermEnvironmentRead, auth.PermContainerRead, auth.PermContainerRestart)
	e.newRole(admin, "basic")
	e.newRole(admin, "shell", auth.PermHostShell)
	if code := admin.do("POST", "/roles", api.CreateRoleRequest{Name: "basic", Permissions: []string{}}, nil); code != 409 {
		t.Fatalf("duplicate role: %d", code)
	}

	bob := e.userWithRole(admin, "bob", "basic")
	bobID := bob.me().User.Id
	var g api.Group
	if code := admin.do("POST", "/groups", api.GroupRequest{Name: "ops"}, &g); code != 201 {
		t.Fatalf("create group: %d", code)
	}
	if code := admin.do("POST", "/groups", api.GroupRequest{Name: "OPS"}, nil); code != 409 {
		t.Fatalf("duplicate group: %d", code)
	}
	if code := admin.do("PUT", "/groups/"+g.Id+"/members/"+bobID, nil, &g); code != 200 || len(g.Members) != 1 || g.Members[0].Username != "bob" {
		t.Fatalf("add member: %d %+v", code, g)
	}
	if code := admin.do("PUT", "/groups/"+g.Id+"/members/"+bobID, nil, nil); code != 200 {
		t.Fatalf("add member twice: %d", code)
	}
	if code := admin.do("PUT", "/groups/"+g.Id+"/members/unknown", nil, nil); code != 404 {
		t.Fatalf("add unknown member: %d", code)
	}
	e.bind(admin, api.SubjectTypeGroup, g.Id, "restarter", e.envID)

	act := func(action string) int {
		return bob.do("POST", "/environments/"+e.envID+"/containers/c10-no-such-container/actions/"+action, nil, nil)
	}
	if code := act("restart"); code != 404 { // permitted; the container just does not exist
		t.Fatalf("restart via group: %d", code)
	}
	if code := act("stop"); code != 403 {
		t.Fatalf("stop via group: %d", code)
	}

	// Role changes apply to the next request.
	if code := admin.do("PATCH", "/roles/restarter", api.UpdateRoleRequest{Permissions: &[]string{auth.PermEnvironmentRead, auth.PermContainerStop}}, nil); code != 200 {
		t.Fatalf("update role: %d", code)
	}
	if code := act("stop"); code != 404 {
		t.Fatalf("stop after role change: %d", code)
	}
	if code := act("restart"); code != 403 {
		t.Fatalf("restart after role change: %d", code)
	}

	// Leaving the group removes the rights.
	if code := admin.do("DELETE", "/groups/"+g.Id+"/members/"+bobID, nil, nil); code != 204 {
		t.Fatalf("remove member: %d", code)
	}
	if code := act("stop"); code != 403 {
		t.Fatalf("stop after leaving group: %d", code)
	}

	// Guard rails.
	if code := admin.do("PATCH", "/roles/administrator", api.UpdateRoleRequest{Permissions: &[]string{auth.PermAuditRead}}, nil); code != 409 {
		t.Fatalf("edit administrator permissions: %d", code)
	}
	desc := "Alles"
	if code := admin.do("PATCH", "/roles/administrator", api.UpdateRoleRequest{Description: &desc}, nil); code != 200 {
		t.Fatalf("edit administrator description: %d", code)
	}
	if code := admin.do("DELETE", "/roles/viewer", nil, nil); code != 409 {
		t.Fatalf("delete built-in: %d", code)
	}
	if code := admin.do("DELETE", "/roles/basic", nil, nil); code != 409 {
		t.Fatalf("delete role in use: %d", code)
	}
	if code := admin.do("POST", "/role-bindings", api.CreateRoleBindingRequest{SubjectType: api.SubjectTypeUser, SubjectId: bobID, Role: "shell"}, nil); code != 400 {
		t.Fatalf("global host:shell binding: %d", code)
	}
	if code := admin.do("POST", "/role-bindings", api.CreateRoleBindingRequest{SubjectType: api.SubjectTypeUser, SubjectId: bobID, Role: "shell", EnvironmentId: &e.envID}, nil); code != 201 {
		t.Fatalf("scoped host:shell binding: %d", code)
	}
	me := bob.me()
	if slices.Contains(me.Permissions, auth.PermHostShell) || !slices.Contains(deref(me.EnvironmentPermissions)[e.envID], auth.PermHostShell) {
		t.Fatalf("host:shell grant: %+v", me)
	}
	// Non-admins cannot manage roles; operators cannot hand out rights.
	op := e.userWithRole(admin, "op", auth.RoleOperator)
	if code := op.do("POST", "/roles", api.CreateRoleRequest{Name: "mine", Permissions: []string{}}, nil); code != 403 {
		t.Fatalf("operator creates role: %d", code)
	}
	if code := op.do("GET", "/roles", nil, nil); code != 200 {
		t.Fatalf("operator lists roles: %d", code)
	}
	if code := admin.do("DELETE", "/groups/"+g.Id, nil, nil); code != 204 {
		t.Fatalf("delete group: %d", code)
	}
	var bindings []api.RoleBinding
	admin.do("GET", "/role-bindings?subjectType=group", nil, &bindings)
	if len(bindings) != 0 {
		t.Fatalf("group bindings survived: %+v", bindings)
	}
}

// platformAdmin creates an administrator with a global binding (a platform
// administrator, M35).
func (e *env) platformAdmin(admin *cl, name string) *cl {
	e.t.Helper()
	c := e.userWithRole(admin, name, auth.RoleAdministrator)
	if code := admin.do("POST", "/role-bindings", api.CreateRoleBindingRequest{SubjectType: api.SubjectTypeUser,
		SubjectId: userID(e.t, admin, name), Role: auth.RoleAdministrator, Scope: ptr(api.CreateRoleBindingRequestScopeGlobal)}, nil); code != 201 {
		e.t.Fatalf("global binding for %s: %d", name, code)
	}
	return c
}

// userID returns the ID of a user by name.
func userID(t *testing.T, admin *cl, name string) string {
	t.Helper()
	var users []api.User
	admin.do("GET", "/users", nil, &users)
	for _, u := range users {
		if u.Username == name {
			return u.Id
		}
	}
	t.Fatalf("user %s not found", name)
	return ""
}
