package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/time/rate"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/notify"
	"github.com/callmetechie/con10er/internal/store"
)

// User profile (0.4.2): e-mail address with confirmation, language, time
// zone, avatar, personal e-mail notifications, forgotten password and the
// system e-mail that sends all of this.

const (
	settingSystemEmail = "system.email"
	emailVerifyTTL     = 24 * time.Hour
	passwordResetTTL   = time.Hour
)

var (
	errMailUnavailable = errStatus(http.StatusConflict, "mail_unavailable",
		"Der E-Mail-Versand ist nicht eingerichtet: ein Administrator richtet ihn unter Einstellungen › Server › E-Mail-Versand ein")
	errEmailTaken   = errStatus(http.StatusConflict, "email_taken", "Diese E-Mail-Adresse nutzt bereits ein anderes Konto")
	errEmailManaged = errStatus(http.StatusConflict, "email_managed",
		"Die E-Mail-Adresse kommt vom Anmeldeanbieter und wird dort geändert")
	errInvalidLink = errStatus(http.StatusBadRequest, "invalid_token", "Der Link ist ungültig, abgelaufen oder wurde schon benutzt")
)

// profileState holds the rate limits of mail-sending endpoints.
type profileState struct {
	mu       sync.Mutex
	limiters map[string]*rate.Limiter
	resets   map[string]chan struct{} // see oneReset
}

// oneReset waits until no other reset link of the account is on its way. A
// new link replaces the one before, so the mails must leave in the order of
// their links: else the last mail to arrive may hold a dead link.
func (s *profileState) oneReset(ctx context.Context, userID string) (release func(), err error) {
	s.mu.Lock()
	if s.resets == nil {
		s.resets = map[string]chan struct{}{}
	}
	c := s.resets[userID]
	if c == nil {
		c = make(chan struct{}, 1)
		s.resets[userID] = c
	}
	s.mu.Unlock()
	select {
	case c <- struct{}{}:
		return func() { <-c }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// allow applies a limit of burst messages, then one per every, per key.
func (s *profileState) allow(key string, every time.Duration, burst int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.limiters == nil {
		s.limiters = map[string]*rate.Limiter{}
	}
	if len(s.limiters) > 10000 {
		for k, l := range s.limiters {
			if l.Tokens() >= float64(l.Burst()) {
				delete(s.limiters, k)
			}
		}
	}
	l, ok := s.limiters[key]
	if !ok {
		l = rate.NewLimiter(rate.Every(every), burst)
		s.limiters[key] = l
	}
	return l.Allow()
}

// ---- notification choices ----

type notifyPrefs struct {
	Approvals    bool `json:"approvals"`
	OwnRequests  bool `json:"ownRequests"`
	Alerts       bool `json:"alerts"`
	Certificates bool `json:"certificates"`
	// SupportRequests: answers to own support requests and new requests at the own level (0.6.0).
	SupportRequests bool `json:"supportRequests"`
}

// prefsOf returns the e-mail notification choices of u (all on by default).
func prefsOf(u store.User) notifyPrefs {
	p := notifyPrefs{Approvals: true, OwnRequests: true, Alerts: true, Certificates: true, SupportRequests: true}
	if u.NotifyPrefs != "" {
		_ = json.Unmarshal([]byte(u.NotifyPrefs), &p)
	}
	return p
}

// ---- e-mail addresses ----

// normalizeEmail checks a bare address ("" stays "").
func normalizeEmail(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || len(s) > 254 || !strings.Contains(s[strings.LastIndexByte(s, '@')+1:], ".") {
		return "", badRequest("Bitte gib eine gültige E-Mail-Adresse an (name@example.com)")
	}
	return s, nil
}

// hidesEmails reports whether the caller is the AI assistant: it never
// sees the addresses of other users.
func (h *handlers) hidesEmails(ctx context.Context) bool {
	p, ok := principalFrom(ctx)
	if !ok {
		return false
	}
	if a, ok := assistantFrom(ctx); ok && a.Assistant {
		return true
	}
	return h.isAssistantAccount(ctx, p.User)
}

// redactEmail removes the address of u unless it is the caller's own.
func redactEmail(ctx context.Context, u api.User) api.User {
	if p, ok := principalFrom(ctx); ok && p.User.ID == u.Id {
		return u
	}
	u.Email, u.EmailVerified, u.PendingEmail = nil, nil, nil
	// New accounts carry their address as internal username (0.10.0).
	if looksLikeEmail(u.Username) {
		u.Username = hiddenEmail
	}
	if u.LoginName != nil && looksLikeEmail(*u.LoginName) {
		u.LoginName = nil
	}
	return u
}

// ---- system mail ----

// systemEmailSetting is the stored form of the system mail (setting
// "system.email"): the SMTP server and sender, the password sealed.
// 0.4.2 stored only ChannelID, the e-mail channel chosen for system mail;
// such a setting is copied into the current form on the first read.
type systemEmailSetting struct {
	ChannelID string `json:"channelId,omitempty"` // 0.4.2 only
	Host      string `json:"host,omitempty"`
	Port      int    `json:"port,omitempty"`
	TLS       string `json:"tls,omitempty"`
	Username  string `json:"username,omitempty"`
	Password  string `json:"password,omitempty"` // sealed, base64
	From      string `json:"from,omitempty"`
	ReplyTo   string `json:"replyTo,omitempty"`
}

const systemEmailAAD = "system-email/password"

// loadSystemEmail returns the stored setting ({} when there is none),
// after copying a 0.4.2 setting (chosen channel) into the current form.
func (h *handlers) loadSystemEmail(ctx context.Context) (systemEmailSetting, error) {
	var s systemEmailSetting
	if h.opts.Store == nil {
		return s, nil
	}
	raw, err := h.opts.Store.GetSetting(ctx, settingSystemEmail)
	if isStoreNotFound(err) || (err == nil && raw == "") {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if json.Unmarshal([]byte(raw), &s) != nil {
		return systemEmailSetting{}, nil
	}
	if s.Host == "" && s.ChannelID != "" {
		return h.migrateSystemEmail(ctx, s.ChannelID)
	}
	return s, nil
}

// migrateSystemEmail copies the SMTP server, sender and password of the
// e-mail channel a 0.4.2 setting chose. A channel that is gone, switched
// off or not usable leaves the setting as it is (no system mail, as before).
func (h *handlers) migrateSystemEmail(ctx context.Context, channelID string) (systemEmailSetting, error) {
	legacy := systemEmailSetting{ChannelID: channelID}
	c, err := h.opts.Store.GetNotificationChannel(store.Unscoped(ctx), channelID)
	if err != nil || c.Kind != "email" || !c.Enabled {
		return legacy, nil //nolint:nilerr // a missing channel means: not set up
	}
	if use, _ := notify.UsesSystemMail(c.Kind, []byte(c.Config)); use {
		return legacy, nil
	}
	var cfg notify.EmailConfig
	if json.Unmarshal([]byte(c.Config), &cfg) != nil {
		return legacy, nil
	}
	secrets, err := h.channelSecrets(c)
	if err != nil {
		return legacy, err
	}
	s := systemEmailSetting{Host: cfg.Host, Port: cfg.Port, TLS: cfg.TLS, Username: cfg.Username, From: cfg.From}
	if pw := secrets["password"]; pw != "" {
		if h.opts.Secrets == nil {
			return legacy, errSecretsMissing
		}
		s.Password = base64.StdEncoding.EncodeToString(h.opts.Secrets.Seal([]byte(pw), systemEmailAAD))
	}
	raw, _ := json.Marshal(s) //nolint:gosec // the password is sealed
	if err := h.opts.Store.SetSetting(ctx, settingSystemEmail, string(raw)); err != nil {
		return legacy, err
	}
	h.log.InfoContext(ctx, "system e-mail: copied SMTP settings from notification channel", "channel", c.Name)
	return s, nil
}

// systemMailConfig returns the SMTP configuration of the system mail
// with the password opened; false when system mail is not set up.
func (h *handlers) systemMailConfig(ctx context.Context) (notify.SystemMailConfig, bool) {
	s, err := h.loadSystemEmail(ctx)
	if err != nil {
		h.log.WarnContext(ctx, "system e-mail settings", "error", err)
		return notify.SystemMailConfig{}, false
	}
	if s.Host == "" || s.From == "" {
		return notify.SystemMailConfig{}, false
	}
	c := notify.SystemMailConfig{Host: s.Host, Port: s.Port, TLS: s.TLS, Username: s.Username, From: s.From, ReplyTo: s.ReplyTo}
	if s.Password != "" {
		pw, err := h.openSystemEmailPassword(s.Password)
		if err != nil {
			h.log.WarnContext(ctx, "system e-mail password", "error", err)
			return notify.SystemMailConfig{}, false
		}
		c.Password = pw
	}
	return c, true
}

func (h *handlers) openSystemEmailPassword(sealed string) (string, error) {
	if h.opts.Secrets == nil {
		return "", errors.New("secret key not configured")
	}
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return "", err
	}
	b, err := h.opts.Secrets.Open(raw, systemEmailAAD)
	if err != nil {
		return "", fmt.Errorf("password cannot be decrypted (wrong CON10ER_SECRET_KEY?): %w", err)
	}
	return string(b), nil
}

func (h *handlers) mailAvailable(ctx context.Context) bool {
	_, ok := h.systemMailConfig(ctx)
	return ok
}

func (h *handlers) mailOptions() notify.Options {
	if h.notifier != nil {
		return h.notifier.opts
	}
	return notify.Options{}
}

// sendSystemMail sends one system mail now.
func (h *handlers) sendSystemMail(ctx context.Context, to string, c mailContent) error {
	cfg, ok := h.systemMailConfig(ctx)
	if !ok {
		return errMailUnavailable
	}
	sctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return notify.SendSystemMail(sctx, cfg, h.mailOptions(), c.render(to))
}

// sendThroughSystemMail delivers a channel message to recipients through
// the system mail (e-mail channels with useSystemMail).
func (h *handlers) sendThroughSystemMail(ctx context.Context, to []string, msg notify.Message) error {
	cfg, ok := h.systemMailConfig(ctx)
	if !ok {
		return errors.New("der Server-E-Mail-Versand ist nicht eingerichtet (Einstellungen › Server › E-Mail-Versand)")
	}
	s, err := notify.NewSystemMailSender(cfg, to, h.mailOptions())
	if err != nil {
		return err
	}
	return s.Send(ctx, msg)
}

// background runs fn after the request, like notification deliveries.
func (h *handlers) background(ctx context.Context, fn func(ctx context.Context)) {
	n := h.notifier
	if n == nil {
		return
	}
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return
	}
	n.wg.Add(1)
	n.mu.Unlock()
	go func() {
		defer n.wg.Done()
		bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		fn(bctx)
	}()
}

// mailLater sends a system mail in the background and logs failures.
func (h *handlers) mailLater(ctx context.Context, to string, c mailContent) {
	h.background(ctx, func(ctx context.Context) {
		if err := h.sendSystemMail(ctx, to, c); err != nil {
			h.log.WarnContext(ctx, "system mail failed", "event", c.Event, "error", err)
		}
	})
}

func (h *handlers) link(ctx context.Context, path string) string {
	return h.publicURL(ctx) + path
}

// ---- profile ----

func (h *handlers) profileOf(ctx context.Context, u store.User) api.Profile {
	p := prefsOf(u)
	return api.Profile{
		User: h.withLoginInfo(ctx, toAPIUser(u), u),
		Notifications: api.NotificationPrefs{Approvals: p.Approvals, OwnRequests: p.OwnRequests, Alerts: p.Alerts,
			Certificates: p.Certificates, SupportRequests: ptr(p.SupportRequests)},
		MailAvailable: h.mailAvailable(ctx),
		EmailManaged:  u.AuthSource == store.AuthSourceExternal,
		PasswordLocal: u.PasswordHash != "" && u.AuthSource != store.AuthSourceExternal,
	}
}

// reloadSelf reads the caller's account again after a change.
func (h *handlers) reloadSelf(ctx context.Context, id string) (store.User, error) {
	return h.opts.Store.GetUser(store.Unscoped(ctx), id)
}

func (h *handlers) GetMyProfile(ctx context.Context, _ api.GetMyProfileRequestObject) (api.GetMyProfileResponseObject, error) {
	p, err := requireAccount(ctx)
	if err != nil {
		return nil, err
	}
	u, err := h.reloadSelf(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	return api.GetMyProfile200JSONResponse(h.profileOf(ctx, u)), nil
}

func (h *handlers) UpdateMyProfile(ctx context.Context, req api.UpdateMyProfileRequestObject) (api.UpdateMyProfileResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	u, err := h.reloadSelf(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	b := req.Body
	prof := store.UserProfile{DisplayName: u.DisplayName, Locale: u.Locale, Timezone: u.Timezone, NotifyPrefs: u.NotifyPrefs}
	changes := map[string]any{}
	if b.DisplayName != nil {
		d := strings.TrimSpace(*b.DisplayName)
		if len([]rune(d)) > 128 || strings.ContainsAny(d, "\r\n\t") {
			return nil, badRequest("Der Anzeigename darf höchstens 128 Zeichen haben")
		}
		if d == "" {
			d = u.Username
		}
		if d != prof.DisplayName {
			prof.DisplayName, changes["displayName"] = d, d
		}
	}
	if b.Locale != nil {
		l := string(*b.Locale)
		if l != "" && l != "de" && l != "en" {
			return nil, badRequest("Sprache: de, en oder leer")
		}
		if l != prof.Locale {
			prof.Locale, changes["locale"] = l, l
		}
	}
	if b.Timezone != nil {
		tz := strings.TrimSpace(*b.Timezone)
		if tz != "" {
			if _, err := time.LoadLocation(tz); err != nil || tz == "Local" || len(tz) > 64 {
				return nil, badRequest("Unbekannte Zeitzone (IANA-Name wie Europe/Berlin)")
			}
		}
		if tz != prof.Timezone {
			prof.Timezone, changes["timezone"] = tz, tz
		}
	}
	if b.Notifications != nil {
		n := notifyPrefs{Approvals: b.Notifications.Approvals, OwnRequests: b.Notifications.OwnRequests,
			Alerts: b.Notifications.Alerts, Certificates: b.Notifications.Certificates, SupportRequests: prefsOf(u).SupportRequests}
		if b.Notifications.SupportRequests != nil {
			n.SupportRequests = *b.Notifications.SupportRequests
		}
		if n != prefsOf(u) {
			raw, _ := json.Marshal(n)
			prof.NotifyPrefs, changes["notifications"] = string(raw), n
		}
	}
	if len(changes) > 0 {
		if err := h.opts.Store.UpdateUserProfile(ctx, u.ID, prof, time.Now().UTC()); err != nil {
			return nil, err
		}
		h.audit(ctx, auditEntry{Action: "user.profile.update", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
			Outcome: outcomeSuccess, Details: changes})
		if u, err = h.reloadSelf(ctx, u.ID); err != nil {
			return nil, err
		}
	}
	return api.UpdateMyProfile200JSONResponse(h.profileOf(ctx, u)), nil
}

// startVerification sends a confirmation link for email to u.
func (h *handlers) startVerification(ctx context.Context, u store.User, email string, changed bool) error {
	raw, hash := auth.NewEmailToken()
	now := time.Now().UTC()
	if err := h.opts.Store.ReplaceEmailToken(ctx, store.EmailToken{ID: uuid.NewString(), UserID: u.ID, Purpose: store.EmailTokenVerify,
		TokenHash: hash, Email: email, CreatedAt: now, ExpiresAt: now.Add(emailVerifyTTL)}); err != nil {
		return err
	}
	h.mailLater(ctx, email, verifyMail(mailLang(u.Locale), u.DisplayName, email, h.link(ctx, "/confirm-email?token="+raw), changed))
	return nil
}

func (h *handlers) ChangeMyEmail(ctx context.Context, req api.ChangeMyEmailRequestObject) (api.ChangeMyEmailResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	u, err := h.reloadSelf(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	if u.AuthSource == store.AuthSourceExternal {
		return nil, errEmailManaged
	}
	email, err := normalizeEmail(req.Body.Email)
	if err != nil {
		return nil, err
	}
	// The address is the login name (0.10.0): changing it needs the password and,
	// when set up, a fresh second factor.
	if err := h.requireFreshIfEnrolled(ctx, p); err != nil {
		return nil, err
	}
	if u.PasswordHash != "" {
		switch err := h.opts.Auth.CheckPassword(ctx, u, deref(req.Body.CurrentPassword)); {
		case errors.Is(err, auth.ErrRateLimited):
			return nil, errRateLimited
		case errors.Is(err, auth.ErrInvalidCredentials):
			h.audit(ctx, auditEntry{Action: "user.email.change", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
				Outcome: outcomeFailure, Details: map[string]any{"reason": "invalid password"}})
			return nil, errStatus(http.StatusBadRequest, "invalid_password", "Das aktuelle Passwort ist falsch")
		case err != nil:
			return nil, err
		}
	}
	now := time.Now().UTC()
	entry := auditEntry{Action: "user.email.change", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeSuccess, Details: map[string]any{}}
	switch {
	case email == "":
		if err := h.opts.Store.SetUserEmail(ctx, u.ID, "", nil, "", now); err != nil {
			return nil, err
		}
		_ = h.opts.Store.DeleteEmailTokens(ctx, u.ID, store.EmailTokenVerify)
		entry.Details["removed"] = true
		if u.EmailVerified() {
			lang := mailLang(u.Locale)
			h.mailLater(ctx, u.Email, securityMail(lang, u.DisplayName,
				tr(lang, "Die E-Mail-Adresse wurde aus deinem CON10ER-Konto entfernt. An diese Adresse kommen keine Nachrichten mehr.",
					"The e-mail address was removed from your CON10ER account. No more messages go to this address."), nil, ""))
		}
	case strings.EqualFold(email, u.Email):
		// Back to the address in force: drop a pending change; confirm it if it never was.
		if err := h.opts.Store.SetUserEmail(ctx, u.ID, u.Email, u.EmailVerifiedAt, "", now); err != nil {
			return nil, err
		}
		_ = h.opts.Store.DeleteEmailTokens(ctx, u.ID, store.EmailTokenVerify)
		if !u.EmailVerified() && h.mailAvailable(ctx) {
			if err := h.startVerification(ctx, u, u.Email, false); err != nil {
				return nil, err
			}
			entry.Details["verificationSent"] = true
		}
	default:
		if inUse, err := h.opts.Store.EmailInUse(ctx, email, u.ID); err != nil {
			return nil, err
		} else if inUse {
			return nil, errEmailTaken
		}
		if !h.mailAvailable(ctx) {
			// Without system mail an address can be stored but not confirmed;
			// a confirmed address is never replaced unconfirmed.
			if u.EmailVerified() {
				return nil, errMailUnavailable
			}
			if err := h.opts.Store.SetUserEmail(ctx, u.ID, email, nil, "", now); err != nil {
				if errors.Is(err, store.ErrConflict) {
					return nil, errEmailTaken
				}
				return nil, err
			}
			entry.Details["email"], entry.Details["verified"] = email, false
			break
		}
		if err := h.opts.Store.SetUserEmail(ctx, u.ID, u.Email, u.EmailVerifiedAt, email, now); err != nil {
			return nil, err
		}
		if err := h.startVerification(ctx, u, email, u.Email != ""); err != nil {
			return nil, err
		}
		if u.EmailVerified() {
			h.mailLater(ctx, u.Email, emailChangeNotice(mailLang(u.Locale), u.DisplayName, email, h.revertLink(ctx, u)))
		}
		entry.Details["pendingEmail"] = email
	}
	h.audit(ctx, entry)
	if u, err = h.reloadSelf(ctx, u.ID); err != nil {
		return nil, err
	}
	return api.ChangeMyEmail200JSONResponse(h.profileOf(ctx, u)), nil
}

func (h *handlers) ResendMyEmailConfirmation(ctx context.Context, _ api.ResendMyEmailConfirmationRequestObject) (api.ResendMyEmailConfirmationResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	u, err := h.reloadSelf(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	target, changed := u.PendingEmail, u.Email != ""
	if target == "" && u.Email != "" && !u.EmailVerified() {
		target, changed = u.Email, false
	}
	if target == "" {
		return nil, errStatus(http.StatusConflict, "nothing_to_confirm", "Es wartet keine Adresse auf Bestätigung")
	}
	if !h.mailAvailable(ctx) {
		return nil, errMailUnavailable
	}
	if !h.prof.allow("verify:"+u.ID, 5*time.Minute, 3) {
		return nil, errStatus(http.StatusTooManyRequests, "rate_limited", "Bitte warte ein paar Minuten, bevor du den Link erneut anforderst")
	}
	if err := h.startVerification(ctx, u, target, changed); err != nil {
		return nil, err
	}
	return api.ResendMyEmailConfirmation204Response{}, nil
}

func (h *handlers) CancelMyEmailChange(ctx context.Context, _ api.CancelMyEmailChangeRequestObject) (api.CancelMyEmailChangeResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	u, err := h.reloadSelf(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	if u.PendingEmail != "" {
		if err := h.opts.Store.SetUserEmail(ctx, u.ID, u.Email, u.EmailVerifiedAt, "", time.Now().UTC()); err != nil {
			return nil, err
		}
		_ = h.opts.Store.DeleteEmailTokens(ctx, u.ID, store.EmailTokenVerify)
		h.audit(ctx, auditEntry{Action: "user.email.change", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
			Outcome: outcomeSuccess, Details: map[string]any{"cancelled": u.PendingEmail}})
		if u, err = h.reloadSelf(ctx, u.ID); err != nil {
			return nil, err
		}
	}
	return api.CancelMyEmailChange200JSONResponse(h.profileOf(ctx, u)), nil
}

func (h *handlers) ConfirmEmail(ctx context.Context, req api.ConfirmEmailRequestObject) (api.ConfirmEmailResponseObject, error) {
	if !h.prof.allow("link-ip:"+reqFrom(ctx).meta.IP, 30*time.Second, 10) {
		return nil, errStatus(http.StatusTooManyRequests, "rate_limited", "Zu viele Versuche, bitte kurz warten")
	}
	uctx := store.Unscoped(ctx)
	now := time.Now().UTC()
	t, err := h.opts.Store.ConsumeEmailToken(uctx, auth.HashToken(strings.TrimSpace(req.Body.Token)), store.EmailTokenVerify, now)
	if isStoreNotFound(err) {
		h.audit(ctx, auditEntry{Action: "user.email.confirm", ResourceType: "user", Outcome: outcomeFailure,
			Details: map[string]any{"reason": "invalid token"}})
		return nil, errInvalidLink
	}
	if err != nil {
		return nil, err
	}
	u, err := h.opts.Store.GetUser(uctx, t.UserID)
	if err != nil {
		return nil, errInvalidLink
	}
	actx := context.WithValue(ctx, ctxPrincipal, &principal{User: u})
	switch {
	case u.PendingEmail != "" && strings.EqualFold(t.Email, u.PendingEmail):
		if inUse, err := h.opts.Store.EmailInUse(uctx, t.Email, u.ID); err != nil {
			return nil, err
		} else if inUse {
			return nil, errEmailTaken
		}
		old, oldVerified := u.Email, u.EmailVerified()
		if err := h.opts.Store.SetUserEmail(uctx, u.ID, u.PendingEmail, &now, "", now); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return nil, errEmailTaken
			}
			return nil, err
		}
		if oldVerified && !strings.EqualFold(old, u.PendingEmail) {
			lang := mailLang(u.Locale)
			mc := securityMail(lang, u.DisplayName,
				tr(lang, "Die E-Mail-Adresse deines CON10ER-Kontos ist jetzt "+u.PendingEmail+". Damit meldest du dich ab jetzt an; an diese Adresse kommen keine Nachrichten mehr.",
					"The e-mail address of your CON10ER account is now "+u.PendingEmail+". You sign in with it from now on; no more messages go to this address."),
				nil, h.revertLinkFor(ctx, u, old))
			mc.Button = tr(lang, "Das war ich nicht", "This was not me")
			h.mailLater(ctx, old, mc)
		}
		if old != "" && !strings.EqualFold(old, u.PendingEmail) {
			// The login name changed: other sessions end (the one that opened the link stays).
			keep := ""
			if cp, ok := principalFrom(ctx); ok && cp.User.ID == u.ID && cp.Token == nil {
				keep = cp.Session.ID
			}
			_ = h.opts.Store.DeleteUserSessions(uctx, u.ID, keep)
		}
		t.Email = u.PendingEmail
	case u.Email != "" && strings.EqualFold(t.Email, u.Email):
		if err := h.opts.Store.SetUserEmail(uctx, u.ID, u.Email, &now, u.PendingEmail, now); err != nil {
			return nil, err
		}
		t.Email = u.Email
	default:
		return nil, errInvalidLink
	}
	h.audit(actx, auditEntry{Action: "user.email.confirm", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeSuccess, TenantID: u.TenantID, Details: map[string]any{"email": t.Email}})
	return api.ConfirmEmail200JSONResponse{Email: t.Email}, nil
}

// ---- avatar ----

func (h *handlers) SetMyAvatar(ctx context.Context, req api.SetMyAvatarRequestObject) (api.SetMyAvatarResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	data, err := normalizeAvatar(req.Body.Image)
	if errors.Is(err, errAvatarInvalid) {
		return nil, badRequest(avatarInvalidMsg)
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if err := h.opts.Store.SetUserAvatar(ctx, p.User.ID, &store.Avatar{ContentType: "image/png", Data: data}, now); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "user.avatar.update", ResourceType: "user", ResourceID: p.User.ID, ResourceName: p.User.LoginName(),
		Outcome: outcomeSuccess})
	u, err := h.reloadSelf(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	return api.SetMyAvatar200JSONResponse(h.profileOf(ctx, u)), nil
}

func (h *handlers) DeleteMyAvatar(ctx context.Context, _ api.DeleteMyAvatarRequestObject) (api.DeleteMyAvatarResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.SetUserAvatar(ctx, p.User.ID, nil, time.Now().UTC()); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "user.avatar.delete", ResourceType: "user", ResourceID: p.User.ID, ResourceName: p.User.LoginName(),
		Outcome: outcomeSuccess})
	u, err := h.reloadSelf(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	return api.DeleteMyAvatar200JSONResponse(h.profileOf(ctx, u)), nil
}

func (h *handlers) GetUserAvatar(ctx context.Context, req api.GetUserAvatarRequestObject) (api.GetUserAvatarResponseObject, error) {
	p, err := requireAccount(ctx)
	if err != nil {
		return nil, err
	}
	// Users of other tenants do not exist for the caller (M35).
	if req.UserId != p.User.ID {
		if _, _, err := h.managedUser(ctx, p, req.UserId); err != nil {
			return nil, errNotFound
		}
	}
	a, err := h.opts.Store.GetUserAvatar(ctx, req.UserId)
	if isStoreNotFound(err) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	if ri := reqFrom(ctx); ri.w != nil {
		ri.w.Header().Set("Cache-Control", "private, max-age=86400")
		ri.w.Header().Set("X-Content-Type-Options", "nosniff")
	}
	return api.GetUserAvatar200ImagepngResponse{Body: io.NopCloser(bytes.NewReader(a.Data)), ContentLength: int64(len(a.Data))}, nil
}

// ---- forgotten password ----

func (h *handlers) ForgotPassword(ctx context.Context, req api.ForgotPasswordRequestObject) (api.ForgotPasswordResponseObject, error) {
	login := strings.TrimSpace(req.Body.Login)
	ip := reqFrom(ctx).meta.IP
	// The answer is the same in every case and the lookup runs after it, so
	// neither content nor timing tells whether an account exists.
	if login == "" || len(login) > 254 {
		return api.ForgotPassword202Response{}, nil
	}
	if !h.prof.allow("forgot-ip:"+ip, 2*time.Minute, 5) {
		h.audit(ctx, auditEntry{Action: "auth.password.forgot", ResourceType: "user", ResourceName: truncate(login, 64),
			Outcome: outcomeDenied, Details: map[string]any{"reason": "rate limited"}})
		return api.ForgotPassword202Response{}, nil
	}
	h.background(ctx, func(bctx context.Context) { h.sendPasswordReset(bctx, login) })
	return api.ForgotPassword202Response{}, nil
}

// sendPasswordReset mails a reset link to the account named by login, if
// it is a local account with a confirmed address.
func (h *handlers) sendPasswordReset(ctx context.Context, login string) {
	uctx := store.Unscoped(ctx)
	if !h.mailAvailable(uctx) {
		return
	}
	var (
		u   store.User
		err error
	)
	if strings.Contains(login, "@") {
		u, err = h.opts.Store.GetUserByEmail(uctx, login)
	}
	if err != nil || u.ID == "" {
		u, err = h.opts.Store.GetUserByUsername(uctx, login)
	}
	if err != nil || u.Kind != store.UserKindUser || u.Disabled || u.AuthSource == store.AuthSourceExternal ||
		u.PasswordHash == "" || !u.EmailVerified() {
		return
	}
	actx := context.WithValue(ctx, ctxPrincipal, &principal{User: u})
	if !h.prof.allow("forgot-user:"+u.ID, 20*time.Minute, 3) {
		h.audit(actx, auditEntry{Action: "auth.password.forgot", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
			Outcome: outcomeDenied, TenantID: u.TenantID, Details: map[string]any{"reason": "rate limited"}})
		return
	}
	release, err := h.prof.oneReset(ctx, u.ID)
	if err != nil {
		h.log.WarnContext(ctx, "password reset mail failed", "error", err)
		return
	}
	defer release()
	raw, hash := auth.NewEmailToken()
	now := time.Now().UTC()
	if err := h.opts.Store.ReplaceEmailToken(uctx, store.EmailToken{ID: uuid.NewString(), UserID: u.ID, Purpose: store.EmailTokenReset,
		TokenHash: hash, Email: u.Email, CreatedAt: now, ExpiresAt: now.Add(passwordResetTTL)}); err != nil {
		h.log.ErrorContext(ctx, "store reset token", "error", err)
		return
	}
	err = h.sendSystemMail(ctx, u.Email, resetMail(mailLang(u.Locale), u.DisplayName, h.link(ctx, "/reset-password?token="+raw)))
	outcome, details := outcomeSuccess, map[string]any{}
	if err != nil {
		outcome, details["error"] = outcomeFailure, truncate(err.Error(), 300)
		h.log.WarnContext(ctx, "password reset mail failed", "error", err)
	}
	h.audit(actx, auditEntry{Action: "auth.password.forgot", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcome, TenantID: u.TenantID, Details: details})
}

func (h *handlers) ResetPassword(ctx context.Context, req api.ResetPasswordRequestObject) (api.ResetPasswordResponseObject, error) {
	if !h.prof.allow("link-ip:"+reqFrom(ctx).meta.IP, 30*time.Second, 10) {
		return nil, errStatus(http.StatusTooManyRequests, "rate_limited", "Zu viele Versuche, bitte kurz warten")
	}
	if err := auth.CheckPasswordPolicy(req.Body.NewPassword); err != nil {
		if msg, ok := validationMessage(err); ok {
			return nil, badRequest(msg)
		}
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	hash := auth.HashToken(strings.TrimSpace(req.Body.Token))
	t, err := h.opts.Store.ConsumeEmailToken(uctx, hash, store.EmailTokenReset, time.Now().UTC())
	if isStoreNotFound(err) {
		// The link of an invitation (0.10.0) sets the first password.
		if it, ierr := h.opts.Store.ConsumeEmailToken(uctx, hash, store.EmailTokenInvite, time.Now().UTC()); ierr == nil {
			if err := h.acceptInvite(ctx, it, req.Body.NewPassword); err != nil {
				return nil, err
			}
			return api.ResetPassword204Response{}, nil
		} else if !isStoreNotFound(ierr) {
			return nil, ierr
		}
	}
	if isStoreNotFound(err) {
		h.audit(ctx, auditEntry{Action: "auth.password.reset", ResourceType: "user", Outcome: outcomeFailure,
			Details: map[string]any{"reason": "invalid token"}})
		return nil, errInvalidLink
	}
	if err != nil {
		return nil, err
	}
	u, err := h.opts.Store.GetUser(uctx, t.UserID)
	if err != nil || u.Disabled || u.Kind != store.UserKindUser || u.AuthSource == store.AuthSourceExternal {
		return nil, errInvalidLink
	}
	// SetPassword ends every session; the second factor stays as it is.
	if err := h.opts.Auth.SetPassword(uctx, u, "", req.Body.NewPassword); err != nil {
		if msg, ok := validationMessage(err); ok {
			return nil, badRequest(msg)
		}
		return nil, err
	}
	_ = h.opts.Store.DeleteEmailTokens(uctx, u.ID, store.EmailTokenReset)
	actx := context.WithValue(ctx, ctxPrincipal, &principal{User: u})
	h.audit(actx, auditEntry{Action: "auth.password.reset", ResourceType: "user", ResourceID: u.ID, ResourceName: u.LoginName(),
		Outcome: outcomeSuccess, TenantID: u.TenantID, Details: map[string]any{"sessionsEnded": true}})
	return api.ResetPassword204Response{}, nil
}

// ---- system e-mail settings ----

func (h *handlers) systemEmailSettings(ctx context.Context) (api.SystemEmailSettings, error) {
	out := api.SystemEmailSettings{Tls: api.SystemEmailTlsStarttls}
	s, err := h.loadSystemEmail(ctx)
	if err != nil {
		return out, err
	}
	if s.Host == "" {
		return out, nil
	}
	out.Host, out.Username, out.From, out.ReplyTo = ptr(s.Host), nonEmpty(s.Username), ptr(s.From), nonEmpty(s.ReplyTo)
	if s.Port != 0 {
		out.Port = ptr(s.Port)
	}
	if t := api.SystemEmailTls(s.TLS); t.Valid() {
		out.Tls = t
	}
	out.PasswordSet = s.Password != ""
	_, out.Configured = h.systemMailConfig(ctx)
	if a, err := mail.ParseAddress(s.From); err == nil {
		out.Sender = ptr(a.Address)
	}
	return out, nil
}

func (h *handlers) GetSystemEmail(ctx context.Context, _ api.GetSystemEmailRequestObject) (api.GetSystemEmailResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	out, err := h.systemEmailSettings(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetSystemEmail200JSONResponse(out), nil
}

var smtpHostRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// checkSystemEmail validates a request and returns the new setting
// (password not yet sealed: in pw; keep reports whether the stored one stays).
func checkSystemEmail(b api.SystemEmailRequest) (s systemEmailSetting, pw string, err error) {
	s.Host = strings.TrimSpace(b.Host)
	if s.Host == "" {
		return s, "", badRequest("Gib den SMTP-Server an (z. B. smtp.example.com)")
	}
	if net.ParseIP(s.Host) == nil && !smtpHostRE.MatchString(s.Host) {
		return s, "", badRequest("Der SMTP-Server ist kein gültiger Hostname und keine IP-Adresse (ohne https:// und ohne Port)")
	}
	if !b.Tls.Valid() {
		return s, "", badRequest("Wähle eine Verschlüsselung: TLS, STARTTLS oder keine")
	}
	s.TLS = string(b.Tls)
	if b.Port != nil && *b.Port != 0 {
		if *b.Port < 1 || *b.Port > 65535 {
			return s, "", badRequest("Der Port muss zwischen 1 und 65535 liegen")
		}
		s.Port = *b.Port
	}
	s.Username = strings.TrimSpace(deref(b.Username))
	if strings.ContainsAny(s.Username, "\r\n") || len(s.Username) > 254 {
		return s, "", badRequest("Der Benutzername ist ungültig")
	}
	s.From = strings.TrimSpace(b.From)
	if s.From == "" {
		return s, "", badRequest("Gib einen Absender an, z. B. CON10ER <hello@example.com>")
	}
	if _, err := mail.ParseAddress(s.From); err != nil || strings.ContainsAny(s.From, "\r\n") {
		return s, "", badRequest("Der Absender ist keine gültige E-Mail-Adresse (z. B. CON10ER <hello@example.com>)")
	}
	s.ReplyTo = strings.TrimSpace(deref(b.ReplyTo))
	if s.ReplyTo != "" {
		if _, err := mail.ParseAddress(s.ReplyTo); err != nil || strings.ContainsAny(s.ReplyTo, "\r\n") {
			return s, "", badRequest("„Antwort an“ ist keine gültige E-Mail-Adresse")
		}
	}
	return s, deref(b.Password), nil
}

func (h *handlers) SetSystemEmail(ctx context.Context, req api.SetSystemEmailRequestObject) (api.SetSystemEmailResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	s, pw, err := checkSystemEmail(*req.Body)
	if err != nil {
		return nil, err
	}
	old, err := h.loadSystemEmail(ctx)
	if err != nil {
		return nil, err
	}
	passwordChanged := false
	switch {
	case pw != "":
		if h.opts.Secrets == nil {
			return nil, errSecretsMissing
		}
		if strings.ContainsAny(pw, "\r\n") || len(pw) > 1024 {
			return nil, badRequest("Das Passwort ist ungültig")
		}
		s.Password = base64.StdEncoding.EncodeToString(h.opts.Secrets.Seal([]byte(pw), systemEmailAAD))
		passwordChanged = true
	case deref(req.Body.ClearPassword):
		passwordChanged = old.Password != ""
	default:
		s.Password = old.Password
	}
	if s.Username != "" && s.Password == "" {
		return nil, badRequest("Zum Benutzernamen gehört ein Passwort")
	}
	if s.Username != "" && s.TLS == notify.TLSNone && !isLoopbackHost(s.Host) {
		return nil, badRequest("Ohne Verschlüsselung darf CON10ER sich nur bei einem SMTP-Server auf diesem Rechner (localhost) anmelden; wähle TLS oder STARTTLS")
	}
	cfg := notify.SystemMailConfig{Host: s.Host, Port: s.Port, TLS: s.TLS, Username: s.Username, Password: "x", From: s.From, ReplyTo: s.ReplyTo}
	if s.Username == "" {
		cfg.Password = ""
	}
	if err := cfg.Validate(); err != nil {
		return nil, errStatus(http.StatusBadRequest, "invalid_config", err.Error())
	}
	raw, _ := json.Marshal(s) //nolint:gosec // the password is sealed
	if err := h.opts.Store.SetSetting(ctx, settingSystemEmail, string(raw)); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "settings.system_email.update", ResourceType: "settings", ResourceID: settingSystemEmail,
		Outcome: outcomeSuccess, Details: map[string]any{"host": s.Host, "port": s.Port, "tls": s.TLS, "from": s.From,
			"username": s.Username, "passwordChanged": passwordChanged}})
	out, err := h.systemEmailSettings(ctx)
	if err != nil {
		return nil, err
	}
	return api.SetSystemEmail200JSONResponse(out), nil
}

// isLoopbackHost reports whether host is localhost or a loopback address.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (h *handlers) DeleteSystemEmail(ctx context.Context, _ api.DeleteSystemEmailRequestObject) (api.DeleteSystemEmailResponseObject, error) {
	if _, err := require(ctx, auth.PermSettingsManage); err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteSetting(ctx, settingSystemEmail); err != nil && !isStoreNotFound(err) {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "settings.system_email.delete", ResourceType: "settings", ResourceID: settingSystemEmail,
		Outcome: outcomeSuccess})
	return api.DeleteSystemEmail204Response{}, nil
}

func (h *handlers) TestSystemEmail(ctx context.Context, _ api.TestSystemEmailRequestObject) (api.TestSystemEmailResponseObject, error) {
	p, err := require(ctx, auth.PermSettingsManage)
	if err != nil {
		return nil, err
	}
	u, err := h.reloadSelf(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	to := u.Email
	if to == "" {
		to = u.PendingEmail
	}
	if to == "" {
		return nil, errStatus(http.StatusConflict, "no_email", "Für dein Konto ist keine E-Mail-Adresse hinterlegt. Trag sie unter Einstellungen › Persönlich › Profil & E-Mail ein; die Testnachricht geht an diese Adresse")
	}
	lang := mailLang(u.Locale)
	c := mailContent{Lang: lang, Event: eventTest,
		Subject: tr(lang, "Testnachricht des E-Mail-Versands", "Test message of the e-mail delivery"),
		Heading: tr(lang, "Der E-Mail-Versand funktioniert", "E-mail delivery works"),
		Paras: []string{tr(lang, "Hallo "+u.DisplayName+",", "Hello "+u.DisplayName+","),
			tr(lang, "über diesen SMTP-Zugang sendet CON10ER Bestätigungslinks, Links zum Zurücksetzen von Passwörtern, Sicherheitshinweise und persönliche Benachrichtigungen.",
				"CON10ER sends confirmation links, password reset links, security notices and personal notifications through this SMTP account.")}}
	if err := h.sendSystemMail(ctx, to, c); err != nil {
		if errors.Is(err, errMailUnavailable) {
			return nil, err
		}
		msg := truncate(strings.TrimPrefix(err.Error(), "notify email: "), 300)
		h.audit(ctx, auditEntry{Action: "settings.system_email.test", ResourceType: "settings", ResourceID: settingSystemEmail,
			Outcome: outcomeFailure, Details: map[string]any{"error": msg}})
		return nil, errStatus(http.StatusBadGateway, "delivery_failed", "Zustellung an "+to+" fehlgeschlagen: "+msg)
	}
	h.audit(ctx, auditEntry{Action: "settings.system_email.test", ResourceType: "settings", ResourceID: settingSystemEmail,
		Outcome: outcomeSuccess, Details: map[string]any{"to": to}})
	return api.TestSystemEmail204Response{}, nil
}

// ---- administrators ----

// adminSetEmail sets the address of u as an administrator: confirmed at
// once only when verified is true, otherwise the user gets a confirmation
// link (when system mail is set up). It returns the audit details.
func (h *handlers) adminSetEmail(ctx context.Context, u store.User, raw string, verified bool) (map[string]any, error) {
	if u.AuthSource == store.AuthSourceExternal {
		return nil, errEmailManaged
	}
	email, err := normalizeEmail(raw)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if email != "" {
		if inUse, err := h.opts.Store.EmailInUse(store.Unscoped(ctx), email, u.ID); err != nil {
			return nil, err
		} else if inUse {
			return nil, errEmailTaken
		}
	}
	var at *time.Time
	switch {
	case email == "":
	case verified:
		at = &now
	case strings.EqualFold(email, u.Email):
		at = u.EmailVerifiedAt // unchanged address keeps its state
	}
	if err := h.opts.Store.SetUserEmail(ctx, u.ID, email, at, "", now); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errEmailTaken
		}
		return nil, err
	}
	_ = h.opts.Store.DeleteEmailTokens(ctx, u.ID, store.EmailTokenVerify)
	out := map[string]any{"email": email, "emailVerified": at != nil}
	if email != "" && at == nil && h.mailAvailable(ctx) {
		if err := h.startVerification(ctx, u, email, false); err != nil {
			return nil, err
		}
		out["verificationSent"] = true
	}
	if u.EmailVerified() && !strings.EqualFold(u.Email, email) {
		lang := mailLang(u.Locale)
		h.mailLater(ctx, u.Email, securityMail(lang, u.DisplayName,
			tr(lang, "Ein Administrator hat die E-Mail-Adresse deines CON10ER-Kontos geändert. An diese Adresse kommen keine Nachrichten mehr.",
				"An administrator changed the e-mail address of your CON10ER account. No more messages go to this address."), nil, ""))
	}
	return out, nil
}

// ---- identity providers ----

// syncExternalEmail takes the address reported by an identity provider
// for an account created through it: confirmed when the provider vouches
// for it (OIDC email_verified, directory attribute).
func (h *handlers) syncExternalEmail(ctx context.Context, u store.User, email string, verified bool) store.User {
	if u.AuthSource != store.AuthSourceExternal {
		return u
	}
	email, err := normalizeEmail(email)
	if err != nil || email == "" {
		return u
	}
	if strings.EqualFold(email, u.Email) && verified == (u.EmailVerifiedAt != nil) {
		return u
	}
	now := time.Now().UTC()
	var at *time.Time
	if verified {
		at = &now
		if strings.EqualFold(email, u.Email) && u.EmailVerifiedAt != nil {
			at = u.EmailVerifiedAt
		}
	}
	if err := h.opts.Store.SetUserEmail(store.Unscoped(ctx), u.ID, email, at, "", now); err != nil {
		if !errors.Is(err, store.ErrConflict) {
			h.log.WarnContext(ctx, "take e-mail from identity provider", "error", err)
		}
		return u
	}
	u.Email, u.EmailVerifiedAt, u.PendingEmail = email, at, ""
	return u
}

// ---- security notices ----

var versionRE = regexp.MustCompile(`[0-9]+([._][0-9]+)*`)

// deviceOf returns a fingerprint of the browser (without version numbers,
// so updates do not count as a new device) and a readable label.
func deviceOf(ua string) (fingerprint, label string) {
	norm := strings.ToLower(versionRE.ReplaceAllString(ua, ""))
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:16]), describeAgent(ua)
}

// describeAgent names browser and system of a user agent roughly.
func describeAgent(ua string) string {
	pick := func(pairs ...string) string {
		for i := 0; i+1 < len(pairs); i += 2 {
			if strings.Contains(ua, pairs[i]) {
				return pairs[i+1]
			}
		}
		return ""
	}
	browser := pick("Edg/", "Edge", "Firefox/", "Firefox", "Chrome/", "Chrome", "Safari/", "Safari", "curl/", "curl")
	system := pick("Windows", "Windows", "Android", "Android", "iPhone", "iOS", "iPad", "iOS", "Mac OS X", "macOS", "Linux", "Linux")
	switch {
	case browser != "" && system != "":
		return browser + " · " + system
	case browser+system != "":
		return browser + system
	case ua == "":
		return "?"
	}
	return truncate(ua, 60)
}

// checkDevice records the sign-in device of u and warns about unknown ones.
func (h *handlers) checkDevice(ctx context.Context, u store.User) {
	if h.opts.Store == nil || u.Kind != store.UserKindUser {
		return
	}
	ri := reqFrom(ctx)
	fp, label := deviceOf(ri.meta.UserAgent)
	isNew, hadOthers, err := h.opts.Store.SeenDevice(store.Unscoped(ctx), u.ID, fp, label, time.Now().UTC())
	if err != nil {
		h.log.WarnContext(ctx, "record sign-in device", "error", err)
		return
	}
	if !isNew || !hadOthers || !u.EmailVerified() {
		return
	}
	lang := mailLang(u.Locale)
	h.mailLater(ctx, u.Email, securityMail(lang, u.DisplayName,
		tr(lang, "Dein CON10ER-Konto wurde von einem Gerät angemeldet, das wir bisher nicht kannten.",
			"Your CON10ER account was signed in from a device we have not seen before."),
		[][2]string{
			{tr(lang, "Gerät", "Device"), label},
			{tr(lang, "IP-Adresse", "IP address"), ri.meta.IP},
			{tr(lang, "Zeit", "Time"), mailTime(time.Now(), lang, u.Timezone)},
		}, h.link(ctx, "/settings/sessions")))
}

// securityNotice sends the mandatory notice for security-relevant audit
// events (called by audit for every successful entry).
func (h *handlers) securityNotice(ctx context.Context, e auditEntry) {
	if e.Outcome != outcomeSuccess {
		return
	}
	p, _ := principalFrom(ctx)
	target := ""
	var what func(lang string) string
	switch e.Action {
	case "auth.mfa.totp.enable":
		what = func(l string) string {
			return tr(l, "Für dein Konto wurde eine Authenticator-App als zweiter Faktor eingerichtet.", "An authenticator app was set up as second factor for your account.")
		}
	case "auth.mfa.totp.disable":
		what = func(l string) string {
			return tr(l, "Die Authenticator-App wurde als zweiter Faktor deines Kontos entfernt.", "The authenticator app was removed as second factor of your account.")
		}
	case "auth.mfa.recovery.regenerate":
		what = func(l string) string {
			return tr(l, "Für dein Konto wurden neue Wiederherstellungscodes erzeugt; die alten gelten nicht mehr.", "New recovery codes were created for your account; the old ones no longer work.")
		}
	case "auth.webauthn.register":
		what = func(l string) string {
			return tr(l, "Deinem Konto wurde ein Passkey oder Sicherheitsschlüssel hinzugefügt: ", "A passkey or security key was added to your account: ") + e.ResourceName
		}
	case "auth.webauthn.delete":
		what = func(l string) string {
			return tr(l, "Ein Passkey oder Sicherheitsschlüssel wurde aus deinem Konto entfernt.", "A passkey or security key was removed from your account.")
		}
	case "token.create":
		// Tokens of people; tokens of service accounts concern no mailbox.
		if kind, _ := e.Details["ownerKind"].(string); kind == store.UserKindService {
			return
		}
		if owner, _ := e.Details["owner"].(string); owner != "" && p != nil && owner != p.User.Username {
			if u, err := h.opts.Store.GetUserByUsername(store.Unscoped(ctx), owner); err == nil {
				target = u.ID
			}
		}
		what = func(l string) string {
			return tr(l, "Für dein Konto wurde ein API-Token angelegt: ", "An API token was created for your account: ") + e.ResourceName
		}
	case "user.password.change":
		what = func(l string) string {
			return tr(l, "Das Passwort deines Kontos wurde geändert; andere Sitzungen wurden beendet.", "The password of your account was changed; other sessions were ended.")
		}
	case "auth.password.reset":
		target = e.ResourceID
		what = func(l string) string {
			return tr(l, "Das Passwort deines Kontos wurde über „Passwort vergessen“ neu gesetzt; alle Sitzungen wurden beendet.",
				"The password of your account was set again through “Forgot password”; every session was ended.")
		}
	case "user.update":
		target = e.ResourceID
		switch {
		case e.Details["password"] == "reset":
			what = func(l string) string {
				return tr(l, "Ein Administrator hat das Passwort deines Kontos neu gesetzt.", "An administrator set a new password for your account.")
			}
		case e.Details["mfa"] == "reset":
			what = func(l string) string {
				return tr(l, "Ein Administrator hat die zweiten Faktoren deines Kontos zurückgesetzt.", "An administrator reset the second factors of your account.")
			}
		}
	}
	if what == nil {
		return
	}
	if target == "" {
		if p == nil {
			return
		}
		target = p.User.ID
	}
	u, err := h.opts.Store.GetUser(store.Unscoped(ctx), target)
	if err != nil || u.Kind != store.UserKindUser || !u.EmailVerified() {
		return
	}
	ri := reqFrom(ctx)
	lang := mailLang(u.Locale)
	facts := [][2]string{{tr(lang, "Zeit", "Time"), mailTime(time.Now(), lang, u.Timezone)}}
	if ri.meta.IP != "" {
		facts = append(facts, [2]string{tr(lang, "IP-Adresse", "IP address"), ri.meta.IP})
	}
	if ri.meta.UserAgent != "" {
		facts = append(facts, [2]string{tr(lang, "Gerät", "Device"), describeAgent(ri.meta.UserAgent)})
	}
	h.mailLater(ctx, u.Email, securityMail(lang, u.DisplayName, what(lang), facts, h.link(ctx, "/settings/profile")))
}

// ---- personal notifications ----

// mailUsers sends events that concern people personally to those who
// switched them on: requests they may decide, the outcome of their own
// requests, expiring certificates and expiring vault entries.
func (h *handlers) mailUsers(ctx context.Context, envID string, m message) {
	if h.opts.Store == nil || !h.mailAvailable(ctx) {
		return
	}
	uctx := store.Unscoped(ctx)
	link := ""
	if m.link != "" {
		link = h.link(ctx, m.link)
	}
	send := func(u store.User) {
		if err := h.sendSystemMail(ctx, u.Email, notificationMail(mailLang(u.Locale), u.DisplayName, m, link)); err != nil {
			h.log.WarnContext(ctx, "personal notification failed", "event", m.event, "error", err)
		}
	}
	switch m.event {
	case eventApprovalRequested, eventApprovalDecided, eventApprovalExecuted, eventApprovalFailed:
		id, ok := strings.CutPrefix(m.link, "/approvals/")
		if !ok || id == "" {
			return
		}
		r, err := h.opts.Store.GetApproval(uctx, id)
		if err != nil {
			return
		}
		if m.event != eventApprovalRequested {
			u, err := h.opts.Store.GetUser(uctx, r.RequestedByID)
			if err == nil && u.Kind == store.UserKindUser && !u.Disabled && u.EmailVerified() && prefsOf(u).OwnRequests {
				send(u)
			}
			return
		}
		users, err := h.opts.Store.ListUsersWithEmail(uctx)
		if err != nil {
			return
		}
		steps := decodePlan(r)
		for _, u := range users {
			if u.ID == r.RequestedByID || !prefsOf(u).Approvals || (r.FourEyes && !u.CanApprove) {
				continue
			}
			g, err := h.opts.Auth.GrantsIn(uctx, u, nil, r.TenantID)
			if err != nil || g.Tenant() != r.TenantID && !g.PlatformAdmin() {
				continue
			}
			if !g.HasAnyEnv(auth.PermApprovalDecide) || !holdsStepPerms(&principal{User: u, Grants: g}, steps) {
				continue
			}
			send(u)
		}
	case eventAssistantShareLimit:
		// To the operator: platform administrators who manage the settings.
		users, err := h.opts.Store.ListUsersWithEmail(uctx)
		if err != nil {
			return
		}
		for _, u := range users {
			g, err := h.opts.Auth.GrantsIn(uctx, u, nil, store.DefaultTenantID)
			if err != nil || !g.PlatformAdmin() || !g.Has(auth.PermSettingsManage) {
				continue
			}
			send(u)
		}
	case eventVaultExpiring:
		// Tresor (0.5.0): to the people who manage the vault of the tenant and
		// receive reminders of expiring certificates.
		tenant, ok := store.TenantFrom(ctx)
		if !ok {
			tenant = store.DefaultTenantID
		}
		users, err := h.opts.Store.ListUsersWithEmail(uctx)
		if err != nil {
			return
		}
		for _, u := range users {
			if !prefsOf(u).Certificates {
				continue
			}
			g, err := h.opts.Auth.GrantsIn(uctx, u, nil, tenant)
			if err != nil || (g.Tenant() != tenant && !g.PlatformAdmin()) || !g.Has(auth.PermVaultManage) {
				continue
			}
			send(u)
		}
	case eventCertificateExpires:
		tenant, ok := store.TenantFrom(ctx)
		if envID != "" {
			if e, err := h.opts.Store.GetEnvironment(uctx, envID); err == nil {
				tenant, ok = e.TenantID, true
			}
		}
		if !ok {
			tenant = store.DefaultTenantID
		}
		users, err := h.opts.Store.ListUsersWithEmail(uctx)
		if err != nil {
			return
		}
		for _, u := range users {
			if !prefsOf(u).Certificates {
				continue
			}
			g, err := h.opts.Auth.GrantsIn(uctx, u, nil, tenant)
			if err != nil || (g.Tenant() != tenant && !g.PlatformAdmin()) || !g.Has(auth.PermProxyManage) {
				continue
			}
			send(u)
		}
	}
}

// sendUserEmail delivers a message of a channel "E-Mail an Benutzer" to
// the named users of the channel's tenant that have a confirmed address
// and keep alarms switched on.
func (h *handlers) sendUserEmail(ctx context.Context, c store.NotificationChannel, msg notify.Message) error {
	names, err := notify.DecodeUserEmail([]byte(c.Config))
	if err != nil {
		return err
	}
	if !h.mailAvailable(ctx) {
		return errors.New("der E-Mail-Versand ist nicht eingerichtet (Einstellungen › Server › E-Mail-Versand)")
	}
	tenant, scoped := store.TenantFrom(ctx)
	m := message{event: msg.Event, severity: msg.Severity, title: msg.Title, body: strings.TrimSpace(msg.Body)}
	if msg.Environment != "" {
		m.body += "\n" + "Umgebung: " + msg.Environment
	}
	sent, skipped := 0, 0
	var failed []string
	for _, name := range names {
		// People are named by e-mail address (0.10.0) or, as before, by username.
		name = strings.TrimSpace(name)
		var (
			u   store.User
			err error
		)
		if strings.Contains(name, "@") {
			u, err = h.opts.Store.GetUserByEmail(store.Unscoped(ctx), name)
		}
		if u.ID == "" {
			u, err = h.opts.Store.GetUserByUsername(store.Unscoped(ctx), name)
		}
		if err != nil || u.Kind != store.UserKindUser || u.Disabled || !u.EmailVerified() || !prefsOf(u).Alerts ||
			(scoped && tenant != "" && u.TenantID != tenant) {
			skipped++
			continue
		}
		if err := h.sendSystemMail(ctx, u.Email, notificationMail(mailLang(u.Locale), u.DisplayName, m, msg.Link)); err != nil {
			failed = append(failed, u.LoginName()+": "+truncate(err.Error(), 200))
			continue
		}
		sent++
	}
	switch {
	case len(failed) > 0:
		return fmt.Errorf("zustellung fehlgeschlagen: %s", strings.Join(failed, "; "))
	case sent == 0:
		return fmt.Errorf("keiner der %d Benutzer hat eine bestätigte Adresse und Alarme eingeschaltet", skipped)
	}
	return nil
}
