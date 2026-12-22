package auth

// CoversGrants reports whether g holds everything o grants, so that whoever
// holds g gains nothing by taking over the account behind o. host:shell can
// be handed out by everybody who may manage role bindings, hence that right
// covers it as well.
func (g *Grants) CoversGrants(o *Grants) bool {
	if g == nil {
		return false
	}
	if o == nil {
		return true
	}
	if o.platformAdmin && !g.platformAdmin {
		return false
	}
	for p := range o.global {
		if !g.global[p] {
			return false
		}
	}
	for env, perms := range o.env {
		for p := range perms {
			if g.HasEnv(p, env) || (PermissionScope(p) == ScopeEnvironmentOnly && g.global[PermRoleManage]) {
				continue
			}
			return false
		}
	}
	return true
}
