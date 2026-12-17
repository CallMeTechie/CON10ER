// Package oauth holds the protocol pieces of the OAuth 2.1 authorization
// server of CON10ER that need no database: Client ID Metadata Documents
// (draft-ietf-oauth-client-id-metadata-document), redirect URI matching,
// PKCE and the token formats. The HTTP endpoints live in internal/server.
package oauth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/url"
	"strings"
)

// Token prefixes make leaked tokens easy to recognise. API tokens of
// service accounts use c10t_ (internal/auth).
const (
	AccessPrefix  = "c10o_"
	RefreshPrefix = "c10r_"
	CodePrefix    = "c10c_"
)

// Scope is the one scope of the MCP server: everything the chosen service
// account may do. OfflineAccess is accepted for clients that ask for refresh
// tokens explicitly.
const (
	Scope         = "mcp"
	OfflineAccess = "offline_access"
)

// NewSecret returns a random token with prefix (256 bits).
func NewSecret(prefix string) string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

// Hash is the stored form of codes and tokens.
func Hash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// ValidChallenge reports whether c looks like an S256 code challenge
// (base64url of 32 bytes).
func ValidChallenge(c string) bool {
	if len(c) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(c)
	return err == nil
}

// VerifyPKCE checks verifier against an S256 challenge (RFC 7636 4.6).
func VerifyPKCE(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	for _, r := range verifier {
		if !unreserved(r) {
			return false
		}
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}

// unreserved reports whether r may appear in a code verifier (RFC 7636 4.1).
func unreserved(r rune) bool {
	switch {
	case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		return true
	}
	return strings.ContainsRune("-._~", r)
}

// IsLoopbackHost reports whether host (without port) is a loopback name or
// address.
func IsLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// ValidRedirectURI checks a registered redirect URI: absolute, no fragment
// or user info, and either https or http on a loopback host (MCP
// authorization, Communication Security).
func ValidRedirectURI(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Fragment != "" || u.User != nil || u.Host == "" || u.Opaque != "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		return IsLoopbackHost(u.Hostname())
	}
	return false
}

// MatchRedirect reports whether requested equals one of the registered
// redirect URIs (simple string comparison). Only for http loopback URIs the
// port is ignored, because native clients bind a random port (RFC 8252
// 7.3, RFC 9700 4.1.3); the host name must still be the same.
func MatchRedirect(registered []string, requested string) bool {
	for _, r := range registered {
		if r == requested {
			return true
		}
	}
	q, err := url.Parse(requested)
	if err != nil || q.Scheme != "http" || !IsLoopbackHost(q.Hostname()) || q.User != nil || q.Fragment != "" {
		return false
	}
	for _, r := range registered {
		u, err := url.Parse(r)
		if err != nil || u.Scheme != "http" || !IsLoopbackHost(u.Hostname()) {
			continue
		}
		if strings.EqualFold(u.Hostname(), q.Hostname()) && u.EscapedPath() == q.EscapedPath() && u.RawQuery == q.RawQuery {
			return true
		}
	}
	return false
}

// OnlyLoopback reports whether every redirect URI points to the own device.
func OnlyLoopback(uris []string) bool {
	if len(uris) == 0 {
		return false
	}
	for _, s := range uris {
		u, err := url.Parse(s)
		if err != nil || !IsLoopbackHost(u.Hostname()) {
			return false
		}
	}
	return true
}

// CanonicalResource normalises a resource indicator for comparison:
// lowercase scheme and host, no trailing slash, no fragment. It returns ""
// for values that are no absolute http(s) URL.
func CanonicalResource(s string) string {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Host == "" || u.Fragment != "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http" &&
		!strings.EqualFold(u.Scheme, "https") && !strings.EqualFold(u.Scheme, "http")) {
		return ""
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u.String()
}

// GrantedScope returns the scopes a request gets: always mcp, plus
// offline_access when asked for. Unknown scopes are ignored rather than
// refused, so clients that send their own defaults still work.
func GrantedScope(requested string) string {
	if strings.Contains(" "+requested+" ", " "+OfflineAccess+" ") {
		return Scope + " " + OfflineAccess
	}
	return Scope
}
