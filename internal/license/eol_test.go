package license

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func signEOL(priv ed25519.PrivateKey, header, claims map[string]any) string {
	h, _ := json.Marshal(header)
	p, _ := json.Marshal(claims)
	in := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	return in + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, []byte(in)))
}

func eolClaims() map[string]any {
	return map[string]any{"iss": Issuer, "typ": "eol", "product": ProductSlug, "scope": "lifetime",
		"message": map[string]any{"de": "CON10ER wird nicht mehr weiterentwickelt.", "en": "CON10ER is no longer developed."}}
}

func eolFile(tok string) []byte {
	b, _ := json.Marshal(map[string]any{"format": "gatecontrol-eol", "v": 1, "product": "con10er", "token": tok})
	return b
}

func jwksFile(keys ...map[string]any) []byte {
	b, _ := json.Marshal(map[string]any{"keys": keys})
	return b
}

func TestUploadedKeys(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.f.set(func() { r.f.down = true }) // a server without internet
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	x := base64.RawURLEncoding.EncodeToString(pub)
	good := map[string]any{"kty": "OKP", "crv": "Ed25519", "kid": "offline-1", "use": "sig", "alg": "EdDSA", "x": x}
	with := func(k, v string) map[string]any {
		m := map[string]any{}
		for a, b := range good {
			m[a] = b
		}
		if v == "" {
			delete(m, k)
		} else {
			m[k] = v
		}
		return m
	}
	for name, raw := range map[string][]byte{
		"alg RS256": jwksFile(with("alg", "RS256")),
		"alg HS256": jwksFile(good, with("alg", "HS256")),
		"alg none":  jwksFile(with("alg", "none")),
		"no alg":    jwksFile(with("alg", "")),
		"rsa":       jwksFile(with("kty", "RSA")),
		"x25519":    jwksFile(with("crv", "X25519")),
		"enc":       jwksFile(with("use", "enc")),
		"no kid":    jwksFile(with("kid", "")),
		"short x":   jwksFile(with("x", "AAAA")),
		"private":   jwksFile(with("d", x)),
		"empty":     jwksFile(),
		"not json":  []byte("hello"),
		"no keys":   []byte(`{"foo":[]}`),
	} {
		if _, _, err := r.m.ImportKeys(ctx, raw); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if s := r.m.Status(ctx); s.Keys.Source != KeySourceNone || len(s.Keys.Kids) != 0 {
		t.Fatalf("refused files changed the keys: %+v", s.Keys)
	}
	kids, s, err := r.m.ImportKeys(ctx, jwksFile(good))
	if err != nil || len(kids) != 1 || kids[0] != "offline-1" || s.Keys.Source != KeySourceUploaded {
		t.Fatalf("upload: %v %v %+v", kids, err, s.Keys)
	}
	// The uploaded key verifies tokens and survives a restart (disk cache).
	tok := signWith(priv, "offline-1", "EdDSA", map[string]any{"iss": Issuer, "pid": ProductSlug, "kind": "app", "plan": "con10er-pro-lifetime",
		"features": map[string]any{}, "fp": testFP, "exp": r.clk.Now().Add(time.Hour).Unix(), "lat": 0})
	if _, err := r.manager().ver.Verify(ctx, tok, testFP); err != nil {
		t.Fatalf("uploaded key: %v", err)
	}
}

func TestEOLVerification(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	hdr := map[string]any{"alg": "EdDSA", "kid": r.f.kid, "typ": "gc-eol+jwt"}
	_, stranger, _ := ed25519.GenerateKey(rand.Reader)
	over := func(k string, v any) map[string]any {
		c := eolClaims()
		c[k] = v
		return c
	}
	hdrWith := func(k, v string) map[string]any {
		h := map[string]any{"alg": "EdDSA", "kid": r.f.kid, "typ": "gc-eol+jwt"}
		h[k] = v
		return h
	}
	cases := map[string]struct {
		tok  string
		want error
	}{
		"unknown key": {signEOL(stranger, map[string]any{"alg": "EdDSA", "kid": "stranger", "typ": "gc-eol+jwt"}, eolClaims()), ErrUnknownKey},
		"forged":      {signEOL(stranger, hdr, eolClaims()), ErrSignature},
		"alg":         {signEOL(r.f.priv, hdrWith("alg", "HS256"), eolClaims()), ErrAlgorithm},
		"header typ":  {signEOL(r.f.priv, hdrWith("typ", "JWT"), eolClaims()), ErrEOLType},
		"claim typ":   {signEOL(r.f.priv, hdr, over("typ", "app")), ErrEOLClaims},
		"product":     {signEOL(r.f.priv, hdr, over("product", "gatecontrol")), ErrEOLClaims},
		"iss":         {signEOL(r.f.priv, hdr, over("iss", "other.example")), ErrEOLClaims},
		"scope":       {signEOL(r.f.priv, hdr, over("scope", "all")), ErrEOLClaims},
		"message":     {signEOL(r.f.priv, hdr, over("message", map[string]any{"de": "nur deutsch"})), ErrEOLMessage},
	}
	for name, c := range cases {
		if _, err := r.m.ver.VerifyEOL(ctx, c.tok); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if _, err := r.m.ImportEOL(ctx, eolFile(c.tok)); err == nil {
			t.Errorf("%s: file accepted", name)
		}
	}
	good := signEOL(r.f.priv, hdr, eolClaims())
	for name, raw := range map[string][]byte{
		"format":  []byte(strings.Replace(string(eolFile(good)), "gatecontrol-eol", "other", 1)),
		"product": []byte(strings.Replace(string(eolFile(good)), `"product":"con10er"`, `"product":"displix"`, 1)),
	} {
		if _, err := r.m.ImportEOL(ctx, raw); err == nil {
			t.Errorf("%s: file accepted", name)
		}
	}
	if s := r.m.Status(ctx); s.EOL != nil {
		t.Fatalf("EOL from refused files: %+v", s.EOL)
	}
	s, err := r.m.ImportEOL(ctx, eolFile(good))
	if err != nil || s.EOL == nil || s.EOL.Source != EOLSourceUpload || s.EOL.Message["en"] != "CON10ER is no longer developed." {
		t.Fatalf("upload: %v %+v", err, s.EOL)
	}
	// The EOL file survives removing the licence and a restart.
	if _, err := r.m.Remove(ctx); err != nil {
		t.Fatal(err)
	}
	if s := r.manager().Status(ctx); s.EOL == nil {
		t.Fatal("EOL lost")
	}
}

func TestEOLKeepsLifetimeRunning(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.f.set(func() { r.f.plan, r.f.lat = "con10er-pro-lifetime", 0 })
	if _, err := r.m.Activate(ctx, testKey); err != nil {
		t.Fatal(err)
	}
	// Info says subscription in the fake; lifetime comes from the plan of ACTIV.8.
	r.m.mu.Lock()
	r.m.st.Info.PlanType = "lifetime"
	r.m.mu.Unlock()

	// Not released: 404 is no error and changes nothing.
	if !r.m.eolDue(ctx) {
		t.Fatal("EOL not due after activation")
	}
	if err := r.m.RefreshEOL(ctx); err != nil {
		t.Fatalf("404: %v", err)
	}
	if r.m.eolDue(ctx) || r.m.Status(ctx).EOL != nil {
		t.Fatal("EOL after 404")
	}

	// ACTIV.8 is gone without EOL: the lifetime licence lapses into grace.
	r.f.set(func() { r.f.down = true })
	r.clk.Add(8 * 24 * time.Hour)
	if s := r.m.Status(ctx); s.State != StateGrace {
		t.Fatalf("without EOL: %s", s.State)
	}

	// With the released EOL file it runs on without ACTIV.8, no grace, no lapse.
	r.f.set(func() {
		r.f.down = false
		r.f.eol = eolFile(signEOL(r.f.priv, map[string]any{"alg": "EdDSA", "kid": r.f.kid, "typ": "gc-eol+jwt"}, eolClaims()))
	})
	r.clk.Add(EOLInterval)
	if err := r.m.RefreshEOL(ctx); err != nil {
		t.Fatal(err)
	}
	r.f.set(func() { r.f.down = true })
	r.clk.Add(3 * 365 * 24 * time.Hour)
	s := r.m.Status(ctx)
	if s.State != StateValid || s.Edition != EditionPro || s.EOL == nil || !s.EOL.Lifetime || s.EOL.Source != EOLSourceOnline ||
		r.m.Limit(MaxHosts) != 20 {
		t.Fatalf("lifetime after EOL: %+v", s)
	}
	r.m.Notifications(ctx)
	for _, e := range r.evs {
		if e.Name == EventGrace || e.Name == EventExpired {
			t.Fatalf("lapse notification after EOL: %+v", e)
		}
	}

	// A subscription is not kept alive by EOL.
	r2 := newRig(t)
	r2.f.set(func() { r2.f.lat = r2.clk.Now().Add(30 * 24 * time.Hour).Unix() })
	if _, err := r2.m.Activate(ctx, testKey); err != nil {
		t.Fatal(err)
	}
	if _, err := r2.m.ImportEOL(ctx, eolFile(signEOL(r2.f.priv, map[string]any{"alg": "EdDSA", "kid": r2.f.kid, "typ": "gc-eol+jwt"},
		eolClaims()))); err != nil {
		t.Fatal(err)
	}
	r2.f.set(func() { r2.f.down = true })
	r2.clk.Add(60 * 24 * time.Hour)
	if s := r2.m.Status(ctx); s.State != StateExpired || s.EOL == nil || s.EOL.Lifetime {
		t.Fatalf("subscription after EOL: %s %+v", s.State, s.EOL)
	}
}
