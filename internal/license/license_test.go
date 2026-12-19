package license

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testFP = "8f3a2c9e-41d7-4b0a-9c55-2e71d06b3f18"

// fakeActiv8 serves the JWKS, validate and deactivate of ACTIV.8.
type fakeActiv8 struct {
	t    *testing.T
	priv ed25519.PrivateKey
	kid  string

	mu          sync.Mutex
	now         func() time.Time
	status      int    // answer of validate (default 200)
	plan        string // plan of issued tokens
	features    map[string]any
	lat         int64
	tokenTTL    time.Duration
	jwksHits    int
	validates   int
	deactivated []string
	down        bool
	jwksDown    bool
	eol         []byte // EOL file (nil: not released)
	eolHits     int
	// Add-ons: keys ACTIV.8 knows, plugins granted by the plan, the plugin
	// keys of the last validation, a plugin token signed with another key.
	pluginKeys     map[string]fakePlugin
	planPlugins    []string
	sentPluginKeys []string
	forgePlugin    bool
}

type fakePlugin struct {
	slug  string
	quota any // nil: no quota feature
	err   string
	lat   int64
}

func (f *fakeActiv8) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

func (f *fakeActiv8) get(fn func() int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fn()
}

func (f *fakeActiv8) deact(i int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.deactivated[i]
}

func newFake(t *testing.T, now func() time.Time) (*fakeActiv8, *httptest.Server) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeActiv8{t: t, priv: priv, kid: "20261008-test", now: now, status: 200, plan: "con10er-pro-yearly",
		features: map[string]any{"max_hosts": 20.0, "max_tenants": 1.0, "sso": true, "four_eyes": true, "tenant_ips": false},
		tokenTTL: 7 * 24 * time.Hour}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeActiv8) jwks() map[string]any {
	pub := f.priv.Public().(ed25519.PublicKey)
	return map[string]any{"keys": []map[string]any{{"kty": "OKP", "crv": "Ed25519", "kid": f.kid, "use": "sig", "alg": "EdDSA",
		"x": base64.RawURLEncoding.EncodeToString(pub)}}}
}

func (f *fakeActiv8) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		hj, ok := w.(http.Hijacker)
		if ok {
			c, _, _ := hj.Hijack()
			_ = c.Close()
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/v/callmetechie/keys":
		f.jwksHits++
		if f.jwksDown {
			w.WriteHeader(503)
			return
		}
		_ = json.NewEncoder(w).Encode(f.jwks())
	case "/api/v2/licenses/validate":
		f.validates++
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		if b["product_slug"] != "con10er" || b["hardware_fingerprint"] == "" {
			w.WriteHeader(422)
			return
		}
		switch f.status {
		case 200:
		case 403:
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"valid":false,"error":"license_invalid","message":"revoked"}`))
			return
		case 429:
			w.Header().Set("Retry-After", "7200")
			w.WriteHeader(429)
			return
		default:
			w.WriteHeader(f.status)
			return
		}
		tok := f.sign(map[string]any{"fp": b["hardware_fingerprint"]})
		plugins := []map[string]any{}
		f.sentPluginKeys = nil
		for _, slug := range f.planPlugins {
			plugins = append(plugins, map[string]any{"slug": slug, "source": "plan", "valid": true,
				"token": f.signPlugin(slug, b["hardware_fingerprint"], map[string]any{"quota": -1}, 0)})
		}
		keys, _ := b["plugin_keys"].([]any)
		for _, k := range keys {
			key, _ := k.(string)
			f.sentPluginKeys = append(f.sentPluginKeys, key)
			masked := MaskKey(key)
			p, ok := f.pluginKeys[key]
			switch {
			case !ok:
				plugins = append(plugins, map[string]any{"slug": "", "source": "license", "key_masked": masked, "valid": false, "error": "not_found"})
			case p.err != "":
				plugins = append(plugins, map[string]any{"slug": p.slug, "source": "license", "key_masked": masked, "valid": false, "error": p.err})
			default:
				feats := map[string]any{}
				if p.quota != nil {
					feats["quota"] = p.quota
				}
				pt := f.signPlugin(p.slug, b["hardware_fingerprint"], feats, p.lat)
				if f.forgePlugin {
					_, other, _ := ed25519.GenerateKey(rand.Reader)
					pt = signWith(other, f.kid, "EdDSA", map[string]any{"iss": Issuer, "pid": p.slug, "kind": "plugin", "fp": testFP,
						"exp": f.now().Add(f.tokenTTL).Unix(), "features": feats})
				}
				plugins = append(plugins, map[string]any{"slug": p.slug, "source": "license", "key_masked": masked, "valid": true, "token": pt})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"valid": true, "token": tok, "plugins": plugins, "server_time": f.now().Format(time.RFC3339),
			"license": map[string]any{"product": "con10er", "plan": f.plan, "plan_type": "subscription", "features": f.features,
				"max_activations": 1, "active_activations": 1}})
	case "/v/callmetechie/eol/con10er":
		f.eolHits++
		if f.eol == nil {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"released":false}`))
			return
		}
		_, _ = w.Write(f.eol)
	case "/api/v2/licenses/deactivate":
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.deactivated = append(f.deactivated, b["license_key"])
		_, _ = w.Write([]byte(`{"success":true,"active_activations":0,"max_activations":1}`))
	default:
		w.WriteHeader(404)
	}
}

// sign issues a token; over replaces claims.
func (f *fakeActiv8) sign(over map[string]any) string {
	now := f.now()
	c := map[string]any{"iss": Issuer, "sub": "501", "pid": ProductSlug, "kind": "app", "plan": f.plan, "features": f.features,
		"fp": testFP, "iat": now.Unix(), "exp": now.Add(f.tokenTTL).Unix(), "lat": f.lat, "upd": 0, "maj": 0}
	for k, v := range over {
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
	}
	return signWith(f.priv, f.kid, "EdDSA", c)
}

// signPlugin issues the token of an add-on.
func (f *fakeActiv8) signPlugin(slug string, fp any, features map[string]any, lat int64) string {
	now := f.now()
	return signWith(f.priv, f.kid, "EdDSA", map[string]any{"iss": Issuer, "sub": "license:77", "pid": slug, "kind": "plugin",
		"features": features, "fp": fp, "iat": now.Unix(), "exp": now.Add(f.tokenTTL).Unix(), "lat": lat, "upd": 0, "maj": 1})
}

func signWith(priv ed25519.PrivateKey, kid, alg string, claims map[string]any) string {
	h, _ := json.Marshal(map[string]any{"typ": "JWT", "alg": alg, "kid": kid})
	p, _ := json.Marshal(claims)
	in := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	return in + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, []byte(in)))
}

// memStore is the settings table.
type memStore struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *memStore) LookupSetting(_ context.Context, k string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[k]
	return v, ok, nil
}

func (s *memStore) SetSetting(_ context.Context, k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = v
	return nil
}

func (s *memStore) DeleteSetting(_ context.Context, k string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, k)
	return nil
}

// xorSealer stands in for the secrets box.
type xorSealer struct{}

func (xorSealer) Seal(p []byte, aad string) []byte {
	out := []byte(aad + ":")
	for _, b := range p {
		out = append(out, b^0x5a)
	}
	return out
}

func (xorSealer) Open(s []byte, aad string) ([]byte, error) {
	if !strings.HasPrefix(string(s), aad+":") {
		return nil, errors.New("aad")
	}
	var out []byte
	for _, b := range s[len(aad)+1:] {
		out = append(out, b^0x5a)
	}
	return out, nil
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type rig struct {
	f     *fakeActiv8
	srv   *httptest.Server
	clk   *clock
	store *memStore
	m     *Manager
	evs   []Event
	cache string
}

func newRig(t *testing.T) *rig {
	clk := &clock{t: time.Date(2026, 12, 17, 6, 12, 0, 0, time.UTC)}
	f, srv := newFake(t, clk.Now)
	r := &rig{f: f, srv: srv, clk: clk, store: &memStore{m: map[string]string{}}, cache: filepath.Join(t.TempDir(), "jwks.json")}
	r.m = r.manager()
	return r
}

func (r *rig) manager() *Manager {
	return New(Config{BaseURL: r.srv.URL, Store: r.store, Sealer: xorSealer{}, Now: r.clk.Now, JWKSCachePath: r.cache,
		InstallationID: func(context.Context) (string, error) { return testFP, nil }, DeviceName: "test",
		Notify: func(_ context.Context, e Event) { r.evs = append(r.evs, e) }})
}

const testKey = "CNTR-7K2Q-ABCD-EFGH-X9PL"

func TestVerifyRejects(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	v := r.m.ver
	if _, err := v.Verify(ctx, r.f.sign(nil), testFP); err != nil {
		t.Fatalf("valid token: %v", err)
	}
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	cases := map[string]struct {
		tok string
		err error
	}{
		"unknown key":   {signWith(other, "other-kid", "EdDSA", map[string]any{"iss": Issuer}), ErrUnknownKey},
		"forged":        {signWith(other, r.f.kid, "EdDSA", map[string]any{"iss": Issuer}), ErrSignature},
		"hs256":         {signWith(r.f.priv, r.f.kid, "HS256", map[string]any{}), ErrAlgorithm},
		"none":          {signWith(r.f.priv, r.f.kid, "none", map[string]any{}), ErrAlgorithm},
		"fingerprint":   {r.f.sign(map[string]any{"fp": "someone-else-1234"}), ErrClaims},
		"product":       {r.f.sign(map[string]any{"pid": "gatecontrol"}), ErrClaims},
		"issuer":        {r.f.sign(map[string]any{"iss": "evil.example"}), ErrClaims},
		"plugin":        {r.f.sign(map[string]any{"kind": "plugin"}), ErrClaims},
		"no plan":       {r.f.sign(map[string]any{"plan": nil}), ErrClaims},
		"no features":   {r.f.sign(map[string]any{"features": nil}), ErrClaims},
		"expired":       {r.f.sign(map[string]any{"exp": r.clk.Now().Add(-time.Minute).Unix()}), ErrTokenExpired},
		"licence ended": {r.f.sign(map[string]any{"lat": r.clk.Now().Add(-time.Minute).Unix()}), ErrLicenceExpired},
		"malformed":     {"a.b", ErrMalformed},
	}
	for name, c := range cases {
		if _, err := v.Verify(ctx, c.tok, testFP); !errors.Is(err, c.err) {
			t.Errorf("%s: got %v, want %v", name, err, c.err)
		}
	}
	// Tampering with the payload breaks the signature.
	parts := strings.Split(r.f.sign(nil), ".")
	p, _ := json.Marshal(map[string]any{"iss": Issuer, "pid": ProductSlug, "kind": "app", "plan": "con10er-operator",
		"features": map[string]any{"max_hosts": -1}, "fp": testFP, "exp": r.clk.Now().Add(time.Hour).Unix()})
	if _, err := v.Verify(ctx, parts[0]+"."+base64.RawURLEncoding.EncodeToString(p)+"."+parts[2], testFP); !errors.Is(err, ErrSignature) {
		t.Errorf("tampered: %v", err)
	}
}

func TestJWKSCacheAndRefetch(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.m.ver.Verify(ctx, r.f.sign(nil), testFP); err != nil {
		t.Fatal(err)
	}
	if r.f.get(func() int { return r.f.jwksHits }) != 1 {
		t.Fatalf("hits %d", r.f.get(func() int { return r.f.jwksHits }))
	}
	// Unknown kid: at most one fetch per hour.
	for range 3 {
		_, _ = r.m.ver.Verify(ctx, signWith(r.f.priv, "rotated", "EdDSA", map[string]any{}), testFP)
	}
	if r.f.get(func() int { return r.f.jwksHits }) != 1 {
		t.Fatalf("refetched within the hour: %d", r.f.get(func() int { return r.f.jwksHits }))
	}
	r.clk.Add(61 * time.Minute)
	_, _ = r.m.ver.Verify(ctx, signWith(r.f.priv, "rotated", "EdDSA", map[string]any{}), testFP)
	if r.f.get(func() int { return r.f.jwksHits }) != 2 {
		t.Fatalf("not refetched after an hour: %d", r.f.get(func() int { return r.f.jwksHits }))
	}
	// A new verifier works offline from the disk cache.
	r.f.set(func() { r.f.down = true })
	v2 := &Verifier{JWKSURL: r.srv.URL + "/v/callmetechie/keys", Issuer: Issuer, Product: ProductSlug, CachePath: r.cache, Now: r.clk.Now}
	r.f.mu.Lock()
	tok := r.f.sign(nil)
	r.f.mu.Unlock()
	if _, err := v2.Verify(ctx, tok, testFP); err != nil {
		t.Fatalf("offline with cache: %v", err)
	}
}

func TestCommunityWithoutLicence(t *testing.T) {
	r := newRig(t)
	s := r.m.Status(context.Background())
	if s.State != StateNone || s.Edition != EditionCommunity || r.m.Limit(MaxHosts) != 3 || r.m.Has(SSO) || r.m.Limit(MaxTenants) != 1 {
		t.Fatalf("%+v", s)
	}
	if !Within(r.m, MaxHosts, 2) || Within(r.m, MaxHosts, 3) {
		t.Fatal("within")
	}
	if Within(Unrestricted(), MaxHosts, 1000) != true || Unrestricted().Has(FourEyes) != true {
		t.Fatal("unrestricted")
	}
}

func TestActivateCheckGraceAndExpiry(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.m.Activate(ctx, "nope"); err == nil {
		t.Fatal("bad format accepted")
	}
	s, err := r.m.Activate(ctx, strings.ToLower(testKey))
	if err != nil {
		t.Fatal(err)
	}
	if s.State != StateValid || s.Edition != EditionPro || s.KeyMasked != "CNTR-7K2Q-••••-••••-X9PL" || r.m.Limit(MaxHosts) != 20 ||
		!r.m.Has(SSO) || r.m.Has(TenantIPs) || r.m.Has(WildcardCerts) {
		t.Fatalf("after activation: %+v", s)
	}
	if raw := r.store.m[keyKey]; raw == "" || strings.Contains(raw, testKey) {
		t.Fatal("key not sealed")
	}
	if want := s.LastCheckOK.Add(CheckInterval); s.NextCheckAt.Sub(want).Abs() > CheckJitter+time.Second &&
		s.NextCheckAt != s.TokenExpires.Add(-time.Hour) {
		t.Fatalf("next check %v", s.NextCheckAt)
	}

	// A fresh manager (restart) reads the state from the store.
	r.m = r.manager()
	if r.m.Edition() != EditionPro {
		t.Fatal("not restored")
	}

	// ACTIV.8 is down: the token keeps the features until exp, then the
	// grace period runs 14 days from the last successful check.
	r.f.set(func() { r.f.down = true })
	r.clk.Add(25 * time.Hour)
	if !r.m.Due(ctx) {
		t.Fatal("check not due")
	}
	s, err = r.m.Check(ctx)
	var un *ErrUnavailable
	if !errors.As(err, &un) || s.State != StateValid || !r.m.Has(SSO) {
		t.Fatalf("network error locked: %v %+v", err, s)
	}
	if s.NextCheckAt.Sub(r.clk.Now()) != RetryInterval {
		t.Fatalf("retry %v", s.NextCheckAt)
	}
	r.clk.Add(6*24*time.Hour + time.Minute) // past exp (7 days)
	s = r.m.Status(ctx)
	if s.State != StateGrace || s.Reason != ReasonTokenExpired || !r.m.Has(SSO) || r.m.Limit(MaxHosts) != 20 {
		t.Fatalf("grace: %+v", s)
	}
	if want := s.LastCheckOK.Add(GracePeriod); !s.GraceUntil.Equal(want) {
		t.Fatalf("grace until %v, want %v", s.GraceUntil, want)
	}
	r.m.Notifications(ctx)
	r.m.Notifications(ctx)
	if len(r.evs) != 1 || r.evs[0].Name != EventGrace {
		t.Fatalf("events: %+v", r.evs)
	}
	r.clk.Add(7 * 24 * time.Hour) // past 14 days without a check
	s = r.m.Status(ctx)
	if s.State != StateExpired || s.Edition != EditionCommunity || s.LicensedEdition != EditionPro || r.m.Has(SSO) || r.m.Limit(MaxHosts) != 3 {
		t.Fatalf("expired: %+v", s)
	}
	r.m.Notifications(ctx)
	if len(r.evs) != 2 || r.evs[1].Name != EventExpired {
		t.Fatalf("events: %+v", r.evs)
	}

	// ACTIV.8 is back: a successful check restores everything.
	r.f.set(func() { r.f.down = false })
	if s, err = r.m.Check(ctx); err != nil || s.State != StateValid || !r.m.Has(SSO) {
		t.Fatalf("back: %v %+v", err, s)
	}
}

func TestServerErrorsNeverLock(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.m.Activate(ctx, testKey); err != nil {
		t.Fatal(err)
	}
	for _, code := range []int{429, 500, 502, 503, 422} {
		r.f.set(func() { r.f.status = code })
		s, err := r.m.Check(ctx)
		if err == nil || s.State != StateValid || !r.m.Has(SSO) {
			t.Fatalf("%d locked: %+v", code, s)
		}
		if code == 429 && s.NextCheckAt.Sub(r.clk.Now()) != 2*time.Hour {
			t.Fatalf("Retry-After ignored: %v", s.NextCheckAt.Sub(r.clk.Now()))
		}
	}
	// JWKS unreachable on a restart: the disk cache verifies the token.
	r.f.set(func() { r.f.down = true })
	r.m = r.manager()
	if !r.m.Has(SSO) {
		t.Fatalf("restart offline: %+v", r.m.Status(ctx))
	}
}

func TestInvalidLocksAtOnce(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.m.Activate(ctx, testKey); err != nil {
		t.Fatal(err)
	}
	r.f.set(func() { r.f.status = 403 })
	s, err := r.m.Check(ctx)
	var inv *ErrInvalid
	if !errors.As(err, &inv) || s.State != StateInvalid || r.m.Has(SSO) || r.m.Limit(MaxHosts) != 3 || s.Message != "revoked" {
		t.Fatalf("invalid: %v %+v", err, s)
	}
	r.m.Notifications(ctx)
	if len(r.evs) != 1 || r.evs[0].Name != EventInvalid {
		t.Fatalf("events %+v", r.evs)
	}
	// Activation of an invalid key is refused and stores nothing new.
	r2 := newRig(t)
	r2.f.set(func() { r2.f.status = 403 })
	if _, err := r2.m.Activate(ctx, testKey); err == nil {
		t.Fatal("invalid key accepted")
	}
	if _, ok := r2.store.m[keyKey]; ok {
		t.Fatal("invalid key stored")
	}
	r2.f.set(func() { r2.f.down = true })
	var ae *ActivationError
	if _, err := r2.m.Activate(ctx, testKey); !errors.As(err, &ae) || ae.Code != "unavailable" {
		t.Fatalf("offline activation: %v", err)
	}
}

func TestLicenceEndGraceAndExpiryNotice(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.f.set(func() { r.f.lat = r.clk.Now().Add(10 * 24 * time.Hour).Unix() })
	r.f.set(func() { r.f.tokenTTL = 30 * 24 * time.Hour })
	if _, err := r.m.Activate(ctx, testKey); err != nil {
		t.Fatal(err)
	}
	r.m.Notifications(ctx)
	if len(r.evs) != 1 || r.evs[0].Name != EventExpiring || r.evs[0].Severity != "info" {
		t.Fatalf("expiring: %+v", r.evs)
	}
	r.clk.Add(8 * 24 * time.Hour)
	r.m.Notifications(ctx)
	if len(r.evs) != 2 || r.evs[1].Severity != "warning" {
		t.Fatalf("expiring soon: %+v", r.evs)
	}
	r.f.set(func() { r.f.down = true })
	r.clk.Add(3 * 24 * time.Hour) // licence ended a day ago, no check possible
	s := r.m.Status(ctx)
	if s.State != StateGrace || s.Reason != ReasonLicenceExpired || !r.m.Has(SSO) {
		t.Fatalf("grace after end: %+v", s)
	}
}

func TestRemoveDeactivates(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.m.Activate(ctx, testKey); err != nil {
		t.Fatal(err)
	}
	// Replacing the key releases the old one.
	if _, err := r.m.Activate(ctx, "CNTR-NEW1-NEW2-NEW3-NEW4"); err != nil {
		t.Fatal(err)
	}
	if r.f.get(func() int { return len(r.f.deactivated) }) != 1 || r.f.deact(0) != testKey {
		t.Fatalf("old key not released: %v", r.f.deactivated)
	}
	warn, err := r.m.Remove(ctx)
	if err != nil || warn != "" {
		t.Fatal(err, warn)
	}
	if r.f.get(func() int { return len(r.f.deactivated) }) != 2 || r.f.deact(1) != "CNTR-NEW1-NEW2-NEW3-NEW4" {
		t.Fatalf("not released: %v", r.f.deactivated)
	}
	if s := r.m.Status(ctx); s.State != StateNone || r.m.Has(SSO) || len(r.store.m) != 0 {
		t.Fatalf("after remove: %+v %v", s, r.store.m)
	}
	// Removing while ACTIV.8 is down still removes locally, with a warning.
	if _, err := r.m.Activate(ctx, testKey); err != nil {
		t.Fatal(err)
	}
	r.f.set(func() { r.f.down = true })
	warn, err = r.m.Remove(ctx)
	if err != nil || warn == "" || r.m.Has(SSO) {
		t.Fatalf("offline remove: %v %q", err, warn)
	}
}

func TestOfflineFile(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.f.set(func() { r.f.plan = "con10er-provider-yearly" })
	r.f.set(func() {
		r.f.features = map[string]any{"max_hosts": -1.0, "max_tenants": 25.0, "tenant_ips": true, "sso": true, "custom_branding": true}
	})
	tok := r.f.sign(map[string]any{"offline": true, "exp": r.clk.Now().Add(365 * 24 * time.Hour).Unix()})
	file := func(over map[string]any) []byte {
		m := map[string]any{"format": "callmetechie-license-file", "version": 1, "product": "con10er",
			"license_key_masked": "CNTR-****-****-****-9TZB", "installation_id": testFP, "token": tok}
		for k, v := range over {
			m[k] = v
		}
		b, _ := json.Marshal(m)
		return b
	}
	for name, over := range map[string]map[string]any{
		"format":  {"format": "other"},
		"product": {"product": "displix"},
		"install": {"installation_id": "another-installation"},
		"online":  {"token": r.f.sign(nil)},
	} {
		if _, err := r.m.ImportFile(ctx, file(over)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	r.f.set(func() { r.f.down = true }) // no internet: the cached JWKS verifies
	s, err := r.m.ImportFile(ctx, file(nil))
	if err != nil {
		t.Fatal(err)
	}
	if s.State != StateValid || !s.Offline || s.Edition != EditionProvider || r.m.Limit(MaxHosts) != Unlimited ||
		r.m.Limit(MaxTenants) != 25 || !r.m.Has(TenantIPs) || r.m.Due(ctx) {
		t.Fatalf("offline: %+v", s)
	}
	if _, err := r.m.Check(ctx); err == nil {
		t.Fatal("offline licence checked online")
	}
	// After its end the offline licence has 14 days of grace too.
	r.clk.Add(365*24*time.Hour + time.Hour)
	if s := r.m.Status(ctx); s.State != StateGrace || !s.GraceUntil.Equal(s.TokenExpires.Add(GracePeriod)) {
		t.Fatalf("offline grace: %+v", s)
	}
}

func TestKeys(t *testing.T) {
	if k, ok := NormalizeKey(" cntr-ab12-cd34 "); !ok || k != "CNTR-AB12-CD34" {
		t.Fatal(k)
	}
	for _, bad := range []string{"", "ACME-1234-5678", "CNTR-12$4-5678", "CNTR"} {
		if _, ok := NormalizeKey(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
	if EditionOfPlan("con10er-provider-unlimited-yearly") != EditionProvider || EditionOfPlan("con10er-operator") != EditionOperator ||
		EditionOfPlan("con10er-pro-lifetime") != EditionPro || EditionOfPlan("con10er-community") != EditionCommunity {
		t.Fatal("editions")
	}
}
