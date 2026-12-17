package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

func (h *handlers) ListUsers(ctx context.Context, _ api.ListUsersRequestObject) (api.ListUsersResponseObject, error) {
	if _, err := require(ctx, auth.PermUserManage); err != nil {
		return nil, err
	}
	users, err := h.opts.Store.ListUsers(ctx, store.UserKindUser)
	if err != nil {
		return nil, err
	}
	ids, err := h.opts.Store.ListIdentities(ctx, "")
	if err != nil {
		return nil, err
	}
	idx, err := h.idpIndex(ctx)
	if err != nil {
		return nil, err
	}
	byUser := map[string][]api.IdentityRef{}
	for _, i := range ids {
		p := idx[i.ProviderID]
		byUser[i.UserID] = append(byUser[i.UserID], api.IdentityRef{ProviderId: p.ID, ProviderName: p.Name, Kind: api.IdentityProviderKind(p.Kind)})
	}
	out := make(api.ListUsers200JSONResponse, 0, len(users))
	hide := h.hidesEmails(ctx)
	for _, u := range users {
		a := toAPIUser(u)
		if hide {
			a = redactEmail(ctx, a)
		}
		if refs := byUser[u.ID]; len(refs) > 0 {
			a.Identities = &refs
		}
		out = append(out, a)
	}
	return out, nil
}

func (h *handlers) CreateUser(ctx context.Context, req api.CreateUserRequestObject) (api.CreateUserResponseObject, error) {
	p, err := require(ctx, auth.PermUserManage)
	if err != nil {
		return nil, err
	}
	b := req.Body
	// New users belong to the active tenant; platform administrators may
	// name another tenant (M35).
	if t := strings.TrimSpace(deref(b.TenantId)); t != "" && t != p.Grants.Tenant() {
		if !p.Grants.PlatformAdmin() {
			return nil, errStatus(http.StatusForbidden, "forbidden", "Benutzer anderer Mandanten legen nur Plattform-Admins an")
		}
		if _, err := h.opts.Store.GetTenant(store.Unscoped(ctx), t); err != nil {
			return nil, tenantNotFound(err)
		}
		ctx = store.WithTenant(ctx, t)
	}
	email, err := normalizeEmail(deref(b.Email))
	if err != nil {
		return nil, err
	}
	if email != "" {
		if inUse, err := h.opts.Store.EmailInUse(store.Unscoped(ctx), email, ""); err != nil {
			return nil, err
		} else if inUse {
			return nil, errEmailTaken
		}
	}
	u, err := h.opts.Auth.CreateUser(ctx, b.Username, deref(b.DisplayName), b.Password, b.Role)
	if err != nil {
		if msg, ok := validationMessage(err); ok {
			if errors.Is(err, store.ErrConflict) {
				return nil, errStatus(http.StatusConflict, "conflict", msg)
			}
			return nil, badRequest(msg)
		}
		return nil, err
	}
	details := map[string]any{"role": u.Role, "tenantId": u.TenantID}
	if email != "" {
		set, err := h.adminSetEmail(ctx, u, email, deref(b.EmailVerified))
		if err != nil {
			return nil, err
		}
		details["email"], details["emailVerified"] = set["email"], set["emailVerified"]
		if u, err = h.opts.Store.GetUser(ctx, u.ID); err != nil {
			return nil, err
		}
	}
	h.audit(ctx, auditEntry{Action: "user.create", ResourceType: "user", ResourceID: u.ID, ResourceName: u.Username,
		Outcome: outcomeSuccess, TenantID: u.TenantID, Details: details})
	return api.CreateUser201JSONResponse(toAPIUser(u)), nil
}

// managedUser looks a user up in the active tenant. Platform administrators
// also reach users of every other tenant (e.g. from "Alle Mandanten" or the
// tenant page); the returned context is then scoped to the user's tenant, so
// checks, changes and the audit entry land there. For everybody else a user
// of another tenant does not exist (404).
func (h *handlers) managedUser(ctx context.Context, p *principal, id string) (context.Context, store.User, error) {
	inTenant := func(u store.User) context.Context {
		tenant := u.TenantID
		if tenant == "" {
			tenant = store.DefaultTenantID
		}
		return store.WithTenant(ctx, tenant)
	}
	u, err := h.opts.Store.GetUser(ctx, id)
	if err == nil {
		if _, scoped := store.TenantFrom(ctx); !scoped {
			return inTenant(u), u, nil // "Alle Mandanten": act in the user's tenant
		}
		return ctx, u, nil
	}
	if !isStoreNotFound(err) || p == nil || !p.Grants.PlatformAdmin() {
		return ctx, u, err
	}
	other, oerr := h.opts.Store.GetUser(store.Unscoped(ctx), id)
	if oerr != nil {
		return ctx, u, err
	}
	return inTenant(other), other, nil
}

func (h *handlers) GetUser(ctx context.Context, req api.GetUserRequestObject) (api.GetUserResponseObject, error) {
	p, err := require(ctx, auth.PermUserManage)
	if err != nil {
		return nil, err
	}
	_, u, err := h.managedUser(ctx, p, req.UserId)
	if isStoreNotFound(err) || (err == nil && u.Kind != store.UserKindUser) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	a := toAPIUser(u)
	if h.hidesEmails(ctx) {
		a = redactEmail(ctx, a)
	}
	return api.GetUser200JSONResponse(a), nil
}

func (h *handlers) UpdateUser(ctx context.Context, req api.UpdateUserRequestObject) (api.UpdateUserResponseObject, error) {
	p, err := require(ctx, auth.PermUserManage)
	if err != nil {
		return nil, err
	}
	ctx, u, err := h.managedUser(ctx, p, req.UserId)
	if isStoreNotFound(err) || (err == nil && u.Kind != store.UserKindUser) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	b := req.Body
	if b.ResetMfa != nil && *b.ResetMfa && u.ID == p.User.ID {
		return nil, errStatus(http.StatusConflict, "self_change", "Die eigenen zweiten Faktoren werden unter „Konto“ verwaltet")
	}
	changes := map[string]any{}
	endSessions := false
	if b.DisplayName != nil && strings.TrimSpace(*b.DisplayName) != u.DisplayName {
		u.DisplayName = strings.TrimSpace(*b.DisplayName)
		if u.DisplayName == "" {
			u.DisplayName = u.Username
		}
		changes["displayName"] = u.DisplayName
	}
	if b.Role != nil && *b.Role != u.Role {
		if ok, err := h.opts.Auth.RoleExists(ctx, *b.Role); err != nil {
			return nil, err
		} else if !ok {
			return nil, badRequest("Unbekannte Rolle")
		}
		if u.ID == p.User.ID {
			return nil, errStatus(http.StatusConflict, "self_change", "Die eigene Rolle kann nicht geändert werden")
		}
		changes["role"] = map[string]string{"from": u.Role, "to": *b.Role}
		u.Role = *b.Role
	}
	if b.CanApprove != nil && *b.CanApprove != u.CanApprove {
		// Who may grant four-eyes approvals is set by an administrator only.
		if !p.Grants.Has(auth.PermApprovalManage) {
			return nil, errStatus(http.StatusForbidden, "forbidden", "Nur Admins (approval:manage) legen fest, wer Vier-Augen-Freigaben erteilen darf")
		}
		if *b.CanApprove && !h.license().Has(licFourEyes) {
			return nil, errStatus(http.StatusForbidden, "four_eyes_not_licensed", "Vier-Augen-Freigaben gehören zur Edition Pro")
		}
		if err := h.opts.Store.SetUserCanApprove(ctx, u.ID, *b.CanApprove, time.Now().UTC()); err != nil {
			return nil, err
		}
		u.CanApprove = *b.CanApprove
		changes["canApprove"] = u.CanApprove
	}
	if b.Disabled != nil && *b.Disabled != u.Disabled {
		if u.ID == p.User.ID && *b.Disabled {
			return nil, errStatus(http.StatusConflict, "self_change", "Das eigene Konto kann nicht deaktiviert werden")
		}
		u.Disabled = *b.Disabled
		changes["disabled"] = u.Disabled
		endSessions = endSessions || u.Disabled
	}
	if err := h.keepAnAdmin(ctx, u); err != nil {
		return nil, err
	}
	if b.Email != nil && (!strings.EqualFold(strings.TrimSpace(*b.Email), u.Email) || deref(b.EmailVerified) && !u.EmailVerified()) {
		set, err := h.adminSetEmail(ctx, u, *b.Email, deref(b.EmailVerified))
		if err != nil {
			return nil, err
		}
		changes["email"] = set
		fresh, err := h.opts.Store.GetUser(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		u.Email, u.EmailVerifiedAt, u.PendingEmail = fresh.Email, fresh.EmailVerifiedAt, fresh.PendingEmail
	}
	u.UpdatedAt = time.Now().UTC()
	if b.Password != nil {
		if err := h.opts.Auth.SetPassword(ctx, u, "", *b.Password); err != nil {
			if msg, ok := validationMessage(err); ok {
				return nil, badRequest(msg)
			}
			return nil, err
		}
		changes["password"] = "reset"
		u, err = h.opts.Store.GetUser(ctx, u.ID)
		if err != nil {
			return nil, err
		}
	} else if err := h.opts.Store.UpdateUser(ctx, u); err != nil {
		return nil, err
	}
	if b.ResetMfa != nil && *b.ResetMfa {
		if err := h.opts.Auth.ResetMFA(ctx, u); err != nil {
			return nil, err
		}
		changes["mfa"] = "reset"
		endSessions = true
	}
	if endSessions {
		if err := h.opts.Store.DeleteUserSessions(ctx, u.ID, ""); err != nil {
			return nil, err
		}
	}
	h.audit(ctx, auditEntry{Action: "user.update", ResourceType: "user", ResourceID: u.ID, ResourceName: u.Username,
		Outcome: outcomeSuccess, Details: changes})
	a := toAPIUser(u)
	if h.hidesEmails(ctx) {
		a = redactEmail(ctx, a)
	}
	return api.UpdateUser200JSONResponse(a), nil
}

// keepAnAdmin refuses changes that would leave no enabled administrator.
func (h *handlers) keepAnAdmin(ctx context.Context, changed store.User) error {
	before, err := h.opts.Store.GetUser(ctx, changed.ID)
	if err != nil {
		return err
	}
	wasAdmin := before.Role == auth.RoleAdministrator && !before.Disabled
	isAdmin := changed.Role == auth.RoleAdministrator && !changed.Disabled
	if !wasAdmin || isAdmin {
		return nil
	}
	n, err := h.opts.Store.CountActiveRole(ctx, auth.RoleAdministrator)
	if err != nil {
		return err
	}
	if n <= 1 {
		return errStatus(http.StatusConflict, "last_admin", "Es muss mindestens ein aktiver Administrator bleiben")
	}
	return nil
}

func (h *handlers) DeleteUser(ctx context.Context, req api.DeleteUserRequestObject) (api.DeleteUserResponseObject, error) {
	p, err := require(ctx, auth.PermUserManage)
	if err != nil {
		return nil, err
	}
	if req.UserId == p.User.ID {
		return nil, errStatus(http.StatusConflict, "self_change", "Das eigene Konto kann nicht gelöscht werden")
	}
	ctx, u, err := h.managedUser(ctx, p, req.UserId)
	if isStoreNotFound(err) || (err == nil && u.Kind != store.UserKindUser) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	gone := u
	gone.Disabled = true
	if err := h.keepAnAdmin(ctx, gone); err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteUser(ctx, u.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "user.delete", ResourceType: "user", ResourceID: u.ID, ResourceName: u.Username, Outcome: outcomeSuccess})
	return api.DeleteUser204Response{}, nil
}
