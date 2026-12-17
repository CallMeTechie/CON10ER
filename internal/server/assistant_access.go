package server

// Automatic accounts of the assistant (0.4.1): people say what they want to
// connect (Claude per OAuth, Claude Code, Codex, Cursor …) and CON10ER
// creates or reuses a service account with the role Assistant for it. What
// these accounts may do is set once under „Was darf der Assistent?“
// (limitAssistant). Accounts without a valid token are removed after 30
// days; program tokens get a reminder before they expire.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/oauth"
	"github.com/callmetechie/con10er/internal/store"
)

const (
	programTokenTTL     = 90 * 24 * time.Hour
	programReminder     = 7 * 24 * time.Hour
	autoAccountIdleDays = 30
	eventAccessExpiring = "assistant.access.expiring"
	eventAccessCleanup  = "assistant.access.cleanup"
)

func init() {
	notificationEvents = append(notificationEvents,
		eventInfo{eventAccessExpiring, "Ein Zugang für Claude Code, Codex, Cursor o. Ä. zum KI-Assistenten läuft in 7 Tagen ab", sevWarning})
}

var programNames = map[api.AssistantProgram]string{
	api.AssistantProgramClaudeCode: "Claude Code", api.AssistantProgramCodex: "Codex", api.AssistantProgramCursor: "Cursor", api.AssistantProgramOther: "MCP-Programm",
}

var accountSlugRE = regexp.MustCompile(`[^a-z0-9]+`)

// accountSlug turns a client or program name into a user name.
func accountSlug(name string) string {
	s := strings.Trim(accountSlugRE.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	if s == "" {
		s = "assistent"
	}
	return s
}

// tenantOfPrincipal is the tenant new automatic accounts belong to.
func tenantOfPrincipal(p *principal) string {
	if t := p.Grants.Tenant(); t != "" {
		return t
	}
	if p.User.TenantID != "" {
		return p.User.TenantID
	}
	return store.DefaultTenantID
}

// ensureAssistantAccount returns the automatic account of a client and
// creates it on first use (idempotent per tenant, kind and key). A taken
// user name gets a number appended.
func (h *handlers) ensureAssistantAccount(ctx context.Context, p *principal, kind, key, displayName string) (store.User, error) {
	tenant := tenantOfPrincipal(p)
	if a, err := h.opts.Store.FindAssistantAccount(store.Unscoped(ctx), tenant, kind, key); err == nil {
		u, err := h.opts.Store.GetUser(store.Unscoped(ctx), a.UserID)
		if err == nil && !u.Disabled && u.Role == auth.RoleAssistant {
			return u, nil
		}
	} else if !isStoreNotFound(err) {
		return store.User{}, err
	}
	if err := h.checkRoleGrant(ctx, p, auth.RoleAssistant); err != nil {
		return store.User{}, err
	}
	base := accountSlug(displayName)
	for i := 1; i <= 50; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		u, err := h.opts.Auth.CreateServiceAccount(store.WithTenant(ctx, tenant), name, displayName, auth.RoleAssistant)
		if errors.Is(err, store.ErrConflict) {
			continue
		}
		if err != nil {
			return store.User{}, err
		}
		if err := h.opts.Store.CreateAssistantAccount(ctx, store.AssistantAccount{UserID: u.ID, TenantID: tenant, Kind: kind,
			ClientKey: key, CreatedAt: time.Now().UTC()}); err != nil {
			return store.User{}, err
		}
		h.audit(ctx, auditEntry{Action: "service_account.create", ResourceType: "user", ResourceID: u.ID, ResourceName: u.Username,
			Outcome: outcomeSuccess, Details: map[string]any{"role": u.Role, "automatic": true, "for": key}})
		return u, nil
	}
	return store.User{}, errStatus(http.StatusConflict, "conflict", "Kein freier Name für das Konto des Assistenten")
}

// autoAccountName is the name the automatic account of a client has or
// will get (shown on the consent page).
func (h *handlers) autoAccountName(ctx context.Context, p *principal, kind, key, displayName string) string {
	if a, err := h.opts.Store.FindAssistantAccount(store.Unscoped(ctx), tenantOfPrincipal(p), kind, key); err == nil && !a.Disabled {
		return a.UserName
	}
	return accountSlug(displayName)
}

func (h *handlers) CreateAssistantProgramAccess(ctx context.Context, req api.CreateAssistantProgramAccessRequestObject) (api.CreateAssistantProgramAccessResponseObject, error) {
	p, err := require(ctx, auth.PermTokenManage)
	if err != nil {
		return nil, err
	}
	if p.Token != nil {
		return nil, errSessionRequired
	}
	prog := req.Body.Program
	label, ok := programNames[prog]
	if !ok {
		return nil, badRequest("Programm: claude-code, codex, cursor oder other")
	}
	u, err := h.ensureAssistantAccount(ctx, p, store.AssistantAccountProgram, string(prog), label)
	if err != nil {
		return nil, err
	}
	exp := time.Now().UTC().Add(programTokenTTL)
	name := label + " " + time.Now().UTC().Format("2006-01-02")
	t, raw, err := h.opts.Auth.CreateToken(store.WithTenant(ctx, tenantOfPrincipal(p)), u, auth.TokenRequest{Name: name, ExpiresAt: &exp,
		CreatedBy: p.User.Username})
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "token.create", ResourceType: "api_token", ResourceID: t.ID, ResourceName: t.Name, Outcome: outcomeSuccess,
		Details: map[string]any{"owner": u.Username, "ownerKind": u.Kind, "program": string(prog), "expiresAt": t.ExpiresAt}})
	return api.CreateAssistantProgramAccess201JSONResponse{Program: prog, Secret: raw, ExpiresAt: *t.ExpiresAt,
		AccountName: u.Username, TokenId: t.ID}, nil
}

func (h *handlers) ListAssistantProgramAccess(ctx context.Context, _ api.ListAssistantProgramAccessRequestObject) (api.ListAssistantProgramAccessResponseObject, error) {
	if _, err := require(ctx, auth.PermTokenManage); err != nil {
		return nil, err
	}
	accounts, err := h.opts.Store.ListAssistantAccounts(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := api.ListAssistantProgramAccess200JSONResponse{}
	for _, a := range accounts {
		if a.Kind != store.AssistantAccountProgram {
			continue
		}
		toks, err := h.opts.Store.ListAPITokens(ctx, a.UserID)
		if err != nil {
			return nil, err
		}
		for _, t := range toks {
			if strings.HasPrefix(t.Prefix, oauth.AccessPrefix) {
				continue
			}
			out = append(out, api.AssistantProgramToken{TokenId: t.ID, Program: api.AssistantProgram(a.ClientKey), AccountName: a.UserName,
				Name: t.Name, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt, Expired: t.ExpiresAt != nil && !now.Before(*t.ExpiresAt),
				LastUsedAt: t.LastUsedAt})
		}
	}
	return out, nil
}

// assistantHousekeeping reminds of expiring program tokens and removes
// automatic accounts that have had no valid token for 30 days.
func (h *handlers) assistantHousekeeping(ctx context.Context, now time.Time) {
	ctx = withActor(store.Unscoped(ctx), actor{Type: "system", Name: "assistant"})
	accounts, err := h.opts.Store.ListAssistantAccounts(ctx)
	if err != nil {
		h.log.ErrorContext(ctx, "list assistant accounts", "error", err)
		return
	}
	for _, a := range accounts {
		if a.Kind != store.AssistantAccountProgram {
			continue
		}
		toks, err := h.opts.Store.ListAPITokens(ctx, a.UserID)
		if err != nil {
			continue
		}
		for _, t := range toks {
			if t.ExpiresAt == nil || !now.Before(*t.ExpiresAt) || t.ExpiresAt.Sub(now) > programReminder {
				continue
			}
			// One reminder per token: the last one went out after it was made.
			if a.RemindedAt != nil && a.RemindedAt.After(t.CreatedAt) {
				continue
			}
			h.notify(ctx, "", message{event: eventAccessExpiring, severity: sevWarning,
				title: "Zugang läuft ab: " + t.Name,
				body: fmt.Sprintf("Der Zugang %q (Konto %s) zum KI-Assistenten läuft am %s ab. Erstelle unter Einstellungen › KI-Assistent einen neuen.",
					t.Name, a.UserName, t.ExpiresAt.Format("02.01.2006")), link: "/settings?tab=assistant"})
			_ = h.opts.Store.SetAssistantReminded(ctx, a.UserID, now)
			break
		}
	}
	stale, err := h.opts.Store.StaleAssistantAccounts(ctx, now.Add(-autoAccountIdleDays*24*time.Hour))
	if err != nil {
		h.log.ErrorContext(ctx, "list stale assistant accounts", "error", err)
		return
	}
	for _, a := range stale {
		if err := h.opts.Store.DeleteUser(ctx, a.UserID); err != nil && !isStoreNotFound(err) {
			h.log.ErrorContext(ctx, "remove unused assistant account", "error", err)
			continue
		}
		h.audit(store.WithTenant(ctx, a.TenantID), auditEntry{Action: eventAccessCleanup, ResourceType: "user", ResourceID: a.UserID,
			ResourceName: a.UserName, Outcome: outcomeSuccess, Details: map[string]any{"reason": "automatisch angelegt, 30 Tage ohne gültigen Zugang",
				"kind": a.Kind, "for": a.ClientKey}})
	}
}
