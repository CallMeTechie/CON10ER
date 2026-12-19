package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/assistant"
	"github.com/callmetechie/con10er/internal/netguard"
)

// modelCacheTTL is how long a model list of a provider is reused.
const modelCacheTTL = time.Hour

type modelCacheEntry struct {
	models  []api.AssistantModel
	fetched time.Time
}

// modelCache keeps model lists per provider address and key (hashed).
type modelCache struct {
	mu sync.Mutex
	m  map[string]modelCacheEntry
}

var errNoProviderKey = errStatus(http.StatusBadRequest, "provider_key_missing",
	"Kein API-Schlüssel: Gib einen Schlüssel ein oder speichere zuerst einen.")

func (h *handlers) ListAssistantModels(ctx context.Context, req api.ListAssistantModelsRequestObject) (api.ListAssistantModelsResponseObject, error) {
	// The connection is the server's (0.6.0): only platform administrators.
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	cfg, err := h.assistantConfig(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	base := cfg.ProviderURL
	if v := strings.TrimRight(strings.TrimSpace(deref(b.ProviderUrl)), "/"); v != "" {
		base = v
	}
	if base == "" {
		base = assistant.DefaultBaseURL
	}
	if _, err := netguard.ValidateURL(base); err != nil {
		return nil, badRequest("Anbieter-URL: " + err.Error())
	}
	key := strings.TrimSpace(deref(b.ApiKey))
	if key == "" {
		if key, err = h.providerKey(ctx); err != nil {
			return nil, err
		}
	}
	if key == "" {
		return nil, errNoProviderKey
	}
	list, err := h.providerModels(ctx, base, key, deref(b.Refresh))
	if err != nil {
		return nil, err
	}
	return api.ListAssistantModels200JSONResponse(list), nil
}

// providerModels asks base with key for its models, cached for an hour per
// address and key (hashed, so a cached list is only served to whoever
// holds the same key).
func (h *handlers) providerModels(ctx context.Context, base, key string, refresh bool) (api.AssistantModelList, error) {
	sum := sha256.Sum256([]byte(base + "\x00" + key))
	ck := hex.EncodeToString(sum[:])
	c := &h.assistant.models
	now := time.Now().UTC()
	if !refresh {
		c.mu.Lock()
		e, ok := c.m[ck]
		c.mu.Unlock()
		if ok && now.Sub(e.fetched) < modelCacheTTL {
			return api.AssistantModelList{Models: e.models, FetchedAt: e.fetched, Cached: true}, nil
		}
	}
	fctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cl := &assistant.Client{BaseURL: base, APIKey: key, HTTP: h.providerClient()}
	list, err := cl.ListModels(fctx)
	if err != nil {
		return api.AssistantModelList{}, providerModelsError(err)
	}
	out := make([]api.AssistantModel, 0, len(list))
	for _, m := range list {
		out = append(out, api.AssistantModel{Id: m.ID, DisplayName: nonEmpty(m.DisplayName), CreatedAt: m.CreatedAt})
	}
	c.mu.Lock()
	if c.m == nil || len(c.m) > 50 {
		c.m = map[string]modelCacheEntry{}
	}
	c.m[ck] = modelCacheEntry{models: out, fetched: now}
	c.mu.Unlock()
	return api.AssistantModelList{Models: out, FetchedAt: now, Cached: false}, nil
}

// providerModelsError turns a failed model query into a clear message.
func providerModelsError(err error) error {
	var ae *assistant.APIError
	switch {
	case errors.As(err, &ae) && (ae.Status == http.StatusUnauthorized || ae.Status == http.StatusForbidden):
		return errStatus(http.StatusBadGateway, "provider_unauthorized",
			"Der Anbieter hat den API-Schlüssel abgelehnt (HTTP "+itoa(ae.Status)+"). Prüfe den Schlüssel.")
	case errors.As(err, &ae) && ae.Status == http.StatusNotFound:
		return errStatus(http.StatusBadGateway, "provider_no_model_list",
			"Der Anbieter bietet unter /v1/models keine Modellliste an. Trag das Modell von Hand ein.")
	case errors.As(err, &ae):
		return errStatus(http.StatusBadGateway, "provider_error", ae.Error())
	case errors.Is(err, netguard.ErrBlocked):
		return errStatus(http.StatusBadRequest, "provider_blocked",
			"Diese Adresse ist intern und nicht erlaubt (CON10ER_ASSISTANT_ALLOW_PRIVATE oder CON10ER_ASSISTANT_ALLOW_HOSTS).")
	}
	return errStatus(http.StatusBadGateway, "provider_unreachable", "Modellliste nicht abrufbar: "+err.Error())
}
