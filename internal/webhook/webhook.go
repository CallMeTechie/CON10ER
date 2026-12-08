// Package webhook verifies incoming Git webhooks.
//
// Supported senders: GitHub (X-Hub-Signature-256), Gitea and Forgejo
// (X-Gitea-Signature / X-Forgejo-Signature), GitLab (X-Gitlab-Token) and a
// generic scheme for scripts: X-Con10er-Timestamp (Unix seconds) and
// X-Con10er-Signature: sha256=<hex HMAC of "<timestamp>.<body>">.
package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Errors returned by Verify.
var (
	ErrNoSignature = errors.New("no supported signature header")
	ErrSignature   = errors.New("signature does not match")
	ErrStale       = errors.New("timestamp outside the allowed window")
	ErrReplay      = errors.New("delivery was already processed")
)

// MaxSkew is the allowed clock difference for the generic scheme.
const MaxSkew = 5 * time.Minute

// Event is what a verified delivery tells us.
type Event struct {
	Sender   string // github, gitea, gitlab, generic
	Delivery string // delivery ID if the sender provides one
	Kind     string // push, ping, ...
	Ref      string // refs/heads/main, refs/tags/v1
	After    string // commit SHA after the push, if known
}

// Branch returns the branch or tag name of Ref.
func (e Event) Branch() string {
	r := strings.TrimPrefix(e.Ref, "refs/heads/")
	return strings.TrimPrefix(r, "refs/tags/")
}

func hmacHex(secret, msg []byte) string {
	m := hmac.New(sha256.New, secret)
	m.Write(msg)
	return hex.EncodeToString(m.Sum(nil))
}

func equalHex(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(strings.ToLower(a)), []byte(strings.ToLower(b))) == 1
}

// Verify checks the signature of a delivery and extracts the event.
func Verify(h http.Header, body, secret []byte, now time.Time) (Event, error) {
	var ev Event
	switch {
	case h.Get("X-Hub-Signature-256") != "":
		ev.Sender, ev.Delivery, ev.Kind = "github", h.Get("X-GitHub-Delivery"), h.Get("X-GitHub-Event")
		sig := strings.TrimPrefix(h.Get("X-Hub-Signature-256"), "sha256=")
		if !equalHex(sig, hmacHex(secret, body)) {
			return ev, ErrSignature
		}
	case h.Get("X-Gitea-Signature") != "" || h.Get("X-Forgejo-Signature") != "":
		sig := h.Get("X-Forgejo-Signature")
		ev.Sender, ev.Delivery, ev.Kind = "forgejo", h.Get("X-Forgejo-Delivery"), h.Get("X-Forgejo-Event")
		if sig == "" {
			sig = h.Get("X-Gitea-Signature")
			ev.Sender, ev.Delivery, ev.Kind = "gitea", h.Get("X-Gitea-Delivery"), h.Get("X-Gitea-Event")
		}
		if !equalHex(sig, hmacHex(secret, body)) {
			return ev, ErrSignature
		}
	case h.Get("X-Gitlab-Token") != "":
		ev.Sender, ev.Delivery = "gitlab", h.Get("X-Gitlab-Event-UUID")
		ev.Kind = strings.ToLower(strings.TrimSuffix(h.Get("X-Gitlab-Event"), " Hook"))
		if subtle.ConstantTimeCompare([]byte(h.Get("X-Gitlab-Token")), secret) != 1 {
			return ev, ErrSignature
		}
	case h.Get("X-Con10er-Signature") != "":
		ev.Sender, ev.Kind, ev.Delivery = "generic", "push", h.Get("X-Con10er-Delivery")
		ts, err := strconv.ParseInt(h.Get("X-Con10er-Timestamp"), 10, 64)
		if err != nil {
			return ev, ErrStale
		}
		if d := now.Sub(time.Unix(ts, 0)); d > MaxSkew || d < -MaxSkew {
			return ev, ErrStale
		}
		msg := append([]byte(strconv.FormatInt(ts, 10)+"."), body...)
		if !equalHex(strings.TrimPrefix(h.Get("X-Con10er-Signature"), "sha256="), hmacHex(secret, msg)) {
			return ev, ErrSignature
		}
		if ev.Delivery == "" {
			ev.Delivery = "ts:" + h.Get("X-Con10er-Timestamp") + ":" + h.Get("X-Con10er-Signature")
		}
	default:
		return ev, ErrNoSignature
	}
	var p struct {
		Ref   string `json:"ref"`
		After string `json:"after"`
		Zen   string `json:"zen"`
	}
	_ = json.Unmarshal(body, &p)
	ev.Ref, ev.After = p.Ref, p.After
	if ev.Kind == "" {
		ev.Kind = "push"
	}
	if p.Zen != "" {
		ev.Kind = "ping"
	}
	return ev, nil
}

// SignGeneric produces headers for the generic scheme (for docs and tests).
func SignGeneric(secret, body []byte, now time.Time) (timestamp, signature string) {
	ts := strconv.FormatInt(now.Unix(), 10)
	return ts, "sha256=" + hmacHex(secret, append([]byte(ts+"."), body...))
}

// SignHub produces an X-Hub-Signature-256 value (GitHub scheme).
func SignHub(secret, body []byte) string { return "sha256=" + hmacHex(secret, body) }

// ReplayGuard remembers delivery IDs for a while.
type ReplayGuard struct {
	mu   sync.Mutex
	seen map[string]time.Time
	TTL  time.Duration
}

// Seen records id and reports whether it was already recorded.
func (g *ReplayGuard) Seen(id string, now time.Time) bool {
	if id == "" {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.seen == nil {
		g.seen = map[string]time.Time{}
	}
	ttl := g.TTL
	if ttl == 0 {
		ttl = 24 * time.Hour
	}
	if len(g.seen) > 10000 {
		for k, t := range g.seen {
			if now.Sub(t) > ttl {
				delete(g.seen, k)
			}
		}
	}
	if t, ok := g.seen[id]; ok && now.Sub(t) <= ttl {
		return true
	}
	g.seen[id] = now
	return false
}
