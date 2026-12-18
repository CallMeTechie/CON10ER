package notify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"strings"
	"testing"
	"time"
)

func TestSendMailMultipart(t *testing.T) {
	f := startSMTP(t, &fakeSMTP{})
	cfg, _ := json.Marshal(map[string]any{"host": "127.0.0.1", "port": f.port(), "tls": "none",
		"from": "CON10ER <noreply@example.com>", "to": []string{"channel@example.com"}})
	opts := Options{DialContext: (&net.Dialer{}).DialContext, Now: func() time.Time { return fixedNow }}
	err := SendMail(context.Background(), "email", cfg, nil, opts, Mail{To: "jana@example.com", Subject: "Bestätige deine Adresse",
		Text: "Hallo Jana,\nbitte bestätigen.", HTML: "<p>Hallo Jana,</p>", Event: "user.email.verify"})
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	// The recipient is the person, never the channel's own list.
	if strings.Join(f.rcpts, ",") != "jana@example.com" || f.from != "noreply@example.com" {
		t.Fatalf("from=%q rcpts=%v", f.from, f.rcpts)
	}
	msg, _ := parseMail(t, f.data)
	subj, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if subj != "Bestätige deine Adresse" || msg.Header.Get("X-Con10er-Event") != "user.email.verify" {
		t.Fatalf("headers = %v", msg.Header)
	}
	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/alternative" {
		t.Fatalf("content type = %q, %v", mt, err)
	}
	mr := multipart.NewReader(strings.NewReader(f.data[strings.Index(f.data, "\r\n\r\n")+4:]), params["boundary"])
	var parts []string
	for {
		p, err := mr.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(quotedprintable.NewReader(p))
		parts = append(parts, p.Header.Get("Content-Type")+"|"+string(b))
	}
	if len(parts) != 2 || !strings.HasPrefix(parts[0], "text/plain") || !strings.Contains(parts[0], "bitte bestätigen") ||
		!strings.HasPrefix(parts[1], "text/html") || !strings.Contains(parts[1], "<p>Hallo Jana,</p>") {
		t.Fatalf("parts = %q", parts)
	}
	if err := SendMail(context.Background(), "slack", nil, nil, opts, Mail{To: "a@example.com"}); !errors.Is(err, ErrNotEmailChannel) {
		t.Fatalf("slack channel: %v", err)
	}
	if err := SendMail(context.Background(), "email", cfg, nil, opts, Mail{To: "not an address"}); err == nil {
		t.Fatal("invalid recipient accepted")
	}
}

func TestUserEmailConfig(t *testing.T) {
	if err := Validate(KindUserEmail, []byte(`{"users":["alice","bob"]}`), nil); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`{"users":[]}`, `{"users":["a b"]}`, `{}`} {
		if err := Validate(KindUserEmail, []byte(bad), nil); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
	names, err := DecodeUserEmail([]byte(`{"users":["alice"]}`))
	if err != nil || len(names) != 1 {
		t.Fatalf("decode = %v, %v", names, err)
	}
	s, _ := New(KindUserEmail, []byte(`{"users":["alice"]}`), nil, Options{})
	if err := s.Send(context.Background(), Message{}); !errors.Is(err, ErrServerDelivered) {
		t.Fatalf("send = %v", err)
	}
}

func TestSendSystemMailConfig(t *testing.T) {
	f := startSMTP(t, &fakeSMTP{})
	opts := Options{DialContext: (&net.Dialer{}).DialContext, Now: func() time.Time { return fixedNow }}
	c := SystemMailConfig{Host: "127.0.0.1", Port: f.port(), TLS: TLSNone, From: "CON10ER <noreply@example.com>", ReplyTo: "ops@example.com"}
	if err := SendSystemMail(context.Background(), c, opts, Mail{To: "jana@example.com", Subject: "Test", Text: "Hallo"}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	msg, _ := parseMail(t, f.data)
	rcpts := strings.Join(f.rcpts, ",")
	f.mu.Unlock()
	if rcpts != "jana@example.com" || msg.Header.Get("Reply-To") != "<ops@example.com>" {
		t.Fatalf("rcpts=%s headers=%v", rcpts, msg.Header)
	}
	if err := (SystemMailConfig{Host: "smtp.example.com", TLS: TLSStartTLS, From: "x"}).Validate(); err == nil {
		t.Fatal("bad sender accepted")
	}
	if err := (SystemMailConfig{Host: "smtp.example.com", TLS: TLSStartTLS, From: "a@example.com", ReplyTo: "y"}).Validate(); err == nil {
		t.Fatal("bad reply-to accepted")
	}
}

func TestEmailChannelUsesSystemMail(t *testing.T) {
	cfg := []byte(`{"useSystemMail":true,"to":["team@example.com"]}`)
	if err := Validate("email", cfg, nil); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if err := Validate("email", []byte(`{"useSystemMail":true}`), nil); err == nil {
		t.Fatal("no recipients accepted")
	}
	if use, to := UsesSystemMail("email", cfg); !use || len(to) != 1 {
		t.Fatalf("uses = %v %v", use, to)
	}
	s, err := New("email", cfg, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), Message{Title: "x"}); !errors.Is(err, ErrServerDelivered) {
		t.Fatalf("send = %v", err)
	}
	if err := SendMail(context.Background(), "email", cfg, nil, Options{}, Mail{To: "a@example.com"}); !errors.Is(err, ErrServerDelivered) {
		t.Fatalf("SendMail = %v", err)
	}
}
