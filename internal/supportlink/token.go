// Package supportlink holds what the CON10ER relay for remote support
// ("Fernsupport", 0.6.0) and the installations share: the vendor tokens the
// shop signs, the support codes and the messages on the control stream.
//
// The whole design is in docs/fernsupport.md. In short: an installation
// whose administrator grants remote support dials out to the relay
// (support.con10er.com) and registers the grant; the relay hands out a
// one-time support code. A member of the vendor's support signs in at the
// shop (con10er.com), enters the code there and gets a short-lived token
// signed with the shop's Ed25519 key. The relay and the installation both
// verify that token; only then does the installation open a "vendor" view
// for that person, and the relay forwards the browser's requests through
// the installation's own outbound connection.
package supportlink

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

// Token types and scopes.
const (
	// TokenType is the "typ" of the token header.
	TokenType = "c10-support+jwt"
	// Issuer is the "iss" every vendor token carries: the shop.
	Issuer = "con10er.com"
	// ScopeConnect lets one person connect to one grant (claim code).
	ScopeConnect = "connect"
	// ScopeList lets the shop list and look up the grants registered at the relay.
	ScopeList = "list"
	// ScopeAssist lets an installation call the shop's assistant endpoint
	// for the vendor's support person (0.8.0, claim code). The shop signs it
	// together with the connect token; it lives as long as the grant.
	ScopeAssist = "assist"
)

// MaxLifetime is the longest a connect or list token may live (exp - iat).
const MaxLifetime = 5 * time.Minute

// MaxAssistLifetime is the longest an assist token may live: the longest
// grant (7 days) and a little room for the time the shop needs to sign it.
const MaxAssistLifetime = 7*24*time.Hour + 10*time.Minute

// maxLifetime returns the longest lifetime of a token of scope.
func maxLifetime(scope string) time.Duration {
	if scope == ScopeAssist {
		return MaxAssistLifetime
	}
	return MaxLifetime
}

// ClockSkew is tolerated between the shop, the relay and the installation.
const ClockSkew = 30 * time.Second

// Claims are the claims of a vendor token. Every field is required unless
// marked otherwise.
type Claims struct {
	Iss   string `json:"iss"`
	Aud   string `json:"aud"`   // the relay's host name, e.g. support.con10er.com
	Sub   string `json:"sub"`   // the support person's e-mail address
	Name  string `json:"name"`  // their display name, e.g. "Marc Backes"
	Scope string `json:"scope"` // connect or list
	// Code is the support code the person entered (scope connect only).
	Code string `json:"code,omitempty"`
	// Customer is the shop's name for the customer (optional, shown in the
	// vendor's frame: "Fernsupport bei <Customer>").
	Customer string `json:"customer,omitempty"`
	// Ticket is the shop's ticket reference (optional, recorded in the audit log).
	Ticket string `json:"ticket,omitempty"`
	Iat    int64  `json:"iat"`
	Exp    int64  `json:"exp"`
	Jti    string `json:"jti"` // unique per token, 16 to 128 characters
}

type header struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid"`
}

// Keys are the shop's public keys by key ID.
type Keys map[string]ed25519.PublicKey

// KeyID is the ID of a public key: the first 8 bytes of its SHA-256, hex.
func KeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

// ParsePublicKey reads "ed25519:<base64 of 32 bytes>".
func ParsePublicKey(s string) (ed25519.PublicKey, error) {
	raw := strings.TrimPrefix(strings.TrimSpace(s), "ed25519:")
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("public key: ed25519:<base64 of 32 bytes> expected")
	}
	return ed25519.PublicKey(b), nil
}

// FormatPublicKey writes "ed25519:<base64>".
func FormatPublicKey(pub ed25519.PublicKey) string {
	return "ed25519:" + base64.StdEncoding.EncodeToString(pub)
}

// ParsePrivateKey reads "ed25519-private:<base64 of the 32-byte seed>".
func ParsePrivateKey(s string) (ed25519.PrivateKey, error) {
	raw := strings.TrimPrefix(strings.TrimSpace(s), "ed25519-private:")
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) != ed25519.SeedSize {
		return nil, errors.New("private key: ed25519-private:<base64 of the 32-byte seed> expected")
	}
	return ed25519.NewKeyFromSeed(b), nil
}

// FormatPrivateKey writes "ed25519-private:<base64 of the seed>".
func FormatPrivateKey(k ed25519.PrivateKey) string {
	return "ed25519-private:" + base64.StdEncoding.EncodeToString(k.Seed())
}

// ParseKeys reads a comma- or whitespace-separated list of public keys.
func ParseKeys(s string) (Keys, error) {
	out := Keys{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }) {
		k, err := ParsePublicKey(f)
		if err != nil {
			return nil, err
		}
		out[KeyID(k)] = k
	}
	return out, nil
}

var b64 = base64.RawURLEncoding

// Sign creates a token (the shop does this; the relay's dev command and the tests too).
func Sign(key ed25519.PrivateKey, c Claims) (string, error) {
	pub, ok := key.Public().(ed25519.PublicKey)
	if !ok {
		return "", errors.New("not an Ed25519 key")
	}
	h, err := json.Marshal(header{Alg: "EdDSA", Typ: TokenType, Kid: KeyID(pub)})
	if err != nil {
		return "", err
	}
	p, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	signing := b64.EncodeToString(h) + "." + b64.EncodeToString(p)
	return signing + "." + b64.EncodeToString(ed25519.Sign(key, []byte(signing))), nil
}

// Errors of Verify. The messages are safe to show.
var (
	ErrMalformed = errors.New("token malformed")
	ErrSignature = errors.New("token signature invalid")
	ErrExpired   = errors.New("token expired")
	ErrClaims    = errors.New("token claims invalid")
)

// MaxTokenSize bounds a token.
const MaxTokenSize = 4096

// Verify checks a token for audience aud and scope: signature by one of
// keys, issuer, audience, scope, lifetime (at most MaxLifetime, for assist
// tokens MaxAssistLifetime; not
// expired) and the form of every claim. It does not check that the jti is
// unused; callers remember the jti until exp.
func Verify(tok string, keys Keys, aud, scope string, now time.Time) (Claims, error) {
	if len(tok) > MaxTokenSize || len(keys) == 0 {
		return Claims{}, ErrMalformed
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return Claims{}, ErrMalformed
	}
	hb, err1 := b64.DecodeString(parts[0])
	pb, err2 := b64.DecodeString(parts[1])
	sig, err3 := b64.DecodeString(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return Claims{}, ErrMalformed
	}
	var h header
	if err := strictJSON(hb, &h); err != nil {
		return Claims{}, ErrMalformed
	}
	if h.Alg != "EdDSA" || h.Typ != TokenType {
		return Claims{}, ErrMalformed
	}
	key, ok := keys[h.Kid]
	if !ok || !ed25519.Verify(key, []byte(parts[0]+"."+parts[1]), sig) {
		return Claims{}, ErrSignature
	}
	var c Claims
	if err := strictJSON(pb, &c); err != nil {
		return Claims{}, ErrMalformed
	}
	iat, exp := time.Unix(c.Iat, 0), time.Unix(c.Exp, 0)
	switch {
	case c.Iss != Issuer, c.Aud != aud, c.Scope != scope:
		return Claims{}, ErrClaims
	case c.Exp <= c.Iat, exp.Sub(iat) > maxLifetime(scope):
		return Claims{}, ErrClaims
	case iat.After(now.Add(ClockSkew)):
		return Claims{}, ErrClaims
	case !now.Before(exp.Add(ClockSkew)):
		return Claims{}, ErrExpired
	}
	if err := checkClaims(&c, scope); err != nil {
		return Claims{}, err
	}
	return c, nil
}

func checkClaims(c *Claims, scope string) error {
	if n := len(c.Jti); n < 16 || n > 128 {
		return fmt.Errorf("%w: jti", ErrClaims)
	}
	if a, err := mail.ParseAddress(c.Sub); err != nil || a.Address != c.Sub || len(c.Sub) > 254 {
		return fmt.Errorf("%w: sub", ErrClaims)
	}
	if !printable(c.Name, 1, 100) || !printable(c.Customer, 0, 120) || !printable(c.Ticket, 0, 64) {
		return fmt.Errorf("%w: name, customer or ticket", ErrClaims)
	}
	switch scope {
	case ScopeConnect, ScopeAssist:
		code, ok := NormalizeCode(c.Code)
		if !ok {
			return fmt.Errorf("%w: code", ErrClaims)
		}
		c.Code = code
	case ScopeList:
		if c.Code != "" {
			return fmt.Errorf("%w: code", ErrClaims)
		}
	}
	return nil
}

// printable reports whether s is valid UTF-8 without control characters and
// between min and max runes long.
func printable(s string, minLen, maxLen int) bool {
	if !utf8.ValidString(s) {
		return false
	}
	n := utf8.RuneCountInString(strings.TrimSpace(s))
	if n < minLen || utf8.RuneCountInString(s) > maxLen {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == '\u2028' || r == '\u2029' {
			return false
		}
	}
	return true
}

func strictJSON(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return errors.New("trailing data")
	}
	return nil
}
