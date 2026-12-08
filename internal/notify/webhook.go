package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Signature headers of the generic webhook.
const (
	HeaderSignature = "X-Con10er-Signature"
	HeaderTimestamp = "X-Con10er-Timestamp"
	HeaderEvent     = "X-Con10er-Event"
)

// WebhookConfig posts the message as JSON to any URL.
//
// Payload:
//
//	{"source":"con10er","event":"…","severity":"…","title":"…","body":"…",
//	 "environment":"…","link":"…","time":"RFC 3339"}
//
// With a signing secret, the request carries X-Con10er-Timestamp (Unix
// seconds) and X-Con10er-Signature: sha256=<hex HMAC-SHA256 over
// "<timestamp>.<body>">. Receivers should reject old timestamps.
type WebhookConfig struct {
	URL string `json:"url" secret:"true"`
	// Secret is the HMAC key for the signature header (optional).
	Secret string `json:"secret,omitempty" secret:"true"`
	// Authorization is sent as the Authorization header (optional), e.g.
	// "Bearer …".
	Authorization string `json:"authorization,omitempty" secret:"true"`
	// Headers are extra, non-secret request headers.
	Headers map[string]string `json:"headers,omitempty"`
}

var reservedHeaders = map[string]bool{
	"host": true, "content-length": true, "content-type": true, "transfer-encoding": true,
	"connection": true, "authorization": true, "user-agent": true, "te": true, "trailer": true,
	"upgrade": true, "keep-alive": true, "proxy-authorization": true, "cookie": true,
}

// Validate checks the configuration.
func (c *WebhookConfig) Validate() error {
	if err := validateURL("url", c.URL); err != nil {
		return err
	}
	if strings.ContainsAny(c.Authorization, "\r\n") {
		return errors.New("authorization must not contain line breaks")
	}
	for k, v := range c.Headers {
		if !validHeaderName(k) {
			return fmt.Errorf("headers: invalid header name %q", k)
		}
		lk := strings.ToLower(k)
		if reservedHeaders[lk] || strings.HasPrefix(lk, "x-con10er-") {
			return fmt.Errorf("headers: %s cannot be set", k)
		}
		if strings.ContainsAny(v, "\r\n\x00") {
			return fmt.Errorf("headers: value of %s must not contain line breaks", k)
		}
	}
	return nil
}

func validHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", r)
		if !ok {
			return false
		}
	}
	return true
}

func (c *WebhookConfig) sender(o Options) Sender {
	return &webhookSender{cfg: *c, h: newHTTPSender("webhook", o, c.URL, c.Secret, c.Authorization), now: o.Now}
}

type webhookSender struct {
	cfg WebhookConfig
	h   httpSender
	now func() time.Time
}

type webhookPayload struct {
	Source      string    `json:"source"`
	Event       string    `json:"event"`
	Severity    Severity  `json:"severity"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	Environment string    `json:"environment,omitempty"`
	Link        string    `json:"link,omitempty"`
	Time        time.Time `json:"time"`
}

func (s *webhookSender) Send(ctx context.Context, m Message) error {
	m = stamp(m, s.now)
	body, err := json.Marshal(webhookPayload{
		Source: "con10er", Event: m.Event, Severity: m.Severity, Title: title(m), Body: m.Body,
		Environment: m.Environment, Link: m.Link, Time: m.Time.UTC(),
	})
	if err != nil {
		return err
	}
	h := http.Header{}
	for k, v := range s.cfg.Headers {
		h.Set(k, v)
	}
	if s.cfg.Authorization != "" {
		h.Set("Authorization", s.cfg.Authorization)
	}
	if m.Event != "" {
		h.Set(HeaderEvent, m.Event)
	}
	if s.cfg.Secret != "" {
		ts := s.now().Unix()
		h.Set(HeaderTimestamp, strconv.FormatInt(ts, 10))
		h.Set(HeaderSignature, Sign([]byte(s.cfg.Secret), ts, body))
	}
	return s.h.doRaw(ctx, http.MethodPost, s.cfg.URL, body, h)
}

// Sign computes the webhook signature header value
// "sha256=<hex HMAC-SHA256(secret, "<ts>.<body>")>".
func Sign(secret []byte, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(strconv.FormatInt(ts, 10)))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// ErrBadSignature is returned by VerifySignature.
var ErrBadSignature = errors.New("invalid webhook signature")

// VerifySignature checks the headers of a signed webhook request, as a
// receiver would. Timestamps further than tolerance from now are rejected.
func VerifySignature(secret []byte, timestamp, signature string, body []byte, now time.Time, tolerance time.Duration) error {
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return ErrBadSignature
	}
	if d := now.Sub(time.Unix(ts, 0)); d > tolerance || d < -tolerance {
		return fmt.Errorf("%w: timestamp outside tolerance", ErrBadSignature)
	}
	if !hmac.Equal([]byte(Sign(secret, ts, body)), []byte(signature)) {
		return ErrBadSignature
	}
	return nil
}
