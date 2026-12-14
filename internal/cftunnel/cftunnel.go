// Package cftunnel runs a managed Cloudflare Tunnel per host (M29): hosts
// without a public IPv4 (DS-Lite, CGNAT, home servers) become reachable
// through an outbound connection from the host to Cloudflare.
//
// On a host with a tunnel, CON10ER runs one cloudflared container next to
// the managed proxy (package proxy). Both join the network con10er-tunnel;
// cloudflared forwards every request to the proxy's tunnel entry point
// (plain HTTP on port 8880, never published on the host), and the proxy
// routes it by hostname as usual. TLS for visitors terminates at Cloudflare.
//
// Two ways to set it up: with a tunnel token the user created in the
// Cloudflare dashboard (the public hostnames are configured there), or with
// a Cloudflare API token, with which CON10ER creates the tunnel, its ingress
// configuration and the DNS records (CNAME to <id>.cfargotunnel.com) for the
// hostnames of the proxy's routes itself.
package cftunnel

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/proxy"
)

// Names and labels of the managed tunnel.
const (
	// DefaultImage is cloudflared, pinned by the digest of its
	// multi-architecture index.
	DefaultImage = "cloudflare/cloudflared:2026.12.0@sha256:cfe98613e211b393c5dd7dfd7adc4d302a16d87d7601b5f193edf343cc1e0254"

	ContainerName = "con10er-tunnel"
	// NetworkName is shared by cloudflared and the proxy.
	NetworkName = "con10er-tunnel"

	RoleTunnel   = "tunnel"
	LabelHash    = "io.con10er.tunnel.hash"
	LabelVersion = "io.con10er.tunnel.version"
	LabelTunnel  = "io.con10er.tunnel.id"
)

// Modes of a tunnel.
const (
	ModeToken = "token"
	ModeAPI   = "api"
)

// OriginService is where cloudflared sends the requests: the tunnel entry
// point of the proxy on the shared network.
func OriginService() string {
	return "http://" + proxy.ContainerName + ":" + strconv.Itoa(proxy.TunnelPort)
}

// Token is the decoded content of a tunnel token.
type Token struct {
	AccountTag string `json:"a"`
	TunnelID   string `json:"t"`
	Secret     string `json:"s"`
	// Raw is the token as cloudflared expects it.
	Raw string `json:"-"`
}

var tokenRE = regexp.MustCompile(`eyJ[A-Za-z0-9+/_-]{20,}={0,2}`)

// ErrNoToken is returned when the input contains no tunnel token.
var ErrNoToken = errors.New("kein Tunnel-Token gefunden: Es beginnt mit eyJ und ist sehr lang")

// ParseToken finds a tunnel token in the input: the bare token or the
// command the Cloudflare dashboard shows (cloudflared service install …,
// docker run … --token …), and checks its content.
func ParseToken(input string) (Token, error) {
	raw := tokenRE.FindString(strings.TrimSpace(input))
	if raw == "" {
		return Token{}, ErrNoToken
	}
	var data []byte
	var err error
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if data, err = enc.DecodeString(raw); err == nil {
			break
		}
	}
	if err != nil {
		return Token{}, errors.New("das Tunnel-Token ist unvollständig oder beschädigt (Base64)")
	}
	var t Token
	if err := json.Unmarshal(data, &t); err != nil {
		return Token{}, errors.New("das ist kein Tunnel-Token von Cloudflare (Inhalt ist kein JSON)")
	}
	if t.AccountTag == "" || t.Secret == "" {
		return Token{}, errors.New("dem Tunnel-Token fehlen Konto oder Geheimnis; bitte das ganze Token kopieren")
	}
	if _, err := uuid.Parse(t.TunnelID); err != nil {
		return Token{}, errors.New("das Tunnel-Token enthält keine gültige Tunnel-ID")
	}
	t.Raw = raw
	return t, nil
}

// RouteTarget is <tunnel ID>.cfargotunnel.com, the CNAME target of the
// hostnames of a tunnel.
func RouteTarget(tunnelID string) string { return tunnelID + ".cfargotunnel.com" }

// Covers reports whether an ingress hostname (maybe a wildcard) serves host.
func Covers(rule, host string) bool {
	if rule == host {
		return true
	}
	if rest, ok := strings.CutPrefix(rule, "*."); ok {
		return strings.HasSuffix(host, "."+rest)
	}
	return false
}
