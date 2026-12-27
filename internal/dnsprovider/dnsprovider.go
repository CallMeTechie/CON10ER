// Package dnsprovider talks to the APIs of DNS providers (M28): check an API
// token, read and set the records of a name (e.g. the wildcard *.example.de
// or _acme-challenge TXT records) and keep A/AAAA records current (DynDNS).
//
// Names are relative to the zone: "@" is the zone itself, "*" the wildcard.
// The API endpoints are fixed; BaseURL exists for tests only.
package dnsprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Provider kinds.
const (
	Cloudflare = "cloudflare"
	Hetzner    = "hetzner"
	INWX       = "inwx"
	IONOS      = "ionos"
	DeSEC      = "desec"
	OVH        = "ovh"
	Strato     = "strato" // no API: instructions only
	Other      = "other"  // no API: instructions only
)

// Kinds lists the providers in the order of the interface.
var Kinds = []string{Cloudflare, Hetzner, INWX, IONOS, OVH, Strato, DeSEC, Other}

// HasAPI reports whether CON10ER can change records of kind via an API.
func HasAPI(kind string) bool {
	return kind == Cloudflare || kind == Hetzner || kind == INWX || kind == IONOS || kind == DeSEC || kind == OVH
}

// Provider changes records of one zone.
type Provider interface {
	// Verify checks the token and access to the zone; it returns a short
	// description of what the token may do.
	Verify(ctx context.Context) (string, error)
	// Get returns the values of name/type ("" values when none).
	Get(ctx context.Context, name, typ string) ([]string, error)
	// Set replaces the values of name/type.
	Set(ctx context.Context, name, typ string, values []string, ttl int) error
	// Delete removes all records of name/type.
	Delete(ctx context.Context, name, typ string) error
	// Add adds one value to name/type and Remove takes one away. Other
	// values under the name stay as they are, so several ACME challenges
	// and TXT records of others live side by side. A value that is already
	// there (or already gone) is no error.
	Add(ctx context.Context, name, typ, value string, ttl int) error
	Remove(ctx context.Context, name, typ, value string) error
}

// ZoneLister is a provider that can list the zones its access sees. The
// zone it was created for does not matter and may be empty.
type ZoneLister interface {
	Zones(ctx context.Context) ([]string, error)
}

// Reason says what is wrong with an access, for a precise message.
type Reason string

// Reasons of a refused request.
const (
	ReasonAccess Reason = "access" // token wrong, expired or not activated
	ReasonZone   Reason = "zone"   // the access does not see the zone
	ReasonRight  Reason = "right"  // the access lacks a right
)

// AccessError is a refusal with a known reason.
type AccessError struct {
	Reason  Reason
	Message string
}

func (e *AccessError) Error() string { return e.Message }

// ReasonOf returns why a provider refused a request, "" when unknown.
func ReasonOf(err error) Reason {
	var ac *AccessError
	if errors.As(err, &ac) {
		return ac.Reason
	}
	var ae *APIError
	if errors.As(err, &ae) {
		switch ae.Status {
		case http.StatusUnauthorized:
			return ReasonAccess
		case http.StatusForbidden:
			return ReasonRight
		}
	}
	return ""
}

func zoneError(format string, args ...any) error {
	return &AccessError{Reason: ReasonZone, Message: fmt.Sprintf(format, args...)}
}

// Options for New.
type Options struct {
	// BaseURL replaces the API endpoint (tests).
	BaseURL string
	Client  *http.Client
}

// ErrNoAPI is returned for providers without an API.
var ErrNoAPI = errors.New("für diesen Anbieter gibt es keine API-Anbindung, die Einträge setzt du selbst")

// New returns the client of a provider for zone (e.g. example.de).
func New(kind, token, zone string, o Options) (Provider, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("API-Token fehlt")
	}
	zone = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(zone)), ".")
	if o.Client == nil {
		o.Client = &http.Client{Timeout: 20 * time.Second}
	}
	b := base{client: o.Client, zone: zone}
	switch kind {
	case Cloudflare:
		b.url = or(o.BaseURL, "https://api.cloudflare.com/client/v4")
		b.header = map[string]string{"Authorization": "Bearer " + token}
		return &cloudflare{base: b}, nil
	case Hetzner:
		b.url = or(o.BaseURL, "https://api.hetzner.cloud/v1")
		b.header = map[string]string{"Authorization": "Bearer " + token}
		return &hetzner{base: b}, nil
	case IONOS:
		b.url = or(o.BaseURL, "https://api.hosting.ionos.com/dns/v1")
		b.header = map[string]string{"X-API-Key": token}
		return &ionos{base: b}, nil
	case DeSEC:
		b.url = or(o.BaseURL, "https://desec.io/api/v1")
		b.header = map[string]string{"Authorization": "Token " + token}
		return &desec{base: b}, nil
	case INWX:
		user, pass, ok := strings.Cut(token, ":")
		if !ok || user == "" || pass == "" {
			return nil, errors.New("INWX: Benutzername und Passwort als benutzer:passwort angeben")
		}
		b.url = or(o.BaseURL, "https://api.domrobot.com/jsonrpc/")
		return &inwx{base: b, user: user, pass: pass}, nil
	case OVH:
		return newOVH(b, token, o.BaseURL)
	}
	return nil, ErrNoAPI
}

func or(a, b string) string {
	if a != "" {
		return strings.TrimRight(a, "/")
	}
	return b
}

// FQDN returns the absolute name (without trailing dot) of a relative name.
func FQDN(name, zone string) string {
	name = strings.TrimSpace(name)
	if name == "" || name == "@" {
		return zone
	}
	return strings.TrimSuffix(name, ".") + "." + zone
}

// APIError is an error answer of a provider.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	switch e.Status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Sprintf("Token ungültig oder ohne Rechte (%d): %s", e.Status, e.Message)
	case http.StatusNotFound:
		return "nicht gefunden: " + e.Message
	}
	return fmt.Sprintf("Anbieter antwortet mit %d: %s", e.Status, e.Message)
}

// IsNotFound reports a 404 of the provider.
func IsNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

type base struct {
	client *http.Client
	url    string
	header map[string]string
	zone   string
}

// do sends a JSON request and decodes the JSON answer into out.
func (b *base) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.url+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range b.header {
		req.Header.Set(k, v)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("keine Verbindung zum Anbieter: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return &APIError{Status: resp.StatusCode, Message: errorText(raw)}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("unerwartete Antwort des Anbieters: %w", err)
		}
	}
	return nil
}

// errorText extracts a short message from an error body.
func errorText(raw []byte) string {
	var v struct {
		Message string `json:"message"`
		Detail  string `json:"detail"`
		Error   any    `json:"error"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(raw, &v) == nil {
		switch {
		case v.Message != "":
			return v.Message
		case v.Detail != "":
			return v.Detail
		case len(v.Errors) > 0:
			return v.Errors[0].Message
		case v.Error != nil:
			if m, ok := v.Error.(map[string]any); ok {
				if s, ok := m["message"].(string); ok {
					return s
				}
			}
			return fmt.Sprint(v.Error)
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func quoteTXT(typ, v string) string {
	if typ == "TXT" && !strings.HasPrefix(v, `"`) {
		return `"` + strings.ReplaceAll(v, `"`, `\"`) + `"`
	}
	return v
}

func unquoteTXT(typ, v string) string {
	if typ == "TXT" && len(v) >= 2 && strings.HasPrefix(v, `"`) && strings.HasSuffix(v, `"`) {
		// "a" "b" -> ab
		parts := strings.Split(v[1:len(v)-1], `" "`)
		return strings.ReplaceAll(strings.Join(parts, ""), `\"`, `"`)
	}
	return v
}

// hostValues writes host names (NS, CNAME) the way a provider expects
// them: absolute with trailing dot or without.
func hostValues(typ string, values []string, dot bool) []string {
	if typ != "NS" && typ != "CNAME" {
		return values
	}
	out := make([]string, 0, len(values))
	for _, v := range values {
		v = strings.TrimSuffix(strings.TrimSpace(v), ".")
		if dot {
			v += "."
		}
		out = append(out, v)
	}
	return out
}

// readHost removes the trailing dot of host names read from a provider.
func readHost(typ, v string) string {
	if typ == "NS" || typ == "CNAME" {
		return strings.TrimSuffix(v, ".")
	}
	return v
}

func sorted(v []string) []string {
	out := slices.Clone(v)
	slices.Sort(out)
	return out
}

// doCookie posts a JSON-RPC request and keeps the session cookie.
func (b *base) doCookie(ctx context.Context, in, out any, cookie *string) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range b.header {
		req.Header.Set(k, v)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("keine Verbindung zum Anbieter: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return &APIError{Status: resp.StatusCode, Message: errorText(body)}
	}
	for _, c := range resp.Cookies() {
		if c.Name == "domrobot" {
			*cookie = c.Name + "=" + c.Value
		}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("unerwartete Antwort des Anbieters: %w", err)
	}
	return nil
}
