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
	PermStackRead         = "stack:read"
	PermStackWrite        = "stack:write"
	PermStackDeploy       = "stack:deploy"
	PermStackSecretsRead  = "stack:secrets.read"
	PermImageRead         = "image:read"
	PermImageManage       = "image:manage"
	PermNetworkRead       = "network:read"
	PermNetworkManage     = "network:manage"
	PermVolumeRead        = "volume:read"
	PermVolumeManage      = "volume:manage"
	PermAuditRead         = "audit:read"
	PermUserManage        = "user:manage"
)

var (
	readPerms = []string{PermEnvironmentRead, PermContainerRead, PermStackRead, PermImageRead, PermNetworkRead, PermVolumeRead}
	opPerms   = []string{PermContainerLogs, PermContainerStart, PermContainerStop, PermContainerRestart, PermContainerKill,
		PermContainerPause, PermContainerRemove, PermContainerExec, PermStackWrite, PermStackDeploy, PermImageManage,
		PermNetworkManage, PermVolumeManage}
)

var rolePermissions = map[string][]string{
	RoleViewer:        concat(readPerms, []string{PermContainerLogs}),
	RoleAuditor:       concat(readPerms, []string{PermAuditRead}),
	RoleOperator:      concat(readPerms, opPerms),
	RoleAdministrator: concat(readPerms, opPerms, []string{PermEnvironmentManage, PermStackSecretsRead, PermAuditRead, PermUserManage}),
}

func concat(lists ...[]string) []string {
	var out []string
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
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
