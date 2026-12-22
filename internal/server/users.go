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
	li, err := h.loginInfo(ctx)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		a := li.apply(toAPIUser(u), u)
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
	// The address is the login name (0.10.0); only old clients send a username instead.
	if email == "" && strings.TrimSpace(deref(b.Username)) == "" {
		return nil, badRequest("Bitte gib eine E-Mail-Adresse an: sie ist der Anmeldename")
	}
	invite, password := deref(b.Invite), deref(b.Password)
	switch {
	case invite && email == "":
		return nil, badRequest("Eine Einladung braucht eine E-Mail-Adresse")
	case invite && password != "":
		return nil, badRequest("Entweder eine Einladung senden oder ein Passwort festlegen, nicht beides")
	case invite && !h.mailAvailable(ctx):
		return nil, errMailUnavailable
	case !invite && password == "":
		return nil, badRequest("Lege ein Passwort fest (mindestens 12 Zeichen) oder sende eine Einladung per E-Mail")
	}
	mine, err := h.grantsIn(ctx, p, tenantOfCtx(ctx))
	if err != nil {
		return nil, err
	}
	if err := h.checkRoleGrant(ctx, mine, b.Role); err != nil {
		return nil, err
	}
	// CON10ER Cloud: the plan limits the people of a tenant.
	defer h.cloudHoldLimits(ctx, tenantOfCtx(ctx))()
	if err := h.cloudCheckUsers(ctx, tenantOfCtx(ctx)); err != nil {
		return nil, err
	}
	if email != "" {
		if inUse, err := h.opts.Store.EmailInUse(store.Unscoped(ctx), email, ""); err != nil {
			return nil, err
		} else if inUse {
			return nil, errEmailTaken
		}
	}
	u, err := h.opts.Auth.CreateAccount(ctx, auth.NewAccount{Email: email, Username: deref(b.Username),
		DisplayName: deref(b.DisplayName), Password: password, Role: b.Role, PasswordChangeRequired: deref(b.PasswordChangeRequired)})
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
	fresh := u
	fresh.Email = ""
	switch {
	case invite:
		// The link of the invitation confirms the address.
		if err := h.opts.Store.SetUserEmail(ctx, u.ID, email, nil, "", time.Now().UTC()); err != nil {
			if errors.Is(err, store.ErrConflict) {
				_ = h.opts.Store.DeleteUser(ctx, u.ID)
				return nil, errEmailTaken
			}
			return nil, err
		}
		details["email"], details["invite"] = email, true
	case email != "":
		set, err := h.adminSetEmail(ctx, fresh, email, deref(b.EmailVerified))
		if err != nil {
			_ = h.opts.Store.DeleteUser(ctx, u.ID)
			return nil, err
		}
		details["email"], details["emailVerified"] = set["email"], set["emailVerified"]
	}
	if u.PasswordChangeRequired {
		details["passwordChangeRequired"] = true
	}
	if u, err = h.opts.Store.GetUser(ctx, u.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "user.create", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeSuccess, TenantID: u.TenantID, Details: details})
	if invite {
		if err := h.sendInvite(ctx, u); err != nil {
			return nil, err
		}
	}
	return api.CreateUser201JSONResponse(h.withLoginInfo(ctx, toAPIUser(u), u)), nil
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
	a := h.withLoginInfo(ctx, toAPIUser(u), u)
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
	if err := h.checkAccountCovered(ctx, p, u); err != nil {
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
		mine, err := h.grantsIn(ctx, p, u.TenantID)
		if err != nil {
			return nil, err
		}
		if err := h.checkRoleGrant(ctx, mine, *b.Role); err != nil {
			return nil, err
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
		if *b.CanApprove && !h.tenantFeature(ctx, licFourEyes) {
			if c, ok := h.activeCloud(ctx); ok {
				return nil, errPlanFeature(c.Plan, licenseFeatureName(licFourEyes))
			}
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
	if b.PasswordChangeRequired != nil && *b.PasswordChangeRequired != u.PasswordChangeRequired && b.Password == nil {
		u.PasswordChangeRequired = *b.PasswordChangeRequired && u.PasswordHash != ""
		changes["passwordChangeRequired"] = u.PasswordChangeRequired
	}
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
		if deref(b.PasswordChangeRequired) {
			u.PasswordChangeRequired, changes["passwordChangeRequired"] = true, true
			if err := h.opts.Store.UpdateUser(ctx, u); err != nil {
				return nil, err
			}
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
	h.audit(ctx, auditEntry{Action: "user.update", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeSuccess, Details: changes})
	a := h.withLoginInfo(ctx, toAPIUser(u), u)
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
	if err := h.checkAccountCovered(ctx, p, u); err != nil {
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
	h.audit(ctx, auditEntry{Action: "user.delete", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(), Outcome: outcomeSuccess})
	return api.DeleteUser204Response{}, nil
}
