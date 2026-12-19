package license

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Errors of the token check. ErrTokenExpired and ErrLicenceExpired come
// with the claims of an otherwise valid token (signature and binding
// checked): the caller decides about the grace period.
var (
	ErrMalformed      = errors.New("token malformed")
	ErrAlgorithm      = errors.New("token algorithm is not EdDSA")
	ErrUnknownKey     = errors.New("token signed with an unknown key")
	ErrSignature      = errors.New("token signature invalid")
	ErrClaims         = errors.New("token claims do not match this installation")
	ErrTokenExpired   = errors.New("token expired")
	ErrLicenceExpired = errors.New("licence expired")
)

// Claims of an app token.
type Claims struct {
	Iss      string         `json:"iss"`
	Sub      string         `json:"sub"`
	Pid      string         `json:"pid"`
	Kind     string         `json:"kind"`
	Plan     *string        `json:"plan"`
	Features map[string]any `json:"features"`
	Fp       string         `json:"fp"`
	Iat      int64          `json:"iat"`
	Exp      *float64       `json:"exp"`
	Lat      int64          `json:"lat"`
	Upd      int64          `json:"upd"`
	Maj      int            `json:"maj"`
	Edition  string         `json:"edition,omitempty"`
	Offline  bool           `json:"offline,omitempty"`
}

// PlanSlug returns the plan.
func (c *Claims) PlanSlug() string {
	if c.Plan == nil {
		return ""
	}
	return *c.Plan
}

// Expires returns exp as a time.
func (c *Claims) Expires() time.Time {
	if c.Exp == nil {
		return time.Time{}
	}
	return time.Unix(int64(*c.Exp), 0).UTC()
}

// LicenceEnd returns lat as a time (zero: no end).
func (c *Claims) LicenceEnd() time.Time {
	if c.Lat <= 0 {
		return time.Time{}
	}
	return time.Unix(c.Lat, 0).UTC()
}

// Value returns a feature as int: numbers as they are, booleans 0 or 1,
// missing features their Community value.
func (c *Claims) Value(key string) int {
	v, ok := c.Features[key]
	if !ok {
		return CommunityValue(key)
	}
	switch t := v.(type) {
	case bool:
		if t {
			return 1
		}
		return 0
	case float64:
		return int(t)
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	}
	return CommunityValue(key)
}

type jwk struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	Use string `json:"use,omitempty"`
	X   string `json:"x"`
}

type jwkSet struct {
	Keys []jwk `json:"keys"`
}

// Verifier checks tokens with the vendor's JWKS. The JWKS is cached in
// memory and on disk; an unknown key ID fetches it again, at most once per
// JWKSRefetch.
type Verifier struct {
	// JWKSURL is https://activ8.dev/v/<vendor>/keys.
	JWKSURL string
	Issuer  string
	Product string
	HTTP    *http.Client
	// CachePath stores the JWKS for the offline case ("" keeps it in memory).
	CachePath string
	Now       func() time.Time

	mu        sync.Mutex
	keys      map[string]ed25519.PublicKey
	fetchedAt time.Time
	fetchedOK time.Time // last successful fetch
	loaded    bool
}

func (v *Verifier) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

func (v *Verifier) client() *http.Client {
	if v.HTTP != nil {
		return v.HTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func parseJWKS(raw []byte) (map[string]ed25519.PublicKey, error) {
	var set jwkSet
	if err := json.Unmarshal(raw, &set); err != nil {
		return nil, fmt.Errorf("JWKS: %w", err)
	}
	out := map[string]ed25519.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "OKP" || k.Crv != "Ed25519" || k.Kid == "" || (k.Alg != "" && k.Alg != "EdDSA") {
			continue
		}
		x, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(k.X, "="))
		if err != nil || len(x) != ed25519.PublicKeySize {
			continue
		}
		out[k.Kid] = ed25519.PublicKey(x)
	}
	return out, nil
}

// loadCache reads the JWKS from disk once.
func (v *Verifier) loadCache() {
	if v.loaded {
		return
	}
	v.loaded = true
	if v.CachePath == "" {
		return
	}
	raw, err := os.ReadFile(v.CachePath)
	if err != nil {
		return
	}
	if keys, err := parseJWKS(raw); err == nil && len(keys) > 0 {
		v.keys = keys
	}
}

// Refresh fetches the JWKS now (at start-up and for unknown key IDs).
func (v *Verifier) Refresh(ctx context.Context) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.loadCache()
	return v.refreshLocked(ctx)
}

func (v *Verifier) refreshLocked(ctx context.Context) error {
	v.fetchedAt = v.now()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.JWKSURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := v.client().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("JWKS HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return err
	}
	keys, err := parseJWKS(raw)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return errors.New("JWKS ohne Ed25519-Schlüssel")
	}
	v.keys = keys
	v.fetchedOK = v.now()
	if v.CachePath != "" {
		_ = os.MkdirAll(filepath.Dir(v.CachePath), 0o700)
		tmp := v.CachePath + ".tmp"
		if err := os.WriteFile(tmp, raw, 0o600); err == nil {
			_ = os.Rename(tmp, v.CachePath)
		}
	}
	return nil
}

// key returns the key with kid, fetching the JWKS for an unknown kid.
func (v *Verifier) key(ctx context.Context, kid string) (ed25519.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.loadCache()
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	if v.fetchedAt.IsZero() || v.now().Sub(v.fetchedAt) >= JWKSRefetch {
		if err := v.refreshLocked(ctx); err != nil {
			return nil, fmt.Errorf("%w (JWKS nicht abrufbar: %w)", ErrUnknownKey, err)
		}
		if k, ok := v.keys[kid]; ok {
			return k, nil
		}
	}
	return nil, ErrUnknownKey
}

// Verify checks an app token for this installation (fingerprint fp). On
// ErrTokenExpired and ErrLicenceExpired the claims are returned too.
func (v *Verifier) Verify(ctx context.Context, token, fp string) (*Claims, error) {
	return v.verify(ctx, token, fp, v.Product, "app")
}

// VerifyPlugin checks the token of an add-on (kind plugin, pid the
// plugin's slug) for this installation, with the same rules as Verify.
func (v *Verifier) VerifyPlugin(ctx context.Context, token, fp, slug string) (*Claims, error) {
	if slug == "" {
		return nil, ErrClaims
	}
	return v.verify(ctx, token, fp, slug, "plugin")
}

func (v *Verifier) verify(ctx context.Context, token, fp, product, kind string) (*Claims, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return nil, ErrMalformed
	}
	hraw, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	praw, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	sig, err3 := base64.RawURLEncoding.DecodeString(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, ErrMalformed
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(hraw, &header); err != nil {
		return nil, ErrMalformed
	}
	if header.Alg != "EdDSA" {
		return nil, ErrAlgorithm
	}
	key, err := v.key(ctx, header.Kid)
	if err != nil {
		return nil, err
	}
	if len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, []byte(parts[0]+"."+parts[1]), sig) {
		return nil, ErrSignature
	}
	var c Claims
	dec := json.NewDecoder(bytes.NewReader(praw))
	if err := dec.Decode(&c); err != nil {
		return nil, ErrMalformed
	}
	if c.Iss != v.Issuer || c.Pid != product || c.Kind != kind || c.Fp != fp || fp == "" {
		return nil, ErrClaims
	}
	if c.Exp == nil || (kind == "app" && (c.Plan == nil || c.Features == nil)) {
		return nil, ErrClaims
	}
	now := v.now().Unix()
	if c.Lat > 0 && c.Lat <= now {
		return &c, ErrLicenceExpired
	}
	if int64(*c.Exp) <= now {
		return &c, ErrTokenExpired
	}
	return &c, nil
}
