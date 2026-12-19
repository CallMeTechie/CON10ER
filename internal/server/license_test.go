package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/testutil/fakeidp"
)

// fakeLicenseServer answers JWKS and validation like ACTIV.8.
type fakeLicenseServer struct {
	priv        ed25519.PrivateKey
	mu          sync.Mutex
	invalid     bool
	features    map[string]any
	deactivated int
	// addons maps add-on keys to plugin slug and quota.
	addons map[string]fakeAddon
}

type fakeAddon struct {
	slug  string
	quota int
}

func newFakeLicenseServer(t *testing.T) (*fakeLicenseServer, *httptest.Server) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeLicenseServer{priv: priv, features: map[string]any{"max_hosts": 20, "max_tenants": 1, "sso": true, "four_eyes": true,
		"monitoring_alerts": true, "app_catalog_git": true, "wildcard_certs": true, "custom_branding": false, "tenant_ips": false,
		"priority_support": false}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v/callmetechie/keys":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{"kty": "OKP", "crv": "Ed25519", "kid": "k1",
				"alg": "EdDSA", "use": "sig", "x": base64.RawURLEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))}}})
		case "/api/v2/licenses/validate":
			var b struct {
				Key        string   `json:"license_key"`
				FP         string   `json:"hardware_fingerprint"`
				PluginKeys []string `json:"plugin_keys"`
			}
			_ = json.NewDecoder(r.Body).Decode(&b)
			if f.invalid || b.Key != "CNTR-AAAA-BBBB-CCCC-DDDD" {
				w.WriteHeader(403)
				_, _ = w.Write([]byte(`{"valid":false,"error":"license_invalid","message":"unknown"}`))
				return
			}
			now := time.Now()
			claims, _ := json.Marshal(map[string]any{"iss": "callmetechie.de", "sub": "1", "pid": "con10er", "kind": "app",
				"plan": "con10er-pro-yearly", "features": f.features, "fp": b.FP, "iat": now.Unix(),
				"exp": now.Add(7 * 24 * time.Hour).Unix(), "lat": now.Add(365 * 24 * time.Hour).Unix()})
			sign := func(claims []byte) string {
				h, _ := json.Marshal(map[string]string{"alg": "EdDSA", "kid": "k1", "typ": "JWT"})
				in := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(claims)
				return in + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, []byte(in)))
			}
			plugins := []map[string]any{}
			for _, k := range b.PluginKeys {
				a, ok := f.addons[k]
				if !ok {
					plugins = append(plugins, map[string]any{"slug": "", "source": "license", "key_masked": license.MaskKey(k), "valid": false,
						"error": "not_found"})
					continue
				}
				pc, _ := json.Marshal(map[string]any{"iss": "callmetechie.de", "sub": "license:9", "pid": a.slug, "kind": "plugin",
					"features": map[string]any{"quota": a.quota}, "fp": b.FP, "iat": now.Unix(),
					"exp": now.Add(7 * 24 * time.Hour).Unix(), "lat": now.Add(365 * 24 * time.Hour).Unix()})
				plugins = append(plugins, map[string]any{"slug": a.slug, "source": "license", "key_masked": license.MaskKey(k), "valid": true,
					"token": sign(pc)})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"valid": true, "token": sign(claims), "plugins": plugins,
				"license": map[string]any{"product": "con10er", "plan": "con10er-pro-yearly", "plan_type": "subscription",
					"max_activations": 1, "active_activations": 1}})
		case "/api/v2/licenses/deactivate":
			f.deactivated++
			_, _ = w.Write([]byte(`{"success":true}`))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func featureOf(s api.LicenseStatus, key string) api.LicenseFeature {
	for _, f := range s.Features {
		if string(f.Key) == key {
			return f
		}
	}
	return api.LicenseFeature{}
}

func TestLicenseAPIAndHostLimit(t *testing.T) {
	fake, srv := newFakeLicenseServer(t)
	e := newEnvWith(t, func(o *Options) { o.License = LicenseOptions{BaseURL: srv.URL, NoLoop: true} })
	admin := e.admin()
	viewer := e.userWithRole(admin, "vera", auth.RoleViewer)

	var st api.LicenseStatus
	if code := admin.do("GET", "/license", nil, &st); code != 200 || st.State != api.LicenseStatusStateNone ||
		st.Edition != api.LicenseEditionCommunity || featureOf(st, "max_hosts").Value != 3 || st.InstallationId == "" ||
		featureOf(st, "max_hosts").Used == nil || *featureOf(st, "max_hosts").Used != 1 {
		t.Fatalf("community: %d %+v", code, st)
	}
	if st, code := errCode(t, viewer, "GET", "/license", nil); st != 403 || code != "forbidden" {
		t.Fatalf("viewer reads licence: %d %s", st, code)
	}
	var sum api.LicenseSummary
	if code := viewer.do("GET", "/license/summary", nil, &sum); code != 200 || sum.Edition != api.LicenseEditionCommunity ||
		sum.Values["max_hosts"] != 3 || sum.Values["sso"] != 0 {
		t.Fatalf("summary: %d %+v", code, sum)
	}

	// Community: three hosts, the fourth is refused, nothing else changes.
	for _, n := range []string{"h2", "h3"} {
		if code := admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: n}, nil); code != 201 {
			t.Fatalf("create %s: %d", n, code)
		}
	}
	if st, code := errCode(t, admin, "POST", "/environments", api.CreateEnvironmentRequest{Name: "h4"}); st != 403 || code != "license_limit" {
		t.Fatalf("fourth host: %d %s", st, code)
	}
	if st, code := errCode(t, admin, "POST", "/identity-providers", api.IdentityProviderRequest{Name: "x", Kind: "oidc"}); st != 403 ||
		code != "license_required" {
		t.Fatalf("sso without licence: %d %s", st, code)
	}

	// Wrong keys are refused and not stored.
	if st, code := errCode(t, admin, "PUT", "/license/key", api.LicenseKeyRequest{Key: "CNTR-0000-0000-0000-0000"}); st != 409 ||
		code != "license_invalid" {
		t.Fatalf("invalid key: %d %s", st, code)
	}
	if st, code := errCode(t, admin, "PUT", "/license/key", api.LicenseKeyRequest{Key: "hello"}); st != 400 || code != "key_format" {
		t.Fatalf("bad format: %d %s", st, code)
	}
	if st, _ := errCode(t, viewer, "PUT", "/license/key", api.LicenseKeyRequest{Key: "CNTR-AAAA-BBBB-CCCC-DDDD"}); st != 403 {
		t.Fatalf("viewer sets key: %d", st)
	}

	// Pro: 20 hosts.
	if code := admin.do("PUT", "/license/key", api.LicenseKeyRequest{Key: "cntr-aaaa-bbbb-cccc-dddd"}, &st); code != 200 ||
		st.State != api.LicenseStatusStateValid || st.Edition != api.LicenseEditionPro || st.KeyMasked == nil ||
		*st.KeyMasked != "CNTR-AAAA-••••-••••-DDDD" || featureOf(st, "max_hosts").Value != 20 || st.ValidUntil == nil ||
		st.NextCheckAt == nil || st.LastCheckOk == nil {
		t.Fatalf("pro: %d %+v", code, st)
	}
	if code := admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "h4"}, nil); code != 201 {
		t.Fatalf("fourth host with pro: %d", code)
	}
	if code := viewer.do("GET", "/license/summary", nil, &sum); code != 200 || sum.Edition != api.LicenseEditionPro || sum.Values["sso"] != 1 {
		t.Fatalf("summary pro: %+v", sum)
	}

	// ACTIV.8 refuses the licence: Pro functions locked, hosts stay.
	fake.mu.Lock()
	fake.invalid = true
	fake.mu.Unlock()
	if code := admin.do("POST", "/license/check", nil, &st); code != 200 || st.State != api.LicenseStatusStateInvalid ||
		st.Edition != api.LicenseEditionCommunity || st.LicensedEdition != api.LicenseEditionPro {
		t.Fatalf("invalid: %d %+v", code, st)
	}
	var envs []api.Environment
	if code := admin.do("GET", "/environments", nil, &envs); code != 200 || len(envs) != 4 {
		t.Fatalf("hosts after lock: %d %d", code, len(envs))
	}
	if st, code := errCode(t, admin, "POST", "/environments", api.CreateEnvironmentRequest{Name: "h5"}); st != 403 || code != "license_limit" {
		t.Fatalf("fifth host after lock: %d %s", st, code)
	}

	// Removing releases the installation.
	if code := admin.do("DELETE", "/license/key", nil, &st); code != 200 || st.State != api.LicenseStatusStateNone || st.HasKey {
		t.Fatalf("remove: %d %+v", code, st)
	}
	fake.mu.Lock()
	n := fake.deactivated
	fake.mu.Unlock()
	if n != 1 {
		t.Fatalf("deactivated %d", n)
	}

	var page api.AuditPage
	admin.do("GET", "/audit?resourceType=license", nil, &page)
	actions := map[string]int{}
	for _, it := range page.Items {
		actions[it.Action]++
	}
	if actions["license.activate"] != 3 || actions["license.check"] != 1 || actions["license.remove"] != 1 {
		t.Fatalf("audit: %v", actions)
	}
}

// switchLimits lets a test change the edition while the server runs.
type switchLimits struct{ pro atomic.Bool }

func (s *switchLimits) cur() license.LicenseLimits {
	if s.pro.Load() {
		return license.Unrestricted()
	}
	return license.Community()
}
func (s *switchLimits) Limit(k string) int { return s.cur().Limit(k) }
func (s *switchLimits) Has(k string) bool  { return s.cur().Has(k) }

func TestLicenseLocksSSO(t *testing.T) {
	sw := &switchLimits{}
	sw.pro.Store(true)
	e := newIDPEnv(t, func(o *Options) { o.License = LicenseOptions{Limits: sw, NoLoop: true} })
	admin := e.admin()
	p := e.createOIDC(t, admin, "keycloak", true)

	sw.pro.Store(false)
	var list []api.IdentityProvider
	if code := admin.do("GET", "/identity-providers", nil, &list); code != 200 || len(list) != 1 || list[0].LicenseLocked == nil ||
		!*list[0].LicenseLocked {
		t.Fatalf("locked provider not shown: %d %+v", code, list)
	}
	body := api.IdentityProviderRequest{Name: "keycloak2", Kind: api.IdentityProviderKindOidc,
		Oidc: &api.OidcConfig{Issuer: e.idpSrv.URL, ClientId: "con10er"}}
	if st, code := errCode(t, admin, "PUT", "/identity-providers/"+p.Id, body); st != 403 || code != "license_required" {
		t.Fatalf("update locked: %d %s", st, code)
	}
	if st, code := errCode(t, admin, "POST", "/identity-providers/"+p.Id+"/test", nil); st != 403 || code != "license_required" {
		t.Fatalf("test locked: %d %s", st, code)
	}
	// Viewers cannot sign in through a locked provider.
	e.idp.SetUser(fakeidp.User{Subject: "sub-1", Claims: map[string]any{"preferred_username": "alice"}})
	if to := e.browserFlow(t, e.client(), p.Id, ""); errorOf(to) != "license_required" {
		t.Fatalf("sign-in through locked provider: %v", to)
	}
	// With the licence back, the same sign-in works and nothing was lost.
	sw.pro.Store(true)
	if to := e.browserFlow(t, e.client(), p.Id, ""); to.String() != "/" {
		t.Fatalf("sign-in with licence: %v", to)
	}
	var again []api.IdentityProvider
	if code := admin.do("GET", "/identity-providers", nil, &again); code != 200 || len(again) != 1 || again[0].LicenseLocked != nil {
		t.Fatalf("after relicensing: %+v", again)
	}
}
