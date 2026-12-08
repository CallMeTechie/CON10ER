package auth

import (
	"slices"
	"testing"
)

var fast = Argon2Params{Memory: 1024, Time: 1, Threads: 1}

func TestPassword(t *testing.T) {
	h, err := HashPassword("correct horse battery", fast)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyPassword("correct horse battery", h); !ok || err != nil {
		t.Fatalf("verify good: %v %v", ok, err)
	}
	if ok, _ := VerifyPassword("wrong horse battery", h); ok {
		t.Fatal("wrong password accepted")
	}
	h2, _ := HashPassword("correct horse battery", fast)
	if h == h2 {
		t.Fatal("salt not random")
	}
	if _, err := VerifyPassword("x", "$2a$10$bcrypt"); err == nil {
		t.Fatal("foreign hash accepted")
	}
}

func TestPolicy(t *testing.T) {
	if CheckPasswordPolicy("short") == nil {
		t.Fatal("short password accepted")
	}
	if err := CheckPasswordPolicy("ääääääääääää"); err != nil {
		t.Fatalf("12 runes rejected: %v", err)
	}
}

func builtinSet() RoleSet {
	set := RoleSet{}
	for _, r := range BuiltinRoles() {
		set[r.Name] = RoleData{Permissions: r.Permissions}
	}
	return set
}

func TestRoles(t *testing.T) {
	set := builtinSet()
	has := func(role, perm string) bool { return ComputeGrants(set, role, nil).Has(perm) }
	if !has(RoleOperator, PermContainerStop) || has(RoleViewer, PermContainerStop) || has(RoleOperator, PermUserManage) {
		t.Fatal("role mapping wrong")
	}
	if has(RoleAuditor, PermContainerLogs) || !has(RoleAuditor, PermAuditRead) {
		t.Fatal("auditor mapping wrong")
	}
	if has(RoleDeployer, PermContainerExec) || !has(RoleDeployer, PermStackDeploy) || has(RoleAssistant, PermContainerExec) ||
		!has(RoleAssistant, PermContainerStop) || has(RoleAssistant, PermStackSecretsRead) {
		t.Fatal("deployer/assistant mapping wrong")
	}
	for _, r := range BuiltinRoles() {
		if slices.Contains(r.Permissions, PermHostShell) {
			t.Fatalf("%s contains host:shell", r.Name)
		}
		for _, p := range r.Permissions {
			if !KnownPermission(p) {
				t.Fatalf("%s: unknown permission %s", r.Name, p)
			}
		}
	}
	if !has(RoleAdministrator, PermRoleManage) || !has(RoleAdministrator, PermTokenManage) {
		t.Fatal("administrator incomplete")
	}
}

func TestGrantScopes(t *testing.T) {
	set := builtinSet()
	set["shell"] = RoleData{Permissions: []string{PermHostShell, PermContainerRead, PermUserManage}, RequireMFA: true}
	g := ComputeGrants(set, "none", []Binding{{Role: RoleViewer, EnvironmentID: "a"}, {Role: "shell", EnvironmentID: "b"}, {Role: "shell"}})
	if g.Has(PermContainerRead) != true || g.Has(PermHostShell) || g.HasEnv(PermHostShell, "a") || !g.HasEnv(PermHostShell, "b") {
		t.Fatal("host:shell must only apply per environment")
	}
	if !g.Has(PermUserManage) || g.Environments()["b"] == nil || slices.Contains(g.Environments()["a"], PermUserManage) == false {
		t.Fatalf("global permissions: %v %v", g.Global(), g.Environments())
	}
	if !g.HasEnv(PermContainerLogs, "a") || g.HasEnv(PermContainerLogs, "b") || !g.RequireMFA {
		t.Fatal("scoped viewer binding wrong")
	}
	g.Restrict([]string{PermContainerRead})
	if g.Has(PermUserManage) || !g.Has(PermContainerRead) || g.HasEnv(PermHostShell, "b") {
		t.Fatal("restriction not applied")
	}
	if !ComputeGrants(set, RoleAdministrator, nil).Covers(AdministratorPermissions()) || g.Covers([]string{PermUserManage}) {
		t.Fatal("covers wrong")
	}
}
