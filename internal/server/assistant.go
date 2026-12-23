package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/assistant"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/store"
)

// Setting keys of the assistant.
const (
	settingAssistantEnabled = "assistant.enabled"      // "true"/"false" (kill switch)
	settingAssistantChanged = "assistant.enabled_by"   // JSON {by, at} of the last switch
	settingAssistantConfig  = "assistant.config"       // JSON assistantConfig
	settingAssistantKey     = "assistant.provider_key" // base64 of the sealed API key
	assistantKeyAAD         = "assistant/provider-key"
)

// Tool categories.
const (
	catRead     = "read"
	catChange   = "change"
	catCritical = "critical"
)

// Level modes.
const (
	modeApproval = "approval"
	modeFourEyes = "four_eyes"
)

// Connections through which a request reaches the server.
const (
	connAPI  = "api"
	connMCP  = "mcp"
	connChat = "chat"
)

// assistantCtx marks work done by or for the assistant. It ends up in the
// audit log (actor type assistant, connection, conversation, plan).
type assistantCtx struct {
	Assistant    bool // the actor is the assistant (MCP, chat, service account with role assistant)
	Connection   string
	Conversation string
	ApprovalID   string
	Approvers    []string
	// Scheduled marks a plan started by the scheduler at its time.
	Scheduled bool
	// FourEyes marks a plan that four eyes approved (people allowed to
	// grant four-eyes approvals, not the requester).
	FourEyes bool
	// Acting is who the assistant acts for (actingUser, or
	// actingRemoteSupport in a remote-support session, 0.8.0).
	Acting string
	// person is the signed-in person of the built-in chat with their own
	// permissions, not those of the assistant (see mayRunAlone).
	person *principal
	// Autonomous marks a plan that runs without approval (0.12.0).
	Autonomous bool
}

const ctxAssistant ctxKey = 100

func withAssistant(ctx context.Context, a assistantCtx) context.Context {
	return context.WithValue(ctx, ctxAssistant, a)
}

func assistantFrom(ctx context.Context) (assistantCtx, bool) {
	a, ok := ctx.Value(ctxAssistant).(assistantCtx)
	return a, ok
}

// assistantConfig is the stored configuration of the assistant.
type assistantConfig struct {
	Levels        map[string]string `json:"levels"`
	ExpiryMinutes int               `json:"expiryMinutes"`
	ProviderURL   string            `json:"providerUrl"`
	Model         string            `json:"model"`
	// Access is what the assistant may do: read, or propose (default).
	Access string `json:"access,omitempty"`
	// Environments limits the assistant to these hosts (empty = all).
	Environments []string `json:"environments,omitempty"`
	// MaxAutonomy is the highest level people may choose in the built-in
	// chat: ask or auto (default, 0.12.0).
	MaxAutonomy string `json:"maxAutonomy,omitempty"`
}

// maxAutonomy is the highest level in the tenant; read only (Access) wins.
func (c assistantConfig) maxAutonomy() string {
	switch {
	case c.access() == string(api.AssistantAccessRead):
		return autonomyRead
	case c.MaxAutonomy == autonomyAsk:
		return autonomyAsk
	}
	return autonomyAuto
}

func (c assistantConfig) access() string {
	if c.Access == string(api.AssistantAccessRead) {
		return c.Access
	}
	return string(api.AssistantAccessPropose)
}

// limitAssistant applies „Was darf der Assistent höchstens?“ to the grants of an
// assistant (chat, MCP, tokens of assistant accounts, execution of their
// plans): read only drops every changing permission, a host list hides all
// other hosts. Changes still need approval in any case.
func (h *handlers) limitAssistant(ctx context.Context, g *auth.Grants) (*auth.Grants, error) {
	tenant := g.Tenant()
	if tenant == "" {
		tenant = store.DefaultTenantID
	}
	cfg, err := h.assistantConfig(store.WithTenant(ctx, tenant))
	if err != nil {
		return nil, err
	}
	if cfg.access() == string(api.AssistantAccessRead) {
		g.Restrict(auth.ReadOnlyPermissions())
	}
	g.LimitEnvironments(cfg.Environments)
	return g, nil
}

func defaultAssistantConfig() assistantConfig {
	// Four eyes are off by default (0.4.0): critical plans need one approval
	// unless the rule assistant_critical of the tenant is switched on.
	return assistantConfig{Levels: map[string]string{catChange: modeApproval, catCritical: modeApproval}, ExpiryMinutes: 30,
		ProviderURL: assistant.DefaultBaseURL}
}

// assistantState serialises changes of the assistant settings.
type assistantState struct {
	mu   sync.Mutex
	busy map[string]bool // conversations with a running turn
	// pauses are running plans asked to stop after their current step.
	pauses map[string]bool
	// limiters of MCP tokens
	limMu    sync.Mutex
	limiters map[string]*tokenLimiter
	// models caches the model lists of providers (settings form).
	models modelCache
}

func (h *handlers) assistantConfig(ctx context.Context) (assistantConfig, error) {
	c := defaultAssistantConfig()
	if h.opts.Store == nil {
		return c, nil
	}
	// The connection (provider URL, model) is the server's.
	sv, sok, err := h.opts.Store.LookupSetting(store.Unscoped(ctx), settingAssistantConfig)
	if err != nil {
		return c, err
	}
	var server assistantConfig
	if sok && json.Unmarshal([]byte(sv), &server) == nil {
		if server.ProviderURL != "" {
			c.ProviderURL = server.ProviderURL
		}
		c.Model = server.Model
	}
	// What the assistant may do is the tenant's.
	v, ok, err := h.tenantSetting(ctx, settingAssistantConfig)
	if err != nil {
		return c, err
	}
	if ok {
		var t assistantConfig
		if json.Unmarshal([]byte(v), &t) == nil {
			c.Levels, c.ExpiryMinutes, c.Access, c.Environments = t.Levels, t.ExpiryMinutes, t.Access, t.Environments
			c.MaxAutonomy = t.MaxAutonomy
		}
	}
	def := defaultAssistantConfig()
	for k, m := range def.Levels {
		if c.Levels[k] != modeApproval && c.Levels[k] != modeFourEyes {
			if c.Levels == nil {
				c.Levels = map[string]string{}
			}
			c.Levels[k] = m
		}
	}
	if c.ExpiryMinutes < 5 || c.ExpiryMinutes > 1440 {
		c.ExpiryMinutes = def.ExpiryMinutes
	}
	if c.Model == "" {
		c.Model = def.Model
	}
	h.applyCriticalRule(ctx, &c)
	return c, nil
}

// applyCriticalRule takes the level of critical plans from the four-eyes
// rule assistant_critical of the tenant (0.4.0): four eyes only when an
// administrator switched the rule on and the licence has four_eyes.
func (h *handlers) applyCriticalRule(ctx context.Context, c *assistantConfig) {
	if c.Levels == nil {
		c.Levels = map[string]string{}
	}
	c.Levels[catCritical] = modeApproval
	if _, on := h.fourEyesRule(ctx, store.RuleAssistantCritical, ""); on {
		c.Levels[catCritical] = modeFourEyes
	}
}

// assistantEnabled reports whether the kill switch is off (default: on,
// i.e. the assistant may work).
func (h *handlers) assistantEnabled(ctx context.Context) bool {
	if h.opts.Store == nil {
		return false
	}
	v, ok, err := h.tenantSetting(ctx, settingAssistantEnabled)
	if err != nil {
		h.log.ErrorContext(ctx, "read assistant switch", "error", err)
		return false // fail closed
	}
	if !ok {
		return true
	}
	b, _ := strconv.ParseBool(v)
	return b
}

// providerKey returns the decrypted API key of the model provider.
func (h *handlers) providerKey(ctx context.Context) (string, error) {
	v, ok, err := h.opts.Store.LookupSetting(ctx, settingAssistantKey)
	if err != nil || !ok || v == "" {
		return "", err
	}
	if h.opts.Secrets == nil {
		return "", errSecretsMissing
	}
	sealed, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return "", err
	}
	b, err := h.opts.Secrets.Open(sealed, assistantKeyAAD)
	if err != nil {
		return "", errors.New("API key of the model provider cannot be decrypted (wrong CON10ER_SECRET_KEY?)")
	}
	return string(b), nil
}

// isAssistantAccount reports whether u is a service account bound to the
// assistant role (globally or by a binding). The kill switch blocks them.
func (h *handlers) isAssistantAccount(ctx context.Context, u store.User) bool {
	if u.Kind != store.UserKindService {
		return false
	}
	if u.Role == auth.RoleAssistant {
		return true
	}
	bs, err := h.opts.Store.BindingsForUser(ctx, u.ID)
	if err != nil {
		return true // fail closed
	}
	for _, b := range bs {
		if b.Role == auth.RoleAssistant {
			return true
		}
	}
	return false
}

var errAssistantDisabled = errStatus(http.StatusServiceUnavailable, "assistant_disabled",
	"Der KI-Assistent ist per Not-Aus abgeschaltet")

func (h *handlers) mcpURL(ctx context.Context) string {
	return strings.TrimRight(h.publicURL(ctx), "/") + "/mcp"
}

func (h *handlers) assistantStatus(ctx context.Context) (api.AssistantStatus, error) {
	cfg, err := h.assistantConfig(ctx)
	if err != nil {
		return api.AssistantStatus{}, err
	}
	conn, err := h.resolveProvider(ctx)
	if err != nil {
		h.log.WarnContext(ctx, "resolve assistant provider", "error", err)
	}
	model := cfg.Model
	if conn.Model != "" {
		model = conn.Model
	}
	st := api.AssistantStatus{Enabled: h.assistantEnabled(ctx), ChatConfigured: conn.configured(), McpUrl: h.mcpURL(ctx),
		Model: ptr(model)}
	if conn.Paused {
		st.Paused, st.PausedUntil = ptr(true), ptr(monthEnd(time.Now()))
	}
	if v, ok, _ := h.tenantSetting(ctx, settingAssistantChanged); ok {
		var c struct {
			By string    `json:"by"`
			At time.Time `json:"at"`
		}
		if json.Unmarshal([]byte(v), &c) == nil {
			st.ChangedBy, st.ChangedAt = nonEmpty(c.By), &c.At
		}
	}
	return st, nil
}

func (h *handlers) GetAssistantStatus(ctx context.Context, _ api.GetAssistantStatusRequestObject) (api.GetAssistantStatusResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	if p, vl, ok := h.vendorChat(ctx); ok {
		// The support person's own assistant: nothing of the customer's provider.
		v := h.vendorAssistStatus(p, vl)
		return api.GetAssistantStatus200JSONResponse{Enabled: h.assistantEnabled(ctx), ChatConfigured: v.Available,
			McpUrl: "", Vendor: v}, nil
	}
	st, err := h.assistantStatus(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetAssistantStatus200JSONResponse(st), nil
}

func (h *handlers) SetAssistantEnabled(ctx context.Context, req api.SetAssistantEnabledRequestObject) (api.SetAssistantEnabledResponseObject, error) {
	// The emergency stop of the tenant (0.6.0): its administrators switch it.
	p, err := require(ctx, auth.PermAssistantManage)
	if err != nil {
		return nil, err
	}
	h.assistant.mu.Lock()
	defer h.assistant.mu.Unlock()
	was := h.assistantEnabled(ctx)
	if err := h.setTenantSetting(ctx, settingAssistantEnabled, strconv.FormatBool(req.Body.Enabled)); err != nil {
		return nil, err
	}
	b, _ := json.Marshal(map[string]any{"by": p.User.Username, "at": time.Now().UTC()})
	if err := h.setTenantSetting(ctx, settingAssistantChanged, string(b)); err != nil {
		return nil, err
	}
	action := "assistant.enable"
	if !req.Body.Enabled {
		action = "assistant.disable"
	}
	details := map[string]any{"previous": was}
	if !req.Body.Enabled {
		details["cancelledApprovals"] = h.cancelAssistantApprovals(ctx)
	}
	h.audit(ctx, auditEntry{Action: action, ResourceType: "settings", ResourceID: "assistant", ResourceName: "KI-Assistent",
		Outcome: outcomeSuccess, Details: details})
	st, err := h.assistantStatus(ctx)
	if err != nil {
		return nil, err
	}
	return api.SetAssistantEnabled200JSONResponse(st), nil
}

func (h *handlers) toAPIAssistantSettings(ctx context.Context) (api.AssistantSettings, error) {
	cfg, err := h.assistantConfig(ctx)
	if err != nil {
		return api.AssistantSettings{}, err
	}
	key, _, err := h.opts.Store.LookupSetting(store.Unscoped(ctx), settingAssistantKey)
	if err != nil {
		return api.AssistantSettings{}, err
	}
	envs := cfg.Environments
	if envs == nil {
		envs = []string{}
	}
	highest := autonomyAuto
	if cfg.MaxAutonomy == autonomyAsk {
		highest = autonomyAsk
	}
	return api.AssistantSettings{Enabled: h.assistantEnabled(ctx), ExpiryMinutes: cfg.ExpiryMinutes, ProviderUrl: cfg.ProviderURL,
		Model: cfg.Model, ApiKeySet: key != "", Access: api.AssistantAccess(cfg.access()), EnvironmentIds: envs,
		MaxAutonomy: api.AutonomyLevel(highest), Levels: api.AssistantLevels{
			Change: api.LevelMode(cfg.Levels[catChange]), Critical: api.LevelMode(cfg.Levels[catCritical])}}, nil
}

func (h *handlers) GetAssistantSettings(ctx context.Context, _ api.GetAssistantSettingsRequestObject) (api.GetAssistantSettingsResponseObject, error) {
	if _, err := require(ctx, auth.PermAssistantManage); err != nil {
		return nil, err
	}
	s, err := h.toAPIAssistantSettings(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetAssistantSettings200JSONResponse(s), nil
}

func validLevel(m api.LevelMode) bool {
	return m == api.LevelModeApproval || m == api.LevelModeFourEyes
}

func (h *handlers) UpdateAssistantSettings(ctx context.Context, req api.UpdateAssistantSettingsRequestObject) (api.UpdateAssistantSettingsResponseObject, error) {
	p, err := require(ctx, auth.PermAssistantManage)
	if err != nil {
		return nil, err
	}
	b := req.Body
	// The connection to the model provider is the server's: only platform administrators.
	serverPart := b.ProviderUrl != nil || b.Model != nil || deref(b.ClearApiKey) || strings.TrimSpace(deref(b.ApiKey)) != ""
	if serverPart && (!p.Grants.PlatformAdmin() || !p.Grants.Has(auth.PermSettingsManage)) {
		return nil, errStatus(http.StatusForbidden, "forbidden", "Die KI-Anbindung (Anbieter, Modell, Schlüssel) stellt nur der Betreiber ein")
	}
	h.assistant.mu.Lock()
	defer h.assistant.mu.Unlock()
	cfg, err := h.assistantConfig(ctx)
	if err != nil {
		return nil, err
	}
	changed := []string{}
	if b.Levels != nil {
		if !validLevel(b.Levels.Change) || !validLevel(b.Levels.Critical) {
			return nil, badRequest("Stufe: approval oder four_eyes")
		}
		if (b.Levels.Critical == api.LevelModeFourEyes) != (cfg.Levels[catCritical] == modeFourEyes) {
			// The level of critical plans is the four-eyes rule of the tenant.
			if b.Levels.Critical == api.LevelModeFourEyes && !h.tenantFeature(ctx, licFourEyes) {
				return nil, errStatus(http.StatusForbidden, "four_eyes_not_licensed", "Vier-Augen-Freigaben gehören zur Edition Pro")
			}
			p, _ := principalFrom(ctx)
			tenant := p.Grants.Tenant()
			if tenant == "" {
				tenant = store.DefaultTenantID
			}
			r, err := h.opts.Store.GetApprovalRule(ctx, tenant, store.RuleAssistantCritical)
			if err != nil {
				return nil, err
			}
			r.Enabled, r.UpdatedBy, r.UpdatedAt = b.Levels.Critical == api.LevelModeFourEyes, p.User.Username, time.Now().UTC()
			if err := h.opts.Store.PutApprovalRule(ctx, r); err != nil {
				return nil, err
			}
		}
		cfg.Levels = map[string]string{catChange: string(b.Levels.Change), catCritical: string(b.Levels.Critical)}
		changed = append(changed, "levels")
	}
	if b.ExpiryMinutes != nil {
		if *b.ExpiryMinutes < 5 || *b.ExpiryMinutes > 1440 {
			return nil, badRequest("Ablaufzeit: 5 bis 1440 Minuten")
		}
		cfg.ExpiryMinutes = *b.ExpiryMinutes
		changed = append(changed, "expiryMinutes")
	}
	if b.ProviderUrl != nil {
		u := strings.TrimRight(strings.TrimSpace(*b.ProviderUrl), "/")
		if u == "" {
			u = assistant.DefaultBaseURL
		}
		if _, err := netguard.ValidateURL(u); err != nil {
			return nil, badRequest("Anbieter-URL: " + err.Error())
		}
		cfg.ProviderURL = u
		changed = append(changed, "providerUrl")
	}
	if b.Access != nil {
		if *b.Access != api.AssistantAccessRead && *b.Access != api.AssistantAccessPropose {
			return nil, badRequest("Rechte: read oder propose")
		}
		cfg.Access = string(*b.Access)
		changed = append(changed, "access")
	}
	if b.MaxAutonomy != nil {
		if m := string(*b.MaxAutonomy); m != autonomyAsk && m != autonomyAuto {
			return nil, badRequest("Höchste Stufe: ask oder auto")
		}
		cfg.MaxAutonomy = string(*b.MaxAutonomy)
		changed = append(changed, "maxAutonomy")
	}
	if b.EnvironmentIds != nil {
		ids := []string{}
		for _, id := range *b.EnvironmentIds {
			if _, err := h.opts.Store.GetEnvironment(store.Unscoped(ctx), id); err != nil {
				return nil, badRequest("Unbekannter Host: " + id)
			}
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		cfg.Environments = ids
		changed = append(changed, "environments")
	}
	if b.Model != nil {
		m := strings.TrimSpace(*b.Model)
		if len(m) > 200 {
			return nil, badRequest("Modellname ist zu lang")
		}
		cfg.Model = m
		changed = append(changed, "model")
	}
	data, _ := json.Marshal(cfg)
	if b.ProviderUrl != nil || b.Model != nil {
		server := assistantConfig{ProviderURL: cfg.ProviderURL, Model: cfg.Model}
		sdata, _ := json.Marshal(server)
		if err := h.opts.Store.SetSetting(store.Unscoped(ctx), settingAssistantConfig, string(sdata)); err != nil {
			return nil, err
		}
	}
	if err := h.setTenantSetting(ctx, settingAssistantConfig, string(data)); err != nil {
		return nil, err
	}
	switch {
	case deref(b.ClearApiKey):
		if err := h.opts.Store.SetSetting(ctx, settingAssistantKey, ""); err != nil {
			return nil, err
		}
		changed = append(changed, "apiKey(cleared)")
	case strings.TrimSpace(deref(b.ApiKey)) != "":
		if h.opts.Secrets == nil {
			return nil, errSecretsMissing
		}
		sealed := h.opts.Secrets.Seal([]byte(strings.TrimSpace(*b.ApiKey)), assistantKeyAAD)
		if err := h.opts.Store.SetSetting(ctx, settingAssistantKey, base64.StdEncoding.EncodeToString(sealed)); err != nil {
			return nil, err
		}
		changed = append(changed, "apiKey")
		h.invalidateSecretCache()
	}
	h.audit(ctx, auditEntry{Action: "assistant.settings.update", ResourceType: "settings", ResourceID: "assistant",
		ResourceName: "KI-Assistent", Outcome: outcomeSuccess, Details: map[string]any{"changed": changed,
			"levels": cfg.Levels, "expiryMinutes": cfg.ExpiryMinutes, "providerUrl": cfg.ProviderURL, "model": cfg.Model,
			"access": cfg.access(), "environments": cfg.Environments, "maxAutonomy": cfg.maxAutonomy()}})
	s, err := h.toAPIAssistantSettings(ctx)
	if err != nil {
		return nil, err
	}
	return api.UpdateAssistantSettings200JSONResponse(s), nil
}

// providerClient returns the HTTP client for the model provider.
func (h *handlers) providerClient() *http.Client {
	if h.opts.AssistantHTTP != nil {
		return h.opts.AssistantHTTP
	}
	return netguard.HTTPClient(h.opts.AssistantPolicy, 3*time.Minute)
}
