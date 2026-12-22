// Package oidc implements the relying-party side of OpenID Connect login:
// discovery, the authorization code flow with PKCE (S256) and validation of
// the returned ID token, mapping its claims to an Identity.
//
// All outbound requests (discovery, JWKS, token, userinfo) go through the
// *http.Client passed to New, so the caller decides about SSRF protection,
// proxies and timeouts.
package oidc

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Defaults for claim names and scopes.
const (
	DefaultUsernameClaim = "preferred_username"
	DefaultEmailClaim    = "email"
	DefaultNameClaim     = "name"
	DefaultGroupsClaim   = "groups"
)

// DefaultScopes are requested when Config.Scopes is empty. "groups" is not
// standard and must be added by configuration where a provider needs it.
var DefaultScopes = []string{gooidc.ScopeOpenID, "profile", "email"}

// Errors returned by Exchange. Wrapped errors carry details.
var (
	ErrInvalidConfig   = errors.New("oidc: invalid configuration")
	ErrNoIDToken       = errors.New("oidc: token response contains no id_token")
	ErrInvalidToken    = errors.New("oidc: invalid id token")
	ErrNonceMismatch   = errors.New("oidc: nonce mismatch")
	ErrMissingClaim    = errors.New("oidc: required claim missing")
	ErrGroupNotAllowed = errors.New("oidc: user is not in an allowed group")
	ErrExchange        = errors.New("oidc: code exchange failed")
)

// Config describes one OpenID Connect provider.
type Config struct {
	// Issuer is the issuer URL; discovery reads
	// <Issuer>/.well-known/openid-configuration and the discovered issuer
	// must match exactly.
	Issuer   string
	ClientID string
	// ClientSecret is confidential; it is redacted when logged with slog.
	ClientSecret string
	// RedirectURL is the callback URL registered at the provider.
	RedirectURL string
	// Scopes requested; "openid" is always added. Default: DefaultScopes.
	Scopes []string

	// Claim names; dotted paths (e.g. "realm_access.roles") address nested
	// objects. Empty values use the defaults. GroupsClaim "-" disables groups.
	UsernameClaim string
	EmailClaim    string
	NameClaim     string
	GroupsClaim   string
	// UsernameOptional accepts a missing username claim, which some providers
	// (e.g. Google) never send; the e-mail address or subject takes its place.
	UsernameOptional bool

	// AllowedGroups restricts login to members of at least one of these
	// groups (exact match). Empty allows everyone.
	AllowedGroups []string
	// AdminGroups marks members as administrators (Identity.Admin). Optional;
	// finer mappings belong to package groupsync.
	AdminGroups []string

	// AllowHTTP permits a plain http issuer (development only).
	AllowHTTP bool
}

// LogValue redacts the client secret.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("issuer", c.Issuer),
		slog.String("clientId", c.ClientID),
		slog.String("clientSecret", redact(c.ClientSecret)),
		slog.String("redirectUrl", c.RedirectURL),
		slog.Any("scopes", c.Scopes),
	)
}

func redact(s string) string {
	if s == "" {
		return ""
	}
	return "[redacted]"
}

// withDefaults returns a copy with defaults applied.
func (c Config) withDefaults() Config {
	if len(c.Scopes) == 0 {
		c.Scopes = slices.Clone(DefaultScopes)
	} else if !slices.Contains(c.Scopes, gooidc.ScopeOpenID) {
		c.Scopes = append([]string{gooidc.ScopeOpenID}, c.Scopes...)
	}
	if c.UsernameClaim == "" {
		c.UsernameClaim = DefaultUsernameClaim
	}
	if c.EmailClaim == "" {
		c.EmailClaim = DefaultEmailClaim
	}
	if c.NameClaim == "" {
		c.NameClaim = DefaultNameClaim
	}
	if c.GroupsClaim == "" {
		c.GroupsClaim = DefaultGroupsClaim
	}
	return c
}

// Validate checks the configuration without contacting the provider.
func (c Config) Validate() error {
	u, err := url.Parse(c.Issuer)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%w: issuer must be an absolute URL without query or fragment", ErrInvalidConfig)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !c.AllowHTTP {
			return fmt.Errorf("%w: issuer must use https", ErrInvalidConfig)
		}
	default:
		return fmt.Errorf("%w: issuer must use https", ErrInvalidConfig)
	}
	if c.ClientID == "" {
		return fmt.Errorf("%w: client id is required", ErrInvalidConfig)
	}
	r, err := url.Parse(c.RedirectURL)
	if err != nil || r.Host == "" || (r.Scheme != "https" && r.Scheme != "http") || r.Fragment != "" {
		return fmt.Errorf("%w: redirect URL must be an absolute http(s) URL without fragment", ErrInvalidConfig)
	}
	for _, s := range c.Scopes {
		if s == "" || strings.ContainsAny(s, " \t\r\n\"\\") {
			return fmt.Errorf("%w: invalid scope %q", ErrInvalidConfig, s)
		}
	}
	return nil
}

// Identity is the authenticated user as reported by the provider. Accounts
// should be linked by (Issuer, Subject), never by Username or Email.
type Identity struct {
	Issuer        string
	Subject       string
	Username      string
	Email         string
	EmailVerified bool
	Name          string
	Groups        []string
	// Admin is true if the user is in one of Config.AdminGroups.
	Admin bool
}

// Provider is a discovered OpenID Connect provider. It is safe for
// concurrent use.
type Provider struct {
	cfg      Config
	client   *http.Client
	provider *gooidc.Provider
	verifier *gooidc.IDTokenVerifier
	oauth    oauth2.Config
}

// New validates cfg and performs discovery through client. A nil client is
// rejected so that no request bypasses the caller's network policy.
func New(ctx context.Context, cfg Config, client *http.Client) (*Provider, error) {
	if client == nil {
		return nil, fmt.Errorf("%w: http client is required", ErrInvalidConfig)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	cfg = cfg.withDefaults()
	issuer := strings.TrimSuffix(cfg.Issuer, "/")
	p, err := gooidc.NewProvider(gooidc.ClientContext(ctx, client), cfg.Issuer)
	var mismatch *gooidc.IssuerMismatchError
	if errors.As(err, &mismatch) && issuer != cfg.Issuer {
		// Issuers are compared exactly; retry without the trailing slash.
		p, err = gooidc.NewProvider(gooidc.ClientContext(ctx, client), issuer)
	}
	if err != nil {
		return nil, fmt.Errorf("oidc: discovery: %w", err)
	}
	if err := checkEndpoints(p, cfg.AllowHTTP); err != nil {
		return nil, err
	}
	return &Provider{
		cfg:      cfg,
		client:   client,
		provider: p,
		verifier: p.Verifier(&gooidc.Config{ClientID: cfg.ClientID}),
		oauth: oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			Endpoint:     p.Endpoint(),
			RedirectURL:  cfg.RedirectURL,
			Scopes:       cfg.Scopes,
		},
	}, nil
}

// checkEndpoints rejects discovered endpoints that are not http(s), or
// plain http unless allowed.
func checkEndpoints(p *gooidc.Provider, allowHTTP bool) error {
	var meta struct {
		JWKS string `json:"jwks_uri"`
	}
	_ = p.Claims(&meta)
	ep := p.Endpoint()
	for name, raw := range map[string]string{
		"authorization_endpoint": ep.AuthURL,
		"token_endpoint":         ep.TokenURL,
		"jwks_uri":               meta.JWKS,
		"userinfo_endpoint":      p.UserInfoEndpoint(),
	} {
		if raw == "" {
			if name == "userinfo_endpoint" {
				continue
			}
			return fmt.Errorf("oidc: discovery: %s missing", name)
		}
		u, err := url.Parse(raw)
		schemeOK := u != nil && (u.Scheme == "https" || (allowHTTP && u.Scheme == "http"))
		if err != nil || u.Host == "" || !schemeOK {
			return fmt.Errorf("oidc: discovery: %s is not an allowed URL", name)
		}
	}
	return nil
}

// CheckKeys fetches the signing keys once and reports whether there are any.
// Discovery alone does not read them.
func (p *Provider) CheckKeys(ctx context.Context) error {
	var meta struct {
		JWKS string `json:"jwks_uri"`
	}
	if err := p.provider.Claims(&meta); err != nil {
		return fmt.Errorf("oidc: signing keys: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, meta.JWKS, nil)
	if err != nil {
		return fmt.Errorf("oidc: signing keys: %w", err)
	}
	res, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("oidc: signing keys: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("oidc: signing keys: status %d", res.StatusCode)
	}
	var set struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&set); err != nil {
		return fmt.Errorf("oidc: signing keys: %w", err)
	}
	if len(set.Keys) == 0 {
		return errors.New("oidc: signing keys: none published")
	}
	return nil
}

// Config returns the effective configuration (with defaults).
func (p *Provider) Config() Config { return p.cfg }

// AuthURL returns the URL to redirect the browser to. PKCE with S256 is
// always used; state, nonce and verifier come from NewState and must be
// kept server-side (or in a signed, short-lived cookie) for Exchange.
func (p *Provider) AuthURL(state, nonce, pkceVerifier string) string {
	return p.oauth.AuthCodeURL(state,
		gooidc.Nonce(nonce),
		oauth2.S256ChallengeOption(pkceVerifier),
	)
}

// Exchange redeems the authorization code, verifies the ID token (signature,
// issuer, audience, expiry, nonce, at_hash) and maps its claims. When the
// groups, username or email claims are absent, the userinfo endpoint is
// queried and its claims fill the gaps.
func (p *Provider) Exchange(ctx context.Context, code, pkceVerifier, nonce string) (*Identity, error) {
	if code == "" || pkceVerifier == "" || nonce == "" {
		return nil, fmt.Errorf("%w: code, verifier and nonce are required", ErrExchange)
	}
	ctx = gooidc.ClientContext(ctx, p.client)
	tok, err := p.oauth.Exchange(ctx, code, oauth2.VerifierOption(pkceVerifier))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrExchange, err)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok || raw == "" {
		return nil, ErrNoIDToken
	}
	idt, err := p.verifier.Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(nonce)) != 1 {
		return nil, ErrNonceMismatch
	}
	if idt.AccessTokenHash != "" {
		if err := idt.VerifyAccessToken(tok.AccessToken); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidToken, err)
		}
	}
	if idt.Subject == "" {
		return nil, fmt.Errorf("%w: sub", ErrMissingClaim)
	}
	claims := map[string]any{}
	if err := idt.Claims(&claims); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}

	if p.needUserInfo(claims) && p.provider.UserInfoEndpoint() != "" && tok.AccessToken != "" {
		ui, err := p.provider.UserInfo(ctx, oauth2.StaticTokenSource(tok))
		if err != nil {
			return nil, fmt.Errorf("oidc: userinfo: %w", err)
		}
		// OIDC Core 5.3.2: the userinfo sub must match the ID token.
		if ui.Subject != idt.Subject {
			return nil, fmt.Errorf("%w: userinfo subject mismatch", ErrInvalidToken)
		}
		extra := map[string]any{}
		if err := ui.Claims(&extra); err != nil {
			return nil, fmt.Errorf("oidc: userinfo: %w", err)
		}
		mergeMissing(claims, extra)
	}
	return p.identity(idt.Issuer, idt.Subject, claims)
}

func (p *Provider) needUserInfo(claims map[string]any) bool {
	_, hasUser := lookup(claims, p.cfg.UsernameClaim)
	_, hasMail := lookup(claims, p.cfg.EmailClaim)
	if !hasUser || !hasMail {
		return true
	}
	if p.cfg.GroupsClaim == "-" {
		return false
	}
	_, hasGroups := lookup(claims, p.cfg.GroupsClaim)
	return !hasGroups
}

// mergeMissing copies top-level keys from src that dst lacks. ID token
// claims take precedence.
func mergeMissing(dst, src map[string]any) {
	for k, v := range src {
		if _, ok := dst[k]; !ok {
			dst[k] = v
		}
	}
}

// identity maps verified claims to an Identity and applies AllowedGroups.
func (p *Provider) identity(issuer, subject string, claims map[string]any) (*Identity, error) {
	id := &Identity{
		Issuer:   issuer,
		Subject:  subject,
		Username: ClaimString(claims, p.cfg.UsernameClaim),
		Email:    ClaimString(claims, p.cfg.EmailClaim),
		Name:     ClaimString(claims, p.cfg.NameClaim),
	}
	if v, ok := lookup(claims, "email_verified"); ok {
		id.EmailVerified = asBool(v)
	}
	if p.cfg.GroupsClaim != "-" {
		id.Groups = ClaimStrings(claims, p.cfg.GroupsClaim)
	}
	if id.Username == "" && p.cfg.UsernameOptional {
		id.Username = cmp.Or(id.Email, id.Subject)
	}
	if id.Username == "" {
		return nil, fmt.Errorf("%w: %s", ErrMissingClaim, p.cfg.UsernameClaim)
	}
	if len(p.cfg.AllowedGroups) > 0 && !intersects(id.Groups, p.cfg.AllowedGroups) {
		return nil, ErrGroupNotAllowed
	}
	id.Admin = intersects(id.Groups, p.cfg.AdminGroups)
	return id, nil
}

func intersects(a, b []string) bool {
	for _, x := range a {
		if slices.Contains(b, x) {
			return true
		}
	}
	return false
}

// lookup resolves a dotted path in nested JSON objects. A key containing
// dots that exists literally at the current level wins over descending, so
// URL-style claim names (e.g. "https://example.com/groups") work.
func lookup(claims map[string]any, path string) (any, bool) {
	if path == "" {
		return nil, false
	}
	if v, ok := claims[path]; ok {
		return v, v != nil
	}
	cur := claims
	parts := strings.Split(path, ".")
	for i, part := range parts {
		v, ok := cur[part]
		if !ok || v == nil {
			// Try the remaining path as one literal key.
			if v, ok := cur[strings.Join(parts[i:], ".")]; ok && v != nil {
				return v, true
			}
			return nil, false
		}
		if i == len(parts)-1 {
			return v, true
		}
		next, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		cur = next
	}
	return nil, false
}

// ClaimString returns the string claim at the dotted path, or "".
func ClaimString(claims map[string]any, path string) string {
	v, _ := lookup(claims, path)
	s, _ := v.(string)
	return s
}

// ClaimStrings returns the claim at path as a string list. A single string
// becomes a one-element list; non-string elements are skipped; duplicates
// and empty values are removed.
func ClaimStrings(claims map[string]any, path string) []string {
	v, ok := lookup(claims, path)
	if !ok {
		return nil
	}
	var out []string
	add := func(s string) {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	switch t := v.(type) {
	case string:
		add(t)
	case []any:
		for _, e := range t {
			if s, ok := e.(string); ok {
				add(s)
			}
		}
	case []string:
		for _, s := range t {
			add(s)
		}
	}
	return out
}

func asBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return strings.EqualFold(t, "true")
	}
	return false
}

// State holds the per-login secrets of one authorization request.
type State struct {
	State    string
	Nonce    string
	Verifier string
}

// NewState generates a random state, nonce and PKCE verifier.
func NewState() (State, error) {
	s, err := randomString(32)
	if err != nil {
		return State{}, err
	}
	n, err := randomString(32)
	if err != nil {
		return State{}, err
	}
	return State{State: s, Nonce: n, Verifier: oauth2.GenerateVerifier()}, nil
}

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// EqualState compares a returned state parameter with the stored one in
// constant time.
func EqualState(got, want string) bool {
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}
