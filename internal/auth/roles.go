package auth

import "slices"

// Built-in roles. Fine-grained, scoped RBAC follows in M4; until then every
// user has exactly one of these roles with global scope.
const (
	RoleAdministrator = "administrator"
	RoleOperator      = "operator"
	RoleViewer        = "viewer"
	RoleAuditor       = "auditor"
)

// Permissions.
const (
	PermEnvironmentRead   = "environment:read"
	PermContainerRead     = "container:read"
	PermContainerLogs     = "container:logs"
	PermContainerStart    = "container:start"
	PermContainerStop     = "container:stop"
	PermContainerRestart  = "container:restart"
	PermContainerKill     = "container:kill"
	PermContainerPause    = "container:pause"
	PermContainerRemove   = "container:remove"
	PermContainerExec     = "container:exec"
	PermEnvironmentManage = "environment:manage"
	PermAuditRead         = "audit:read"
	PermUserManage        = "user:manage"
)

var rolePermissions = map[string][]string{
	RoleViewer:  {PermEnvironmentRead, PermContainerRead, PermContainerLogs},
	RoleAuditor: {PermEnvironmentRead, PermContainerRead, PermAuditRead},
	RoleOperator: {PermEnvironmentRead, PermContainerRead, PermContainerLogs, PermContainerStart, PermContainerStop,
		PermContainerRestart, PermContainerKill, PermContainerPause, PermContainerRemove, PermContainerExec},
	RoleAdministrator: {PermEnvironmentRead, PermContainerRead, PermContainerLogs, PermContainerStart, PermContainerStop,
		PermContainerRestart, PermContainerKill, PermContainerPause, PermContainerRemove, PermContainerExec,
		PermEnvironmentManage, PermAuditRead, PermUserManage},
}

// ValidRole reports whether r is a built-in role.
func ValidRole(r string) bool {
	_, ok := rolePermissions[r]
	return ok
}

// Permissions returns the sorted permissions of a role.
func Permissions(role string) []string {
	p := slices.Clone(rolePermissions[role])
	slices.Sort(p)
	return p
}

// Has reports whether role grants perm.
func Has(role, perm string) bool {
	return slices.Contains(rolePermissions[role], perm)
}
