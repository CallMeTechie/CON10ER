package oidc

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// fakeIDP is a minimal in-process OpenID provider for tests.
type fakeIDP struct {
	t      *testing.T
	srv    *httptest.Server
	key    *rsa.PrivateKey
	signer jose.Signer
	issuer string // value of "issuer" in discovery and "iss" in tokens

	mu        sync.Mutex
	codes     map[string]authReq
	claims    map[string]any // extra ID token claims
	userinfo  map[string]any // nil: no userinfo endpoint data
	tokenMod  func(c map[string]any)
	userinfoN int
	discoverN int
}

type authReq struct {
	challenge, nonce, clientID, redirect string
}

func newFakeIDP(t *testing.T) *fakeIDP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "k1"}},
		(&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIDP{t: t, key: key, signer: signer, codes: map[string]authReq{}, claims: map[string]any{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", f.discovery)
	mux.HandleFunc("/jwks", f.jwks)
	mux.HandleFunc("/token", f.token)
	mux.HandleFunc("/userinfo", f.userinfoHandler)
	f.srv = httptest.NewUnstartedServer(mux)
	f.srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	f.srv.StartTLS()
	f.issuer = f.srv.URL
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeIDP) discovery(w http.ResponseWriter, _ *http.Request) {
	f.mu.Lock()
	f.discoverN++
	f.mu.Unlock()
	writeJSON(w, map[string]any{
		"issuer":                                f.issuer,
		"authorization_endpoint":                f.srv.URL + "/authorize",
		"token_endpoint":                        f.srv.URL + "/token",
		"jwks_uri":                              f.srv.URL + "/jwks",
		"userinfo_endpoint":                     f.srv.URL + "/userinfo",
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported":      []string{"S256"},
	})
}

func (f *fakeIDP) jwks(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &f.key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
}

// authorize simulates the browser visiting the auth URL and returns a code.
func (f *fakeIDP) authorize(authURL string) string {
	u, err := url.Parse(authURL)
	if err != nil {
		f.t.Fatal(err)
	}
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
		f.t.Fatalf("auth URL without S256 PKCE: %s", authURL)
	}
	if q.Get("response_type") != "code" || !strings.Contains(q.Get("scope"), "openid") {
		f.t.Fatalf("bad auth URL: %s", authURL)
	}
	code := "code-" + q.Get("state")
	f.mu.Lock()
	f.codes[code] = authReq{challenge: q.Get("code_challenge"), nonce: q.Get("nonce"),
		clientID: q.Get("client_id"), redirect: q.Get("redirect_uri")}
	f.mu.Unlock()
	return code
}

func (f *fakeIDP) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id != "con10er" || secret != "s3cret" {
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(w, map[string]string{"error": "invalid_client"})
		return
	}
	f.mu.Lock()
	req, ok := f.codes[r.PostForm.Get("code")]
	delete(f.codes, r.PostForm.Get("code"))
	f.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != req.challenge || r.PostForm.Get("redirect_uri") != req.redirect {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "invalid_grant"})
		return
	}
	now := time.Now()
	c := map[string]any{
		"iss": f.issuer, "sub": "user-1", "aud": req.clientID, "nonce": req.nonce,
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
	}
	f.mu.Lock()
	for k, v := range f.claims {
		c[k] = v
	}
	mod := f.tokenMod
	f.mu.Unlock()
	if mod != nil {
		mod(c)
	}
	raw, err := jwt.Signed(f.signer).Claims(c).Serialize()
	if err != nil {
		f.t.Error(err)
		return
	}
	writeJSON(w, map[string]any{"access_token": "at-1", "token_type": "Bearer", "expires_in": 300, "id_token": raw})
}

func (f *fakeIDP) userinfoHandler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.userinfoN++
	ui := f.userinfo
	f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer at-1" || ui == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	writeJSON(w, ui)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeIDP) config() Config {
	return Config{Issuer: f.srv.URL, ClientID: "con10er", ClientSecret: "s3cret",
		RedirectURL: "https://con10er.example/auth/oidc/callback"}
}

func login(t *testing.T, f *fakeIDP, p *Provider) (*Identity, error) {
	t.Helper()
	st, err := NewState()
	if err != nil {
		t.Fatal(err)
	}
	code := f.authorize(p.AuthURL(st.State, st.Nonce, st.Verifier))
	return p.Exchange(context.Background(), code, st.Verifier, st.Nonce)
}

func TestLoginFlow(t *testing.T) {
	f := newFakeIDP(t)
	f.claims = map[string]any{"preferred_username": "alice", "email": "alice@example.com",
		"email_verified": true, "name": "Alice", "groups": []string{"devs", "ops"}}
	cfg := f.config()
	cfg.AdminGroups = []string{"ops"}
	p, err := New(context.Background(), cfg, f.srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	id, err := login(t, f, p)
	if err != nil {
		t.Fatal(err)
	}
	want := Identity{Issuer: f.srv.URL, Subject: "user-1", Username: "alice", Email: "alice@example.com",
		EmailVerified: true, Name: "Alice", Groups: []string{"devs", "ops"}, Admin: true}
	if !equalIdentity(*id, want) {
		t.Fatalf("got %+v, want %+v", *id, want)
	}
	if f.userinfoN != 0 {
		t.Fatalf("userinfo called although all claims present")
	}
}

func equalIdentity(a, b Identity) bool {
	return a.Issuer == b.Issuer && a.Subject == b.Subject && a.Username == b.Username && a.Email == b.Email &&
		a.EmailVerified == b.EmailVerified && a.Name == b.Name && slices.Equal(a.Groups, b.Groups) && a.Admin == b.Admin
}

func TestUserinfoMerge(t *testing.T) {
	f := newFakeIDP(t)
	f.claims = map[string]any{"preferred_username": "bob", "email": "bob@example.com"}
	f.userinfo = map[string]any{"sub": "user-1", "groups": []string{"admins"}, "email": "other@example.com"}
	p, err := New(context.Background(), f.config(), f.srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	id, err := login(t, f, p)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(id.Groups, []string{"admins"}) || id.Email != "bob@example.com" {
		t.Fatalf("merge: %+v", id)
	}

	// A userinfo response for another subject must be rejected.
	f.userinfo = map[string]any{"sub": "intruder", "groups": []string{"admins"}}
	if _, err := login(t, f, p); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("subject mismatch: %v", err)
	}
}

func TestNestedClaimsAndAllowedGroups(t *testing.T) {
	f := newFakeIDP(t)
	f.claims = map[string]any{"preferred_username": "carol", "email": "c@example.com",
		"realm_access": map[string]any{"roles": []string{"con10er-user", "x"}}}
	cfg := f.config()
	cfg.GroupsClaim = "realm_access.roles"
	cfg.AllowedGroups = []string{"con10er-user"}
	p, err := New(context.Background(), cfg, f.srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	id, err := login(t, f, p)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(id.Groups, []string{"con10er-user", "x"}) {
		t.Fatalf("groups %v", id.Groups)
	}

	cfg.AllowedGroups = []string{"nope"}
	p, _ = New(context.Background(), cfg, f.srv.Client())
	if _, err := login(t, f, p); !errors.Is(err, ErrGroupNotAllowed) {
		t.Fatalf("allowed groups: %v", err)
	}
}

func TestTokenValidation(t *testing.T) {
	cases := []struct {
		name string
		mod  func(c map[string]any)
		want error
	}{
		{"wrong audience", func(c map[string]any) { c["aud"] = "someone-else" }, ErrInvalidToken},
		{"wrong issuer", func(c map[string]any) { c["iss"] = "https://evil.example" }, ErrInvalidToken},
		{"expired", func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() }, ErrInvalidToken},
		{"wrong nonce", func(c map[string]any) { c["nonce"] = "replayed" }, ErrNonceMismatch},
		{"no username", func(c map[string]any) { delete(c, "preferred_username") }, ErrMissingClaim},
		{"bad at_hash", func(c map[string]any) { c["at_hash"] = "AAAAAAAAAAAAAAAAAAAAAA" }, ErrInvalidToken},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeIDP(t)
			f.claims = map[string]any{"preferred_username": "dave", "email": "d@example.com", "groups": []string{}}
			f.userinfo = map[string]any{"sub": "user-1"}
			f.tokenMod = tc.mod
			p, err := New(context.Background(), f.config(), f.srv.Client())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := login(t, f, p); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestBadSignature(t *testing.T) {
	f := newFakeIDP(t)
	f.claims = map[string]any{"preferred_username": "eve", "email": "e@example.com", "groups": []string{}}
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	f.signer, _ = jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: other, KeyID: "k1"}}, nil)
	p, err := New(context.Background(), f.config(), f.srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := login(t, f, p); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("got %v", err)
	}
}

func TestExchangeErrors(t *testing.T) {
	f := newFakeIDP(t)
	f.claims = map[string]any{"preferred_username": "x", "email": "x@example.com", "groups": []string{}}
	p, err := New(context.Background(), f.config(), f.srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	st, _ := NewState()
	code := f.authorize(p.AuthURL(st.State, st.Nonce, st.Verifier))
	// Wrong PKCE verifier.
	if _, err := p.Exchange(context.Background(), code, "wrong-verifier-wrong-verifier-wrong-verifier", st.Nonce); !errors.Is(err, ErrExchange) {
		t.Fatalf("verifier: %v", err)
	}
	if _, err := p.Exchange(context.Background(), "", st.Verifier, st.Nonce); !errors.Is(err, ErrExchange) {
		t.Fatalf("empty code: %v", err)
	}
}

func TestDiscovery(t *testing.T) {
	f := newFakeIDP(t)
	ctx := context.Background()
	if _, err := New(ctx, f.config(), nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil client: %v", err)
	}
	// Discovery must go through the injected client: the default client
	// does not trust the test certificate.
	if _, err := New(ctx, f.config(), &http.Client{}); err == nil {
		t.Fatal("discovery bypassed the injected client")
	}
	// Issuer mismatch.
	f.issuer = "https://other.example"
	if _, err := New(ctx, f.config(), f.srv.Client()); err == nil {
		t.Fatal("issuer mismatch accepted")
	}
	f.issuer = f.srv.URL
	// Trailing slash in configuration.
	cfg := f.config()
	cfg.Issuer += "/"
	if _, err := New(ctx, cfg, f.srv.Client()); err != nil {
		t.Fatalf("trailing slash: %v", err)
	}
}

func TestCache(t *testing.T) {
	f := newFakeIDP(t)
	now := time.Unix(1000, 0)
	c := &Cache{TTL: time.Minute, Now: func() time.Time { return now }}
	ctx := context.Background()
	cl := f.srv.Client()
	p1, err := c.Get(ctx, "a", f.config(), cl)
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := c.Get(ctx, "a", f.config(), cl)
	if p1 != p2 || f.discoverN != 1 {
		t.Fatalf("not cached: %d", f.discoverN)
	}
	cfg := f.config()
	cfg.Scopes = []string{"openid", "groups"}
	if p3, _ := c.Get(ctx, "a", cfg, cl); p3 == p1 || f.discoverN != 2 {
		t.Fatal("config change not detected")
	}
	now = now.Add(2 * time.Minute)
	_, _ = c.Get(ctx, "a", cfg, cl)
	c.Invalidate("a")
	_, _ = c.Get(ctx, "a", cfg, cl)
	if f.discoverN != 4 {
		t.Fatalf("ttl/invalidate: %d", f.discoverN)
	}
}

func TestValidate(t *testing.T) {
	ok := Config{Issuer: "https://idp.example/realms/x", ClientID: "c", RedirectURL: "https://app.example/cb"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []func(c *Config){
		func(c *Config) { c.Issuer = "http://idp.example" },
		func(c *Config) { c.Issuer = "ftp://idp.example" },
		func(c *Config) { c.Issuer = "https://idp.example/?a=b" },
		func(c *Config) { c.Issuer = "https://user:pw@idp.example" },
		func(c *Config) { c.ClientID = "" },
		func(c *Config) { c.RedirectURL = "/relative" },
		func(c *Config) { c.Scopes = []string{"openid email"} },
	}
	for i, m := range bad {
		c := ok
		m(&c)
		if err := c.Validate(); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("case %d accepted", i)
		}
	}
	c := ok
	c.Issuer, c.AllowHTTP = "http://localhost:8080", true
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	d := Config{Scopes: []string{"email", "groups"}}.withDefaults()
	if d.Scopes[0] != "openid" || d.UsernameClaim != DefaultUsernameClaim || d.GroupsClaim != DefaultGroupsClaim {
		t.Fatalf("defaults %+v", d)
	}
}

func TestClaimHelpers(t *testing.T) {
	claims := map[string]any{
		"https://example.com/groups": []any{"a", "b", "a", 3, ""},
		"realm_access":               map[string]any{"roles": []any{"r1"}},
		"single":                     "solo",
		"nested":                     map[string]any{"x.y": "lit"},
	}
	if got := ClaimStrings(claims, "https://example.com/groups"); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("literal dotted key: %v", got)
	}
	if got := ClaimStrings(claims, "realm_access.roles"); !slices.Equal(got, []string{"r1"}) {
		t.Fatalf("nested: %v", got)
	}
	if got := ClaimStrings(claims, "single"); !slices.Equal(got, []string{"solo"}) {
		t.Fatalf("single: %v", got)
	}
	if got := ClaimString(claims, "nested.x.y"); got != "lit" {
		t.Fatalf("nested literal: %q", got)
	}
	if ClaimStrings(claims, "missing.path") != nil || ClaimString(claims, "realm_access.roles.x") != "" {
		t.Fatal("missing path")
	}
}

func TestState(t *testing.T) {
	a, err := NewState()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewState()
	if a.State == b.State || a.Nonce == b.Nonce || a.Verifier == b.Verifier || len(a.State) < 40 || len(a.Verifier) < 43 {
		t.Fatalf("weak state: %+v", a)
	}
	if !EqualState(a.State, a.State) || EqualState(a.State, b.State) || EqualState("", "") {
		t.Fatal("EqualState")
	}
}
