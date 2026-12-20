package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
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

// TestAssistantTenantModels: the model dropdown of a tenant's own provider
// lists with the key from the form or the tenant's stored key, never with
// the operator's connection, and only for the tenant's assistant admins.
func TestAssistantTenantModels(t *testing.T) {
	var keys []string
	var mu sync.Mutex
	prov := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		keys = append(keys, r.Header.Get("x-api-key"))
		mu.Unlock()
		if r.Header.Get("x-api-key") != "sk-tenant" {
			w.WriteHeader(401)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"assist-standard","display_name":"Standard"},{"id":"assist-fast"}],"has_more":false}`)
	}))
	defer prov.Close()
	f := newTenantFixtureWith(t, func(o *Options) { o.AssistantPolicy = netguard.Policy{AllowPrivate: true} })
	opKey, model := "sk-operator-9876", "assist-standard"
	if code := f.admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{ApiKey: &opKey, ProviderUrl: &prov.URL, Model: &model}, nil); code != 200 {
		t.Fatalf("operator provider: %d", code)
	}
	if code := f.admin.do("PUT", "/assistant/sharing", api.AssistantSharingUpdate{Tenants: &[]struct {
		Id    string  `json:"id"` //nolint:revive // generated name
		Limit float64 `json:"limit"`
		Share bool    `json:"share"`
	}{{Id: f.a.Id, Share: true}}}, nil); code != 200 {
		t.Fatal("share with tenant A")
	}

	// A member without assistant:manage may not ask.
	var u api.User
	if code := f.admin.do("POST", "/tenants/"+f.a.Id+"/users", api.CreateUserRequest{Username: ptr("olaf"), Password: ptr("user password 12"),
		Role: auth.RoleOperator}, &u); code != 201 {
		t.Fatalf("create operator: %d", code)
	}
	op := f.e.client()
	if code := op.do("POST", "/auth/login", api.LoginRequest{Username: ptr("olaf"), Password: "user password 12"}, nil); code != 200 {
		t.Fatalf("login: %d", code)
	}
	if code := op.do("POST", "/assistant/provider/models", api.AssistantModelsRequest{}, nil); code != 403 {
		t.Fatalf("operator of the tenant: %d", code)
	}

	// Without an own key nothing of the operator's connection is used.
	var er api.Error
	if code := f.adminA.do("POST", "/assistant/provider/models", api.AssistantModelsRequest{ProviderUrl: &prov.URL}, &er); code != 400 ||
		er.Code != "provider_key_missing" {
		t.Fatalf("no own key: %d %+v", code, er)
	}
	// With the key from the form (not stored) …
	good := "sk-tenant"
	var list api.AssistantModelList
	if code := f.adminA.do("POST", "/assistant/provider/models", api.AssistantModelsRequest{ProviderUrl: &prov.URL, ApiKey: &good}, &list); code != 200 ||
		len(list.Models) != 2 {
		t.Fatalf("form key: %d %+v", code, list)
	}
	var tp api.AssistantTenantProvider
	if f.adminA.do("GET", "/assistant/provider", nil, &tp); tp.Own.ApiKeySet {
		t.Fatal("listing models stored the key")
	}
	// … and with the stored key.
	if code := f.adminA.do("PUT", "/assistant/provider", api.AssistantOwnProviderUpdate{ApiKey: &good, ProviderUrl: &prov.URL}, nil); code != 200 {
		t.Fatalf("store own key: %d", code)
	}
	if code := f.adminA.do("POST", "/assistant/provider/models", api.AssistantModelsRequest{Refresh: ptr(true)}, &list); code != 200 ||
		len(list.Models) != 2 || list.Cached {
		t.Fatalf("stored key: %d %+v", code, list)
	}
	// Tenant B has no key of its own: the stored key of A is not its.
	if code := f.adminB.do("POST", "/assistant/provider/models", api.AssistantModelsRequest{}, &er); code != 400 || er.Code != "provider_key_missing" {
		t.Fatalf("tenant B: %d %+v", code, er)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, k := range keys {
		if k == opKey {
			t.Fatal("the operator's key was used for a tenant's model list")
		}
	}
}
