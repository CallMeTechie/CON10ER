package server

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/quotedprintable"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/store"
)

// mailbox is a minimal SMTP server that keeps every message.
type mailbox struct {
	refused string
	ln      net.Listener
	mu      sync.Mutex
	msgs    []sentMail
	wg      sync.WaitGroup
	// delay holds a message back before it is accepted, by its number.
	delay func(n int) time.Duration
	seen  int
}

type sentMail struct {
	to   string
	body string // decoded (quoted-printable) message
}

func startMailbox(t *testing.T) *mailbox {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mb := &mailbox{ln: ln}
	mb.wg.Add(1)
	go func() {
		defer mb.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mb.wg.Add(1)
			go func() {
				defer mb.wg.Done()
				mb.serve(c)
			}()
		}
	}()
	t.Cleanup(func() { _ = ln.Close(); mb.wg.Wait() })
	return mb
}

// refuse makes the mail server refuse addresses that contain part ("" = none).
func (mb *mailbox) refuse(part string) {
	mb.mu.Lock()
	mb.refused = part
	mb.mu.Unlock()
}

func (mb *mailbox) refuses(line string) bool {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	return mb.refused != "" && strings.Contains(line, mb.refused)
}

func (mb *mailbox) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(c)
	w := func(s string) { _, _ = io.WriteString(c, s+"\r\n") }
	w("220 mailbox")
	var to []string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			w("250 mailbox")
		case strings.HasPrefix(cmd, "MAIL FROM"):
			to = nil
			w("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO") && mb.refuses(line):
			w("550 no such mailbox")
		case strings.HasPrefix(cmd, "RCPT TO"):
			to = append(to, strings.Trim(strings.TrimSpace(line[len("RCPT TO:"):]), "<>"))
			w("250 ok")
		case cmd == "DATA":
			w("354 go")
			var data strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				data.WriteString(strings.TrimPrefix(l, "."))
			}
			dec, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(data.String())))
			mb.mu.Lock()
			mb.seen++
			n, delay := mb.seen, mb.delay
			mb.mu.Unlock()
			if delay != nil {
				time.Sleep(delay(n))
			}
			mb.mu.Lock()
			mb.msgs = append(mb.msgs, sentMail{to: strings.Join(to, ","), body: string(dec)})
			mb.mu.Unlock()
			w("250 queued")
		case cmd == "QUIT":
			w("221 bye")
			return
		default:
			w("250 ok")
		}
	}
}

func (mb *mailbox) port() int { return mb.ln.Addr().(*net.TCPAddr).Port }

// to returns the messages sent to addr so far.
func (mb *mailbox) to(addr string) []sentMail {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	var out []sentMail
	for _, m := range mb.msgs {
		if strings.EqualFold(m.to, addr) {
			out = append(out, m)
		}
	}
	return out
}

func (mb *mailbox) count() int {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	return len(mb.msgs)
}

// wait waits until addr received n messages and returns them.
func (mb *mailbox) wait(t *testing.T, addr string, n int) []sentMail {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := mb.to(addr)
		if len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %d messages, want %d", addr, len(got), n)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

var tokenRE = regexp.MustCompile(`token=([A-Za-z0-9_-]+)`)

func mailToken(t *testing.T, m sentMail) string {
	t.Helper()
	got := tokenRE.FindStringSubmatch(m.body)
	if got == nil {
		t.Fatalf("no token in mail:\n%s", m.body)
	}
	return got[1]
}

// mailEnv is a server whose system e-mail points at mb.
func mailEnv(t *testing.T) (*env, *cl, *mailbox) {
	t.Helper()
	e := newEnvWith(t, func(o *Options) { o.NotifyPolicy = netguard.Policy{AllowPrivate: true} })
	mb := startMailbox(t)
	admin := e.admin()
	var st api.SystemEmailSettings
	if code := admin.do("PUT", "/settings/system-email", api.SystemEmailRequest{Host: "127.0.0.1", Port: ptr(mb.port()),
		Tls: api.SystemEmailTlsNone, From: "CON10ER <noreply@example.com>"}, &st); code != 200 || !st.Configured ||
		deref(st.Sender) != "noreply@example.com" || st.PasswordSet {
		t.Fatalf("system email: %d %+v", code, st)
	}
	return e, admin, mb
}

// verifiedUser creates a user with a confirmed address and signs in.
func (e *env) verifiedUser(admin *cl, name, email string, role api.Role) *cl {
	e.t.Helper()
	if code := admin.do("POST", "/users", api.CreateUserRequest{Username: ptr(name), Password: ptr("user password 12"), Role: role,
		Email: ptr(email), EmailVerified: ptr(true)}, nil); code != 201 {
		e.t.Fatalf("create %s: %d", name, code)
	}
	c := e.client()
	c.h.Transport = uaTransport("Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0")
	if code := c.do("POST", "/auth/login", api.LoginRequest{Username: ptr(name), Password: "user password 12"}, nil); code != 200 {
		e.t.Fatalf("login %s: %d", name, code)
	}
	return c
}

type uaTransport string

func (u uaTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r.Header.Set("User-Agent", string(u))
	return http.DefaultTransport.RoundTrip(r)
}

func TestProfileWithoutSystemMail(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	var prof api.Profile
	if code := admin.do("GET", "/auth/me/profile", nil, &prof); code != 200 || prof.MailAvailable || prof.EmailManaged || !prof.PasswordLocal ||
		!prof.Notifications.Approvals || !prof.Notifications.Alerts {
		t.Fatalf("profile: %d %+v", code, prof)
	}
	var st api.AuthStatus
	e.client().do("GET", "/auth/status", nil, &st)
	if deref(st.PasswordReset) {
		t.Fatal("password reset offered without system mail")
	}
	// Without system mail an address is stored, unconfirmed.
	if code := admin.do("PUT", "/auth/me/email", api.ChangeEmailRequest{Email: "admin@example.com", CurrentPassword: ptr("wrong password")}, nil); code != 400 {
		t.Fatalf("wrong password: %d", code)
	}
	if code := admin.do("PUT", "/auth/me/email", api.ChangeEmailRequest{Email: "no address", CurrentPassword: ptr("admin password 1")}, nil); code != 400 {
		t.Fatalf("invalid address: %d", code)
	}
	if code := admin.do("PUT", "/auth/me/email", api.ChangeEmailRequest{Email: "admin@example.com", CurrentPassword: ptr("admin password 1")}, &prof); code != 200 ||
		deref(prof.User.Email) != "admin@example.com" || deref(prof.User.EmailVerified) || prof.User.PendingEmail != nil {
		t.Fatalf("store address: %d %+v", code, prof.User)
	}
	if code := admin.do("POST", "/auth/me/email/resend", nil, nil); code != 409 {
		t.Fatalf("resend without mail: %d", code)
	}
	// Profile fields.
	if code := admin.do("PATCH", "/auth/me/profile", api.UpdateProfileRequest{DisplayName: ptr("Ada Admin"), Locale: ptr(api.UpdateProfileRequestLocaleEn),
		Timezone: ptr("Europe/Berlin"), Notifications: &api.NotificationPrefs{Approvals: true, OwnRequests: false, Alerts: true, Certificates: false}}, &prof); code != 200 ||
		prof.User.DisplayName != "Ada Admin" || deref(prof.User.Locale) != "en" || deref(prof.User.Timezone) != "Europe/Berlin" ||
		prof.Notifications.OwnRequests || prof.Notifications.Certificates {
		t.Fatalf("update: %d %+v", code, prof)
	}
	if code := admin.do("PATCH", "/auth/me/profile", api.UpdateProfileRequest{Timezone: ptr("Mars/Olympus")}, nil); code != 400 {
		t.Fatalf("bad time zone: %d", code)
	}
}

func TestEmailChangeAndConfirmation(t *testing.T) {
	e, admin, mb := mailEnv(t)
	// The admin's first address waits for confirmation (pending).
	var prof api.Profile
	if code := admin.do("PUT", "/auth/me/email", api.ChangeEmailRequest{Email: "admin@example.com", CurrentPassword: ptr("admin password 1")}, &prof); code != 200 ||
		deref(prof.User.PendingEmail) != "admin@example.com" || prof.User.Email != nil {
		t.Fatalf("first address: %d %+v", code, prof.User)
	}
	tok := mailToken(t, mb.wait(t, "admin@example.com", 1)[0])
	anon := e.client()
	var conf api.EmailConfirmed
	if code := anon.do("POST", "/auth/email/confirm", api.TokenRequest{Token: tok}, &conf); code != 200 || conf.Email != "admin@example.com" {
		t.Fatalf("confirm: %d %+v", code, conf)
	}
	// A token works once.
	if code := anon.do("POST", "/auth/email/confirm", api.TokenRequest{Token: tok}, nil); code != 400 {
		t.Fatalf("second use: %d", code)
	}
	prof = api.Profile{}
	admin.do("GET", "/auth/me/profile", nil, &prof)
	if deref(prof.User.Email) != "admin@example.com" || !deref(prof.User.EmailVerified) || prof.User.PendingEmail != nil {
		t.Fatalf("after confirm: %+v", prof.User)
	}

	// Change: the new address gets a link, the old one a notice; the old stays in force.
	if code := admin.do("PUT", "/auth/me/email", api.ChangeEmailRequest{Email: "ada@example.org", CurrentPassword: ptr("admin password 1")}, &prof); code != 200 ||
		deref(prof.User.Email) != "admin@example.com" || deref(prof.User.PendingEmail) != "ada@example.org" {
		t.Fatalf("change: %d %+v", code, prof.User)
	}
	tok = mailToken(t, mb.wait(t, "ada@example.org", 1)[0])
	notice := mb.wait(t, "admin@example.com", 2)[1]
	if !strings.Contains(notice.body, "ada@example.org") || !strings.Contains(notice.body, "/confirm-email?revert=1&token=") {
		t.Fatalf("notice to the old address:\n%s", notice.body)
	}
	// Uniqueness: nobody else may take the address in force.
	bob := e.verifiedUser(admin, "bob", "bob@example.com", "viewer")
	if code := bob.do("PUT", "/auth/me/email", api.ChangeEmailRequest{Email: "ADMIN@example.com", CurrentPassword: ptr("user password 12")}, nil); code != 409 {
		t.Fatalf("taken address: %d", code)
	}
	if code := admin.do("POST", "/users", api.CreateUserRequest{Username: ptr("carl"), Password: ptr("user password 12"), Role: "viewer",
		Email: ptr("bob@example.com")}, nil); code != 409 {
		t.Fatalf("admin reuses address: %d", code)
	}
	// Expired links do not work.
	if _, err := e.db.ExecContext(context.Background(), `UPDATE user_email_tokens SET expires_at = 1`); err != nil {
		t.Fatal(err)
	}
	if code := anon.do("POST", "/auth/email/confirm", api.TokenRequest{Token: tok}, nil); code != 400 {
		t.Fatalf("expired link: %d", code)
	}
	if code := admin.do("POST", "/auth/me/email/resend", nil, nil); code != 204 {
		t.Fatalf("resend: %d", code)
	}
	tok = mailToken(t, mb.wait(t, "ada@example.org", 2)[1])
	if code := anon.do("POST", "/auth/email/confirm", api.TokenRequest{Token: tok}, &conf); code != 200 || conf.Email != "ada@example.org" {
		t.Fatalf("confirm change: %d", code)
	}
	// The login name changed: other sessions ended; the new address signs in.
	if code := admin.do("GET", "/auth/me/profile", nil, nil); code != 401 {
		t.Fatalf("old session after the change: %d", code)
	}
	admin = e.client()
	if code := admin.do("POST", "/auth/login", api.LoginRequest{Email: ptr("ADA@example.org"), Password: "admin password 1"}, nil); code != 200 {
		t.Fatalf("login with the new address: %d", code)
	}
	prof = api.Profile{}
	admin.do("GET", "/auth/me/profile", nil, &prof)
	if deref(prof.User.Email) != "ada@example.org" || !deref(prof.User.EmailVerified) {
		t.Fatalf("after change: %+v", prof.User)
	}
	// The old address hears that it no longer counts.
	if last := mb.wait(t, "admin@example.com", 3)[2]; !strings.Contains(last.body, "ada@example.org") {
		t.Fatalf("final notice:\n%s", last.body)
	}
	// Withdrawing a pending change.
	admin.do("PUT", "/auth/me/email", api.ChangeEmailRequest{Email: "other@example.org", CurrentPassword: ptr("admin password 1")}, nil)
	prof = api.Profile{}
	if code := admin.do("DELETE", "/auth/me/email/pending", nil, &prof); code != 200 || prof.User.PendingEmail != nil ||
		deref(prof.User.Email) != "ada@example.org" {
		t.Fatalf("cancel: %d %+v", code, prof.User)
	}
	tok = mailToken(t, mb.wait(t, "other@example.org", 1)[0])
	if code := anon.do("POST", "/auth/email/confirm", api.TokenRequest{Token: tok}, nil); code != 400 {
		t.Fatalf("withdrawn link: %d", code)
	}
}

func TestForgotPassword(t *testing.T) {
	e, admin, mb := mailEnv(t)
	var st api.AuthStatus
	e.client().do("GET", "/auth/status", nil, &st)
	if !deref(st.PasswordReset) {
		t.Fatal("password reset not offered")
	}
	bob := e.verifiedUser(admin, "bob", "bob@example.com", "viewer")
	// A local user without confirmed address and an unknown name get the same answer and no mail.
	if code := admin.do("POST", "/users", api.CreateUserRequest{Username: ptr("nomail"), Password: ptr("user password 12"), Role: "viewer"}, nil); code != 201 {
		t.Fatal(code)
	}
	anon := e.client()
	for _, login := range []string{"nobody", "nomail", "ghost@example.com"} {
		if code := anon.do("POST", "/auth/password/forgot", api.ForgotPasswordRequest{Login: login}, nil); code != 202 {
			t.Fatalf("%s: %d", login, code)
		}
	}
	if code := anon.do("POST", "/auth/password/forgot", api.ForgotPasswordRequest{Login: "BOB@example.com"}, nil); code != 202 {
		t.Fatalf("bob: %d", code)
	}
	mailToken(t, mb.wait(t, "bob@example.com", 1)[0])
	time.Sleep(100 * time.Millisecond)
	if n := mb.count(); n != 1 {
		t.Fatalf("%d mails, want only bob's", n)
	}
	// Per account at most three links in a row.
	for range 4 {
		e.h.prof.mu.Lock()
		delete(e.h.prof.limiters, "forgot-ip:127.0.0.1")
		e.h.prof.mu.Unlock()
		anon.do("POST", "/auth/password/forgot", api.ForgotPasswordRequest{Login: "bob"}, nil)
	}
	mb.wait(t, "bob@example.com", 3) // sent in the background
	time.Sleep(300 * time.Millisecond)
	if got := len(mb.to("bob@example.com")); got != 3 {
		t.Fatalf("rate limit: %d mails", got)
	}
	links := mb.to("bob@example.com")
	for i, old := range links[:2] {
		if code := anon.do("POST", "/auth/password/reset", api.ResetPasswordRequest{Token: mailToken(t, old), NewPassword: "brand new password 1"}, nil); code != 400 {
			t.Fatalf("superseded link %d: %d", i, code)
		}
	}
	tok := mailToken(t, links[2]) // only the newest link works
	if code := anon.do("POST", "/auth/password/reset", api.ResetPasswordRequest{Token: tok, NewPassword: "short"}, nil); code != 400 {
		t.Fatalf("weak password: %d", code)
	}
	if code := anon.do("POST", "/auth/password/reset", api.ResetPasswordRequest{Token: "bogus", NewPassword: "brand new password 1"}, nil); code != 400 {
		t.Fatalf("bogus token: %d", code)
	}
	if code := anon.do("POST", "/auth/password/reset", api.ResetPasswordRequest{Token: tok, NewPassword: "brand new password 1"}, nil); code != 204 {
		t.Fatalf("reset: %d", code)
	}
	if code := anon.do("POST", "/auth/password/reset", api.ResetPasswordRequest{Token: tok, NewPassword: "another password 12"}, nil); code != 400 {
		t.Fatalf("token reused: %d", code)
	}
	// Every session ended; the new password works.
	if code := bob.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("old session: %d", code)
	}
	if code := e.client().do("POST", "/auth/login", api.LoginRequest{Username: ptr("bob"), Password: "brand new password 1"}, nil); code != 200 {
		t.Fatalf("login with new password: %d", code)
	}
	// The mandatory security notice arrives.
	mails := mb.wait(t, "bob@example.com", 4)
	if !strings.Contains(mails[3].body, "Passwort vergessen") {
		t.Fatalf("security notice:\n%s", mails[3].body)
	}
	var events api.AuditPage
	admin.do("GET", "/audit?action=auth.password.reset", nil, &events)
	found := false
	for _, ev := range events.Items {
		found = found || (ev.Action == "auth.password.reset" && ev.Outcome == "success")
	}
	if !found {
		t.Fatal("reset not audited")
	}
}

// Of several links asked for in a row the one that arrives last works, also
// when the mail server takes longer for an earlier one.
func TestForgotPasswordLastMailWorks(t *testing.T) {
	e, admin, mb := mailEnv(t)
	e.verifiedUser(admin, "bob", "bob@example.com", "viewer")
	mb.mu.Lock()
	first := mb.seen + 1
	mb.delay = func(n int) time.Duration {
		if n == first {
			return 500 * time.Millisecond
		}
		return 0
	}
	mb.mu.Unlock()
	anon := e.client()
	for range 3 {
		if code := anon.do("POST", "/auth/password/forgot", api.ForgotPasswordRequest{Login: "bob@example.com"}, nil); code != 202 {
			t.Fatal(code)
		}
	}
	mails := mb.wait(t, "bob@example.com", 3)
	var codes []int
	for _, m := range mails {
		codes = append(codes, anon.do("POST", "/auth/password/reset", api.ResetPasswordRequest{Token: mailToken(t, m), NewPassword: "brand new password 1"}, nil))
	}
	if !slices.Equal(codes, []int{400, 400, 204}) {
		t.Fatalf("links in the order of arrival: %v, want only the last one to work", codes)
	}
}

func TestAdminSetsEmail(t *testing.T) {
	e, admin, mb := mailEnv(t)
	var u api.User
	if code := admin.do("POST", "/users", api.CreateUserRequest{Username: ptr("vera"), Password: ptr("user password 12"), Role: "viewer",
		Email: ptr("vera@example.com"), EmailVerified: ptr(true)}, &u); code != 201 || !deref(u.EmailVerified) {
		t.Fatalf("create verified: %d %+v", code, u)
	}
	if code := admin.do("PATCH", "/users/"+u.Id, api.UpdateUserRequest{Email: ptr("vera@example.org")}, &u); code != 200 ||
		deref(u.Email) != "vera@example.org" || deref(u.EmailVerified) {
		t.Fatalf("set unverified: %d %+v", code, u)
	}
	tok := mailToken(t, mb.wait(t, "vera@example.org", 1)[0])
	mb.wait(t, "vera@example.com", 1) // the old confirmed address hears about it
	if code := e.client().do("POST", "/auth/email/confirm", api.TokenRequest{Token: tok}, nil); code != 200 {
		t.Fatalf("confirm: %d", code)
	}
	id := u.Id
	u = api.User{}
	admin.do("GET", "/users/"+id, nil, &u)
	if !deref(u.EmailVerified) {
		t.Fatalf("after confirm: %+v", u)
	}
	// The assistant never sees addresses of others.
	ctx := withAssistant(context.WithValue(context.Background(), ctxPrincipal, &principal{User: store.User{ID: "bot"}}),
		assistantCtx{Assistant: true, Connection: connMCP})
	if !e.h.hidesEmails(ctx) {
		t.Fatal("assistant sees addresses")
	}
	if r := redactEmail(ctx, u); r.Email != nil || r.PendingEmail != nil {
		t.Fatalf("redacted = %+v", r)
	}
}

func TestExternalEmailTakeover(t *testing.T) {
	e := newEnv(t)
	e.admin()
	ctx := context.Background()
	now := time.Now().UTC()
	ext := store.User{ID: uuid.NewString(), Username: "oidc-user", DisplayName: "OIDC", Role: "viewer", Kind: store.UserKindUser,
		AuthSource: store.AuthSourceExternal, CreatedAt: now, UpdatedAt: now}
	if err := e.db.CreateUser(ctx, ext); err != nil {
		t.Fatal(err)
	}
	got := e.h.syncExternalEmail(ctx, ext, "oidc@example.com", false)
	if got.Email != "oidc@example.com" || got.EmailVerified() {
		t.Fatalf("unverified claim: %+v", got)
	}
	got = e.h.syncExternalEmail(ctx, got, "oidc@example.com", true)
	stored, _ := e.db.GetUser(ctx, ext.ID)
	if !got.EmailVerified() || !stored.EmailVerified() {
		t.Fatalf("verified claim: %+v", stored)
	}
	// Local accounts are never overwritten by a provider.
	local, _ := e.db.GetUserByUsername(ctx, "admin")
	if got := e.h.syncExternalEmail(ctx, local, "x@example.com", true); got.Email != "" {
		t.Fatalf("local account changed: %+v", got)
	}
	// Users cannot change an address managed by the provider.
	if _, err := e.h.adminSetEmail(ctx, stored, "new@example.com", true); !errors.Is(err, errEmailManaged) {
		t.Fatalf("admin change of managed address: %v", err)
	}
}

func TestPersonalNotificationsOnlyToConfirmed(t *testing.T) {
	e, admin, mb := mailEnv(t)
	e.verifiedUser(admin, "alice", "alice@example.com", "viewer")
	if code := admin.do("POST", "/users", api.CreateUserRequest{Username: ptr("carol"), Password: ptr("user password 12"), Role: "viewer",
		Email: ptr("carol@example.com")}, nil); code != 201 {
		t.Fatal(code)
	}
	mb.wait(t, "carol@example.com", 1) // her confirmation link only
	dave := e.verifiedUser(admin, "dave", "dave@example.com", "viewer")
	if code := dave.do("PATCH", "/auth/me/profile", api.UpdateProfileRequest{Notifications: &api.NotificationPrefs{Approvals: true,
		OwnRequests: true, Alerts: false, Certificates: true}}, nil); code != 200 {
		t.Fatal(code)
	}
	var ch api.NotificationChannel
	if code := admin.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "people", Kind: api.NotificationChannelRequestKindUserEmail,
		Config: map[string]any{"users": []string{"alice", "carol", "dave"}}}, &ch); code != 201 {
		t.Fatalf("channel: %d", code)
	}
	if code := admin.do("POST", "/notification-channels/"+ch.Id+"/test", nil, nil); code != 200 && code != 204 {
		t.Fatalf("test: %d", code)
	}
	mb.wait(t, "alice@example.com", 1)
	time.Sleep(100 * time.Millisecond)
	if n := len(mb.to("carol@example.com")); n != 1 {
		t.Fatalf("unconfirmed address got %d mails", n)
	}
	if n := len(mb.to("dave@example.com")); n != 0 {
		t.Fatalf("alarms switched off, got %d mails", n)
	}
}

func TestSecurityNoticesAndDevices(t *testing.T) {
	e, admin, mb := mailEnv(t)
	alice := e.verifiedUser(admin, "alice", "alice@example.com", "operator")
	// The first sign-in device is known from then on: no notice.
	time.Sleep(100 * time.Millisecond)
	if n := len(mb.to("alice@example.com")); n != 0 {
		t.Fatalf("first device: %d mails", n)
	}
	other := e.client()
	other.h.Transport = uaTransport("Mozilla/5.0 (Windows NT 10.0) Chrome/130.0 Safari/537.36")
	if code := other.do("POST", "/auth/login", api.LoginRequest{Username: ptr("alice"), Password: "user password 12"}, nil); code != 200 {
		t.Fatal(code)
	}
	if m := mb.wait(t, "alice@example.com", 1)[0]; !strings.Contains(m.body, "Chrome · Windows") {
		t.Fatalf("device notice:\n%s", m.body)
	} else if !strings.Contains(m.body, "/settings/sessions") || strings.Contains(m.body, "/account") {
		// Since 0.6.0 the sessions live under Einstellungen › Persönlich › Sitzungen.
		t.Fatalf("device notice link:\n%s", m.body)
	}
	// A browser update is not a new device.
	again := e.client()
	again.h.Transport = uaTransport("Mozilla/5.0 (Windows NT 10.0) Chrome/131.0 Safari/537.36")
	again.do("POST", "/auth/login", api.LoginRequest{Username: ptr("alice"), Password: "user password 12"}, nil)
	// Creating a token always mails.
	if code := alice.do("POST", "/auth/tokens", api.CreateTokenRequest{Name: "ci"}, nil); code != 201 {
		t.Fatalf("token: %d", code)
	}
	mails := mb.wait(t, "alice@example.com", 2)
	if !strings.Contains(mails[1].body, "API-Token") || !strings.Contains(mails[1].body, "ci") {
		t.Fatalf("token notice:\n%s", mails[1].body)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(mb.to("alice@example.com")); n != 2 {
		t.Fatalf("%d mails", n)
	}
}

func TestAvatarUpload(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	img := image.NewRGBA(image.Rect(0, 0, 600, 400))
	for y := range 400 {
		for x := range 600 {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	var prof api.Profile
	if code := admin.do("PUT", "/auth/me/avatar", api.AvatarUpload{Image: buf.Bytes()}, &prof); code != 200 || prof.User.AvatarAt == nil {
		t.Fatalf("upload: %d %+v", code, prof.User)
	}
	res, err := admin.h.Get(e.srv.URL + "/api/v1/users/" + prof.User.Id + "/avatar")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	got, err := png.Decode(res.Body)
	if err != nil || res.Header.Get("Content-Type") != "image/png" || got.Bounds().Dx() != 256 || got.Bounds().Dy() != 256 {
		t.Fatalf("avatar: %v %s %v", err, res.Header.Get("Content-Type"), got)
	}
	if code := admin.do("PUT", "/auth/me/avatar", api.AvatarUpload{Image: []byte("GIF89a not really")}, nil); code != 400 {
		t.Fatalf("gif: %d", code)
	}
	if code := admin.do("PUT", "/auth/me/avatar", api.AvatarUpload{Image: bytes.Repeat([]byte{0x89}, avatarMaxBytes+1)}, nil); code != 400 {
		t.Fatalf("too large: %d", code)
	}
	prof = api.Profile{}
	if code := admin.do("DELETE", "/auth/me/avatar", nil, &prof); code != 200 || prof.User.AvatarAt != nil {
		t.Fatalf("delete: %d", code)
	}
}
