package server

import (
	"context"
	"errors"
	"slices"

	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// Whoever manages accounts hands out only rights they hold themselves: by
// role, by group, and by taking over an account (password, address, second
// factor, API token).

var errAccountStronger = errStatus(403, "escalation",
	"Dieses Konto hat Berechtigungen, die du selbst nicht hast – ändern kann es nur jemand mit mindestens denselben Berechtigungen")

// grantsIn returns the caller's permissions in tenant. They differ from
// p.Grants only for platform administrators who act on another tenant.
func (h *handlers) grantsIn(ctx context.Context, p *principal, tenant string) (*auth.Grants, error) {
	if tenant == "" || p.Grants.Tenant() == tenant || !p.Grants.PlatformAdmin() || p.View != nil {
		return p.Grants, nil
	}
	var restrict []string
	if p.Token != nil {
		restrict = p.Token.Permissions
	}
	return h.opts.Auth.GrantsIn(ctx, p.User, restrict, tenant)
}

// checkAccountCovered refuses to manage an account that may do more than
// the caller.
func (h *handlers) checkAccountCovered(ctx context.Context, p *principal, u store.User) error {
	tenant := u.TenantID
	if tenant == "" {
		tenant = store.DefaultTenantID
	}
	mine, err := h.grantsIn(ctx, p, tenant)
	if err != nil {
		return err
	}
	global, err := h.hasGlobalBinding(ctx, u.ID)
	if err != nil {
		return err
	}
	if global && !mine.PlatformAdmin() {
		return errAccountStronger
	}
	theirs, err := h.opts.Auth.GrantsIn(ctx, u, nil, tenant)
	if err != nil {
		return err
	}
	if !mine.CoversGrants(theirs) {
		return errAccountStronger
	}
	return nil
}

// checkRoleCovered refuses a role with permissions the caller lacks: in the
// tenant, on one host (envID) or on the whole server (global).
func checkRoleCovered(g *auth.Grants, perms []string, envID string, global bool) error {
	if global && !g.PlatformAdmin() {
		return errEscalation
	}
	if envID == "" {
		if !g.CoversIn(perms, global) {
			return errEscalation
		}
		return nil
	}
	for _, perm := range perms {
		if auth.PermissionScope(perm) == auth.ScopeEnvironment && !g.HasEnv(perm, envID) {
			return errEscalation
		}
		if auth.PermissionScope(perm) == auth.ScopeEnvironmentOnly && !g.HasEnv(perm, envID) && !g.Has(auth.PermRoleManage) {
			return errEscalation
		}
	}
	return nil
}

// checkGroupCovered refuses to put people into a group whose roles grant
// more than the caller may do.
func (h *handlers) checkGroupCovered(ctx context.Context, g *auth.Grants, groupID string) error {
	uctx := store.Unscoped(ctx)
	bs, err := h.opts.Store.ListBindings(uctx, store.BindingFilter{SubjectType: store.SubjectGroup, SubjectID: groupID})
	if err != nil {
		return err
	}
	for _, b := range bs {
		r, err := h.opts.Store.GetRole(uctx, b.Role)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if err := checkRoleCovered(g, r.Permissions, b.EnvironmentID, b.Global); err != nil {
			return err
		}
	}
	return nil
}

// tenantOfCtx is the tenant a request acts in.
func tenantOfCtx(ctx context.Context) string {
	if t, ok := store.TenantFrom(ctx); ok {
		return t
	}
	return store.DefaultTenantID
}

// hasGlobalBinding reports whether a role of the user applies to the whole
// server.
func (h *handlers) hasGlobalBinding(ctx context.Context, userID string) (bool, error) {
	bs, err := h.opts.Store.BindingsForUser(store.Unscoped(ctx), userID)
	return slices.ContainsFunc(bs, func(b store.RoleBinding) bool { return b.Global }), err
}
