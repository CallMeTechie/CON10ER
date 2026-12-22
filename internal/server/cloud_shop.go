package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// "Shop verbinden" (0.11.0): one click of a platform administrator gives the
// shop access to the cloud API. CON10ER creates the service account "shop"
// with a role that holds only cloud:manage, creates a token and writes it
// straight into the secret CON10ER_CLOUD_TOKEN of the shop's stack. The
// value is never shown, returned, logged or audited here. It is an action of
// a person: it needs a sign-in session and a fresh confirmation, API tokens
// are refused and no assistant or MCP tool exists for it.

const (
	settingShopLink = "cloud.shop_link"
	shopAccountName = "shop"
	shopRoleName    = "cloud-shop"
	// shopSecretName is the stack secret the shop reads its token from.
	shopSecretName = "CON10ER_CLOUD_TOKEN" //nolint:gosec // the name of a secret, not its value
	// shopStackName is the stack suggested first.
	shopStackName = "con10er-shop"
	// shopTokenGrace is how long the token before stays valid after a renewal
	// when the new one is not used: time to redeploy the shop.
	shopTokenGrace = 24 * time.Hour
)

var (
	errShopNotLinked = errStatus(http.StatusConflict, "shop_not_connected", "Der Shop ist nicht verbunden")
	errShopStackGone = errStatus(http.StatusConflict, "shop_stack_gone",
		"Den Stack des Shops gibt es nicht mehr. Trenne die Verbindung und verbinde den Shop neu.")
	shopSecretRE = regexp.MustCompile(`\b` + shopSecretName + `\b`)
)

// shopLink is the stored state of the connection (setting cloud.shop_link).
// It holds IDs and dates, never the token.
type shopLink struct {
	StackID     string    `json:"stackId"`
	StackName   string    `json:"stackName"`
	AccountID   string    `json:"accountId"`
	TokenID     string    `json:"tokenId"`
	SecretHash  string    `json:"secretHash"` // keyed digest, tells whether the secret is still ours
	ConnectedAt time.Time `json:"connectedAt"`
	ConnectedBy string    `json:"connectedBy"`
	TokenAt     time.Time `json:"tokenAt"`
	// PreviousTokenID is the token before the last renewal: it goes with the
	// first request of the new one, at the latest at PreviousUntil.
	PreviousTokenID string     `json:"previousTokenId,omitempty"`
	PreviousUntil   *time.Time `json:"previousUntil,omitempty"`
}

// shopMu serialises changes of the connection.
var shopMu sync.Mutex

// shopLinkState loads the connection; ok is false without one or when its
// token or account was deleted elsewhere.
func (h *handlers) shopLinkState(ctx context.Context) (shopLink, bool, error) {
	var l shopLink
	uctx := store.Unscoped(ctx)
	raw, ok, err := h.opts.Store.LookupSetting(uctx, settingShopLink)
	if err != nil || !ok || raw == "" {
		return l, false, err
	}
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		return l, false, err
	}
	if _, err := h.opts.Store.GetAPIToken(uctx, l.TokenID); isStoreNotFound(err) {
		return l, false, nil
	} else if err != nil {
		return l, false, err
	}
	return l, true, nil
}

func (h *handlers) saveShopLink(ctx context.Context, l shopLink) error {
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return h.opts.Store.SetSetting(store.Unscoped(ctx), settingShopLink, string(b))
}

// requireShopAdmin admits a platform administrator with a sign-in session.
func (h *handlers) requireShopAdmin(ctx context.Context) (*principal, error) {
	if !h.opts.Cloud.Enabled {
		return nil, errCloudDisabled
	}
	if _, err := requireSession(ctx); err != nil {
		return nil, err
	}
	return requirePlatform(ctx)
}

// requireShopChange also demands a fresh confirmation: the second factor, or
// the password without one.
func (h *handlers) requireShopChange(ctx context.Context, password *string) (*principal, error) {
	p, err := h.requireShopAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if h.opts.Secrets == nil {
		return nil, errStatus(http.StatusNotImplemented, "secrets_unavailable", "Kein Schlüssel für Secrets konfiguriert")
	}
	return p, h.confirmWithPassword(ctx, p, deref(password), "cloud.shop.confirm", "Bitte bestätige das mit deinem Passwort")
}

// shopStack loads the stack of the shop. Stacks of cloud customers are refused:
// the token manages every cloud tenant.
func (h *handlers) shopStack(ctx context.Context, id string) (store.Stack, store.Environment, error) {
	uctx := store.Unscoped(ctx)
	s, err := h.opts.Store.GetStack(uctx, id)
	if isStoreNotFound(err) {
		return s, store.Environment{}, errStatus(http.StatusNotFound, "not_found", "Stack nicht gefunden")
	}
	if err != nil {
		return s, store.Environment{}, err
	}
	e, err := h.opts.Store.GetEnvironment(uctx, s.EnvironmentID)
	if err != nil {
		return s, e, envNotFound(err)
	}
	t, err := h.opts.Store.GetTenant(uctx, e.TenantID)
	if err != nil {
		return s, e, tenantNotFound(err)
	}
	if t.Kind == store.TenantKindCloud {
		return s, e, errStatus(http.StatusForbidden, "shop_stack_foreign",
			"Dieser Stack gehört einem Cloud-Kunden. Das Token des Shops verwaltet alle Cloud-Mandanten und darf dort nicht liegen.")
	}
	return s, e, nil
}

// shopAccount returns the service account "shop" with exactly cloud:manage,
// creating role, account and binding when they are missing. An account of
// that name with other rights is left alone and refused.
func (h *handlers) shopAccount(ctx context.Context, p *principal) (store.User, error) {
	dctx := store.WithTenant(ctx, store.DefaultTenantID)
	uctx := store.Unscoped(ctx)
	now := time.Now().UTC()
	only := []string{auth.PermCloudManage}
	taken := func(what string) error {
		return errStatus(http.StatusConflict, "shop_account_taken", what+" gibt es schon mit anderen Rechten. Benenne es um oder lösche es, dann verbinde den Shop erneut.")
	}
	role, err := h.opts.Store.GetRole(uctx, shopRoleName)
	switch {
	case isStoreNotFound(err):
		role = store.RoleDef{Name: shopRoleName, Description: "Shop: Cloud-Mandanten über die Cloud-Schnittstelle verwalten (nur cloud:manage)",
			Permissions: only, CreatedAt: now, UpdatedAt: now}
		if err := h.opts.Store.CreateRole(dctx, role); err != nil {
			return store.User{}, err
		}
		h.audit(dctx, auditEntry{Action: "role.create", ResourceType: "role", ResourceID: role.Name, ResourceName: role.Name,
			Outcome: outcomeSuccess, Details: map[string]any{"permissions": role.Permissions}})
	case err != nil:
		return store.User{}, err
	case role.Builtin || role.TenantID != store.DefaultTenantID || !slices.Equal(role.Permissions, only):
		return store.User{}, taken("Die Rolle „" + shopRoleName + "“")
	}
	u, err := h.opts.Store.GetUserByUsername(uctx, shopAccountName)
	switch {
	case isStoreNotFound(err):
		if u, err = h.opts.Auth.CreateServiceAccount(dctx, shopAccountName, "CON10ER Shop", shopRoleName); err != nil {
			return u, err
		}
		h.audit(dctx, auditEntry{Action: "service_account.create", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
			Outcome: outcomeSuccess, Details: map[string]any{"role": u.Role}})
	case err != nil:
		return u, err
	case u.Kind != store.UserKindService || u.Role != shopRoleName || u.Disabled || homeTenant(u) != store.DefaultTenantID:
		return u, taken("Das Konto „" + shopAccountName + "“")
	}
	bindings, err := h.opts.Store.BindingsForUser(uctx, u.ID)
	if err != nil {
		return u, err
	}
	bound := false
	for _, b := range bindings {
		if b.Role != shopRoleName {
			return u, taken("Das Konto „" + shopAccountName + "“")
		}
		bound = bound || b.Global
	}
	if !bound {
		// cloud:manage is a platform permission: it takes effect in a global binding only.
		b := store.RoleBinding{ID: uuid.NewString(), SubjectType: store.SubjectUser, SubjectID: u.ID, Role: shopRoleName,
			CreatedAt: now, CreatedBy: p.User.Username, Global: true}
		if err := h.opts.Store.CreateBinding(uctx, b); err != nil {
			return u, err
		}
	}
	return u, nil
}

// issueShopToken creates a token of the account and writes it into the secret
// of the stack. The value does not leave this function.
func (h *handlers) issueShopToken(ctx context.Context, p *principal, u store.User, s store.Stack) (tokenID, digest string, err error) {
	dctx := store.WithTenant(ctx, store.DefaultTenantID)
	created, err := h.issueToken(dctx, p, u, api.CreateTokenRequest{Name: "Shop " + s.Name, Permissions: &[]string{auth.PermCloudManage}})
	if err != nil {
		return "", "", err
	}
	value := []byte(created.Secret)
	sec := store.StackSecret{StackID: s.ID, Name: shopSecretName, Value: h.opts.Secrets.Seal(value, s.ID+"/"+shopSecretName),
		ValueHash: h.opts.Secrets.Digest(value), UpdatedAt: time.Now(), UpdatedBy: p.User.Username}
	if err := h.opts.Store.SetStackSecret(store.Unscoped(ctx), sec); err != nil {
		_ = h.opts.Store.DeleteAPIToken(store.Unscoped(ctx), created.Token.Id)
		return "", "", err
	}
	h.invalidateSecretCache()
	h.audit(ctx, auditEntry{Action: "stack.secret.set", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"secret": shopSecretName}})
	return created.Token.Id, sec.ValueHash, nil
}

// dropShopToken revokes a token of the connection (one gone already is fine).
func (h *handlers) dropShopToken(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	if err := h.revokeToken(store.Unscoped(ctx), "", id); err != nil {
		var he *httpError
		if errors.As(err, &he) && he.Status == http.StatusNotFound {
			return nil
		}
		return err
	}
	return nil
}

// shopTokenUsed ends the token before a renewal with the first request of the new one.
func (h *handlers) shopTokenUsed(ctx context.Context, p *principal) {
	if p.Token == nil || p.User.Username != shopAccountName {
		return
	}
	shopMu.Lock()
	defer shopMu.Unlock()
	l, ok, err := h.shopLinkState(ctx)
	if err != nil || !ok || l.PreviousTokenID == "" || p.Token.ID != l.TokenID {
		return
	}
	if err := h.dropShopToken(ctx, l.PreviousTokenID); err != nil {
		h.log.WarnContext(ctx, "revoking the previous shop token failed", "error", err)
		return
	}
	l.PreviousTokenID, l.PreviousUntil = "", nil
	if err := h.saveShopLink(ctx, l); err != nil {
		h.log.WarnContext(ctx, "storing the shop connection failed", "error", err)
	}
}

// usesShopSecret reports whether a stack passes the secret on to a service.
func usesShopSecret(s store.Stack) bool { return shopSecretRE.MatchString(s.DraftCompose) }

// shopLinkAPI describes the connection.
func (h *handlers) shopLinkAPI(ctx context.Context) (api.CloudShopLink, error) {
	uctx := store.Unscoped(ctx)
	out := api.CloudShopLink{SecretName: shopSecretName, AccountName: shopAccountName, ShopAdminUrl: h.shopBase() + cloudShopAdminPath}
	l, ok, err := h.shopLinkState(ctx)
	if err != nil {
		return out, err
	}
	out.Connected = ok
	if !ok {
		return out, h.shopStacks(ctx, &out)
	}
	out.StackId, out.StackName, out.ConnectedBy = &l.StackID, &l.StackName, &l.ConnectedBy
	out.ConnectedAt, out.TokenCreatedAt = &l.ConnectedAt, &l.TokenAt
	if t, err := h.opts.Store.GetAPIToken(uctx, l.TokenID); err == nil {
		out.LastUsedAt = t.LastUsedAt
	}
	if l.PreviousUntil != nil && time.Now().Before(*l.PreviousUntil) {
		out.PreviousTokenUntil = l.PreviousUntil
	}
	s, e, err := h.shopStack(ctx, l.StackID)
	if err != nil {
		var he *httpError
		if !errors.As(err, &he) {
			return out, err
		}
		out.StackMissing = ptr(true)
		return out, nil
	}
	out.StackName, out.EnvironmentName = &s.Name, &e.Name
	out.DeployNeeded = ptr(s.DeployedAt == nil || s.DeployedAt.Before(l.TokenAt))
	out.SecretUsed = ptr(usesShopSecret(s))
	secrets, err := h.opts.Store.ListStackSecrets(uctx, s.ID)
	if err != nil {
		return out, err
	}
	// Overwritten or deleted by hand: the shop would work with something else.
	out.SecretChanged = ptr(!slices.ContainsFunc(secrets, func(x store.StackSecret) bool { return x.Name == shopSecretName && x.ValueHash == l.SecretHash }))
	draft := false
	if s.ActiveRevision != nil {
		if r, err := h.opts.Store.GetStackRevision(uctx, s.ID, *s.ActiveRevision); err == nil {
			draft = r.Compose != s.DraftCompose || r.Env != s.DraftEnv
		}
	}
	out.DraftChanged = &draft
	return out, nil
}

// shopStacks lists the stacks the shop may run in.
func (h *handlers) shopStacks(ctx context.Context, out *api.CloudShopLink) error {
	uctx := store.Unscoped(ctx)
	envs, err := h.opts.Store.ListEnvironments(uctx)
	if err != nil {
		return err
	}
	tenants, err := h.opts.Store.ListTenants(uctx)
	if err != nil {
		return err
	}
	byID := map[string]store.Tenant{}
	for _, t := range tenants {
		byID[t.ID] = t
	}
	list := []api.CloudShopStack{}
	for _, e := range envs {
		t, ok := byID[e.TenantID]
		if !ok || t.Kind == store.TenantKindCloud {
			continue
		}
		stacks, err := h.opts.Store.ListStacks(uctx, e.ID)
		if err != nil {
			return err
		}
		for _, s := range stacks {
			list = append(list, api.CloudShopStack{Id: s.ID, Name: s.Name, EnvironmentName: e.Name, TenantName: t.Name,
				Suggested: s.Name == shopStackName && t.ID == store.DefaultTenantID, SecretUsed: usesShopSecret(s)})
		}
	}
	slices.SortStableFunc(list, func(a, b api.CloudShopStack) int {
		if a.Suggested != b.Suggested {
			if a.Suggested {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	out.Stacks = &list
	return nil
}

func (h *handlers) GetCloudShopLink(ctx context.Context, _ api.GetCloudShopLinkRequestObject) (api.GetCloudShopLinkResponseObject, error) {
	if _, err := h.requireShopAdmin(ctx); err != nil {
		return nil, err
	}
	out, err := h.shopLinkAPI(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetCloudShopLink200JSONResponse(out), nil
}

func (h *handlers) ConnectCloudShop(ctx context.Context, req api.ConnectCloudShopRequestObject) (api.ConnectCloudShopResponseObject, error) {
	p, err := h.requireShopChange(ctx, req.Body.Password)
	if err != nil {
		return nil, err
	}
	shopMu.Lock()
	defer shopMu.Unlock()
	if _, ok, err := h.shopLinkState(ctx); err != nil {
		return nil, err
	} else if ok {
		return nil, errStatus(http.StatusConflict, "shop_connected", "Der Shop ist schon verbunden. Erneuere das Token oder trenne die Verbindung zuerst.")
	}
	s, _, err := h.shopStack(ctx, req.Body.StackId)
	if err != nil {
		return nil, err
	}
	u, err := h.shopAccount(ctx, p)
	if err != nil {
		return nil, err
	}
	id, digest, err := h.issueShopToken(ctx, p, u, s)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	l := shopLink{StackID: s.ID, StackName: s.Name, AccountID: u.ID, TokenID: id, SecretHash: digest, ConnectedAt: now,
		ConnectedBy: cmp.Or(p.User.DisplayName, p.User.LoginName()), TokenAt: now}
	if err := h.saveShopLink(ctx, l); err != nil {
		_ = h.dropShopToken(ctx, id)
		return nil, err
	}
	h.auditShop(ctx, "cloud.shop.connect", l, nil)
	out, err := h.shopLinkAPI(ctx)
	if err != nil {
		return nil, err
	}
	return api.ConnectCloudShop200JSONResponse(out), nil
}

func (h *handlers) RotateCloudShopToken(ctx context.Context, req api.RotateCloudShopTokenRequestObject) (api.RotateCloudShopTokenResponseObject, error) {
	p, err := h.requireShopChange(ctx, req.Body.Password)
	if err != nil {
		return nil, err
	}
	shopMu.Lock()
	defer shopMu.Unlock()
	l, ok, err := h.shopLinkState(ctx)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errShopNotLinked
	}
	s, _, err := h.shopStack(ctx, l.StackID)
	if err != nil {
		var he *httpError
		if errors.As(err, &he) && he.Status == http.StatusNotFound {
			return nil, errShopStackGone
		}
		return nil, err
	}
	u, err := h.shopAccount(ctx, p)
	if err != nil {
		return nil, err
	}
	// First the new token into the secret, then the old one ends: with the
	// first request of the new one, at the latest after a day. The running
	// shop keeps working until it is deployed again.
	id, digest, err := h.issueShopToken(ctx, p, u, s)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	until := now.Add(shopTokenGrace)
	old, before := l.TokenID, l.PreviousTokenID
	l.TokenID, l.SecretHash, l.TokenAt, l.StackName = id, digest, now, s.Name
	l.PreviousTokenID, l.PreviousUntil = old, &until
	if err := h.saveShopLink(ctx, l); err != nil {
		return nil, err
	}
	if err := h.opts.Store.ExpireAPIToken(store.Unscoped(ctx), old, until); err != nil && !isStoreNotFound(err) {
		return nil, err
	}
	if err := h.dropShopToken(ctx, before); err != nil {
		return nil, err
	}
	h.auditShop(ctx, "cloud.shop.rotate", l, map[string]any{"previousUntil": until})
	out, err := h.shopLinkAPI(ctx)
	if err != nil {
		return nil, err
	}
	return api.RotateCloudShopToken200JSONResponse(out), nil
}

func (h *handlers) DisconnectCloudShop(ctx context.Context, req api.DisconnectCloudShopRequestObject) (api.DisconnectCloudShopResponseObject, error) {
	if _, err := h.requireShopChange(ctx, req.Body.Password); err != nil {
		return nil, err
	}
	shopMu.Lock()
	defer shopMu.Unlock()
	uctx := store.Unscoped(ctx)
	l, ok, err := h.shopLinkState(ctx)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errShopNotLinked
	}
	for _, id := range []string{l.TokenID, l.PreviousTokenID} {
		if err := h.dropShopToken(ctx, id); err != nil {
			return nil, err
		}
	}
	// The secret goes when it is still the one written here.
	secrets, err := h.opts.Store.ListStackSecrets(uctx, l.StackID)
	if err != nil {
		return nil, err
	}
	for _, x := range secrets {
		if x.Name != shopSecretName || x.ValueHash != l.SecretHash {
			continue
		}
		if err := h.opts.Store.DeleteStackSecret(uctx, l.StackID, shopSecretName); err != nil && !isStoreNotFound(err) {
			return nil, err
		}
		h.invalidateSecretCache()
	}
	if u, err := h.opts.Store.GetUser(uctx, l.AccountID); err == nil && u.Kind == store.UserKindService {
		if err := h.opts.Store.DeleteUser(uctx, u.ID); err != nil {
			return nil, err
		}
		h.audit(store.WithTenant(ctx, store.DefaultTenantID), auditEntry{Action: "service_account.delete", ResourceType: "user",
			ResourceID: u.ID, ResourceName: u.LoginName(), Outcome: outcomeSuccess})
	}
	if err := h.opts.Store.DeleteSetting(uctx, settingShopLink); err != nil {
		return nil, err
	}
	h.auditShop(ctx, "cloud.shop.disconnect", l, nil)
	return api.DisconnectCloudShop204Response{}, nil
}

func (h *handlers) auditShop(ctx context.Context, action string, l shopLink, more map[string]any) {
	details := map[string]any{"account": shopAccountName, "secret": shopSecretName, "tokenId": l.TokenID}
	for k, v := range more {
		details[k] = v
	}
	h.audit(store.WithTenant(ctx, store.DefaultTenantID), auditEntry{Action: action, ResourceType: "stack", ResourceID: l.StackID,
		ResourceName: l.StackName, Outcome: outcomeSuccess, Details: details})
}
