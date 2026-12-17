package notify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/netguard"
)

var fixedNow = time.Date(2026, 12, 8, 10, 30, 0, 0, time.UTC)

func testOptions(srv *httptest.Server) Options {
	return Options{HTTPClient: srv.Client(), Now: func() time.Time { return fixedNow }}
}

func sampleMessage() Message {
	return Message{
		Title:       "Backup failed",
		Body:        "restic exited with code 1 <oops> & more",
		Severity:    SeverityError,
		Event:       "job.failed",
		Environment: "prod-1",
		Link:        "https://con10er.example.com/jobs/42",
		Time:        fixedNow,
	}
}

// captured is one request seen by the recording server.
type captured struct {
	Method string
	Path   string
	Header http.Header
	Body   []byte
}

type recorder struct {
	mu     sync.Mutex
	reqs   []captured
	status int
	reply  string
}

func (r *recorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	b, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	r.reqs = append(r.reqs, captured{Method: req.Method, Path: req.URL.EscapedPath(), Header: req.Header.Clone(), Body: b})
	status, reply := r.status, r.reply
	r.mu.Unlock()
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, reply)
}

func (r *recorder) last(t *testing.T) captured {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.reqs) == 0 {
		t.Fatal("no request received")
	}
	return r.reqs[len(r.reqs)-1]
}

func newServer(t *testing.T) (*httptest.Server, *recorder) {
	t.Helper()
	rec := &recorder{}
	srv := httptest.NewServer(rec)
	t.Cleanup(srv.Close)
	return srv, rec
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func decodeBody(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("invalid JSON %q: %v", b, err)
	}
	return m
}

// path walks a decoded JSON document, e.g. path(m, "embeds", 0, "title").
func path(t *testing.T, v any, keys ...any) any {
	t.Helper()
	for _, k := range keys {
		switch k := k.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("not an object at %v", k)
			}
			v = m[k]
		case int:
			a, ok := v.([]any)
			if !ok || k >= len(a) {
				t.Fatalf("not an array or too short at %v", k)
			}
			v = a[k]
		}
	}
	return v
}

func TestSeverity(t *testing.T) {
	order := []Severity{"bogus", SeverityInfo, SeverityWarning, SeverityError, SeverityCritical}
	for i := 1; i < len(order); i++ {
		if order[i].Rank() <= order[i-1].Rank() {
			t.Fatalf("%s should rank above %s", order[i], order[i-1])
		}
		if !order[i].Valid() {
			t.Fatalf("%s should be valid", order[i])
		}
	}
	if Severity("bogus").Valid() {
		t.Fatal("bogus should be invalid")
	}
}

func TestKindsAndSecretFields(t *testing.T) {
	want := []string{"discord", "email", "gotify", "matrix", "ntfy", "slack", "teams", "user_email", "webhook"}
	if got := Kinds(); !slices.Equal(got, want) {
		t.Fatalf("Kinds() = %v", got)
	}
	tests := map[string][]string{
		"webhook": {"url", "secret", "authorization"},
		"ntfy":    {"topic", "token"},
		"gotify":  {"token"},
		"slack":   {"webhookUrl"},
		"discord": {"webhookUrl"},
		"teams":   {"url"},
		"matrix":  {"accessToken"},
		"email":   {"password"},
		"nope":    nil,
	}
	for kind, want := range tests {
		if got := SecretFields(kind); !slices.Equal(got, want) {
			t.Errorf("SecretFields(%s) = %v, want %v", kind, got, want)
		}
	}
}

func TestSplitSecrets(t *testing.T) {
	combined := `{"host":"smtp.example.com","tls":"starttls","username":"u","password":"hunter2!","from":"a@example.com","to":["b@example.com"]}`
	cfg, sec, err := SplitSecrets("email", []byte(combined))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cfg), "hunter2") || strings.Contains(string(cfg), "password") {
		t.Fatalf("secret left in config: %s", cfg)
	}
	if sec["password"] != "hunter2!" || len(sec) != 1 {
		t.Fatalf("secrets = %v", sec)
	}
	if err := Validate("email", cfg, sec); err != nil {
		t.Fatalf("round trip: %v", err)
	}

	// Empty secrets are dropped (keep stored value on update).
	_, sec, err = SplitSecrets("slack", []byte(`{"webhookUrl":""}`))
	if err != nil || len(sec) != 0 {
		t.Fatalf("sec = %v, err = %v", sec, err)
	}
	if _, _, err := SplitSecrets("slack", []byte(`{"webhookUrl":5}`)); err == nil {
		t.Fatal("non-string secret should fail")
	}
	if _, _, err := SplitSecrets("slack", []byte(`[`)); err == nil {
		t.Fatal("invalid JSON should fail")
	}
	if _, _, err := SplitSecrets("fax", []byte(`{}`)); !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("err = %v", err)
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		kind    string
		config  string
		secrets map[string]string
		wantErr string
	}{
		{"unknown kind", "fax", `{}`, nil, "unknown"},
		{"unknown field", "slack", `{"webhookUrl":"https://h.example/x","extra":1}`, nil, "unknown field"},
		{"unknown secret", "slack", `{}`, map[string]string{"token": "abcdef"}, "unknown secret"},
		{"slack ok via secret", "slack", `{}`, map[string]string{"webhookUrl": "https://hooks.slack.com/services/T/B/X"}, ""},
		{"slack missing url", "slack", `{}`, nil, "webhookUrl is required"},
		{"slack bad scheme", "slack", `{}`, map[string]string{"webhookUrl": "ftp://x"}, "scheme"},
		{"webhook ok", "webhook", `{"headers":{"X-Team":"ops"}}`, map[string]string{"url": "https://example.com/hook"}, ""},
		{"webhook reserved header", "webhook", `{"headers":{"Host":"evil"}}`, map[string]string{"url": "https://example.com/hook"}, "cannot be set"},
		{"webhook own header", "webhook", `{"headers":{"X-Con10er-Signature":"x"}}`, map[string]string{"url": "https://example.com/hook"}, "cannot be set"},
		{"webhook bad header name", "webhook", `{"headers":{"Bad Name":"x"}}`, map[string]string{"url": "https://example.com/hook"}, "invalid header name"},
		{"webhook header injection", "webhook", `{"headers":{"X-A":"a\r\nX-B: b"}}`, map[string]string{"url": "https://example.com/hook"}, "line breaks"},
		{"ntfy ok", "ntfy", `{"priorities":{"critical":5}}`, map[string]string{"topic": "con10er_alerts"}, ""},
		{"ntfy bad topic", "ntfy", `{}`, map[string]string{"topic": "a/b"}, "topic"},
		{"ntfy bad priority", "ntfy", `{"priorities":{"critical":9}}`, map[string]string{"topic": "t"}, "between 1 and 5"},
		{"ntfy bad severity", "ntfy", `{"priorities":{"panic":3}}`, map[string]string{"topic": "t"}, "unknown severity"},
		{"gotify ok", "gotify", `{"url":"https://gotify.example.com"}`, map[string]string{"token": "AbCdEf"}, ""},
		{"gotify no token", "gotify", `{"url":"https://gotify.example.com"}`, nil, "token"},
		{"discord long name", "discord", `{"username":"` + strings.Repeat("x", 81) + `"}`, map[string]string{"webhookUrl": "https://discord.com/api/webhooks/1/x"}, "username"},
		{"teams ok", "teams", `{}`, map[string]string{"url": "https://prod.westeurope.logic.azure.com/workflows/x"}, ""},
		{"matrix ok", "matrix", `{"homeserver":"https://matrix.example.org","roomId":"!abc:example.org"}`, map[string]string{"accessToken": "syt_x"}, ""},
		{"matrix alias", "matrix", `{"homeserver":"https://matrix.example.org","roomId":"#ops:example.org"}`, map[string]string{"accessToken": "syt_x"}, "roomId"},
		{"email ok", "email", `{"host":"smtp.example.com","tls":"tls","username":"u","from":"CON10ER <a@example.com>","to":["b@example.com"]}`, map[string]string{"password": "pw"}, ""},
		{"email plain auth remote", "email", `{"host":"smtp.example.com","tls":"none","username":"u","from":"a@example.com","to":["b@example.com"]}`, map[string]string{"password": "pw"}, "without TLS"},
		{"email plain auth localhost", "email", `{"host":"127.0.0.1","tls":"none","username":"u","from":"a@example.com","to":["b@example.com"]}`, map[string]string{"password": "pw"}, ""},
		{"email no password", "email", `{"host":"smtp.example.com","tls":"tls","username":"u","from":"a@example.com","to":["b@example.com"]}`, nil, "password"},
		{"email bad tls", "email", `{"host":"smtp.example.com","tls":"ssl","from":"a@example.com","to":["b@example.com"]}`, nil, "tls must be"},
		{"email bad from", "email", `{"host":"smtp.example.com","tls":"tls","from":"nope","to":["b@example.com"]}`, nil, "from"},
		{"email no rcpt", "email", `{"host":"smtp.example.com","tls":"tls","from":"a@example.com","to":[]}`, nil, "recipient"},
		{"email bad rcpt", "email", `{"host":"smtp.example.com","tls":"tls","from":"a@example.com","to":["x"]}`, nil, "recipient"},
		{"email bad host", "email", `{"host":"smtp.example.com:25","tls":"tls","from":"a@example.com","to":["b@example.com"]}`, nil, "host"},
		{"email bad port", "email", `{"host":"smtp.example.com","port":70000,"tls":"tls","from":"a@example.com","to":["b@example.com"]}`, nil, "port"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(tt.kind, []byte(tt.config), tt.secrets)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestWebhook(t *testing.T) {
	srv, rec := newServer(t)
	s, err := New("webhook", mustJSON(t, map[string]any{"headers": map[string]string{"X-Team": "ops"}}),
		map[string]string{"url": srv.URL + "/hook?k=1", "secret": "s3cr3t-key", "authorization": "Bearer abc123"}, testOptions(srv))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), sampleMessage()); err != nil {
		t.Fatal(err)
	}
	r := rec.last(t)
	if r.Method != http.MethodPost || r.Path != "/hook" {
		t.Fatalf("got %s %s", r.Method, r.Path)
	}
	if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Team") != "ops" ||
		r.Header.Get("Authorization") != "Bearer abc123" || r.Header.Get(HeaderEvent) != "job.failed" {
		t.Fatalf("headers = %v", r.Header)
	}
	ts := r.Header.Get(HeaderTimestamp)
	if ts != "1796725800" {
		t.Fatalf("timestamp = %q", ts)
	}
	if err := VerifySignature([]byte("s3cr3t-key"), ts, r.Header.Get(HeaderSignature), r.Body, fixedNow, 5*time.Minute); err != nil {
		t.Fatalf("signature: %v", err)
	}
	if !strings.HasPrefix(r.Header.Get(HeaderSignature), "sha256=") {
		t.Fatal("signature prefix missing")
	}
	m := decodeBody(t, r.Body)
	want := map[string]any{
		"source": "con10er", "event": "job.failed", "severity": "error", "title": "Backup failed",
		"body": "restic exited with code 1 <oops> & more", "environment": "prod-1",
		"link": "https://con10er.example.com/jobs/42", "time": "2026-12-08T10:30:00Z",
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %v, want %v", k, m[k], v)
		}
	}
}

func TestWebhookUnsigned(t *testing.T) {
	srv, rec := newServer(t)
	s, err := New("webhook", nil, map[string]string{"url": srv.URL}, testOptions(srv))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), Message{Body: "x"}); err != nil {
		t.Fatal(err)
	}
	r := rec.last(t)
	if r.Header.Get(HeaderSignature) != "" || r.Header.Get(HeaderTimestamp) != "" {
		t.Fatal("unsigned webhook must not carry a signature")
	}
	m := decodeBody(t, r.Body)
	if m["severity"] != "info" || m["title"] != "CON10ER" || m["time"] != "2026-12-08T10:30:00Z" {
		t.Fatalf("defaults not applied: %v", m)
	}
}

func TestVerifySignature(t *testing.T) {
	body := []byte(`{"a":1}`)
	sig := Sign([]byte("k"), fixedNow.Unix(), body)
	ts := "1796725800"
	tests := []struct {
		name string
		ts   string
		sig  string
		body []byte
		now  time.Time
		ok   bool
	}{
		{"valid", ts, sig, body, fixedNow, true},
		{"tampered body", ts, sig, []byte(`{"a":2}`), fixedNow, false},
		{"wrong sig", ts, "sha256=00", body, fixedNow, false},
		{"bad ts", "abc", sig, body, fixedNow, false},
		{"too old", ts, sig, body, fixedNow.Add(10 * time.Minute), false},
		{"in future", ts, sig, body, fixedNow.Add(-10 * time.Minute), false},
	}
	for _, tt := range tests {
		err := VerifySignature([]byte("k"), tt.ts, tt.sig, tt.body, tt.now, 5*time.Minute)
		if (err == nil) != tt.ok {
			t.Errorf("%s: err = %v", tt.name, err)
		}
		if err != nil && !errors.Is(err, ErrBadSignature) {
			t.Errorf("%s: error should wrap ErrBadSignature", tt.name)
		}
	}
}

func TestNtfy(t *testing.T) {
	srv, rec := newServer(t)
	s, err := New("ntfy", mustJSON(t, map[string]any{"server": srv.URL + "/", "priorities": map[string]int{"error": 2}}),
		map[string]string{"topic": "alerts_x", "token": "tk_abcdef"}, testOptions(srv))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), sampleMessage()); err != nil {
		t.Fatal(err)
	}
	r := rec.last(t)
	if r.Method != http.MethodPost || r.Path != "/" || r.Header.Get("Authorization") != "Bearer tk_abcdef" {
		t.Fatalf("got %s %s %v", r.Method, r.Path, r.Header)
	}
	m := decodeBody(t, r.Body)
	if m["topic"] != "alerts_x" || m["title"] != "Backup failed" || m["priority"] != float64(2) ||
		m["click"] != "https://con10er.example.com/jobs/42" || path(t, m, "tags", 0) != "x" {
		t.Fatalf("payload = %v", m)
	}
	if msg, _ := m["message"].(string); !strings.Contains(msg, "restic exited") || !strings.Contains(msg, "Environment: prod-1") {
		t.Fatalf("message = %q", msg)
	}

	// Default priority mapping.
	if err := s.Send(context.Background(), Message{Title: "x", Severity: SeverityCritical}); err != nil {
		t.Fatal(err)
	}
	if p := decodeBody(t, rec.last(t).Body)["priority"]; p != float64(5) {
		t.Fatalf("critical priority = %v", p)
	}
}

func TestGotify(t *testing.T) {
	srv, rec := newServer(t)
	s, err := New("gotify", mustJSON(t, map[string]any{"url": srv.URL + "/gotify/"}), map[string]string{"token": "AppToken1"}, testOptions(srv))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), sampleMessage()); err != nil {
		t.Fatal(err)
	}
	r := rec.last(t)
	if r.Path != "/gotify/message" || r.Header.Get("X-Gotify-Key") != "AppToken1" {
		t.Fatalf("got %s %v", r.Path, r.Header)
	}
	m := decodeBody(t, r.Body)
	if m["title"] != "Backup failed" || m["priority"] != float64(8) ||
		path(t, m, "extras", "client::notification", "click", "url") != "https://con10er.example.com/jobs/42" {
		t.Fatalf("payload = %v", m)
	}
}

func TestSlack(t *testing.T) {
	srv, rec := newServer(t)
	s, err := New("slack", nil, map[string]string{"webhookUrl": srv.URL + "/services/T0/B0/XYZ"}, testOptions(srv))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), sampleMessage()); err != nil {
		t.Fatal(err)
	}
	r := rec.last(t)
	if r.Path != "/services/T0/B0/XYZ" {
		t.Fatalf("path = %s", r.Path)
	}
	m := decodeBody(t, r.Body)
	if m["text"] != "Backup failed" {
		t.Fatalf("text = %v", m["text"])
	}
	if path(t, m, "blocks", 0, "type") != "header" || path(t, m, "blocks", 0, "text", "text") != "Backup failed" {
		t.Fatalf("header block = %v", path(t, m, "blocks", 0))
	}
	if got := path(t, m, "blocks", 1, "text", "text"); got != "restic exited with code 1 &lt;oops&gt; &amp; more" {
		t.Fatalf("section not escaped: %v", got)
	}
	ctxText, _ := path(t, m, "blocks", 2, "elements", 0, "text").(string)
	if !strings.Contains(ctxText, "*error*") || !strings.Contains(ctxText, "prod-1") || !strings.Contains(ctxText, "<https://con10er.example.com/jobs/42|") {
		t.Fatalf("context = %q", ctxText)
	}
}

func TestDiscord(t *testing.T) {
	srv, rec := newServer(t)
	rec.status = http.StatusNoContent
	s, err := New("discord", mustJSON(t, map[string]any{"username": "CON10ER"}),
		map[string]string{"webhookUrl": srv.URL + "/api/webhooks/1/tok"}, testOptions(srv))
	if err != nil {
		t.Fatal(err)
	}
	msg := sampleMessage()
	msg.Severity = SeverityCritical
	if err := s.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	m := decodeBody(t, rec.last(t).Body)
	if m["username"] != "CON10ER" {
		t.Fatalf("username = %v", m["username"])
	}
	e := path(t, m, "embeds", 0)
	if path(t, e, "title") != "Backup failed" || path(t, e, "color") != float64(0x991B1B) ||
		path(t, e, "url") != "https://con10er.example.com/jobs/42" || path(t, e, "timestamp") != "2026-12-08T10:30:00Z" ||
		path(t, e, "fields", 0, "value") != "critical" || path(t, e, "description") != msg.Body {
		t.Fatalf("embed = %v", e)
	}
	if parse := path(t, m, "allowed_mentions", "parse"); len(parse.([]any)) != 0 {
		t.Fatal("mentions must be disabled")
	}
}

func TestSeverityColor(t *testing.T) {
	seen := map[int]bool{}
	for _, s := range []Severity{SeverityInfo, SeverityWarning, SeverityError, SeverityCritical} {
		seen[SeverityColor(s)] = true
	}
	if len(seen) != 4 || SeverityColor("x") != SeverityColor(SeverityInfo) {
		t.Fatal("colours must differ per severity")
	}
}

func TestTeams(t *testing.T) {
	srv, rec := newServer(t)
	rec.status = http.StatusAccepted
	s, err := New("teams", nil, map[string]string{"url": srv.URL + "/workflows/abc/triggers/manual/paths/invoke?sig=SIGNATURE1"}, testOptions(srv))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), sampleMessage()); err != nil {
		t.Fatal(err)
	}
	m := decodeBody(t, rec.last(t).Body)
	if m["type"] != "message" || path(t, m, "attachments", 0, "contentType") != "application/vnd.microsoft.card.adaptive" {
		t.Fatalf("envelope = %v", m)
	}
	card := path(t, m, "attachments", 0, "content")
	if path(t, card, "type") != "AdaptiveCard" || path(t, card, "version") != "1.4" ||
		path(t, card, "body", 0, "text") != "Backup failed" || path(t, card, "body", 0, "color") != "Attention" ||
		path(t, card, "body", 1, "text") != sampleMessage().Body || path(t, card, "body", 2, "type") != "FactSet" ||
		path(t, card, "actions", 0, "url") != "https://con10er.example.com/jobs/42" {
		t.Fatalf("card = %v", card)
	}
}

func TestMatrix(t *testing.T) {
	srv, rec := newServer(t)
	rec.reply = `{"event_id":"$x"}`
	s, err := New("matrix", mustJSON(t, map[string]any{"homeserver": srv.URL, "roomId": "!room:example.org"}),
		map[string]string{"accessToken": "syt_secret_token"}, testOptions(srv))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), sampleMessage()); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), sampleMessage()); err != nil {
		t.Fatal(err)
	}
	r := rec.last(t)
	if r.Method != http.MethodPut || r.Header.Get("Authorization") != "Bearer syt_secret_token" {
		t.Fatalf("got %s %v", r.Method, r.Header)
	}
	prefix := "/_matrix/client/v3/rooms/%21room:example.org/send/m.room.message/con10er-"
	if !strings.HasPrefix(r.Path, prefix) {
		t.Fatalf("path = %s", r.Path)
	}
	if rec.reqs[0].Path == rec.reqs[1].Path {
		t.Fatal("transaction IDs must be unique")
	}
	m := decodeBody(t, r.Body)
	if m["msgtype"] != "m.notice" || m["format"] != "org.matrix.custom.html" {
		t.Fatalf("payload = %v", m)
	}
	fb, _ := m["formatted_body"].(string)
	if !strings.Contains(fb, "<strong>Backup failed</strong>") || !strings.Contains(fb, "&lt;oops&gt;") ||
		!strings.Contains(fb, `href="https://con10er.example.com/jobs/42"`) {
		t.Fatalf("formatted_body = %q", fb)
	}
	if b, _ := m["body"].(string); !strings.HasPrefix(b, "Backup failed\n\nrestic") {
		t.Fatalf("body = %q", b)
	}
}

func TestUnsafeLinkDropped(t *testing.T) {
	srv, rec := newServer(t)
	s, err := New("discord", nil, map[string]string{"webhookUrl": srv.URL + "/x"}, testOptions(srv))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), Message{Title: "t", Link: "javascript:alert(1)"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rec.last(t).Body), "javascript") {
		t.Fatal("unsafe link must be dropped")
	}
}

func TestHTTPErrorRedacted(t *testing.T) {
	srv, rec := newServer(t)
	secretPath := "/services/T0/B0/SUPERSECRETTOKEN"
	rec.status = http.StatusForbidden
	rec.reply = "invalid token for " + secretPath + " " + strings.Repeat("x", 1000)
	s, err := New("slack", nil, map[string]string{"webhookUrl": srv.URL + secretPath}, testOptions(srv))
	if err != nil {
		t.Fatal(err)
	}
	err = s.Send(context.Background(), sampleMessage())
	var he *HTTPError
	if !errors.As(err, &he) {
		t.Fatalf("err = %v", err)
	}
	if he.StatusCode != http.StatusForbidden || he.Kind != "slack" {
		t.Fatalf("he = %+v", he)
	}
	if strings.Contains(err.Error(), "SUPERSECRETTOKEN") {
		t.Fatalf("secret leaked: %v", err)
	}
	if len(he.Body) > maxErrorBody+len("…") {
		t.Fatalf("body not truncated: %d", len(he.Body))
	}
}

func TestTransportErrorRedacted(t *testing.T) {
	// The strict netguard client refuses loopback; the error must not
	// contain the secret URL path.
	srv, _ := newServer(t)
	s, err := New("teams", nil, map[string]string{"url": srv.URL + "/workflows/SECRETSIG"},
		Options{HTTPClient: netguard.HTTPClient(netguard.Policy{}, time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	err = s.Send(context.Background(), sampleMessage())
	if err == nil {
		t.Fatal("expected blocked error")
	}
	if !strings.Contains(err.Error(), "blocked") || strings.Contains(err.Error(), "SECRETSIG") {
		t.Fatalf("err = %v", err)
	}
}

func TestDefaultOptionsAreStrict(t *testing.T) {
	srv, rec := newServer(t)
	s, err := New("webhook", nil, map[string]string{"url": srv.URL}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), sampleMessage()); err == nil {
		t.Fatal("default client must block loopback")
	}
	if len(rec.reqs) != 0 {
		t.Fatal("request must not arrive")
	}
}

func TestRuleMatch(t *testing.T) {
	msg := func(ev string, sev Severity) Message { return Message{Event: ev, Severity: sev} }
	tests := []struct {
		name  string
		rule  Rule
		msg   Message
		envID int64
		want  bool
	}{
		{"empty rule matches all", Rule{}, msg("job.failed", SeverityInfo), 0, true},
		{"exact event", Rule{Events: []string{"job.failed"}}, msg("job.failed", SeverityInfo), 1, true},
		{"other event", Rule{Events: []string{"job.failed"}}, msg("job.done", SeverityInfo), 1, false},
		{"wildcard all", Rule{Events: []string{"*"}}, msg("anything", SeverityInfo), 1, true},
		{"prefix", Rule{Events: []string{"stack.*"}}, msg("stack.deploy.failed", SeverityInfo), 1, true},
		{"prefix needs dot", Rule{Events: []string{"stack.*"}}, msg("stackx", SeverityInfo), 1, false},
		{"prefix not bare", Rule{Events: []string{"stack.*"}}, msg("stack.", SeverityInfo), 1, false},
		{"prefix not parent", Rule{Events: []string{"stack.*"}}, msg("stack", SeverityInfo), 1, false},
		{"one of many", Rule{Events: []string{"scan.*", "job.failed"}}, msg("job.failed", SeverityInfo), 1, true},
		{"min severity met", Rule{MinSeverity: SeverityWarning}, msg("x", SeverityError), 1, true},
		{"min severity equal", Rule{MinSeverity: SeverityWarning}, msg("x", SeverityWarning), 1, true},
		{"min severity not met", Rule{MinSeverity: SeverityError}, msg("x", SeverityWarning), 1, false},
		{"missing severity is info", Rule{MinSeverity: SeverityWarning}, msg("x", ""), 1, false},
		{"env listed", Rule{Environments: []int64{1, 2}}, msg("x", SeverityInfo), 2, true},
		{"env not listed", Rule{Environments: []int64{1, 2}}, msg("x", SeverityInfo), 3, false},
		{"no env with env list", Rule{Environments: []int64{1}}, msg("x", SeverityInfo), 0, false},
		{"all criteria", Rule{Events: []string{"scan.*"}, Environments: []int64{7}, MinSeverity: SeverityCritical}, msg("scan.finished", SeverityCritical), 7, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.rule.Match(tt.msg, tt.envID); got != tt.want {
				t.Fatalf("Match = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("äöü", 3); got != "ä…" {
		t.Fatalf("got %q", got)
	}
	if got := truncate("abc", 3); got != "abc" {
		t.Fatalf("got %q", got)
	}
}
