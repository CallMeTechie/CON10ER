package auth

import (
	"context"
	"slices"

	"github.com/callmetechie/con10er/internal/store"
)

// IsTenantAdmin reports whether u administers tenant: the administrator role
// in the home tenant or through a binding in that tenant.
func IsTenantAdmin(u store.User, tenant string, bindings []Binding) bool {
	home := u.TenantID
	if home == "" {
		home = store.DefaultTenantID
	}
	if home == tenant && u.Role == RoleAdministrator {
		return true
	}
	return slices.ContainsFunc(bindings, func(b Binding) bool {
		return !b.Global && b.EnvironmentID == "" && b.TenantID == tenant && b.Role == RoleAdministrator
	})
}

func (s *Service) userBindings(ctx context.Context, u store.User) ([]Binding, error) {
	bs, err := s.db.BindingsForUser(store.Unscoped(ctx), u.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Binding, 0, len(bs))
	for _, b := range bs {
		out = append(out, Binding{Role: b.Role, EnvironmentID: b.EnvironmentID, TenantID: b.TenantID, Global: b.Global})
	}
	return out, nil
}

// providerAdminFor reports whether u administers the provider that owns the
// sub-tenant tenant.
func (s *Service) providerAdminFor(ctx context.Context, u store.User, bindings []Binding, tenant string) bool {
	ctx = store.Unscoped(ctx)
	t, err := s.db.GetTenant(ctx, tenant)
	if err != nil || t.ParentID == "" {
		return false
	}
	parent, err := s.db.GetTenant(ctx, t.ParentID)
	if err != nil || !parent.Provider {
		return false
	}
	return IsTenantAdmin(u, parent.ID, bindings)
}

// ProviderOf returns the provider tenant u administers ("" when none): the
// home tenant of u when it is a provider and u one of its administrators.
func (s *Service) ProviderOf(ctx context.Context, u store.User) (string, error) {
	ctx = store.Unscoped(ctx)
	home := u.TenantID
	if home == "" {
		home = store.DefaultTenantID
	}
	t, err := s.db.GetTenant(ctx, home)
	if err != nil || !t.Provider {
		return "", nil //nolint:nilerr // an unknown home tenant is no provider
	}
	bs, err := s.userBindings(ctx, u)
	if err != nil {
		return "", err
	}
	if !IsTenantAdmin(u, home, bs) {
		return "", nil
	}
	return home, nil
}

// RoleGrantsIn computes the permissions a person with role as home role
// would have in tenant, without any binding: the view of "the
// administrators of a tenant" without a certain person (0.6.0).
func (s *Service) RoleGrantsIn(ctx context.Context, role, tenant string) (*Grants, error) {
	ctx = store.Unscoped(ctx)
	set, err := s.RoleSet(ctx)
	if err != nil {
		return nil, err
	}
	envTenants, err := s.db.EnvironmentTenants(ctx)
	if err != nil {
		return nil, err
	}
	return ComputeTenantGrants(set, TenantGrantInput{HomeRole: role, HomeTenant: tenant, ActiveTenant: tenant,
		EnvTenants: envTenants}), nil
}

// ForView prepares grants for a borrowed view: second-factor demands of the
// target do not apply (the operator signed in with their own), and nothing
// of the platform remains.
func (g *Grants) ForView() *Grants {
	if g == nil {
		return g
	}
	g.RequireMFA, g.MFASetupRequired = false, false
	g.platformAdmin = false
	for p := range g.global {
		if PermissionScope(p) == ScopePlatform {
			delete(g.global, p)
		}
	}
	return g
}
