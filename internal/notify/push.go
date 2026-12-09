package notify

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// NtfyConfig publishes to an ntfy server (https://ntfy.sh or self-hosted)
// using its JSON publishing API.
type NtfyConfig struct {
	// Server is the base URL; default https://ntfy.sh.
	Server string `json:"server,omitempty"`
	// Topic is secret because on a shared server whoever knows the topic
	// can read it.
	Topic string `json:"topic" secret:"true"`
	// Token is an access token (tk_…) for protected topics (optional).
	Token string `json:"token,omitempty" secret:"true"`
	// Priorities overrides the ntfy priority (1–5) per severity.
	Priorities map[Severity]int `json:"priorities,omitempty"`
}

// DefaultNtfyServer is used when NtfyConfig.Server is empty.
const DefaultNtfyServer = "https://ntfy.sh"

var ntfyTopic = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)

var ntfyPriorities = map[Severity]int{SeverityInfo: 3, SeverityWarning: 4, SeverityError: 4, SeverityCritical: 5}

var ntfyTags = map[Severity]string{
	SeverityInfo: "information_source", SeverityWarning: "warning", SeverityError: "x", SeverityCritical: "rotating_light",
}

// Validate checks the configuration.
func (c *NtfyConfig) Validate() error {
	if c.Server != "" {
		if err := validateURL("server", c.Server); err != nil {
			return err
		}
	}
	if !ntfyTopic.MatchString(c.Topic) {
		return errors.New("topic must be 1–64 letters, digits, '-' or '_'")
	}
	if strings.ContainsAny(c.Token, "\r\n ") {
		return errors.New("token must not contain spaces or line breaks")
	}
	return validatePriorities(c.Priorities, 1, 5)
}

func (c *NtfyConfig) sender(o Options) Sender {
	return &ntfySender{cfg: *c, h: newHTTPSender("ntfy", o, c.Topic, c.Token), now: o.Now}
}

type ntfySender struct {
	cfg NtfyConfig
	h   httpSender
	now func() time.Time
}

type ntfyPayload struct {
	Topic    string   `json:"topic"`
	Title    string   `json:"title,omitempty"`
	Message  string   `json:"message"`
	Priority int      `json:"priority"`
	Tags     []string `json:"tags,omitempty"`
	Click    string   `json:"click,omitempty"`
}

func (s *ntfySender) Send(ctx context.Context, m Message) error {
	m = stamp(m, s.now)
	server := s.cfg.Server
	if server == "" {
		server = DefaultNtfyServer
	}
	h := http.Header{}
	if s.cfg.Token != "" {
		h.Set("Authorization", "Bearer "+s.cfg.Token)
	}
	return s.h.do(ctx, http.MethodPost, strings.TrimRight(server, "/")+"/", ntfyPayload{
		Topic:    s.cfg.Topic,
		Title:    title(m),
		Message:  plainText(m),
		Priority: priority(s.cfg.Priorities, ntfyPriorities, m.Severity),
		Tags:     []string{ntfyTags[m.Severity]},
		Click:    m.Link,
	}, h)
}

// GotifyConfig sends to a Gotify server with an application token.
type GotifyConfig struct {
	URL   string `json:"url"`
	Token string `json:"token" secret:"true"`
	// Priorities overrides the Gotify priority (0–10) per severity.
	Priorities map[Severity]int `json:"priorities,omitempty"`
}

var gotifyPriorities = map[Severity]int{SeverityInfo: 3, SeverityWarning: 5, SeverityError: 8, SeverityCritical: 10}

// Validate checks the configuration.
func (c *GotifyConfig) Validate() error {
	if err := validateURL("url", c.URL); err != nil {
		return err
	}
	if c.Token == "" || strings.ContainsAny(c.Token, "\r\n ") {
		return errors.New("token is required and must not contain spaces")
	}
	return validatePriorities(c.Priorities, 0, 10)
}

func (c *GotifyConfig) sender(o Options) Sender {
	return &gotifySender{cfg: *c, h: newHTTPSender("gotify", o, c.Token), now: o.Now}
}

type gotifySender struct {
	cfg GotifyConfig
	h   httpSender
	now func() time.Time
}

func (s *gotifySender) Send(ctx context.Context, m Message) error {
	m = stamp(m, s.now)
	payload := map[string]any{
		"title":    title(m),
		"message":  plainText(m),
		"priority": priority(s.cfg.Priorities, gotifyPriorities, m.Severity),
	}
	if m.Link != "" {
		payload["extras"] = map[string]any{
			"client::notification": map[string]any{"click": map[string]string{"url": m.Link}},
		}
	}
	h := http.Header{}
	h.Set("X-Gotify-Key", s.cfg.Token)
	return s.h.do(ctx, http.MethodPost, strings.TrimRight(s.cfg.URL, "/")+"/message", payload, h)
}
