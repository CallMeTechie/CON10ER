package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/assistant"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/store"
)

// Sharing the operator's provider key with tenants (0.8.0, Einstellungen ›
// Server › KI-Assistent): per tenant whether it may use the operator's key
// ("Betreiber-Schlüssel nutzen") and a monthly limit in euros. A tenant's
// own key always wins (resolveProvider). The cost is an estimate: the
// tokens the provider reports for each request times the operator's prices
// per 1000 input and output tokens, as set when the request ran. At the
// limit the assistant pauses for the tenant until the end of the month;
// the operator is told at 80 % and 100 %. Tenants never learn who pays.

const (
	// settingAssistantSharing holds the operator's prices and the defaults
	// for new tenants (server setting, JSON sharingConfig).
	settingAssistantSharing = "assistant.sharing"
	// settingAssistantShareLimit is a tenant's monthly limit for the
	// operator's key in micro-euros (tenant setting; missing or 0 = none).
	settingAssistantShareLimit = "assistant.share_limit"
	// eventAssistantShareLimit tells the operator that a tenant used 80 % or
	// 100 % of its monthly limit.
	eventAssistantShareLimit = "assistant.share.limit"
)

// Default prices in micro-euros per 1000 tokens (placeholders until the
// operator enters the prices of the provider).
const (
	defaultPriceInMicros  = 3000
	defaultPriceOutMicros = 15000
)

type sharingConfig struct {
	DefaultShare       *bool `json:"defaultShare,omitempty"`
	DefaultLimitMicros int64 `json:"defaultLimitMicros"`
	PriceInMicros      int64 `json:"priceInMicros"`
	PriceOutMicros     int64 `json:"priceOutMicros"`
}

func (c sharingConfig) defaultShare() bool { return c.DefaultShare == nil || *c.DefaultShare }

func (h *handlers) sharingConfig(ctx context.Context) sharingConfig {
	c := sharingConfig{PriceInMicros: defaultPriceInMicros, PriceOutMicros: defaultPriceOutMicros}
	if h.opts.Store == nil {
		return c
	}
	if v, ok, err := h.opts.Store.LookupSetting(store.Unscoped(ctx), settingAssistantSharing); err == nil && ok {
		_ = json.Unmarshal([]byte(v), &c)
	}
	return c
}

// usageMonth is the accounting month of t (UTC).
func usageMonth(t time.Time) string { return t.UTC().Format("2006-01") }

// monthEnd is the start of the month after t (UTC): when a pause ends.
func monthEnd(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, time.UTC)
}

// costMicros estimates the cost of one request.
func (c sharingConfig) costMicros(in, out int) int64 {
	return (int64(in)*c.PriceInMicros + int64(out)*c.PriceOutMicros) / 1000
}

// tenantShare returns whether tenant may use the operator's key and its
// monthly limit (0 = none). The operator's own tenant always may, without
// a limit.
func (h *handlers) tenantShare(ctx context.Context, tenant string) (bool, int64) {
	if tenant == store.DefaultTenantID {
		return true, 0
	}
	uctx := store.Unscoped(ctx)
	shared := true
	if v, ok, err := h.opts.Store.LookupTenantSetting(uctx, tenant, settingAssistantShareOperator); err == nil && ok {
		shared, _ = strconv.ParseBool(v)
	}
	var limit int64
	if v, ok, err := h.opts.Store.LookupTenantSetting(uctx, tenant, settingAssistantShareLimit); err == nil && ok {
		limit, _ = strconv.ParseInt(v, 10, 64)
	}
	return shared, max(limit, 0)
}

// applyShareDefaults gives a new tenant the operator's defaults.
func (h *handlers) applyShareDefaults(ctx context.Context, tenant string) {
	c := h.sharingConfig(ctx)
	uctx := store.Unscoped(ctx)
	if err := h.opts.Store.SetTenantSetting(uctx, tenant, settingAssistantShareOperator, strconv.FormatBool(c.defaultShare())); err != nil {
		h.log.WarnContext(ctx, "assistant sharing defaults", "tenant", tenant, "error", err)
	}
	if err := h.opts.Store.SetTenantSetting(uctx, tenant, settingAssistantShareLimit, strconv.FormatInt(c.DefaultLimitMicros, 10)); err != nil {
		h.log.WarnContext(ctx, "assistant sharing defaults", "tenant", tenant, "error", err)
	}
}

// sharePaused reports whether tenant used up its monthly limit of the
// operator's key.
func (h *handlers) sharePaused(ctx context.Context, tenant string, now time.Time) bool {
	_, limit := h.tenantShare(ctx, tenant)
	if limit <= 0 {
		return false
	}
	u, err := h.opts.Store.GetProviderUsage(store.Unscoped(ctx), tenant, usageMonth(now), store.UsageSourceOperator)
	return err == nil && u.CostMicros >= limit
}

var errAssistantPaused = errStatus(http.StatusConflict, "assistant_paused",
	"Der Assistent pausiert bis zum Monatsende und steht ab dem 1. wieder zur Verfügung.")

// meteredBackend counts the tokens of every request of a tenant's chat.
type meteredBackend struct {
	h      *handlers
	inner  modelBackend
	tenant string
	source string
}

func (b *meteredBackend) Create(ctx context.Context, system string, msgs []assistant.Message, tools []assistant.Tool) (assistant.Response, error) {
	if b.source == store.UsageSourceOperator && b.h.sharePaused(ctx, b.tenant, time.Now()) {
		return assistant.Response{}, errAssistantPaused
	}
	r, err := b.inner.Create(ctx, system, msgs, tools)
	if err == nil {
		b.h.recordProviderUsage(ctx, b.tenant, b.source, r.Usage)
	}
	return r, err
}

// recordProviderUsage adds one request to the tenant's month and tells the
// operator when the tenant reaches 80 % or 100 % of its limit.
func (h *handlers) recordProviderUsage(ctx context.Context, tenant, source string, u assistant.Usage) {
	now := time.Now().UTC()
	cfg := h.sharingConfig(ctx)
	uctx := store.Unscoped(context.WithoutCancel(ctx))
	total, err := h.opts.Store.AddProviderUsage(uctx, tenant, usageMonth(now), source, int64(u.InputTokens), int64(u.OutputTokens),
		cfg.costMicros(u.InputTokens, u.OutputTokens), now)
	if err != nil {
		h.log.WarnContext(ctx, "recording assistant usage failed", "tenant", tenant, "error", err)
		return
	}
	if source != store.UsageSourceOperator {
		return
	}
	_, limit := h.tenantShare(ctx, tenant)
	if limit <= 0 {
		return
	}
	level := 0
	switch {
	case total.CostMicros >= limit:
		level = 100
	case total.CostMicros*10 >= limit*8:
		level = 80
	}
	if level == 0 || total.Notified >= level {
		return
	}
	if ok, err := h.opts.Store.MarkProviderUsageNotified(uctx, tenant, total.Month, source, level); err != nil || !ok {
		return
	}
	name := tenant
	if t, err := h.opts.Store.GetTenant(uctx, tenant); err == nil {
		name = t.Name
	}
	title := "KI-Assistent: " + name + " hat 80 % des Monatslimits erreicht"
	body := "Verbrauch " + euros(total.CostMicros) + " von " + euros(limit) + " in diesem Monat."
	sev := sevWarning
	if level == 100 {
		title = "KI-Assistent: " + name + " hat das Monatslimit erreicht"
		body += " Der Assistent pausiert für den Mandanten bis zum Monatsende."
		sev = sevError
	}
	h.notify(store.WithTenant(uctx, store.DefaultTenantID), "", message{event: eventAssistantShareLimit, severity: sev, title: title,
		body: body, link: "/settings/server/ai"})
	actx := withActor(uctx, actor{Type: "system", Name: "system"})
	h.audit(actx, auditEntry{Action: "assistant.share.limit", ResourceType: "tenant", ResourceID: tenant, ResourceName: name,
		Outcome: outcomeSuccess, Details: map[string]any{"level": level, "usedMicros": total.CostMicros, "limitMicros": limit,
			"month": total.Month}})
}

// euros formats micro-euros as "12,80 €".
func euros(micros int64) string {
	cents := (micros + 5000) / 10000
	s := strconv.FormatInt(cents/100, 10) + "," + leftPad(strconv.FormatInt(cents%100, 10))
	return s + " €"
}

func leftPad(s string) string {
	if len(s) < 2 {
		return "0" + s
	}
	return s
}

// toEuros and fromEuros convert between micro-euros and the API's euros.
func toEuros(micros int64) float64 { return math.Round(float64(micros)/10000) / 100 }

func fromEuros(e float64) int64 {
	if e <= 0 || math.IsNaN(e) || math.IsInf(e, 0) {
		return 0
	}
	return int64(math.Round(e * 1_000_000))
}

// ---- API: Einstellungen › Server › KI-Assistent ----

func (h *handlers) requireSharing(ctx context.Context) (*principal, error) {
	p, err := requirePlatform(ctx)
	if err != nil {
		return nil, err
	}
	if !p.Grants.Has(auth.PermSettingsManage) {
		return nil, errForbidden
	}
	return p, nil
}

func (h *handlers) toAPISharing(ctx context.Context) (api.AssistantSharing, error) {
	uctx := store.Unscoped(ctx)
	now := time.Now().UTC()
	month := usageMonth(now)
	cfg := h.sharingConfig(ctx)
	ac, err := h.assistantConfig(ctx)
	if err != nil {
		return api.AssistantSharing{}, err
	}
	key, err := h.providerKey(uctx)
	if err != nil {
		h.log.WarnContext(ctx, "operator key", "error", err)
	}
	out := api.AssistantSharing{Month: month, DaysLeft: int(monthEnd(now).Sub(now).Hours()/24) + 1,
		Provider: api.AssistantSharingProvider{ProviderUrl: ac.ProviderURL, Model: ac.Model, ApiKeySet: key != ""},
		Prices:   api.AssistantPrices{InputPer1k: toEurosFine(cfg.PriceInMicros), OutputPer1k: toEurosFine(cfg.PriceOutMicros)},
		Defaults: api.AssistantShareDefaults{Share: cfg.defaultShare(), Limit: toEuros(cfg.DefaultLimitMicros)},
		Tenants:  []api.AssistantSharingTenant{}}
	if key != "" {
		out.Provider.ApiKeyHint = ptr(keyHint(key))
	}
	usage, err := h.opts.Store.ListProviderUsage(uctx, month)
	if err != nil {
		return api.AssistantSharing{}, err
	}
	used := map[string]int64{}
	var total int64
	for _, u := range usage {
		if u.Source == store.UsageSourceOperator {
			used[u.TenantID] += u.CostMicros
			total += u.CostMicros
		}
	}
	out.TotalCost = toEuros(total)
	tenants, err := h.opts.Store.ListTenants(uctx)
	if err != nil {
		return api.AssistantSharing{}, err
	}
	for _, t := range tenants {
		shared, limit := h.tenantShare(ctx, t.ID)
		own, _, _ := h.opts.Store.LookupTenantSetting(uctx, t.ID, settingAssistantTenantKey)
		row := api.AssistantSharingTenant{Id: t.ID, Name: t.Name, Operator: t.ID == store.DefaultTenantID, Provider: t.Provider,
			Sub: t.ParentID != "", OwnKey: own != "", Share: shared, Limit: toEuros(limit), Used: toEuros(used[t.ID]),
			Paused: shared && own == "" && limit > 0 && used[t.ID] >= limit}
		out.Tenants = append(out.Tenants, row)
	}
	return out, nil
}

// toEurosFine keeps the precision of a price per 1000 tokens (6 decimals).
func toEurosFine(micros int64) float64 { return float64(micros) / 1_000_000 }

// keyHint is the end of an API key ("…3f9a").
func keyHint(key string) string {
	r := []rune(strings.TrimSpace(key))
	if len(r) < 8 {
		return "…"
	}
	return "…" + string(r[len(r)-4:])
}

func (h *handlers) GetAssistantSharing(ctx context.Context, _ api.GetAssistantSharingRequestObject) (api.GetAssistantSharingResponseObject, error) {
	if _, err := h.requireSharing(ctx); err != nil {
		return nil, err
	}
	out, err := h.toAPISharing(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetAssistantSharing200JSONResponse(out), nil
}

func (h *handlers) UpdateAssistantSharing(ctx context.Context, req api.UpdateAssistantSharingRequestObject) (api.UpdateAssistantSharingResponseObject, error) {
	if _, err := h.requireSharing(ctx); err != nil {
		return nil, err
	}
	b := req.Body
	uctx := store.Unscoped(ctx)
	h.assistant.mu.Lock()
	defer h.assistant.mu.Unlock()
	cfg := h.sharingConfig(ctx)
	details := map[string]any{}
	if b.Prices != nil {
		if b.Prices.InputPer1k < 0 || b.Prices.OutputPer1k < 0 || b.Prices.InputPer1k > 1000 || b.Prices.OutputPer1k > 1000 {
			return nil, badRequest("Preise: 0 bis 1000 € je 1000 Tokens")
		}
		cfg.PriceInMicros, cfg.PriceOutMicros = fromEuros(b.Prices.InputPer1k), fromEuros(b.Prices.OutputPer1k)
		details["prices"] = map[string]any{"inputPer1k": b.Prices.InputPer1k, "outputPer1k": b.Prices.OutputPer1k}
	}
	if b.Defaults != nil {
		if b.Defaults.Limit < 0 || b.Defaults.Limit > 1_000_000 {
			return nil, badRequest("Monatslimit: 0 bis 1.000.000 €")
		}
		cfg.DefaultShare, cfg.DefaultLimitMicros = ptr(b.Defaults.Share), fromEuros(b.Defaults.Limit)
		details["defaults"] = map[string]any{"share": b.Defaults.Share, "limit": b.Defaults.Limit}
	}
	if b.Prices != nil || b.Defaults != nil {
		data, _ := json.Marshal(cfg)
		if err := h.opts.Store.SetSetting(uctx, settingAssistantSharing, string(data)); err != nil {
			return nil, err
		}
	}
	if b.Tenants != nil {
		changed := []map[string]any{}
		for _, t := range *b.Tenants {
			tn, err := h.opts.Store.GetTenant(uctx, t.Id)
			if err != nil {
				return nil, badRequest("Unbekannter Mandant: " + t.Id)
			}
			if t.Id == store.DefaultTenantID {
				continue // the operator's own tenant always uses the key
			}
			if t.Limit < 0 || t.Limit > 1_000_000 {
				return nil, badRequest("Monatslimit: 0 bis 1.000.000 €")
			}
			if err := h.opts.Store.SetTenantSetting(uctx, t.Id, settingAssistantShareOperator, strconv.FormatBool(t.Share)); err != nil {
				return nil, err
			}
			if err := h.opts.Store.SetTenantSetting(uctx, t.Id, settingAssistantShareLimit, strconv.FormatInt(fromEuros(t.Limit), 10)); err != nil {
				return nil, err
			}
			changed = append(changed, map[string]any{"tenant": tn.Name, "share": t.Share, "limit": t.Limit})
		}
		details["tenants"] = changed
	}
	h.audit(ctx, auditEntry{Action: "assistant.sharing.update", ResourceType: "settings", ResourceID: "assistant.sharing",
		ResourceName: "KI-Assistent · Für Mandanten freigeben", Outcome: outcomeSuccess, Details: details})
	out, err := h.toAPISharing(ctx)
	if err != nil {
		return nil, err
	}
	return api.UpdateAssistantSharing200JSONResponse(out), nil
}

// ---- API: Einstellungen › Mandant › KI-Assistent (own provider) ----

type tenantProviderConn struct {
	ProviderURL string `json:"providerUrl"`
	Model       string `json:"model"`
}

func (h *handlers) toAPITenantProvider(ctx context.Context) (api.AssistantTenantProvider, error) {
	conn, err := h.resolveProvider(ctx)
	if err != nil {
		h.log.WarnContext(ctx, "resolve assistant provider", "error", err)
	}
	out := api.AssistantTenantProvider{Configured: conn.configured(), Paused: conn.Paused}
	if conn.Paused {
		out.PausedUntil = ptr(monthEnd(time.Now()))
	}
	key, _, err := h.tenantSetting(ctx, settingAssistantTenantKey)
	if err != nil {
		return out, err
	}
	out.Own = api.AssistantOwnProvider{ApiKeySet: key != ""}
	if raw, ok, _ := h.tenantSetting(ctx, settingAssistantTenantConn); ok {
		var t tenantProviderConn
		if json.Unmarshal([]byte(raw), &t) == nil {
			out.Own.ProviderUrl, out.Own.Model = t.ProviderURL, t.Model
		}
	}
	return out, nil
}

func (h *handlers) GetAssistantTenantProvider(ctx context.Context, _ api.GetAssistantTenantProviderRequestObject) (api.GetAssistantTenantProviderResponseObject, error) {
	if _, err := require(ctx, auth.PermAssistantManage); err != nil {
		return nil, err
	}
	out, err := h.toAPITenantProvider(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetAssistantTenantProvider200JSONResponse(out), nil
}

func (h *handlers) UpdateAssistantTenantProvider(ctx context.Context, req api.UpdateAssistantTenantProviderRequestObject) (api.UpdateAssistantTenantProviderResponseObject, error) {
	if _, err := require(ctx, auth.PermAssistantManage); err != nil {
		return nil, err
	}
	b := req.Body
	h.assistant.mu.Lock()
	defer h.assistant.mu.Unlock()
	var t tenantProviderConn
	if raw, ok, _ := h.tenantSetting(ctx, settingAssistantTenantConn); ok {
		_ = json.Unmarshal([]byte(raw), &t)
	}
	changed := []string{}
	if b.ProviderUrl != nil {
		u := strings.TrimRight(strings.TrimSpace(*b.ProviderUrl), "/")
		if u != "" {
			if _, err := netguard.ValidateURL(u); err != nil {
				return nil, badRequest("Basis-URL: " + err.Error())
			}
		}
		t.ProviderURL = u
		changed = append(changed, "providerUrl")
	}
	if b.Model != nil {
		m := strings.TrimSpace(*b.Model)
		if len(m) > 200 {
			return nil, badRequest("Modellname ist zu lang")
		}
		t.Model = m
		changed = append(changed, "model")
	}
	if b.ProviderUrl != nil || b.Model != nil {
		data, _ := json.Marshal(t)
		if err := h.setTenantSetting(ctx, settingAssistantTenantConn, string(data)); err != nil {
			return nil, err
		}
	}
	switch {
	case deref(b.ClearApiKey):
		if err := h.setTenantSetting(ctx, settingAssistantTenantKey, ""); err != nil {
			return nil, err
		}
		changed = append(changed, "apiKey(cleared)")
	case strings.TrimSpace(deref(b.ApiKey)) != "":
		if h.opts.Secrets == nil {
			return nil, errSecretsMissing
		}
		sealed := h.opts.Secrets.Seal([]byte(strings.TrimSpace(*b.ApiKey)), tenantKeyAAD(settingsTenant(ctx)))
		if err := h.setTenantSetting(ctx, settingAssistantTenantKey, base64.StdEncoding.EncodeToString(sealed)); err != nil {
			return nil, err
		}
		changed = append(changed, "apiKey")
		h.invalidateSecretCache()
	}
	h.audit(ctx, auditEntry{Action: "assistant.provider.update", ResourceType: "settings", ResourceID: "assistant.provider",
		ResourceName: "KI-Assistent · Eigener Modellanbieter", Outcome: outcomeSuccess,
		Details: map[string]any{"changed": changed, "providerUrl": t.ProviderURL, "model": t.Model}})
	out, err := h.toAPITenantProvider(ctx)
	if err != nil {
		return nil, err
	}
	return api.UpdateAssistantTenantProvider200JSONResponse(out), nil
}

// tenantProviderTarget is the address and key a tenant's own provider is
// asked with: the values from the form, else the tenant's stored ones. The
// operator's connection and key are never used here, so nothing of it
// reaches a tenant.
func (h *handlers) tenantProviderTarget(ctx context.Context, formURL, formKey *string) (base, key string, err error) {
	var t tenantProviderConn
	if raw, ok, _ := h.tenantSetting(ctx, settingAssistantTenantConn); ok {
		_ = json.Unmarshal([]byte(raw), &t)
	}
	base = t.ProviderURL
	if v := strings.TrimRight(strings.TrimSpace(deref(formURL)), "/"); v != "" {
		base = v
	}
	if base == "" {
		base = assistant.DefaultBaseURL
	}
	if _, err := netguard.ValidateURL(base); err != nil {
		return "", "", badRequest("Basis-URL: " + err.Error())
	}
	key = strings.TrimSpace(deref(formKey))
	if key == "" {
		v, ok, err := h.tenantSetting(ctx, settingAssistantTenantKey)
		if err != nil {
			return "", "", err
		}
		if ok && v != "" {
			if key, err = h.openSealed(v, tenantKeyAAD(settingsTenant(ctx))); err != nil {
				return "", "", err
			}
		}
	}
	if key == "" {
		return "", "", errNoProviderKey
	}
	return base, key, nil
}

// TestAssistantTenantProvider asks the tenant's own provider (or the one in
// the form) for its models.
func (h *handlers) TestAssistantTenantProvider(ctx context.Context, req api.TestAssistantTenantProviderRequestObject) (api.TestAssistantTenantProviderResponseObject, error) {
	if _, err := require(ctx, auth.PermAssistantManage); err != nil {
		return nil, err
	}
	var formURL, formKey *string
	if req.Body != nil {
		formURL, formKey = req.Body.ProviderUrl, req.Body.ApiKey
	}
	base, key, err := h.tenantProviderTarget(ctx, formURL, formKey)
	if err != nil {
		return nil, err
	}
	fctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cl := &assistant.Client{BaseURL: base, APIKey: key, HTTP: h.providerClient()}
	list, err := cl.ListModels(fctx)
	if err != nil {
		return nil, providerModelsError(err)
	}
	return api.TestAssistantTenantProvider200JSONResponse{Ok: true, Models: len(list), CheckedAt: time.Now().UTC()}, nil
}

// ListAssistantTenantModels fills the model dropdown of the tenant's own
// provider (Einstellungen › Mandant › KI-Assistent › Verbindung).
func (h *handlers) ListAssistantTenantModels(ctx context.Context, req api.ListAssistantTenantModelsRequestObject) (api.ListAssistantTenantModelsResponseObject, error) {
	if _, err := require(ctx, auth.PermAssistantManage); err != nil {
		return nil, err
	}
	var formURL, formKey *string
	refresh := false
	if req.Body != nil {
		formURL, formKey, refresh = req.Body.ProviderUrl, req.Body.ApiKey, deref(req.Body.Refresh)
	}
	base, key, err := h.tenantProviderTarget(ctx, formURL, formKey)
	if err != nil {
		return nil, err
	}
	list, err := h.providerModels(ctx, base, key, refresh)
	if err != nil {
		return nil, err
	}
	return api.ListAssistantTenantModels200JSONResponse(list), nil
}
