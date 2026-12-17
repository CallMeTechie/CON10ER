// Package notify delivers notifications to user-configured channels:
// generic webhooks, ntfy, Gotify, Slack, Discord, Microsoft Teams, Matrix
// and e-mail (SMTP).
//
// A channel is configured with a kind and a JSON document. Fields that hold
// credentials (tokens, passwords, webhook URLs that embed a token) are
// marked as secret: the server stores them separately and encrypted, and
// passes them to New as a map keyed by their JSON field name. SecretFields
// and SplitSecrets help to keep the two apart.
//
// HTTP channels use the *http.Client given in Options, which the server
// creates with netguard so that user-supplied URLs cannot reach private
// networks. Errors never contain secret values: URLs are reduced to scheme
// and host, and response bodies are truncated and scrubbed.
package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/callmetechie/con10er/internal/netguard"
)

// Severity of a message.
type Severity string

// Severities in ascending order.
const (
	SeverityInfo     Severity = "info"
	SeverityWarning  Severity = "warning"
	SeverityError    Severity = "error"
	SeverityCritical Severity = "critical"
)

// Rank orders severities; unknown values rank 0, below info.
func (s Severity) Rank() int {
	switch s {
	case SeverityInfo:
		return 1
	case SeverityWarning:
		return 2
	case SeverityError:
		return 3
	case SeverityCritical:
		return 4
	}
	return 0
}

// Valid reports whether s is one of the defined severities.
func (s Severity) Valid() bool { return s.Rank() > 0 }

// Message is one notification.
type Message struct {
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	Severity    Severity  `json:"severity"`
	Event       string    `json:"event"`                 // e.g. "job.failed", "scan.critical"
	Environment string    `json:"environment,omitempty"` // display name
	Link        string    `json:"link,omitempty"`        // deep link into the UI
	Time        time.Time `json:"time"`
}

// Sender delivers messages to one channel.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// Options are the dependencies of senders.
type Options struct {
	// HTTPClient is used by all HTTP channels. nil: a netguard client with
	// the strictest policy and a 15 s timeout.
	HTTPClient *http.Client
	// DialContext opens SMTP connections. nil: a netguard dialer with the
	// strictest policy. The server passes a dialer with the same policy as
	// its HTTP client.
	DialContext func(ctx context.Context, network, address string) (net.Conn, error)
	// TLSConfig is cloned for SMTP connections (e.g. to add a private CA).
	// ServerName is always set to the configured host.
	TLSConfig *tls.Config
	// UserAgent for HTTP requests. Default "con10er".
	UserAgent string
	// Now returns the current time (signatures, Date header). Default time.Now.
	Now func() time.Time
}

func (o Options) withDefaults() Options {
	if o.HTTPClient == nil {
		o.HTTPClient = netguard.HTTPClient(netguard.Policy{}, 15*time.Second)
	}
	if o.DialContext == nil {
		d := &netguard.Dialer{}
		o.DialContext = d.DialContext
	}
	if o.UserAgent == "" {
		o.UserAgent = "con10er"
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return o
}

// channel is implemented by every config struct.
type channel interface {
	Validate() error
	sender(o Options) Sender
}

var kinds = map[string]func() channel{
	"webhook": func() channel { return &WebhookConfig{} },
	"ntfy":    func() channel { return &NtfyConfig{} },
	"gotify":  func() channel { return &GotifyConfig{} },
	"slack":   func() channel { return &SlackConfig{} },
	"discord": func() channel { return &DiscordConfig{} },
	"teams":   func() channel { return &TeamsConfig{} },
	"matrix":  func() channel { return &MatrixConfig{} },
	"email":   func() channel { return &EmailConfig{} },

	KindUserEmail: func() channel { return &UserEmailConfig{} },
}

// Kinds returns the supported channel kinds, sorted.
func Kinds() []string {
	out := make([]string, 0, len(kinds))
	for k := range kinds {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ErrUnknownKind is returned for unsupported channel kinds.
var ErrUnknownKind = errors.New("unknown notification channel kind")

func newChannel(kind string) (channel, error) {
	f, ok := kinds[kind]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKind, kind)
	}
	return f(), nil
}

// SecretFields returns the JSON names of the secret fields of a kind.
func SecretFields(kind string) []string {
	ch, err := newChannel(kind)
	if err != nil {
		return nil
	}
	var out []string
	t := reflect.TypeOf(ch).Elem()
	for i := range t.NumField() {
		f := t.Field(i)
		if f.Tag.Get("secret") == "true" {
			out = append(out, jsonName(f))
		}
	}
	return out
}

func jsonName(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	if name == "" {
		return f.Name
	}
	return name
}

// SplitSecrets takes a configuration as entered by a user (secrets
// included) and separates it into the public configuration and the secret
// values. Empty secret values are dropped, so that an update form can leave
// a secret blank to keep the stored value.
func SplitSecrets(kind string, combined []byte) (config []byte, secrets map[string]string, err error) {
	if _, err := newChannel(kind); err != nil {
		return nil, nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(combined, &m); err != nil {
		return nil, nil, fmt.Errorf("invalid %s configuration: %w", kind, err)
	}
	secrets = map[string]string{}
	for _, name := range SecretFields(kind) {
		raw, ok := m[name]
		if !ok {
			continue
		}
		delete(m, name)
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, nil, fmt.Errorf("invalid %s configuration: %s must be a string", kind, name)
		}
		if s != "" {
			secrets[name] = s
		}
	}
	config, err = json.Marshal(m)
	return config, secrets, err
}

// decode builds the config struct of a kind from public JSON and secrets.
func decode(kind string, config []byte, secrets map[string]string) (channel, error) {
	ch, err := newChannel(kind)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(config)) == 0 {
		config = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(config))
	dec.DisallowUnknownFields()
	if err := dec.Decode(ch); err != nil {
		return nil, fmt.Errorf("invalid %s configuration: %w", kind, err)
	}
	v := reflect.ValueOf(ch).Elem()
	t := v.Type()
	byName := map[string]int{}
	for i := range t.NumField() {
		if t.Field(i).Tag.Get("secret") == "true" {
			byName[jsonName(t.Field(i))] = i
		}
	}
	for name, val := range secrets {
		i, ok := byName[name]
		if !ok {
			return nil, fmt.Errorf("invalid %s configuration: unknown secret %q", kind, name)
		}
		v.Field(i).SetString(val)
	}
	if err := ch.Validate(); err != nil {
		return nil, fmt.Errorf("invalid %s configuration: %w", kind, err)
	}
	return ch, nil
}

// Validate checks a configuration without creating a sender.
func Validate(kind string, config []byte, secrets map[string]string) error {
	_, err := decode(kind, config, secrets)
	return err
}

// New creates a sender for a channel.
func New(kind string, config []byte, secrets map[string]string, opts Options) (Sender, error) {
	ch, err := decode(kind, config, secrets)
	if err != nil {
		return nil, err
	}
	return ch.sender(opts.withDefaults()), nil
}

// HTTPError is returned when a channel answers with a non-2xx status.
type HTTPError struct {
	Kind       string
	StatusCode int
	Body       string // truncated and scrubbed of secrets
}

func (e *HTTPError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("notify %s: HTTP %d", e.Kind, e.StatusCode)
	}
	return fmt.Sprintf("notify %s: HTTP %d: %s", e.Kind, e.StatusCode, e.Body)
}

const maxErrorBody = 300

// httpSender holds what all HTTP channels share.
type httpSender struct {
	kind    string
	client  *http.Client
	ua      string
	secrets []string // values scrubbed from error messages
}

func newHTTPSender(kind string, o Options, secrets ...string) httpSender {
	var s []string
	for _, v := range secrets {
		// Very short values would garble messages more than they protect.
		if len(v) >= 6 {
			s = append(s, v)
			if u, err := url.Parse(v); err == nil && u.Host != "" {
				// Also scrub the path and query, which hold the token.
				if p := u.EscapedPath(); len(p) > 1 {
					s = append(s, p)
				}
				if u.RawQuery != "" {
					s = append(s, u.RawQuery)
				}
			}
		}
	}
	// Longest first, so that a whole URL is replaced before its parts.
	sort.Slice(s, func(i, j int) bool { return len(s[i]) > len(s[j]) })
	return httpSender{kind: kind, client: o.HTTPClient, ua: o.UserAgent, secrets: s}
}

func (h httpSender) scrub(s string) string {
	for _, v := range h.secrets {
		s = strings.ReplaceAll(s, v, "[redacted]")
	}
	return s
}

// do sends body as JSON and checks the status.
func (h httpSender) do(ctx context.Context, method, target string, body any, header http.Header) error {
	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("notify %s: %w", h.kind, err)
	}
	return h.doRaw(ctx, method, target, data, header)
}

func (h httpSender) doRaw(ctx context.Context, method, target string, data []byte, header http.Header) error {
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("notify %s: invalid request to %s", h.kind, redactURL(target))
	}
	for k, vs := range header {
		req.Header[k] = vs
	}
	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", h.ua)
	resp, err := h.client.Do(req)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return fmt.Errorf("notify %s: %s %s: %s", h.kind, method, redactURL(target), h.scrub(err.Error()))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	return &HTTPError{Kind: h.kind, StatusCode: resp.StatusCode, Body: h.scrub(truncate(strings.TrimSpace(string(b)), maxErrorBody))}
}

// redactURL keeps only scheme and host of a URL.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "[url]"
	}
	return u.Scheme + "://" + u.Host
}

// truncate shortens s to at most n bytes without splitting a UTF-8 rune.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// validateURL checks a channel URL.
func validateURL(field, raw string) error {
	if raw == "" {
		return fmt.Errorf("%s is required", field)
	}
	if _, err := netguard.ValidateURL(raw, "https", "http"); err != nil {
		return fmt.Errorf("%s: %w", field, err)
	}
	return nil
}

// validatePriorities checks a severity → priority map.
func validatePriorities(p map[Severity]int, lo, hi int) error {
	for s, v := range p {
		if !s.Valid() {
			return fmt.Errorf("priorities: unknown severity %q", s)
		}
		if v < lo || v > hi {
			return fmt.Errorf("priorities: %s must be between %d and %d", s, lo, hi)
		}
	}
	return nil
}

func priority(custom map[Severity]int, defaults map[Severity]int, s Severity) int {
	if v, ok := custom[s]; ok {
		return v
	}
	if v, ok := defaults[s]; ok {
		return v
	}
	return defaults[SeverityInfo]
}

// title returns the message title or a fallback.
func title(m Message) string {
	if t := strings.TrimSpace(m.Title); t != "" {
		return t
	}
	if m.Event != "" {
		return m.Event
	}
	return "CON10ER"
}

// severityOrInfo returns a valid severity.
func severityOrInfo(s Severity) Severity {
	if s.Valid() {
		return s
	}
	return SeverityInfo
}

// details renders event, environment and time as text lines.
func details(m Message) []string {
	var out []string
	out = append(out, "Severity: "+string(severityOrInfo(m.Severity)))
	if m.Event != "" {
		out = append(out, "Event: "+m.Event)
	}
	if m.Environment != "" {
		out = append(out, "Environment: "+m.Environment)
	}
	if !m.Time.IsZero() {
		out = append(out, "Time: "+m.Time.UTC().Format(time.RFC3339))
	}
	return out
}

// plainText renders a message as plain text for channels without markup.
func plainText(m Message) string {
	var b strings.Builder
	if m.Body != "" {
		b.WriteString(m.Body)
		b.WriteString("\n\n")
	}
	b.WriteString(strings.Join(details(m), "\n"))
	if m.Link != "" {
		b.WriteString("\n")
		b.WriteString(m.Link)
	}
	return b.String()
}

// stamp fills in the time if it is missing.
func stamp(m Message, now func() time.Time) Message {
	if m.Time.IsZero() {
		m.Time = now()
	}
	m.Severity = severityOrInfo(m.Severity)
	m.Link = safeLink(m.Link)
	return m
}

// safeLink returns link if it is an absolute http(s) URL, else "".
func safeLink(link string) string {
	if link == "" {
		return ""
	}
	if _, err := netguard.ValidateURL(link, "https", "http"); err != nil {
		return ""
	}
	return link
}
