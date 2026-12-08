package notify

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSMTP is a minimal in-process SMTP server for tests.
type fakeSMTP struct {
	ln       net.Listener
	tlsConf  *tls.Config // enables STARTTLS (or implicit TLS when implicit)
	implicit bool
	auth     bool // advertise AUTH PLAIN
	user, pw string
	mu       sync.Mutex
	from     string
	rcpts    []string
	data     string
	authed   string
	sawTLS   bool
	wg       sync.WaitGroup
}

func startSMTP(t *testing.T, f *fakeSMTP) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if f.implicit {
		ln = tls.NewListener(ln, f.tlsConf)
	}
	f.ln = ln
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			f.wg.Add(1)
			go func() {
				defer f.wg.Done()
				f.serve(c)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		f.wg.Wait()
	})
	return f
}

func (f *fakeSMTP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeSMTP) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	_, isTLS := c.(*tls.Conn)
	r := bufio.NewReader(c)
	w := func(s string) { _, _ = io.WriteString(c, s+"\r\n") }
	w("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		cmd := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(cmd, "EHLO"):
			lines := []string{"fake"}
			if f.tlsConf != nil && !f.implicit && !isTLS {
				lines = append(lines, "STARTTLS")
			}
			if f.auth {
				lines = append(lines, "AUTH PLAIN")
			}
			for i, l := range lines {
				sep := "-"
				if i == len(lines)-1 {
					sep = " "
				}
				w("250" + sep + l)
			}
		case cmd == "STARTTLS":
			w("220 go ahead")
			tc := tls.Server(c, f.tlsConf)
			if err := tc.Handshake(); err != nil {
				return
			}
			c, isTLS = tc, true
			r = bufio.NewReader(c)
			f.mu.Lock()
			f.sawTLS = true
			f.mu.Unlock()
		case strings.HasPrefix(cmd, "AUTH PLAIN"):
			parts := strings.Fields(line)
			if len(parts) != 3 {
				w("501 syntax")
				continue
			}
			dec, _ := base64.StdEncoding.DecodeString(parts[2])
			fields := strings.Split(string(dec), "\x00")
			if len(fields) != 3 || fields[1] != f.user || fields[2] != f.pw {
				w("535 bad credentials")
				continue
			}
			f.mu.Lock()
			f.authed = fields[1]
			f.mu.Unlock()
			w("235 ok")
		case strings.HasPrefix(cmd, "MAIL FROM:"):
			f.mu.Lock()
			f.from = strings.Trim(line[len("MAIL FROM:"):], "<> ")
			if i := strings.Index(f.from, ">"); i >= 0 {
				f.from = f.from[:i]
			}
			f.mu.Unlock()
			w("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO:"):
			f.mu.Lock()
			f.rcpts = append(f.rcpts, strings.Trim(line[len("RCPT TO:"):], "<> "))
			f.mu.Unlock()
			w("250 ok")
		case cmd == "DATA":
			w("354 end with .")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				l = strings.TrimPrefix(l, ".")
				b.WriteString(l)
			}
			f.mu.Lock()
			f.data = b.String()
			f.mu.Unlock()
			w("250 queued")
		case cmd == "QUIT":
			w("221 bye")
			return
		case cmd == "RSET" || cmd == "NOOP":
			w("250 ok")
		default:
			w("502 unknown")
		}
	}
}

// testCert borrows the certificate of an httptest TLS server (valid for
// 127.0.0.1 and example.com) and returns a server config and a client pool.
func testCert(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return &tls.Config{Certificates: srv.TLS.Certificates, MinVersion: tls.VersionTLS12}, pool
}

func emailSenderFor(t *testing.T, cfg map[string]any, secrets map[string]string, pool *x509.CertPool) Sender {
	t.Helper()
	d := &net.Dialer{}
	opts := Options{
		DialContext: d.DialContext,
		Now:         func() time.Time { return fixedNow },
	}
	if pool != nil {
		opts.TLSConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	s, err := New("email", mustJSON(t, cfg), secrets, opts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func parseMail(t *testing.T, data string) (*mail.Message, string) {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(data))
	if err != nil {
		t.Fatalf("invalid message: %v\n%s", err, data)
	}
	body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil {
		t.Fatal(err)
	}
	return msg, string(body)
}

func TestEmailPlainLocalhost(t *testing.T) {
	f := startSMTP(t, &fakeSMTP{auth: true, user: "alerts", pw: "pa55word"})
	s := emailSenderFor(t, map[string]any{
		"host": "127.0.0.1", "port": f.port(), "tls": "none", "username": "alerts",
		"from": "CON10ER Bot <bot@example.com>", "to": []string{"ops@example.com", "Jörg <joerg@example.com>"},
	}, map[string]string{"password": "pa55word"}, nil)

	m := sampleMessage()
	m.Title = "Sicherung fehlgeschlagen – Größe überschritten"
	m.Body = "Zeile 1\n.Zeile mit Punkt\nÄÖÜ"
	if err := s.Send(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.authed != "alerts" || f.from != "bot@example.com" || strings.Join(f.rcpts, ",") != "ops@example.com,joerg@example.com" {
		t.Fatalf("auth=%q from=%q rcpts=%v", f.authed, f.from, f.rcpts)
	}
	msg, body := parseMail(t, f.data)
	dec := new(mime.WordDecoder)
	subj, err := dec.DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		t.Fatal(err)
	}
	if subj != "[ERROR] Sicherung fehlgeschlagen – Größe überschritten (prod-1)" {
		t.Fatalf("subject = %q (raw %q)", subj, msg.Header.Get("Subject"))
	}
	if !strings.HasPrefix(msg.Header.Get("Subject"), "=?utf-8?q?") {
		t.Fatalf("subject not Q-encoded: %q", msg.Header.Get("Subject"))
	}
	if d, err := msg.Header.Date(); err != nil || !d.Equal(fixedNow) {
		t.Fatalf("date = %v, %v", d, err)
	}
	id := msg.Header.Get("Message-ID")
	if !strings.HasPrefix(id, "<") || !strings.HasSuffix(id, "@example.com>") {
		t.Fatalf("Message-ID = %q", id)
	}
	if msg.Header.Get("Content-Type") != "text/plain; charset=utf-8" || msg.Header.Get("MIME-Version") != "1.0" {
		t.Fatalf("headers = %v", msg.Header)
	}
	to, err := msg.Header.AddressList("To")
	if err != nil || len(to) != 2 || to[1].Name != "Jörg" {
		t.Fatalf("To = %v, %v", to, err)
	}
	from, err := msg.Header.AddressList("From")
	if err != nil || from[0].Name != "CON10ER Bot" {
		t.Fatalf("From = %v, %v", from, err)
	}
	for _, want := range []string{"Zeile 1\r\n.Zeile mit Punkt\r\nÄÖÜ", "Event: job.failed", "https://con10er.example.com/jobs/42"} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q:\n%s", want, body)
		}
	}
}

func TestEmailStartTLS(t *testing.T) {
	srvConf, pool := testCert(t)
	f := startSMTP(t, &fakeSMTP{tlsConf: srvConf, auth: true, user: "u", pw: "secret-pw"})
	s := emailSenderFor(t, map[string]any{
		"host": "127.0.0.1", "port": f.port(), "tls": "starttls", "username": "u",
		"from": "bot@example.com", "to": []string{"ops@example.com"},
	}, map[string]string{"password": "secret-pw"}, pool)
	if err := s.Send(context.Background(), sampleMessage()); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.sawTLS || f.authed != "u" || f.data == "" {
		t.Fatalf("sawTLS=%v authed=%q", f.sawTLS, f.authed)
	}
}

func TestEmailImplicitTLS(t *testing.T) {
	srvConf, pool := testCert(t)
	f := startSMTP(t, &fakeSMTP{tlsConf: srvConf, implicit: true})
	s := emailSenderFor(t, map[string]any{
		"host": "127.0.0.1", "port": f.port(), "tls": "tls",
		"from": "bot@example.com", "to": []string{"ops@example.com"},
	}, nil, pool)
	if err := s.Send(context.Background(), sampleMessage()); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.data == "" {
		t.Fatal("no message delivered")
	}
}

func TestEmailFailures(t *testing.T) {
	srvConf, _ := testCert(t)
	tests := []struct {
		name    string
		server  *fakeSMTP
		cfg     map[string]any
		secrets map[string]string
		wantErr string
	}{
		{
			name:    "starttls required but not offered",
			server:  &fakeSMTP{},
			cfg:     map[string]any{"tls": "starttls"},
			wantErr: "does not offer STARTTLS",
		},
		{
			name:    "untrusted certificate",
			server:  &fakeSMTP{tlsConf: srvConf},
			cfg:     map[string]any{"tls": "starttls"},
			wantErr: "STARTTLS",
		},
		{
			name:    "wrong password is redacted",
			server:  &fakeSMTP{auth: true, user: "u", pw: "right-pw"},
			cfg:     map[string]any{"tls": "none", "username": "u"},
			secrets: map[string]string{"password": "wrong-pw-123"},
			wantErr: "authentication failed",
		},
		{
			name:    "auth not offered",
			server:  &fakeSMTP{},
			cfg:     map[string]any{"tls": "none", "username": "u"},
			secrets: map[string]string{"password": "pw"},
			wantErr: "does not offer authentication",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := startSMTP(t, tt.server)
			cfg := map[string]any{"host": "127.0.0.1", "port": f.port(), "from": "bot@example.com", "to": []string{"ops@example.com"}}
			for k, v := range tt.cfg {
				cfg[k] = v
			}
			s := emailSenderFor(t, cfg, tt.secrets, nil)
			err := s.Send(context.Background(), sampleMessage())
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
			}
			for _, v := range tt.secrets {
				if strings.Contains(err.Error(), v) {
					t.Fatalf("secret leaked: %v", err)
				}
			}
		})
	}
}

func TestEmailConnectBlockedByDefault(t *testing.T) {
	f := startSMTP(t, &fakeSMTP{})
	s, err := New("email", mustJSON(t, map[string]any{
		"host": "127.0.0.1", "port": f.port(), "tls": "none", "from": "bot@example.com", "to": []string{"ops@example.com"},
	}), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), sampleMessage()); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildMailHeaderInjection(t *testing.T) {
	from, _ := mail.ParseAddress("bot@example.com")
	to, _ := mail.ParseAddress("ops@example.com")
	m := Message{Title: "hi\r\nBcc: victim@example.com", Event: "x\ny", Severity: SeverityInfo}
	raw := string(buildMail(from, []*mail.Address{to}, m, fixedNow))
	head, _, _ := strings.Cut(raw, "\r\n\r\n")
	for _, l := range strings.Split(head, "\r\n") {
		if strings.HasPrefix(strings.ToLower(l), "bcc:") {
			t.Fatalf("header injected: %q", head)
		}
	}
	if !strings.Contains(head, "Subject: [INFO] hi Bcc: victim@example.com") {
		t.Fatalf("subject = %q", head)
	}
}

func TestEmailDefaultPorts(t *testing.T) {
	for mode, want := range map[string]int{TLSNone: 25, TLSStartTLS: 587, TLSImplicit: 465} {
		c := EmailConfig{TLS: mode}
		if c.port() != want {
			t.Errorf("%s: port %d, want %d", mode, c.port(), want)
		}
	}
	c := EmailConfig{TLS: TLSImplicit, Port: 2465}
	if c.port() != 2465 {
		t.Error("explicit port ignored")
	}
}
