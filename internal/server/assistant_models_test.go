package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/netguard"
)

func TestAssistantModels(t *testing.T) {
	var hits atomic.Int32
	prov := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("x-api-key") != "sk-good" {
			w.WriteHeader(401)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
			return
		}
		if r.URL.Query().Get("after_id") == "" {
			_, _ = io.WriteString(w, `{"data":[{"id":"model-a","display_name":"Model A","created_at":"2025-01-01T00:00:00Z"}],"has_more":true,"last_id":"model-a"}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"model-b","display_name":"Model B","created_at":"2026-01-01T00:00:00Z"}],"has_more":false,"last_id":"model-b"}`)
	}))
	defer prov.Close()
	e := newEnvWith(t, func(o *Options) { o.AssistantPolicy = netguard.Policy{AllowPrivate: true} })
	admin := e.admin()
	op := e.userWithRole(admin, "op", auth.RoleOperator)
	if code := op.do("POST", "/assistant/models", api.AssistantModelsRequest{}, nil); code != 403 {
		t.Fatalf("operator: %d", code)
	}
	var er api.Error
	if code := admin.do("POST", "/assistant/models", api.AssistantModelsRequest{ProviderUrl: &prov.URL}, &er); code != 400 || er.Code != "provider_key_missing" {
		t.Fatalf("no key: %d %+v", code, er)
	}
	bad := "sk-bad"
	if code := admin.do("POST", "/assistant/models", api.AssistantModelsRequest{ProviderUrl: &prov.URL, ApiKey: &bad}, &er); code != 502 ||
		er.Code != "provider_unauthorized" {
		t.Fatalf("401: %d %+v", code, er)
	}
	// With a new key (not stored), then with the stored key.
	good := "sk-good"
	var list api.AssistantModelList
	if code := admin.do("POST", "/assistant/models", api.AssistantModelsRequest{ProviderUrl: &prov.URL, ApiKey: &good}, &list); code != 200 ||
		len(list.Models) != 2 || list.Models[0].Id != "model-b" || list.Cached {
		t.Fatalf("list: %d %+v", code, list)
	}
	var set api.AssistantSettings
	admin.do("GET", "/assistant/settings", nil, &set)
	if set.ApiKeySet {
		t.Fatal("listing models stored the key")
	}
	admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{ApiKey: &good, ProviderUrl: &prov.URL}, nil)
	n := hits.Load()
	if code := admin.do("POST", "/assistant/models", api.AssistantModelsRequest{}, &list); code != 200 || !list.Cached || hits.Load() != n {
		t.Fatalf("cached with stored key: %d %+v", code, list)
	}
	if code := admin.do("POST", "/assistant/models", api.AssistantModelsRequest{Refresh: ptr(true)}, &list); code != 200 || list.Cached || hits.Load() == n {
		t.Fatalf("refresh: %d %+v", code, list)
	}
}

// TestAssistantModelsBlocked: internal endpoints only with the setting.
func TestAssistantModelsBlocked(t *testing.T) {
	prov := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("internal provider was contacted")
	}))
	defer prov.Close()
	e := newEnv(t)
	admin := e.admin()
	key := "sk-x"
	var er api.Error
	if code := admin.do("POST", "/assistant/models", api.AssistantModelsRequest{ProviderUrl: &prov.URL, ApiKey: &key}, &er); code != 400 ||
		er.Code != "provider_blocked" {
		t.Fatalf("blocked: %d %+v", code, er)
	}
}
