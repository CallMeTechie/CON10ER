package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// SMTP transport security modes.
const (
	TLSNone     = "none"     // plain SMTP (port 25); no authentication except to localhost
	TLSStartTLS = "starttls" // upgrade with STARTTLS (port 587); required, never skipped
	TLSImplicit = "tls"      // TLS from the first byte (port 465)
)

// EmailConfig sends plain-text e-mail over SMTP.
type EmailConfig struct {
	Host     string   `json:"host"`
	Port     int      `json:"port,omitempty"` // default by TLS mode: 25, 587, 465
	TLS      string   `json:"tls"`            // none | starttls | tls
	Username string   `json:"username,omitempty"`
	Password string   `json:"password,omitempty" secret:"true"`
	From     string   `json:"from"` // "CON10ER <alerts@example.com>"
	To       []string `json:"to"`
	// UseSystemMail sends through the server's system mail (SMTP server
	// and sender set up once under settings); only To is used then.
	UseSystemMail bool `json:"useSystemMail,omitempty"`
}

func (c *EmailConfig) port() int {
	if c.Port != 0 {
		return c.Port
	}
	switch c.TLS {
	case TLSImplicit:
		return 465
	case TLSStartTLS:
		return 587
	}
	return 25
}

func isLocalhost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Validate checks the configuration.
func (c *EmailConfig) Validate() error {
	if !c.UseSystemMail {
		if err := c.validateServer(); err != nil {
			return err
		}
	}
	if len(c.To) == 0 {
		return errors.New("at least one recipient is required")
	}
	if len(c.To) > 50 {
		return errors.New("at most 50 recipients are allowed")
	}
	for _, to := range c.To {
		if _, err := mail.ParseAddress(to); err != nil {
			return fmt.Errorf("invalid recipient %q", to)
		}
	}
	return nil
}

// validateServer checks the SMTP server and the sender address.
func (c *EmailConfig) validateServer() error {
	if c.Host == "" || (strings.ContainsAny(c.Host, " /:@\r\n") && net.ParseIP(c.Host) == nil) {
		return errors.New("host is required and must be a host name or IP address")
	}
	if c.Port < 0 || c.Port > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	switch c.TLS {
	case TLSNone, TLSStartTLS, TLSImplicit:
	default:
		return errors.New("tls must be one of none, starttls, tls")
	}
	if c.Username != "" && c.Password == "" {
		return errors.New("password is required when a username is set")
	}
	if c.Username != "" && c.TLS == TLSNone && !isLocalhost(c.Host) {
		return errors.New("authentication without TLS is only allowed to localhost; use starttls or tls")
	}
	if strings.ContainsAny(c.Username, "\r\n") {
		return errors.New("username must not contain line breaks")
	}
	if _, err := mail.ParseAddress(c.From); err != nil {
		return errors.New("from must be a valid e-mail address")
	}
	return nil
}

func (c *EmailConfig) sender(o Options) Sender {
	if c.UseSystemMail {
		return serverDelivered{}
	}
	return &emailSender{cfg: *c, o: o}
}

// UsesSystemMail reports whether an e-mail channel sends through the
// system mail, and returns its recipients.
func UsesSystemMail(kind string, config []byte) (bool, []string) {
	if kind != "email" {
		return false, nil
	}
	var c struct {
		UseSystemMail bool     `json:"useSystemMail"`
		To            []string `json:"to"`
	}
	if json.Unmarshal(config, &c) != nil {
		return false, nil
	}
	return c.UseSystemMail, c.To
}

// SystemMailConfig is the SMTP server and sender of the system mail: the
// server sends confirmation links, password resets, security notices and
// personal notifications through it.
type SystemMailConfig struct {
	Host     string
	Port     int
	TLS      string
	Username string
	Password string
	From     string
	ReplyTo  string
}

func (c SystemMailConfig) email(to []string) EmailConfig {
	return EmailConfig{Host: c.Host, Port: c.Port, TLS: c.TLS, Username: c.Username, Password: c.Password, From: c.From, To: to}
}

// Validate checks the configuration.
func (c SystemMailConfig) Validate() error {
	e := c.email(nil)
	if err := e.validateServer(); err != nil {
		return err
	}
	if c.ReplyTo != "" {
		if _, err := mail.ParseAddress(c.ReplyTo); err != nil {
			return errors.New("reply-to must be a valid e-mail address")
		}
	}
	return nil
}

// NewSystemMailSender returns a sender that delivers channel messages to
// the recipients to through the system mail.
func NewSystemMailSender(c SystemMailConfig, to []string, opts Options) (Sender, error) {
	e := c.email(to)
	if err := e.Validate(); err != nil {
		return nil, fmt.Errorf("invalid email configuration: %w", err)
	}
	return &emailSender{cfg: e, o: opts.withDefaults(), replyTo: c.ReplyTo}, nil
}

// SendSystemMail sends m through the system mail.
func SendSystemMail(ctx context.Context, c SystemMailConfig, opts Options, m Mail) error {
	if err := c.Validate(); err != nil {
		return fmt.Errorf("invalid email configuration: %w", err)
	}
	if m.ReplyTo == "" {
		m.ReplyTo = c.ReplyTo
	}
	return sendMail(ctx, c.email(nil), opts, m)
}

type emailSender struct {
	cfg     EmailConfig
	o       Options
	replyTo string
}

func (s *emailSender) Send(ctx context.Context, m Message) error {
	m = stamp(m, s.o.Now)
	from, err := mail.ParseAddress(s.cfg.From)
	if err != nil {
		return fmt.Errorf("notify email: invalid from address")
	}
	var rcpts []*mail.Address
	for _, t := range s.cfg.To {
		a, err := mail.ParseAddress(t)
		if err != nil {
			return fmt.Errorf("notify email: invalid recipient")
		}
		rcpts = append(rcpts, a)
	}
	msg := buildMail(from, rcpts, m, s.o.Now())
	if s.replyTo != "" {
		if a, err := mail.ParseAddress(s.replyTo); err == nil {
			msg = append([]byte("Reply-To: "+a.String()+"\r\n"), msg...)
		}
	}
	if err := s.deliver(ctx, from.Address, rcpts, msg); err != nil {
		e := err.Error()
		if s.cfg.Password != "" {
			e = strings.ReplaceAll(e, s.cfg.Password, "[redacted]")
		}
		return fmt.Errorf("notify email: %s", e)
	}
	return nil
}

func (s *emailSender) tlsConfig() *tls.Config {
	var c *tls.Config
	if s.o.TLSConfig != nil {
		c = s.o.TLSConfig.Clone()
	} else {
		c = &tls.Config{}
	}
	c.ServerName = s.cfg.Host
	if c.MinVersion < tls.VersionTLS12 {
		c.MinVersion = tls.VersionTLS12
	}
	return c
}

func (s *emailSender) deliver(ctx context.Context, from string, rcpts []*mail.Address, msg []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	addr := net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.port()))
	conn, err := s.o.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("connect %s: %w", addr, err)
	}
	defer func() { _ = conn.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	if s.cfg.TLS == TLSImplicit {
		tc := tls.Client(conn, s.tlsConfig())
		if err := tc.HandshakeContext(ctx); err != nil {
			return fmt.Errorf("TLS handshake: %w", err)
		}
		conn = tc
	}
	c, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		return fmt.Errorf("SMTP greeting: %w", err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Hello("con10er.localhost"); err != nil {
		return fmt.Errorf("EHLO: %w", err)
	}
	if s.cfg.TLS == TLSStartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("server does not offer STARTTLS")
		}
		if err := c.StartTLS(s.tlsConfig()); err != nil {
			return fmt.Errorf("STARTTLS: %w", err)
		}
	}
	if s.cfg.Username != "" {
		if ok, _ := c.Extension("AUTH"); !ok {
			return errors.New("server does not offer authentication")
		}
		// PlainAuth itself refuses to send credentials without TLS unless
		// the host is localhost.
		if err := c.Auth(smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)); err != nil {
			return fmt.Errorf("authentication failed: %w", err)
		}
	}
	if err := c.Mail(from); err != nil {
		return fmt.Errorf("MAIL FROM: %w", err)
	}
	for _, r := range rcpts {
		if err := c.Rcpt(r.Address); err != nil {
			return fmt.Errorf("RCPT TO %s: %w", r.Address, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("DATA: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("DATA: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("DATA: %w", err)
	}
	return c.Quit()
}

// headerSafe removes line breaks so a value cannot start a new header.
func headerSafe(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '\r' || r == '\n' }), " ")
}

// buildMail renders an RFC 5322 message with a quoted-printable UTF-8 body.
func buildMail(from *mail.Address, to []*mail.Address, m Message, now time.Time) []byte {
	var b bytes.Buffer
	subject := "[" + strings.ToUpper(string(m.Severity)) + "] " + title(m)
	if m.Environment != "" {
		subject += " (" + m.Environment + ")"
	}
	toList := make([]string, len(to))
	for i, a := range to {
		toList[i] = a.String()
	}
	domain := "con10er.localhost"
	if at := strings.LastIndexByte(from.Address, '@'); at >= 0 {
		domain = from.Address[at+1:]
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)

	hdr := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	hdr("From", from.String())
	hdr("To", strings.Join(toList, ", "))
	hdr("Subject", mime.QEncoding.Encode("utf-8", headerSafe(subject)))
	hdr("Date", now.Format(time.RFC1123Z))
	hdr("Message-ID", "<"+hex.EncodeToString(id)+"@"+domain+">")
	hdr("MIME-Version", "1.0")
	hdr("Content-Type", "text/plain; charset=utf-8")
	hdr("Content-Transfer-Encoding", "quoted-printable")
	hdr("Auto-Submitted", "auto-generated")
	if m.Event != "" {
		hdr("X-Con10er-Event", mime.QEncoding.Encode("utf-8", headerSafe(m.Event)))
	}
	b.WriteString("\r\n")

	text := title(m) + "\n\n" + plainText(m) + "\n"
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
	qp := quotedprintable.NewWriter(&b)
	_, _ = qp.Write([]byte(text))
	_ = qp.Close()
	return b.Bytes()
}

// Mail is a message the server itself sends to one person (system mail:
// address confirmation, password reset, security notices, personal
// notifications). HTML is optional; Text is always sent.
type Mail struct {
	To      string
	Subject string
	Text    string
	HTML    string
	// Event is put into the X-Con10er-Event header.
	Event string
	// ReplyTo is put into the Reply-To header when set.
	ReplyTo string
}

// ErrNotEmailChannel is returned by SendMail for channels of another kind.
var ErrNotEmailChannel = errors.New("system mail needs an e-mail channel")

// SendMail sends m through the SMTP server and sender address of an e-mail
// channel; the recipients configured in the channel are not used.
func SendMail(ctx context.Context, kind string, config []byte, secrets map[string]string, opts Options, m Mail) error {
	if kind != "email" {
		return ErrNotEmailChannel
	}
	ch, err := decode(kind, config, secrets)
	if err != nil {
		return err
	}
	if ch.(*EmailConfig).UseSystemMail {
		return ErrServerDelivered
	}
	return sendMail(ctx, *ch.(*EmailConfig), opts, m)
}

func sendMail(ctx context.Context, cfg EmailConfig, opts Options, m Mail) error {
	to, err := mail.ParseAddress(m.To)
	if err != nil {
		return fmt.Errorf("notify email: invalid recipient")
	}
	from, err := mail.ParseAddress(cfg.From)
	if err != nil {
		return fmt.Errorf("notify email: invalid from address")
	}
	o := opts.withDefaults()
	s := &emailSender{cfg: cfg, o: o}
	msg := buildSystemMail(from, to, m, o.Now())
	if err := s.deliver(ctx, from.Address, []*mail.Address{to}, msg); err != nil {
		e := err.Error()
		if cfg.Password != "" {
			e = strings.ReplaceAll(e, cfg.Password, "[redacted]")
		}
		return fmt.Errorf("notify email: %s", e)
	}
	return nil
}

// buildSystemMail renders m as text/plain, or as multipart/alternative with
// an HTML part.
func buildSystemMail(from, to *mail.Address, m Mail, now time.Time) []byte {
	var b bytes.Buffer
	domain := "con10er.localhost"
	if at := strings.LastIndexByte(from.Address, '@'); at >= 0 {
		domain = from.Address[at+1:]
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	hdr := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	hdr("From", from.String())
	hdr("To", to.String())
	if m.ReplyTo != "" {
		if a, err := mail.ParseAddress(m.ReplyTo); err == nil {
			hdr("Reply-To", a.String())
		}
	}
	hdr("Subject", mime.QEncoding.Encode("utf-8", headerSafe(m.Subject)))
	hdr("Date", now.Format(time.RFC1123Z))
	hdr("Message-ID", "<"+hex.EncodeToString(id)+"@"+domain+">")
	hdr("MIME-Version", "1.0")
	hdr("Auto-Submitted", "auto-generated")
	if m.Event != "" {
		hdr("X-Con10er-Event", mime.QEncoding.Encode("utf-8", headerSafe(m.Event)))
	}
	part := func(ct, body string) {
		b.WriteString("Content-Type: " + ct + "; charset=utf-8\r\n")
		b.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
		body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n")
		qp := quotedprintable.NewWriter(&b)
		_, _ = qp.Write([]byte(body))
		_ = qp.Close()
		b.WriteString("\r\n")
	}
	if m.HTML == "" {
		part("text/plain", m.Text)
		return b.Bytes()
	}
	boundary := "c10-" + hex.EncodeToString(id[:8])
	hdr("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
	b.WriteString("\r\n")
	b.WriteString("--" + boundary + "\r\n")
	part("text/plain", m.Text)
	b.WriteString("--" + boundary + "\r\n")
	part("text/html", m.HTML)
	b.WriteString("--" + boundary + "--\r\n")
	return b.Bytes()
}
