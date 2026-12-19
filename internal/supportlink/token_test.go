package supportlink

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTokenVerify(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	keys := Keys{KeyID(pub): pub}
	now := time.Unix(1_800_000_000, 0)
	base := Claims{Iss: Issuer, Aud: "support.con10er.com", Sub: "marc@con10er.com", Name: "Marc Backes", Scope: ScopeConnect,
		Code: "c10 4827kq", Iat: now.Unix(), Exp: now.Add(2 * time.Minute).Unix(), Jti: "0123456789abcdef"}
	sign := func(mod func(*Claims)) string {
		c := base
		if mod != nil {
			mod(&c)
		}
		tok, err := Sign(key, c)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	c, err := Verify(sign(nil), keys, "support.con10er.com", ScopeConnect, now)
	if err != nil || c.Code != "C10-4827-KQ" || c.Sub != "marc@con10er.com" {
		t.Fatalf("valid token: %+v %v", c, err)
	}
	for name, tc := range map[string]struct {
		tok  string
		want error
	}{
		"expired":       {sign(func(c *Claims) { c.Iat, c.Exp = now.Add(-5*time.Minute).Unix(), now.Add(-time.Minute).Unix() }), ErrExpired},
		"too long":      {sign(func(c *Claims) { c.Exp = now.Add(6 * time.Minute).Unix() }), ErrClaims},
		"future":        {sign(func(c *Claims) { c.Iat, c.Exp = now.Add(time.Hour).Unix(), now.Add(time.Hour+time.Minute).Unix() }), ErrClaims},
		"audience":      {sign(func(c *Claims) { c.Aud = "evil.example" }), ErrClaims},
		"issuer":        {sign(func(c *Claims) { c.Iss = "evil" }), ErrClaims},
		"scope":         {sign(func(c *Claims) { c.Scope = ScopeList }), ErrClaims},
		"short jti":     {sign(func(c *Claims) { c.Jti = "x" }), ErrClaims},
		"bad mail":      {sign(func(c *Claims) { c.Sub = "Marc <marc@con10er.com>" }), ErrClaims},
		"control chars": {sign(func(c *Claims) { c.Name = "Marc\nBackes" }), ErrClaims},
		"bad code":      {sign(func(c *Claims) { c.Code = "C10-48I7-KQ" }), ErrClaims},
		"truncated":     {"abc.def", ErrMalformed},
		"tampered":      {strings.Replace(sign(nil), ".", ".x", 1), ErrMalformed},
		"wrong key":     {func() string { _, k2, _ := ed25519.GenerateKey(rand.Reader); tok, _ := Sign(k2, base); return tok }(), ErrSignature},
		"unknown claims": {func() string {
			return signRaw(t, key, `{"alg":"EdDSA","typ":"`+TokenType+`","kid":"`+KeyID(pub)+`"}`, `{"iss":"con10er.com","admin":true}`)
		}(), ErrMalformed},
		"alg none": {func() string {
			return signRaw(t, key, `{"alg":"none","typ":"`+TokenType+`","kid":"`+KeyID(pub)+`"}`, `{}`)
		}(), ErrMalformed},
	} {
		if _, err := Verify(tc.tok, keys, "support.con10er.com", ScopeConnect, now); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	list := sign(func(c *Claims) { c.Scope, c.Code = ScopeList, "" })
	if _, err := Verify(list, keys, "support.con10er.com", ScopeList, now); err != nil {
		t.Fatalf("list token: %v", err)
	}
}

func signRaw(t *testing.T, key ed25519.PrivateKey, header, payload string) string {
	t.Helper()
	s := b64.EncodeToString([]byte(header)) + "." + b64.EncodeToString([]byte(payload))
	return s + "." + b64.EncodeToString(ed25519.Sign(key, []byte(s)))
}

func TestCodes(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		c, err := NewCode()
		if err != nil {
			t.Fatal(err)
		}
		n, ok := NormalizeCode(c)
		if !ok || n != c || len(c) != 11 {
			t.Fatalf("code %q → %q %v", c, n, ok)
		}
		seen[c] = true
	}
	if len(seen) < 190 {
		t.Fatalf("codes repeat: %d distinct", len(seen))
	}
	for in, want := range map[string]string{"C10-4827-KQ": "C10-4827-KQ", " c10 4827 kq": "C10-4827-KQ", "4827KQ": "C10-4827-KQ"} {
		if got, ok := NormalizeCode(in); !ok || got != want {
			t.Errorf("%q → %q", in, got)
		}
	}
	for _, bad := range []string{"", "C10-482-KQ", "C10-4827-K1", "C10-4827-KO", "C10-4827-KQ1", "Ｃ10-4827-KQ"} {
		if _, ok := NormalizeCode(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestKeys(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	ks, err := ParseKeys(FormatPublicKey(pub) + ", " + FormatPublicKey(pub))
	if err != nil || len(ks) != 1 || !ks[KeyID(pub)].Equal(pub) {
		t.Fatalf("keys: %v %v", ks, err)
	}
	p2, err := ParsePrivateKey(FormatPrivateKey(priv))
	if err != nil || !p2.Equal(priv) {
		t.Fatalf("private key: %v", err)
	}
	if _, err := ParseKeys("ed25519:abc"); err == nil {
		t.Fatal("bad key accepted")
	}
}

// TestAssistToken: assist tokens (0.8.0) carry a code and may live as long as
// the longest grant, but no longer.
func TestAssistToken(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	keys := Keys{KeyID(pub): pub}
	now := time.Unix(1_800_000_000, 0)
	sign := func(life time.Duration, code string) string {
		tok, err := Sign(key, Claims{Iss: Issuer, Aud: "support.con10er.com", Sub: "marc@con10er.com", Name: "Marc Backes", Scope: ScopeAssist,
			Code: code, Iat: now.Unix(), Exp: now.Add(life).Unix(), Jti: "0123456789abcdef"})
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	if c, err := Verify(sign(7*24*time.Hour, "c10-4827-kq"), keys, "support.con10er.com", ScopeAssist, now); err != nil || c.Code != "C10-4827-KQ" {
		t.Fatalf("7 days: %+v %v", c, err)
	}
	for name, tok := range map[string]string{
		"8 days":  sign(8*24*time.Hour, "C10-4827-KQ"),
		"no code": sign(time.Hour, ""),
	} {
		if _, err := Verify(tok, keys, "support.con10er.com", ScopeAssist, now); !errors.Is(err, ErrClaims) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// An assist token is no connect token.
	if _, err := Verify(sign(time.Minute, "C10-4827-KQ"), keys, "support.con10er.com", ScopeConnect, now); !errors.Is(err, ErrClaims) {
		t.Errorf("assist as connect: %v", err)
	}
}
