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

func toAPIToken(t store.APIToken, now time.Time) api.ApiToken {
	perms := t.Permissions
	if perms == nil {
		perms = []string{}
	}
	return api.ApiToken{Id: t.ID, Name: t.Name, Prefix: t.Prefix, OwnerId: t.UserID, OwnerName: t.OwnerName,
		OwnerKind: api.UserKind(t.OwnerKind), Permissions: perms, ExpiresAt: t.ExpiresAt,
		Expired: t.ExpiresAt != nil && !now.Before(*t.ExpiresAt), CreatedAt: t.CreatedAt, CreatedBy: t.CreatedBy,
		LastUsedAt: t.LastUsedAt, LastUsedIp: nonEmpty(t.LastUsedIP), TenantId: nonEmpty(t.TenantID)}
}

func toAPITokens(list []store.APIToken) []api.ApiToken {
	now := time.Now()
	out := make([]api.ApiToken, 0, len(list))
	for _, t := range list {
		out = append(out, toAPIToken(t, now))
	}
	return out
}

func tokenNotFound(err error) error {
	if isStoreNotFound(err) {
		return errStatus(http.StatusNotFound, "not_found", "Token nicht gefunden")
	}
	return err
}

// issueToken creates a token for owner and writes the audit entry.
func (h *handlers) issueToken(ctx context.Context, p *principal, owner store.User, b api.CreateTokenRequest) (api.ApiTokenCreated, error) {
	t, raw, err := h.opts.Auth.CreateToken(ctx, owner, auth.TokenRequest{Name: b.Name, ExpiresAt: b.ExpiresAt,
		Permissions: deref(b.Permissions), CreatedBy: p.User.Username})
	if err != nil {
		if msg, ok := validationMessage(err); ok {
			return api.ApiTokenCreated{}, badRequest(msg)
		}
		return api.ApiTokenCreated{}, err
	}
	if stored, err := h.opts.Store.GetAPIToken(store.Unscoped(ctx), t.ID); err == nil {
		t = stored // with the tenant the store bound it to
	}
	h.audit(ctx, auditEntry{Action: "token.create", ResourceType: "api_token", ResourceID: t.ID, ResourceName: t.Name, Outcome: outcomeSuccess,
		Details: map[string]any{"owner": owner.Username, "ownerKind": owner.Kind, "permissions": t.Permissions, "expiresAt": t.ExpiresAt}})
	return api.ApiTokenCreated{Token: toAPIToken(t, time.Now()), Secret: raw}, nil
}

// revokeToken deletes a token if it belongs to ownerID ("" = any owner).
func (h *handlers) revokeToken(ctx context.Context, ownerID, tokenID string) error {
	t, err := h.opts.Store.GetAPIToken(ctx, tokenID)
	if err != nil {
		return tokenNotFound(err)
	}
	if ownerID != "" && t.UserID != ownerID {
		return tokenNotFound(store.ErrNotFound)
	}
	if err := h.opts.Store.DeleteAPIToken(ctx, t.ID); err != nil {
		return tokenNotFound(err)
	}
	h.audit(ctx, auditEntry{Action: "token.revoke", ResourceType: "api_token", ResourceID: t.ID, ResourceName: t.Name, Outcome: outcomeSuccess,
		Details: map[string]any{"owner": t.OwnerName}})
	return nil
}

func (h *handlers) ListOwnTokens(ctx context.Context, _ api.ListOwnTokensRequestObject) (api.ListOwnTokensResponseObject, error) {
	p, err := requireAccount(ctx)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListAPITokens(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	return api.ListOwnTokens200JSONResponse(toAPITokens(list)), nil
}

func (h *handlers) CreateOwnToken(ctx context.Context, req api.CreateOwnTokenRequestObject) (api.CreateOwnTokenResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if p.Grants.MFASetupRequired {
		return nil, errMFASetupRequired
	}
	out, err := h.issueToken(ctx, p, p.User, *req.Body)
	if err != nil {
		return nil, err
	}
	return api.CreateOwnToken201JSONResponse(out), nil
}

func (h *handlers) RevokeOwnToken(ctx context.Context, req api.RevokeOwnTokenRequestObject) (api.RevokeOwnTokenResponseObject, error) {
	p, err := requireAccount(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.revokeToken(ctx, p.User.ID, req.TokenId); err != nil {
		return nil, err
	}
	return api.RevokeOwnToken204Response{}, nil
}

func (h *handlers) ListAllTokens(ctx context.Context, _ api.ListAllTokensRequestObject) (api.ListAllTokensResponseObject, error) {
	if _, err := require(ctx, auth.PermTokenManage); err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListAPITokens(ctx, "")
	if err != nil {
		return nil, err
	}
	return api.ListAllTokens200JSONResponse(toAPITokens(list)), nil
}

func (h *handlers) RevokeToken(ctx context.Context, req api.RevokeTokenRequestObject) (api.RevokeTokenResponseObject, error) {
	if _, err := require(ctx, auth.PermTokenManage); err != nil {
		return nil, err
	}
	if err := h.revokeToken(ctx, "", req.TokenId); err != nil {
		return nil, err
	}
	return api.RevokeToken204Response{}, nil
}

// Service accounts.

func (h *handlers) serviceAccount(ctx context.Context, id string) (store.User, error) {
	u, err := h.opts.Store.GetUser(ctx, id)
	if isStoreNotFound(err) || (err == nil && u.Kind != store.UserKindService) {
		return store.User{}, errStatus(http.StatusNotFound, "not_found", "Dienstkonto nicht gefunden")
	}
	return u, err
}

// checkRoleGrant refuses roles with global permissions the caller lacks.
func (h *handlers) checkRoleGrant(ctx context.Context, g *auth.Grants, role string) error {
	r, err := h.opts.Store.GetRole(ctx, role)
	if isStoreNotFound(err) {
		return badRequest("Unbekannte Rolle")
	}
	if err != nil {
		return err
	}
	return checkRoleCovered(g, r.Permissions, "", false)
}

func (h *handlers) ListServiceAccounts(ctx context.Context, _ api.ListServiceAccountsRequestObject) (api.ListServiceAccountsResponseObject, error) {
	if _, err := require(ctx, auth.PermTokenManage); err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListUsers(ctx, store.UserKindService)
	if err != nil {
		return nil, err
	}
	out := make(api.ListServiceAccounts200JSONResponse, 0, len(list))
	for _, u := range list {
		out = append(out, toAPIUser(u))
	}
	return out, nil
}

func (h *handlers) CreateServiceAccount(ctx context.Context, req api.CreateServiceAccountRequestObject) (api.CreateServiceAccountResponseObject, error) {
	p, err := require(ctx, auth.PermTokenManage)
	if err != nil {
		return nil, err
	}
	b := req.Body
	if err := h.checkRoleGrant(ctx, p.Grants, b.Role); err != nil {
		return nil, err
	}
	u, err := h.opts.Auth.CreateServiceAccount(ctx, b.Name, deref(b.DisplayName), b.Role)
	if err != nil {
		if msg, ok := validationMessage(err); ok {
			if errors.Is(err, store.ErrConflict) {
				return nil, errStatus(http.StatusConflict, "conflict", "Dieser Name ist bereits vergeben")
			}
			return nil, badRequest(msg)
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "service_account.create", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeSuccess, Details: map[string]any{"role": u.Role}})
	return api.CreateServiceAccount201JSONResponse(toAPIUser(u)), nil
}

func (h *handlers) GetServiceAccount(ctx context.Context, req api.GetServiceAccountRequestObject) (api.GetServiceAccountResponseObject, error) {
	if _, err := require(ctx, auth.PermTokenManage); err != nil {
		return nil, err
	}
	u, err := h.serviceAccount(ctx, req.UserId)
	if err != nil {
		return nil, err
	}
	return api.GetServiceAccount200JSONResponse(toAPIUser(u)), nil
}

func (h *handlers) UpdateServiceAccount(ctx context.Context, req api.UpdateServiceAccountRequestObject) (api.UpdateServiceAccountResponseObject, error) {
	p, err := require(ctx, auth.PermTokenManage)
	if err != nil {
		return nil, err
	}
	u, err := h.serviceAccount(ctx, req.UserId)
	if err != nil {
		return nil, err
	}
	if err := h.checkAccountCovered(ctx, p, u); err != nil {
		return nil, err
	}
	b := req.Body
	changes := map[string]any{}
	if b.DisplayName != nil {
		u.DisplayName = strings.TrimSpace(*b.DisplayName)
		if u.DisplayName == "" {
			u.DisplayName = u.Username
		}
		changes["displayName"] = u.DisplayName
	}
	if b.Role != nil && *b.Role != u.Role {
		if err := h.checkRoleGrant(ctx, p.Grants, *b.Role); err != nil {
			return nil, err
		}
		changes["role"] = map[string]string{"from": u.Role, "to": *b.Role}
		u.Role = *b.Role
	}
	if b.Disabled != nil && *b.Disabled != u.Disabled {
		u.Disabled = *b.Disabled
		changes["disabled"] = u.Disabled
	}
	u.UpdatedAt = time.Now().UTC()
	if err := h.opts.Store.UpdateUser(ctx, u); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "service_account.update", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeSuccess, Details: changes})
	return api.UpdateServiceAccount200JSONResponse(toAPIUser(u)), nil
}

func (h *handlers) DeleteServiceAccount(ctx context.Context, req api.DeleteServiceAccountRequestObject) (api.DeleteServiceAccountResponseObject, error) {
	if _, err := require(ctx, auth.PermTokenManage); err != nil {
		return nil, err
	}
	u, err := h.serviceAccount(ctx, req.UserId)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteUser(ctx, u.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "service_account.delete", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(), Outcome: outcomeSuccess})
	return api.DeleteServiceAccount204Response{}, nil
}

func (h *handlers) ListServiceAccountTokens(ctx context.Context, req api.ListServiceAccountTokensRequestObject) (api.ListServiceAccountTokensResponseObject, error) {
	if _, err := require(ctx, auth.PermTokenManage); err != nil {
		return nil, err
	}
	u, err := h.serviceAccount(ctx, req.UserId)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListAPITokens(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	return api.ListServiceAccountTokens200JSONResponse(toAPITokens(list)), nil
}

func (h *handlers) CreateServiceAccountToken(ctx context.Context, req api.CreateServiceAccountTokenRequestObject) (api.CreateServiceAccountTokenResponseObject, error) {
	p, err := require(ctx, auth.PermTokenManage)
	if err != nil {
		return nil, err
	}
	u, err := h.serviceAccount(ctx, req.UserId)
	if err != nil {
		return nil, err
	}
	if err := h.checkAccountCovered(ctx, p, u); err != nil {
		return nil, err
	}
	out, err := h.issueToken(ctx, p, u, *req.Body)
	if err != nil {
		return nil, err
	}
	return api.CreateServiceAccountToken201JSONResponse(out), nil
}

func (h *handlers) RevokeServiceAccountToken(ctx context.Context, req api.RevokeServiceAccountTokenRequestObject) (api.RevokeServiceAccountTokenResponseObject, error) {
	if _, err := require(ctx, auth.PermTokenManage); err != nil {
		return nil, err
	}
	u, err := h.serviceAccount(ctx, req.UserId)
	if err != nil {
		return nil, err
	}
	if err := h.revokeToken(ctx, u.ID, req.TokenId); err != nil {
		return nil, err
	}
	return api.RevokeServiceAccountToken204Response{}, nil
}
