// Package gatecontrol connects CON10ER to GateControl, the optional public
// entrance (M25, M29): a client of the integration API
// (docs/gatecontrol-vertrag.md), the mapping of CON10ER routes to the
// declarative route specs, the managed gateway container per host and the
// proposal of its connection mode.
package gatecontrol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// APILevel is the level of the integration API this CON10ER speaks.
const APILevel = 1

// CapV02 marks the additions of contract V0.2 (§10): token info, requests
// per minute, gateway check, WAF and TLS for L4 routes, allowed targets.
// Without it CON10ER shows those values as unknown.
const CapV02 = "con10er-v0.2"

// basePath is the path of the integration API on the GateControl server.
const basePath = "/api/v1/integrations/con10er"

// Error codes of the integration API (contract §4).
const (
	CodeUnauthorized         = "unauthorized"
	CodeForbiddenScope       = "forbidden_scope"
	CodeInstallationMismatch = "installation_mismatch"
	CodeLicenseLimit         = "license_limit"
	CodeConflictDomain       = "conflict_domain"
	CodeConflictPort         = "conflict_port"
	CodeLockedField          = "locked_field"
	CodeInvalid              = "invalid"
	CodeNotFound             = "not_found"
	CodeGatewayOffline       = "gateway_offline"
)

// Error is an error answer of GateControl or a transport failure (Status 0).
type Error struct {
	Status  int `json:"-"`
	body    []byte
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
}

func (e *Error) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	if e.Code != "" {
		msg = e.Code + ": " + msg
	}
	if e.Field != "" {
		msg += " (" + e.Field + ")"
	}
	return "GateControl: " + msg
}

// IsCode reports whether err is a GateControl error with that code.
func IsCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

// Usage is a counted license value; Limit -1 means unlimited.
type Usage struct {
	Used  int `json:"used"`
	Limit int `json:"limit"`
}

// License are the license values GateControl reports.
type License struct {
	Plan              string `json:"plan"`
	APITokens         bool   `json:"api_tokens"`
	HTTPRoutes        Usage  `json:"http_routes"`
	L4Routes          Usage  `json:"l4_routes"`
	GatewayPeers      Usage  `json:"gateway_peers"`
	GatewayTCPRouting bool   `json:"gateway_tcp_routing"`
	RouteAuth         bool   `json:"route_auth"`
	WAF               bool   `json:"waf"`
}

// ACME are the certificate settings of GateControl (read only in CON10ER).
type ACME struct {
	Email   string `json:"email"`
	Staging bool   `json:"staging"`
}

// TokenInfo describes the calling integration token (V0.2).
type TokenInfo struct {
	CreatedAt  *time.Time `json:"created_at"`
	CreatedBy  string     `json:"created_by"`
	Scope      string     `json:"scope"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// Info is the answer of GET info.
type Info struct {
	GateControlVersion string   `json:"gatecontrol_version"`
	APILevel           int      `json:"api_level"`
	APILevelMin        int      `json:"api_level_min"`
	ServerURL          string   `json:"server_url"`
	PublicIPv4         string   `json:"public_ipv4"`
	PublicIPv6         string   `json:"public_ipv6"`
	WireGuardPort      int      `json:"wireguard_port"`
	InstallationID     *string  `json:"installation_id"`
	License            License  `json:"license"`
	Capabilities       []string `json:"capabilities"`
	ACME               ACME     `json:"acme"`
	UIURL              string   `json:"ui_url"`
	// Token is set from V0.2 on.
	Token *TokenInfo `json:"token,omitempty"`
}

// CheckLevel refuses a GateControl whose integration API this CON10ER
// cannot speak: it needs api_level >= 1 and accepts higher levels as long
// as level 1 is still supported (api_level_min <= 1).
func (i Info) CheckLevel() error {
	if i.APILevel < APILevel {
		return fmt.Errorf("GateControl %s spricht API-Level %d, CON10ER braucht mindestens %d (GateControl aktualisieren)",
			i.GateControlVersion, i.APILevel, APILevel)
	}
	if i.APILevelMin > APILevel {
		return fmt.Errorf("GateControl %s unterstützt API-Level %d nicht mehr (ältester: %d), CON10ER aktualisieren",
			i.GateControlVersion, APILevel, i.APILevelMin)
	}
	return nil
}

// HasCapability reports whether GateControl announces c (e.g. path-routes).
func (i Info) HasCapability(c string) bool {
	for _, x := range i.Capabilities {
		if x == c {
			return true
		}
	}
	return false
}

// Endpoint is where GateControl reaches a gateway in mode direct.
type Endpoint struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// Gateway is a container gateway as GateControl sees it.
type Gateway struct {
	ID           int        `json:"id"`
	ExternalRef  string     `json:"external_ref"`
	Name         string     `json:"name"`
	Transport    string     `json:"transport"`
	Endpoint     *Endpoint  `json:"endpoint,omitempty"`
	Paired       bool       `json:"paired"`
	Alive        bool       `json:"alive"`
	LastSeen     *time.Time `json:"last_seen,omitempty"`
	Version      string     `json:"version"`
	Capabilities []string   `json:"capabilities"`
	Networks     []string   `json:"networks"`
	LocalAddress *string    `json:"local_address,omitempty"`
	TunnelIP     *string    `json:"tunnel_ip,omitempty"`
	RouteCount   int        `json:"route_count"`
	ConfigHash   string     `json:"config_hash"`
	// RequestsPerMinute is the mean of the last 5 minutes (V0.2; nil: no log).
	RequestsPerMinute *float64 `json:"requests_per_minute,omitempty"`
}

// Pairing is the one-time code of a new gateway.
type Pairing struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
}

// GatewayInput creates or changes a gateway.
type GatewayInput struct {
	ExternalRef string    `json:"external_ref,omitempty"`
	Name        string    `json:"name,omitempty"`
	Transport   string    `json:"transport,omitempty"`
	Endpoint    *Endpoint `json:"endpoint,omitempty"`
}

// Target is host and port of a route target, as the gateway resolves it
// (Docker DNS).
type Target struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// PathSpec is a path entry of an HTTP route.
type PathSpec struct {
	Prefix      string `json:"prefix"`
	Target      Target `json:"target"`
	StripPrefix bool   `json:"strip_prefix"`
}

// HTTPSpec are the HTTP fields of a route spec.
type HTTPSpec struct {
	Target        Target     `json:"target"`
	Paths         []PathSpec `json:"paths"`
	BackendHTTPS  bool       `json:"backend_https"`
	HTTPSRedirect bool       `json:"https_redirect"`
	HSTS          bool       `json:"hsts"`
	MaxBodyMB     int        `json:"max_body_mb"`
	RouteLogin    bool       `json:"route_login"`
	IPAllow       []string   `json:"ip_allow"`
	// WAF is sent from V0.2 on (nil: not sent).
	WAF *bool `json:"waf,omitempty"`
}

// L4Spec are the fields of a TCP route.
type L4Spec struct {
	Protocol   string `json:"protocol"`
	ListenPort int    `json:"listen_port"`
	Target     Target `json:"target"`
	// TLS is none or terminate (V0.2; "" is not sent).
	TLS string `json:"tls,omitempty"`
}

// RouteSpec is one managed route in GateControl.
type RouteSpec struct {
	ExternalRef string    `json:"external_ref"`
	Domain      string    `json:"domain"`
	Type        string    `json:"type"`
	GatewayID   int       `json:"gateway_id"`
	Enabled     bool      `json:"enabled"`
	HTTP        *HTTPSpec `json:"http"`
	L4          *L4Spec   `json:"l4"`
}

// TLSState is the certificate state of a route.
type TLSState struct {
	Status   string     `json:"status"`
	NotAfter *time.Time `json:"not_after"`
}

// Route result statuses of PUT routes.
const (
	StatusApplied   = "applied"
	StatusUnchanged = "unchanged"
	StatusConflict  = "conflict"
	StatusError     = "error"
)

// RouteResult is the outcome of one route of PUT routes.
type RouteResult struct {
	ExternalRef string    `json:"external_ref"`
	ID          int       `json:"id"`
	Status      string    `json:"status"`
	Error       *Error    `json:"error"`
	TLS         *TLSState `json:"tls"`
	UIURL       string    `json:"ui_url"`
}

// SyncResult is the answer of PUT routes.
type SyncResult struct {
	ConfigHash string        `json:"config_hash"`
	Results    []RouteResult `json:"results"`
}

// Protection is what GateControl protects a route with (owned by GateControl).
type Protection struct {
	RouteAuth  *string `json:"route_auth"`
	WAF        bool    `json:"waf"`
	IPFilter   bool    `json:"ip_filter"`
	RateLimit  bool    `json:"rate_limit"`
	BotBlocker bool    `json:"bot_blocker"`
}

// RouteState is a managed route as GET routes returns it.
type RouteState struct {
	RouteSpec
	ID         int         `json:"id"`
	TLS        *TLSState   `json:"tls"`
	UIURL      string      `json:"ui_url"`
	Protection *Protection `json:"protection"`
}

// Certificate is the state of a certificate in GateControl.
type Certificate struct {
	Domain      string     `json:"domain"`
	Status      string     `json:"status"`
	Issuer      string     `json:"issuer"`
	NotAfter    *time.Time `json:"not_after"`
	Error       *string    `json:"error"`
	LastAttempt *time.Time `json:"last_attempt"`
}

// AccessEntry is one request of the access log.
type AccessEntry struct {
	TS         time.Time `json:"ts"`
	Domain     string    `json:"domain"`
	Path       string    `json:"path"`
	Status     int       `json:"status"`
	Method     string    `json:"method"`
	DurationMS int       `json:"duration_ms"`
	ClientIP   string    `json:"client_ip"`
	GatewayID  int       `json:"gateway_id"`
}

// Client talks to the integration API of one GateControl server.
type Client struct {
	// BaseURL is the URL of the GateControl server (https://gc.example.de).
	BaseURL string
	// Token is the integration token (gc_…).
	Token string
	// InstallationID identifies this CON10ER installation.
	InstallationID string
	// HTTP is the HTTP client (default: 20 s timeout).
	HTTP *http.Client
}

// NormalizeURL checks and normalizes the URL of a GateControl server:
// https (http only for loopback addresses, e.g. tests), no path, query or
// user info.
func NormalizeURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", errors.New("URL von GateControl ungültig (z. B. https://gc.example.de)")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return "", errors.New("URL von GateControl ohne Pfad, Anmeldedaten und Parameter angeben")
	}
	switch u.Scheme {
	case "https":
	case "http":
		ip := net.ParseIP(u.Hostname())
		if u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("GateControl nur über https anbinden")
		}
	default:
		return "", errors.New("URL von GateControl muss mit https:// beginnen")
	}
	return u.Scheme + "://" + u.Host, nil
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// do sends a request to path (below the server URL) and decodes the answer
// into out. installation adds the installation header.
func (c *Client) do(ctx context.Context, method, path string, body, out any, installation bool) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if installation && c.InstallationID != "" {
		req.Header.Set("X-Con10er-Installation", c.InstallationID)
	}
	res, err := c.httpClient().Do(req)
	if err != nil {
		return &Error{Code: "unreachable", Message: "nicht erreichbar: " + shortErr(err)}
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return &Error{Status: res.StatusCode, Code: "unreachable", Message: "Antwort abgebrochen: " + shortErr(err)}
	}
	if e := parseError(res.StatusCode, data); e != nil {
		return e
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return &Error{Status: res.StatusCode, Code: "bad_response", Message: "Antwort nicht lesbar: " + shortErr(err)}
	}
	return nil
}

// parseError reads an error answer: {"ok":false,"error":{code,message,field}}
// (integration API) or {"ok":false,"error":"<text>","code":"…","field":"…"}
// (other APIs of GateControl, e.g. pairing). nil when the answer is no error.
func parseError(status int, data []byte) *Error {
	var env struct {
		OK    *bool           `json:"ok"`
		Error json.RawMessage `json:"error"`
		Code  string          `json:"code"`
		Field string          `json:"field"`
	}
	_ = json.Unmarshal(data, &env)
	if status < 300 && (env.OK == nil || *env.OK) {
		return nil
	}
	e := &Error{Status: status, body: data}
	var obj Error
	var text string
	switch {
	case json.Unmarshal(env.Error, &obj) == nil && obj.Code != "":
		e.Code, e.Message, e.Field = obj.Code, obj.Message, obj.Field
	case json.Unmarshal(env.Error, &text) == nil && text != "":
		e.Code, e.Message, e.Field = env.Code, text, env.Field
		if e.Code == "" {
			e.Code = text
		}
	}
	if e.Code == "" {
		e.Code = "http_" + strconv.Itoa(status)
		e.Message = strings.TrimSpace(string(data[:min(len(data), 200)]))
	}
	return e
}

func shortErr(err error) string {
	msg := err.Error()
	if i := strings.LastIndex(msg, ": "); i >= 0 && len(msg) > 160 {
		msg = msg[i+2:]
	}
	return msg
}

// Register binds the token to this installation (idempotent).
func (c *Client) Register(ctx context.Context, name, version string) error {
	body := map[string]string{"installation_id": c.InstallationID, "name": name, "con10er_version": version}
	return c.do(ctx, http.MethodPost, basePath+"/register", body, nil, false)
}

// Info reads version, addresses, license and capabilities.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var out Info
	err := c.do(ctx, http.MethodGet, basePath+"/info", nil, &out, false)
	return out, err
}

// Gateways lists the gateways of this installation.
func (c *Client) Gateways(ctx context.Context) ([]Gateway, error) {
	var out struct {
		Gateways []Gateway `json:"gateways"`
	}
	err := c.do(ctx, http.MethodGet, basePath+"/gateways", nil, &out, true)
	return out.Gateways, err
}

// CreateGateway creates the gateway of a host, or returns the existing one
// for the same external_ref, with a new pairing code.
func (c *Client) CreateGateway(ctx context.Context, in GatewayInput) (Gateway, Pairing, error) {
	var out struct {
		Gateway Gateway `json:"gateway"`
		Pairing Pairing `json:"pairing"`
	}
	err := c.do(ctx, http.MethodPost, basePath+"/gateways", in, &out, true)
	return out.Gateway, out.Pairing, err
}

// UpdateGateway changes transport, endpoint or name of a gateway. A
// changed transport comes with a new pairing code (contract §8.4).
func (c *Client) UpdateGateway(ctx context.Context, id int, in GatewayInput) (Gateway, *Pairing, error) {
	var out struct {
		Gateway *Gateway `json:"gateway"`
		Pairing *Pairing `json:"pairing"`
	}
	raw := map[string]json.RawMessage{}
	if err := c.do(ctx, http.MethodPatch, basePath+"/gateways/"+strconv.Itoa(id), in, &raw, true); err != nil {
		return Gateway{}, nil, err
	}
	b, _ := json.Marshal(raw)
	_ = json.Unmarshal(b, &out)
	var g Gateway
	if out.Gateway != nil {
		g = *out.Gateway
	} else {
		_ = json.Unmarshal(b, &g)
	}
	if out.Pairing != nil && out.Pairing.Code == "" {
		out.Pairing = nil
	}
	return g, out.Pairing, nil
}

// CheckResult is the answer of POST gateways/:id/check (V0.2).
type CheckResult struct {
	OK          bool `json:"ok"`
	GCToGateway struct {
		OK        bool    `json:"ok"`
		LatencyMS int     `json:"latency_ms"`
		Error     *string `json:"error"`
	} `json:"gc_to_gateway"`
	PortReachable *struct {
		OK    bool    `json:"ok"`
		Error *string `json:"error"`
	} `json:"port_reachable"`
	Probe struct {
		OK     bool    `json:"ok"`
		Status int     `json:"status"`
		Error  *string `json:"error"`
	} `json:"probe"`
}

// CheckGateway lets GateControl test the way to a gateway (management
// call, port of mode direct, probe through the HTTP proxy). An offline
// gateway answers 503 gateway_offline with the result; it is returned
// together with the error.
func (c *Client) CheckGateway(ctx context.Context, id int) (CheckResult, error) {
	var out CheckResult
	err := c.do(ctx, http.MethodPost, basePath+"/gateways/"+strconv.Itoa(id)+"/check", map[string]any{}, &out, true)
	var e *Error
	if errors.As(err, &e) && e.Code == CodeGatewayOffline && len(e.body) > 0 {
		_ = json.Unmarshal(e.body, &out)
	}
	return out, err
}

// DeleteGateway removes a gateway and all managed routes through it.
func (c *Client) DeleteGateway(ctx context.Context, id int) error {
	return c.do(ctx, http.MethodDelete, basePath+"/gateways/"+strconv.Itoa(id), nil, nil, true)
}

// Pair redeems a pairing code at the public pairing endpoint and returns
// the content of gateway.env (profile container).
func (c *Client) Pair(ctx context.Context, code string) ([]byte, error) {
	b, _ := json.Marshal(map[string]string{"code": code, "profile": "container"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/api/v1/gateway/pair", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.httpClient().Do(req)
	if err != nil {
		return nil, &Error{Code: "unreachable", Message: "Kopplung: " + shortErr(err)}
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, &Error{Code: "unreachable", Message: "Kopplung: " + shortErr(err)}
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		// {"ok":true,"envContent":"…"}; errors {"ok":false,"error":"invalid_or_expired"}.
		if e := parseError(res.StatusCode, trimmed); e != nil {
			e.Message = "Kopplung abgelehnt: " + e.Message
			return nil, e
		}
		var env struct {
			EnvContent string `json:"envContent"`
			Env        string `json:"env"`
		}
		if err := json.Unmarshal(trimmed, &env); err != nil {
			return nil, &Error{Status: res.StatusCode, Code: "bad_response", Message: "Kopplung: Antwort nicht lesbar"}
		}
		data = []byte(env.EnvContent)
		if env.EnvContent == "" {
			data = []byte(env.Env)
		}
	} else if res.StatusCode >= 300 {
		return nil, &Error{Status: res.StatusCode, Code: "pair_failed", Message: strings.TrimSpace(string(trimmed[:min(len(trimmed), 200)]))}
	}
	if err := ValidateEnvFile(data); err != nil {
		return nil, err
	}
	return data, nil
}

// ValidateEnvFile checks that data looks like a gateway.env: KEY=value
// lines (comments and blank lines allowed) with GC_SERVER_URL.
func ValidateEnvFile(data []byte) error {
	found := false
	for _, l := range strings.Split(string(data), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		k, _, ok := strings.Cut(l, "=")
		if !ok || k == "" || strings.ContainsAny(k, " \t") {
			return &Error{Code: "bad_response", Message: "gateway.env der Kopplung nicht lesbar"}
		}
		if k == "GC_SERVER_URL" {
			found = true
		}
	}
	if !found {
		return &Error{Code: "bad_response", Message: "gateway.env der Kopplung ohne GC_SERVER_URL"}
	}
	return nil
}

// PutRoutes replaces the whole set of managed routes of this installation.
func (c *Client) PutRoutes(ctx context.Context, specs []RouteSpec) (SyncResult, error) {
	if specs == nil {
		specs = []RouteSpec{}
	}
	var out SyncResult
	err := c.do(ctx, http.MethodPut, basePath+"/routes", map[string]any{"routes": specs}, &out, true)
	return out, err
}

// Routes lists the managed routes with certificate and protection state.
func (c *Client) Routes(ctx context.Context) ([]RouteState, error) {
	var out struct {
		Routes []RouteState `json:"routes"`
	}
	err := c.do(ctx, http.MethodGet, basePath+"/routes", nil, &out, true)
	return out.Routes, err
}

// Certificates lists the certificates of the domains of this installation.
func (c *Client) Certificates(ctx context.Context) ([]Certificate, error) {
	var out struct {
		Certificates []Certificate `json:"certificates"`
	}
	err := c.do(ctx, http.MethodGet, basePath+"/certificates", nil, &out, true)
	return out.Certificates, err
}

// RetryCertificate asks GateControl to try the certificate of domain again.
func (c *Client) RetryCertificate(ctx context.Context, domain string) error {
	return c.do(ctx, http.MethodPost, basePath+"/certificates/"+url.PathEscape(domain)+"/retry", nil, nil, true)
}

// AccessLog returns requests of the domains of this installation since a
// point in time (zero: GateControl's default), at most limit (≤ 1000).
func (c *Client) AccessLog(ctx context.Context, since time.Time, limit int) ([]AccessEntry, error) {
	q := url.Values{}
	if !since.IsZero() {
		q.Set("since", since.UTC().Format(time.RFC3339))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(min(limit, 1000)))
	}
	path := basePath + "/access-log"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out struct {
		Entries []AccessEntry `json:"entries"`
	}
	err := c.do(ctx, http.MethodGet, path, nil, &out, true)
	return out.Entries, err
}
