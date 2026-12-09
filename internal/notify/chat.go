package notify

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// --- Slack ---------------------------------------------------------------

// SlackConfig posts to a Slack incoming webhook (also understood by
// Mattermost and Rocket.Chat for the "text" field).
type SlackConfig struct {
	WebhookURL string `json:"webhookUrl" secret:"true"`
}

// Validate checks the configuration.
func (c *SlackConfig) Validate() error { return validateURL("webhookUrl", c.WebhookURL) }

func (c *SlackConfig) sender(o Options) Sender {
	return &slackSender{url: c.WebhookURL, h: newHTTPSender("slack", o, c.WebhookURL), now: o.Now}
}

type slackSender struct {
	url string
	h   httpSender
	now func() time.Time
}

var slackEmoji = map[Severity]string{
	SeverityInfo: ":information_source:", SeverityWarning: ":warning:", SeverityError: ":x:", SeverityCritical: ":rotating_light:",
}

// slackEscape escapes the three characters Slack's mrkdwn treats as markup.
func slackEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func (s *slackSender) Send(ctx context.Context, m Message) error {
	m = stamp(m, s.now)
	t := title(m)
	blocks := []map[string]any{
		{"type": "header", "text": map[string]any{"type": "plain_text", "text": truncate(t, 150), "emoji": true}},
	}
	if m.Body != "" {
		blocks = append(blocks, map[string]any{
			"type": "section", "text": map[string]any{"type": "mrkdwn", "text": truncate(slackEscape(m.Body), 3000)},
		})
	}
	ctxText := slackEmoji[m.Severity] + " *" + string(m.Severity) + "*"
	if m.Event != "" {
		ctxText += " · " + slackEscape(m.Event)
	}
	if m.Environment != "" {
		ctxText += " · " + slackEscape(m.Environment)
	}
	if m.Link != "" {
		link := strings.NewReplacer("|", "%7C", ">", "%3E", "<", "%3C").Replace(m.Link)
		ctxText += " · <" + link + "|Open in CON10ER>"
	}
	blocks = append(blocks, map[string]any{
		"type": "context", "elements": []map[string]any{{"type": "mrkdwn", "text": ctxText}},
	})
	return s.h.do(ctx, http.MethodPost, s.url, map[string]any{
		"text":   truncate(slackEscape(t), 3000), // fallback for notifications
		"blocks": blocks,
	}, nil)
}

// --- Discord -------------------------------------------------------------

// DiscordConfig posts an embed to a Discord channel webhook.
type DiscordConfig struct {
	WebhookURL string `json:"webhookUrl" secret:"true"`
	// Username overrides the webhook's display name (optional).
	Username string `json:"username,omitempty"`
}

// Validate checks the configuration.
func (c *DiscordConfig) Validate() error {
	if len(c.Username) > 80 {
		return errors.New("username must be at most 80 characters")
	}
	return validateURL("webhookUrl", c.WebhookURL)
}

func (c *DiscordConfig) sender(o Options) Sender {
	return &discordSender{cfg: *c, h: newHTTPSender("discord", o, c.WebhookURL), now: o.Now}
}

type discordSender struct {
	cfg DiscordConfig
	h   httpSender
	now func() time.Time
}

// SeverityColor is the RGB colour used for a severity in embeds and cards.
func SeverityColor(s Severity) int {
	switch s {
	case SeverityWarning:
		return 0xF59E0B
	case SeverityError:
		return 0xEF4444
	case SeverityCritical:
		return 0x991B1B
	default:
		return 0x3B82F6
	}
}

func (s *discordSender) Send(ctx context.Context, m Message) error {
	m = stamp(m, s.now)
	fields := []map[string]any{{"name": "Severity", "value": string(m.Severity), "inline": true}}
	if m.Event != "" {
		fields = append(fields, map[string]any{"name": "Event", "value": truncate(m.Event, 1024), "inline": true})
	}
	if m.Environment != "" {
		fields = append(fields, map[string]any{"name": "Environment", "value": truncate(m.Environment, 1024), "inline": true})
	}
	embed := map[string]any{
		"title":     truncate(title(m), 256),
		"color":     SeverityColor(m.Severity),
		"timestamp": m.Time.UTC().Format(time.RFC3339),
		"fields":    fields,
		"footer":    map[string]string{"text": "CON10ER"},
	}
	if m.Body != "" {
		embed["description"] = truncate(m.Body, 4096)
	}
	if m.Link != "" {
		embed["url"] = m.Link
	}
	payload := map[string]any{
		"embeds":           []any{embed},
		"allowed_mentions": map[string]any{"parse": []string{}},
	}
	if s.cfg.Username != "" {
		payload["username"] = s.cfg.Username
	}
	return s.h.do(ctx, http.MethodPost, s.cfg.WebhookURL, payload, nil)
}

// --- Microsoft Teams -----------------------------------------------------

// TeamsConfig posts an Adaptive Card to a Teams workflow ("Post to a
// channel when a webhook request is received") or incoming-webhook URL.
type TeamsConfig struct {
	URL string `json:"url" secret:"true"`
}

// Validate checks the configuration.
func (c *TeamsConfig) Validate() error { return validateURL("url", c.URL) }

func (c *TeamsConfig) sender(o Options) Sender {
	return &teamsSender{url: c.URL, h: newHTTPSender("teams", o, c.URL), now: o.Now}
}

type teamsSender struct {
	url string
	h   httpSender
	now func() time.Time
}

var teamsColor = map[Severity]string{
	SeverityInfo: "Accent", SeverityWarning: "Warning", SeverityError: "Attention", SeverityCritical: "Attention",
}

func (s *teamsSender) Send(ctx context.Context, m Message) error {
	m = stamp(m, s.now)
	body := []map[string]any{
		{"type": "TextBlock", "text": title(m), "size": "Large", "weight": "Bolder", "wrap": true, "color": teamsColor[m.Severity]},
	}
	if m.Body != "" {
		body = append(body, map[string]any{"type": "TextBlock", "text": m.Body, "wrap": true})
	}
	facts := []map[string]string{{"title": "Severity", "value": string(m.Severity)}}
	if m.Event != "" {
		facts = append(facts, map[string]string{"title": "Event", "value": m.Event})
	}
	if m.Environment != "" {
		facts = append(facts, map[string]string{"title": "Environment", "value": m.Environment})
	}
	facts = append(facts, map[string]string{"title": "Time", "value": m.Time.UTC().Format(time.RFC3339)})
	body = append(body, map[string]any{"type": "FactSet", "facts": facts})
	card := map[string]any{
		"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
		"type":    "AdaptiveCard",
		"version": "1.4",
		"body":    body,
	}
	if m.Link != "" {
		card["actions"] = []map[string]string{{"type": "Action.OpenUrl", "title": "Open in CON10ER", "url": m.Link}}
	}
	return s.h.do(ctx, http.MethodPost, s.url, map[string]any{
		"type": "message",
		"attachments": []map[string]any{{
			"contentType": "application/vnd.microsoft.card.adaptive",
			"contentUrl":  nil,
			"content":     card,
		}},
	}, nil)
}

// --- Matrix --------------------------------------------------------------

// MatrixConfig sends an m.notice event to a room via the client-server API.
type MatrixConfig struct {
	Homeserver  string `json:"homeserver"` // e.g. https://matrix.example.org
	AccessToken string `json:"accessToken" secret:"true"`
	RoomID      string `json:"roomId"` // "!opaque:server", not an alias
}

// Validate checks the configuration.
func (c *MatrixConfig) Validate() error {
	if err := validateURL("homeserver", c.Homeserver); err != nil {
		return err
	}
	if c.AccessToken == "" || strings.ContainsAny(c.AccessToken, "\r\n ") {
		return errors.New("accessToken is required and must not contain spaces")
	}
	if !strings.HasPrefix(c.RoomID, "!") || len(c.RoomID) < 2 || strings.ContainsAny(c.RoomID, " /\r\n") {
		return errors.New("roomId must be a room ID starting with '!' (aliases are not supported)")
	}
	return nil
}

func (c *MatrixConfig) sender(o Options) Sender {
	return &matrixSender{cfg: *c, h: newHTTPSender("matrix", o, c.AccessToken), now: o.Now}
}

type matrixSender struct {
	cfg MatrixConfig
	h   httpSender
	now func() time.Time
}

func txnID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "con10er-" + hex.EncodeToString(b)
}

func (s *matrixSender) Send(ctx context.Context, m Message) error {
	m = stamp(m, s.now)
	t := title(m)
	plain := t + "\n\n" + plainText(m)

	var b strings.Builder
	fmt.Fprintf(&b, "<p><strong>%s</strong></p>", html.EscapeString(t))
	if m.Body != "" {
		fmt.Fprintf(&b, "<p>%s</p>", strings.ReplaceAll(html.EscapeString(m.Body), "\n", "<br>"))
	}
	b.WriteString("<p>")
	for i, line := range details(m) {
		if i > 0 {
			b.WriteString("<br>")
		}
		b.WriteString(html.EscapeString(line))
	}
	b.WriteString("</p>")
	if m.Link != "" {
		fmt.Fprintf(&b, `<p><a href="%s">Open in CON10ER</a></p>`, html.EscapeString(m.Link))
	}

	target := strings.TrimRight(s.cfg.Homeserver, "/") + "/_matrix/client/v3/rooms/" +
		url.PathEscape(s.cfg.RoomID) + "/send/m.room.message/" + url.PathEscape(txnID())
	h := http.Header{}
	h.Set("Authorization", "Bearer "+s.cfg.AccessToken)
	return s.h.do(ctx, http.MethodPut, target, map[string]string{
		"msgtype":        "m.notice",
		"body":           plain,
		"format":         "org.matrix.custom.html",
		"formatted_body": b.String(),
	}, h)
}
