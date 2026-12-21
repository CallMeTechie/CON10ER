package auth

import (
	"context"
	"errors"
	"slices"

	"github.com/callmetechie/con10er/internal/store"
)

// EnsureRoles creates missing built-in roles and keeps the administrator
// role complete. Edited built-in roles are left as they are.
func (s *Service) EnsureRoles(ctx context.Context) error {
	existing, err := s.db.ListRoles(ctx)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	for _, b := range BuiltinRoles() {
		i := slices.IndexFunc(existing, func(r store.RoleDef) bool { return r.Name == b.Name })
		if i < 0 {
			err := s.db.CreateRole(ctx, store.RoleDef{Name: b.Name, Description: b.Description, Builtin: true,
				Permissions: b.Permissions, CreatedAt: now, UpdatedAt: now})
			if err != nil && !errors.Is(err, store.ErrConflict) {
				return err
			}
			continue
		}
		if b.Name == RoleAdministrator && !slices.Equal(sorted(existing[i].Permissions), b.Permissions) {
			r := existing[i]
			r.Permissions, r.UpdatedAt = b.Permissions, now
			if err := s.db.UpdateRole(ctx, r); err != nil {
				return err
			}
		}
	}
	return nil
}

// RoleExists reports whether a role with this name exists.
func (s *Service) RoleExists(ctx context.Context, name string) (bool, error) {
	_, err := s.db.GetRole(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// RoleSet loads all roles for grant computation.
func (s *Service) RoleSet(ctx context.Context) (RoleSet, error) {
	roles, err := s.db.ListRoles(ctx)
	if err != nil {
		return nil, err
	}
	set := RoleSet{}
	for _, r := range roles {
		set[r.Name] = RoleData{Permissions: r.Permissions, RequireMFA: r.RequireMFA}
	}
	return set, nil
}

// Grants computes the effective permissions of a user in their home
// tenant. A non-empty restrict list (an API token's scope) limits them further.
func (s *Service) Grants(ctx context.Context, u store.User, restrict []string) (*Grants, error) {
	return s.GrantsIn(ctx, u, restrict, u.TenantID)
}

// GrantsIn computes the effective permissions of a user in the tenant they
// want to work in. Only platform administrators may work in another
// tenant than their home tenant or in the platform view (tenant ""); for
// everybody else the home tenant applies.
func (s *Service) GrantsIn(ctx context.Context, u store.User, restrict []string, tenant string) (*Grants, error) {
	ctx = store.Unscoped(ctx)
	set, err := s.RoleSet(ctx)
	if err != nil {
		return nil, err
	}
	bs, err := s.db.BindingsForUser(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	bindings := make([]Binding, 0, len(bs))
	platform := false
	for _, b := range bs {
		bindings = append(bindings, Binding{Role: b.Role, EnvironmentID: b.EnvironmentID, TenantID: b.TenantID, Global: b.Global})
		if b.Global && slices.Contains(set[b.Role].Permissions, PermTenantManage) && (len(restrict) == 0 || slices.Contains(restrict, PermTenantManage)) {
			platform = true
		}
	}
	home := u.TenantID
	if home == "" {
		home = store.DefaultTenantID
	}
	switch {
	case platform && (tenant != "" || u.Kind != store.UserKindService):
	case !platform && tenant != "" && tenant != home && s.providerAdminFor(ctx, u, bindings, tenant):
		// Provider administrators (0.6.0) administer the sub-tenants of their provider.
		bindings = append(bindings, Binding{Role: RoleAdministrator, TenantID: tenant})
	default:
		tenant = home
	}
	envTenants, err := s.db.EnvironmentTenants(ctx)
	if err != nil {
		return nil, err
	}
	in := TenantGrantInput{HomeRole: u.Role, HomeTenant: home, Bindings: bindings, ActiveTenant: tenant, EnvTenants: envTenants}
	if t, err := s.db.GetTenant(ctx, tenant); err == nil && t.Kind == store.TenantKindCloud {
		in.TenantPlatform = CloudTenantPermissions
	}
	g := ComputeTenantGrants(set, in)
	g.Restrict(restrict)
	policy, err := s.MFAPolicy(ctx)
	if err != nil {
		return nil, err
	}
	if PolicyRequiresMFA(policy, u) {
		g.RequireMFA = true
	}
	if g.RequireMFA && u.Kind != store.UserKindService {
		has, err := s.HasSecondFactor(ctx, u)
		if err != nil {
			return nil, err
		}
		g.MFASetupRequired = !has
	}
	return g, nil
}
