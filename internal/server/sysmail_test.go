package server

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/store"
)

// TestSystemEmailSettings: the SMTP settings are stored with the password
// sealed, the password is never returned, kept when the form leaves it
// empty and removed on request; bad input gets a clear message.
func TestSystemEmailSettings(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	var st api.SystemEmailSettings
	if code := admin.do("GET", "/settings/system-email", nil, &st); code != 200 || st.Configured || st.Host != nil || st.Tls != api.SystemEmailTlsStarttls {
		t.Fatalf("empty: %d %+v", code, st)
	}
	req := api.SystemEmailRequest{Host: "smtp.example.com", Tls: api.SystemEmailTlsStarttls, Username: ptr("mailer"),
		Password: ptr("smtp secret 42"), From: "CON10ER <hello@example.com>", ReplyTo: ptr("ops@example.com")}
	code, _, body := admin.raw("PUT", "/settings/system-email", "application/json", jsonBody(t, req), nil)
	if code != 200 || strings.Contains(string(body), "smtp secret 42") {
		t.Fatalf("put: %d %s", code, body)
	}
	_ = json.Unmarshal(body, &st)
	if !st.Configured || !st.PasswordSet || deref(st.Host) != "smtp.example.com" || st.Port != nil || deref(st.Username) != "mailer" ||
		deref(st.ReplyTo) != "ops@example.com" || deref(st.Sender) != "hello@example.com" {
		t.Fatalf("settings: %+v", st)
	}
	raw, err := e.db.GetSetting(context.Background(), settingSystemEmail)
	if err != nil || strings.Contains(raw, "smtp secret 42") || !strings.Contains(raw, `"password":"`) {
		t.Fatalf("stored: %q %v", raw, err)
	}
	code, _, body = admin.raw("GET", "/settings/system-email", "", nil, nil)
	if code != 200 || strings.Contains(string(body), "smtp secret 42") || strings.Contains(string(body), `"password"`) {
		t.Fatalf("get: %d %s", code, body)
	}
	cfg, ok := e.h.systemMailConfig(context.Background())
	if !ok || cfg.Password != "smtp secret 42" || cfg.ReplyTo != "ops@example.com" {
		t.Fatalf("config: %v %+v", ok, cfg)
	}

	// Empty password keeps the stored one.
	req.Password, req.Port = nil, ptr(2525)
	if code := admin.do("PUT", "/settings/system-email", req, &st); code != 200 || !st.PasswordSet || deref(st.Port) != 2525 {
		t.Fatalf("keep: %d %+v", code, st)
	}
	if cfg, _ := e.h.systemMailConfig(context.Background()); cfg.Password != "smtp secret 42" {
		t.Fatal("password not kept")
	}
	// A username needs a password.
	req.ClearPassword = ptr(true)
	if code, c := admin.fileErr("PUT", "/settings/system-email", req); code != 400 || c != "bad_request" {
		t.Fatalf("clear with user: %d %s", code, c)
	}
	req.Username = nil
	st = api.SystemEmailSettings{}
	if code := admin.do("PUT", "/settings/system-email", req, &st); code != 200 || st.PasswordSet || st.Username != nil {
		t.Fatalf("clear: %d %+v", code, st)
	}

	for name, bad := range map[string]api.SystemEmailRequest{
		"no host":      {Tls: api.SystemEmailTlsTls, From: "a@example.com"},
		"url as host":  {Host: "https://smtp.example.com", Tls: api.SystemEmailTlsTls, From: "a@example.com"},
		"bad tls":      {Host: "smtp.example.com", Tls: "ssl", From: "a@example.com"},
		"bad port":     {Host: "smtp.example.com", Tls: api.SystemEmailTlsTls, Port: ptr(70000), From: "a@example.com"},
		"no from":      {Host: "smtp.example.com", Tls: api.SystemEmailTlsTls},
		"bad from":     {Host: "smtp.example.com", Tls: api.SystemEmailTlsTls, From: "CON10ER"},
		"bad reply-to": {Host: "smtp.example.com", Tls: api.SystemEmailTlsTls, From: "a@example.com", ReplyTo: ptr("x")},
		"auth plain": {Host: "smtp.example.com", Tls: api.SystemEmailTlsNone, From: "a@example.com", Username: ptr("u"),
			Password: ptr("p")},
	} {
		var er api.Error
		if code := admin.do("PUT", "/settings/system-email", bad, &er); code != 400 || er.Message == "" {
			t.Errorf("%s: %d %+v", name, code, er)
		}
	}

	// Switching off removes the settings.
	if code := admin.do("DELETE", "/settings/system-email", nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	st = api.SystemEmailSettings{}
	if code := admin.do("GET", "/settings/system-email", nil, &st); code != 200 || st.Configured || st.Host != nil {
		t.Fatalf("after delete: %d %+v", code, st)
	}
	events, _ := e.db.ListAudit(context.Background(), store.AuditFilter{ActionPrefix: "settings.system_email."})
	var actions []string
	for _, ev := range events {
		actions = append(actions, ev.Action)
		if strings.Contains(ev.Details, "smtp secret") {
			t.Fatalf("audit leaks the password: %s", ev.Details)
		}
	}
	if !strings.Contains(strings.Join(actions, ","), "settings.system_email.delete") {
		t.Fatalf("audit: %v", actions)
	}

	// Only settings:manage.
	viewer := e.verifiedUser(admin, "vera", "vera@example.com", "viewer")
	if code := viewer.do("GET", "/settings/system-email", nil, nil); code != 403 {
		t.Fatalf("viewer: %d", code)
	}
}

func jsonBody(t *testing.T, v any) *strings.Reader {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return strings.NewReader(string(b))
}

// TestSystemEmailLegacyChannel: a 0.4.2 setting that chose an e-mail
// channel keeps working and is copied into the new form (SMTP settings and
// password) on the first read.
func TestSystemEmailLegacyChannel(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.NotifyPolicy = netguard.Policy{AllowPrivate: true} })
	mb := startMailbox(t)
	admin := e.admin()
	var ch api.NotificationChannel
	if code := admin.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "smtp", Kind: api.NotificationChannelRequestKindEmail,
		Config: map[string]any{"host": "127.0.0.1", "port": mb.port(), "tls": "none", "from": "CON10ER <noreply@example.com>",
			"username": "mailer", "password": "legacy secret", "to": []string{"ops@example.com"}}}, &ch); code != 201 {
		t.Fatalf("channel: %d", code)
	}
	ctx := context.Background()
	if err := e.db.SetSetting(ctx, settingSystemEmail, `{"channelId":"`+ch.Id+`"}`); err != nil {
		t.Fatal(err)
	}
	var st api.SystemEmailSettings
	if code := admin.do("GET", "/settings/system-email", nil, &st); code != 200 || !st.Configured || deref(st.Host) != "127.0.0.1" ||
		deref(st.Port) != mb.port() || st.Tls != api.SystemEmailTlsNone || deref(st.Username) != "mailer" || !st.PasswordSet ||
		deref(st.From) != "CON10ER <noreply@example.com>" {
		t.Fatalf("migrated: %d %+v", code, st)
	}
	raw, _ := e.db.GetSetting(ctx, settingSystemEmail)
	var s systemEmailSetting
	if err := json.Unmarshal([]byte(raw), &s); err != nil || s.ChannelID != "" || s.Host != "127.0.0.1" || strings.Contains(raw, "legacy secret") {
		t.Fatalf("stored after migration: %s", raw)
	}
	if cfg, ok := e.h.systemMailConfig(ctx); !ok || cfg.Password != "legacy secret" {
		t.Fatalf("password not copied: %+v", cfg)
	}
	// Deleting the channel no longer matters.
	if code := admin.do("DELETE", "/notification-channels/"+ch.Id, nil, nil); code != 204 {
		t.Fatalf("delete channel: %d", code)
	}
	if !e.h.mailAvailable(ctx) {
		t.Fatal("system mail lost with the channel")
	}

	// A legacy setting whose channel is switched off stays "not set up".
	if code := admin.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "off", Kind: api.NotificationChannelRequestKindEmail,
		Enabled: ptr(false), Config: map[string]any{"host": "127.0.0.1", "tls": "none", "from": "a@example.com", "to": []string{"b@example.com"}}},
		&ch); code != 201 {
		t.Fatalf("channel: %d", code)
	}
	_ = e.db.SetSetting(ctx, settingSystemEmail, `{"channelId":"`+ch.Id+`"}`)
	st = api.SystemEmailSettings{}
	if code := admin.do("GET", "/settings/system-email", nil, &st); code != 200 || st.Configured || st.Host != nil {
		t.Fatalf("disabled legacy channel: %d %+v", code, st)
	}
	// Legacy sends work right away (without a GET first).
	_ = e.db.SetSetting(ctx, settingSystemEmail, `{"channelId":"missing"}`)
	if e.h.mailAvailable(ctx) {
		t.Fatal("missing channel counts as set up")
	}
}

// TestSystemEmailTest: the test goes to the own address, also an
// unconfirmed one; failures come back with the SMTP error and are audited.
func TestSystemEmailTest(t *testing.T) {
	e, admin, mb := mailEnv(t)
	var er api.Error
	if code := admin.do("POST", "/settings/system-email/test", nil, &er); code != 409 || er.Code != "no_email" ||
		!strings.Contains(er.Message, "Einstellungen › Persönlich") {
		t.Fatalf("no address: %d %+v", code, er)
	}
	// An unconfirmed address (set while mail was off) is enough for the test.
	ctx := context.Background()
	u, err := e.db.GetUserByUsername(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.db.SetUserEmail(ctx, u.ID, "admin@example.com", nil, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if code := admin.do("POST", "/settings/system-email/test", nil, nil); code != 204 {
		t.Fatalf("test: %d", code)
	}
	got := mb.wait(t, "admin@example.com", 1)
	if !strings.Contains(got[0].body, "E-Mail-Versand") && !strings.Contains(got[0].body, "e-mail delivery") {
		t.Fatalf("mail: %s", got[0].body)
	}

	// Nothing listens on the port: 502 with a readable reason.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	if code := admin.do("PUT", "/settings/system-email", api.SystemEmailRequest{Host: "127.0.0.1", Port: ptr(port), Tls: api.SystemEmailTlsNone,
		From: "noreply@example.com"}, nil); code != 200 {
		t.Fatalf("put: %d", code)
	}
	er = api.Error{}
	if code := admin.do("POST", "/settings/system-email/test", nil, &er); code != 502 || er.Code != "delivery_failed" ||
		!strings.Contains(er.Message, "admin@example.com") || !strings.Contains(er.Message, "connect") || strings.Contains(er.Message, "notify email:") {
		t.Fatalf("failure: %d %+v", code, er)
	}
	events, _ := e.db.ListAudit(ctx, store.AuditFilter{ActionPrefix: "settings.system_email.test"})
	failed := false
	for _, ev := range events {
		failed = failed || ev.Outcome == outcomeFailure
	}
	if !failed {
		t.Fatalf("failure not audited: %+v", events)
	}
}

// TestChannelUsesSystemMail: an e-mail channel can send through the
// system mail; it then only needs recipients.
func TestChannelUsesSystemMail(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.NotifyPolicy = netguard.Policy{AllowPrivate: true} })
	mb := startMailbox(t)
	admin := e.admin()
	cfg := map[string]any{"useSystemMail": true, "to": []string{"team@example.com"}}
	var er api.Error
	if code := admin.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "team", Kind: api.NotificationChannelRequestKindEmail,
		Config: cfg}, &er); code != 400 || !strings.Contains(er.Message, "E-Mail-Versand") {
		t.Fatalf("without system mail: %d %+v", code, er)
	}
	if code := admin.do("PUT", "/settings/system-email", api.SystemEmailRequest{Host: "127.0.0.1", Port: ptr(mb.port()), Tls: api.SystemEmailTlsNone,
		From: "CON10ER <noreply@example.com>", ReplyTo: ptr("ops@example.com")}, nil); code != 200 {
		t.Fatalf("put: %d", code)
	}
	var ch api.NotificationChannel
	if code := admin.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "team", Kind: api.NotificationChannelRequestKindEmail,
		Config: cfg}, &ch); code != 201 {
		t.Fatalf("channel: %d", code)
	}
	// Recipients are still required.
	if code := admin.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "empty", Kind: api.NotificationChannelRequestKindEmail,
		Config: map[string]any{"useSystemMail": true}}, nil); code != 400 {
		t.Fatalf("no recipients: %d", code)
	}
	var res api.NotificationTestResult
	if code := admin.do("POST", "/notification-channels/"+ch.Id+"/test", nil, &res); code != 200 || !res.Ok {
		t.Fatalf("test: %d %+v", code, res)
	}
	got := mb.wait(t, "team@example.com", 1)
	if !strings.Contains(got[0].body, "From: \"CON10ER\" <noreply@example.com>") || !strings.Contains(got[0].body, "Reply-To: <ops@example.com>") ||
		!strings.Contains(got[0].body, "Testnachricht") {
		t.Fatalf("mail: %s", got[0].body)
	}
	// Switched off: the channel reports the reason.
	if code := admin.do("DELETE", "/settings/system-email", nil, nil); code != 204 {
		t.Fatal("delete")
	}
	if code := admin.do("POST", "/notification-channels/"+ch.Id+"/test", nil, &res); code != 200 || res.Ok ||
		!strings.Contains(deref(res.Error), "E-Mail-Versand") {
		t.Fatalf("test off: %d %+v", code, res)
	}
}

// TestSystemMailChannelPlatformOnly: only platform administrators may let
// a channel send through the server's SMTP account; tenant administrators
// enter their own SMTP server. Channels that already use it keep working.
func TestSystemMailChannelPlatformOnly(t *testing.T) {
	f := newTenantFixture(t)
	if code := f.admin.do("PUT", "/settings/system-email", api.SystemEmailRequest{Host: "127.0.0.1", Port: ptr(2525), Tls: api.SystemEmailTlsNone,
		From: "noreply@example.com"}, nil); code != 200 {
		t.Fatalf("put: %d", code)
	}
	sys := map[string]any{"useSystemMail": true, "to": []string{"kanzlei@example.com"}}
	var er api.Error
	if code := f.adminA.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "kanzlei", Kind: api.NotificationChannelRequestKindEmail,
		Config: sys}, &er); code != 403 || !strings.Contains(er.Message, "Server-Administratoren") {
		t.Fatalf("tenant admin: %d %+v", code, er)
	}
	// Own SMTP works for the tenant administrator.
	var own api.NotificationChannel
	if code := f.adminA.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "eigen", Kind: api.NotificationChannelRequestKindEmail,
		Config: map[string]any{"host": "smtp.example.com", "tls": "starttls", "from": "a@example.com", "to": []string{"b@example.com"}}}, &own); code != 201 {
		t.Fatalf("own smtp: %d", code)
	}
	// ... but may not switch it to the system mail.
	if code := f.adminA.do("PUT", "/notification-channels/"+own.Id, api.NotificationChannelRequest{Name: "eigen", Kind: api.NotificationChannelRequestKindEmail,
		Config: sys}, nil); code != 403 {
		t.Fatalf("switch: %d", code)
	}
	// A channel of the tenant that already uses it stays editable.
	ctx := store.WithTenant(context.Background(), f.a.Id)
	now := time.Now().UTC()
	if err := f.e.db.CreateNotificationChannel(ctx, store.NotificationChannel{ID: "c-legacy", Name: "alt", Kind: "email", Enabled: true,
		Config: `{"useSystemMail":true,"to":["kanzlei@example.com"]}`, CreatedBy: "admin", CreatedAt: now, UpdatedBy: "admin", UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if code := f.adminA.do("PUT", "/notification-channels/c-legacy", api.NotificationChannelRequest{Name: "alt", Kind: api.NotificationChannelRequestKindEmail,
		Config: sys, Enabled: ptr(false)}, nil); code != 200 {
		t.Fatalf("edit existing: %d", code)
	}
	// The platform administrator may.
	if code := f.admin.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "plattform", Kind: api.NotificationChannelRequestKindEmail,
		Config: sys}, nil); code != 201 {
		t.Fatalf("platform admin: %d", code)
	}
}
