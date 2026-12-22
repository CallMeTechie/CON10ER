package server

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/store"
)

// loginErr signs in and returns the status and error of the answer.
func loginErr(c *cl, body api.LoginRequest) (int, api.Error) {
	c.t.Helper()
	var e api.Error
	code := c.do("POST", "/auth/login", body, &e)
	return code, e
}

func TestSetupAndLoginWithEmail(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	if code := c.do("POST", "/auth/setup", api.SetupRequest{SetupToken: e.token, Password: "admin password 1"}, nil); code != 400 {
		t.Fatalf("setup without address: %d", code)
	}
	var me api.User
	if code := c.do("POST", "/auth/setup", api.SetupRequest{SetupToken: e.token, Email: ptr("Marc.Backes@Example.com"), DisplayName: ptr("Marc Backes"),
		Password: "admin password 1"}, &me); code != 201 || deref(me.Email) != "Marc.Backes@Example.com" || deref(me.LoginName) != "Marc.Backes@Example.com" {
		t.Fatalf("setup: %d %+v", code, me)
	}
	anon := e.client()
	// Same answer for a wrong password and an unknown address.
	code1, e1 := loginErr(anon, api.LoginRequest{Email: ptr("marc.backes@example.com"), Password: "wrong password 1"})
	code2, e2 := loginErr(anon, api.LoginRequest{Email: ptr("nobody@example.com"), Password: "wrong password 1"})
	if code1 != 401 || code2 != 401 || e1.Code != e2.Code || e1.Message != e2.Message || !strings.Contains(e1.Message, "E-Mail-Adresse oder Passwort") {
		t.Fatalf("errors: %d %+v / %d %+v", code1, e1, code2, e2)
	}
	if code, _ := loginErr(anon, api.LoginRequest{Email: ptr("MARC.BACKES@EXAMPLE.COM"), Password: "admin password 1"}); code != 200 {
		t.Fatalf("login with address: %d", code)
	}
	// Old clients send the address in the field username.
	if code, _ := loginErr(e.client(), api.LoginRequest{Username: ptr("marc.backes@example.com"), Password: "admin password 1"}); code != 200 {
		t.Fatalf("old field: %d", code)
	}
	// The failed attempt is audited under the normalised login name.
	var page api.AuditPage
	anon.do("GET", "/audit?action=auth.login", nil, &page)
	found := false
	for _, ev := range page.Items {
		if ev.Outcome == "failure" && deref(ev.ResourceName) == "nobody@example.com" {
			found = true
		}
	}
	if !found {
		t.Fatalf("failed attempt not audited: %+v", page.Items)
	}
}

func TestCreateUserWithEmail(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	// The address is the login name: no username needed, but an address or a username is.
	if code := admin.do("POST", "/users", api.CreateUserRequest{Password: ptr("user password 12"), Role: "viewer"}, nil); code != 400 {
		t.Fatalf("neither address nor username: %d", code)
	}
	if code := admin.do("POST", "/users", api.CreateUserRequest{Email: ptr("deniz@example.com"), Role: "viewer"}, nil); code != 400 {
		t.Fatalf("neither password nor invitation: %d", code)
	}
	if code := admin.do("POST", "/users", api.CreateUserRequest{Email: ptr("deniz@example.com"), Invite: ptr(true), Role: "viewer"}, nil); code != 409 {
		t.Fatalf("invitation without system mail: %d", code)
	}
	var u api.User
	if code := admin.do("POST", "/users", api.CreateUserRequest{Email: ptr("Deniz@Example.com"), DisplayName: ptr("Deniz Arslan"),
		Password: ptr("user password 12"), PasswordChangeRequired: ptr(true), Role: "operator"}, &u); code != 201 ||
		deref(u.LoginName) != "Deniz@Example.com" || !deref(u.PasswordChangeRequired) || !deref(u.PasswordSet) || deref(u.UsernameLogin) {
		t.Fatalf("create: %d %+v", code, u)
	}
	if code := admin.do("POST", "/users", api.CreateUserRequest{Email: ptr("deniz@EXAMPLE.com"), Password: ptr("user password 12"), Role: "viewer"}, nil); code != 409 {
		t.Fatalf("address taken (case): %d", code)
	}
	// Old clients: username without address still works, and signs in with it.
	var old api.User
	if code := admin.do("POST", "/users", api.CreateUserRequest{Username: ptr("jrichter"), Password: ptr("user password 12"), Role: "deployer"}, &old); code != 201 ||
		!deref(old.UsernameLogin) || deref(old.LoginName) != "jrichter" || old.UsernameLoginUntil != nil {
		t.Fatalf("old client: %d %+v", code, old)
	}
	if code, _ := loginErr(e.client(), api.LoginRequest{Username: ptr("jrichter"), Password: "user password 12"}); code != 200 {
		t.Fatalf("username login without address: %d", code)
	}
	// The first password set by an administrator has to be replaced first.
	deniz := e.client()
	if code, _ := loginErr(deniz, api.LoginRequest{Email: ptr("deniz@example.com"), Password: "user password 12"}); code != 200 {
		t.Fatalf("login: %d", code)
	}
	if code, msg := deniz.fileErr("GET", "/environments", nil); code != 403 || msg != "password_change_required" {
		t.Fatalf("before the change: %d %s", code, msg)
	}
	var me api.Me
	if code := deniz.do("GET", "/auth/me", nil, &me); code != 200 || !deref(me.User.PasswordChangeRequired) {
		t.Fatalf("me: %d %+v", code, me.User)
	}
	if code := deniz.do("PUT", "/auth/me/password", api.ChangePasswordRequest{CurrentPassword: "user password 12", NewPassword: "my own password 1"}, nil); code != 204 {
		t.Fatalf("change: %d", code)
	}
	if code := deniz.do("GET", "/environments", nil, nil); code != 200 {
		t.Fatalf("after the change: %d", code)
	}
	// The list shows how each account signs in.
	var list []api.User
	admin.do("GET", "/users", nil, &list)
	for _, x := range list {
		if x.Id == old.Id && (!deref(x.UsernameLogin) || deref(x.LoginName) != "jrichter") {
			t.Fatalf("list: %+v", x)
		}
		if x.Id == u.Id && (deref(x.UsernameLogin) || deref(x.PasswordChangeRequired)) {
			t.Fatalf("list: %+v", x)
		}
	}
}

func TestInvitation(t *testing.T) {
	e, admin, mb := mailEnv(t)
	var u api.User
	if code := admin.do("POST", "/users", api.CreateUserRequest{Email: ptr("deniz@example.com"), DisplayName: ptr("Deniz Arslan"), Invite: ptr(true),
		Role: "operator"}, &u); code != 201 || deref(u.PasswordSet) || u.InviteExpiresAt == nil ||
		u.InviteExpiresAt.Before(time.Now().Add(6*24*time.Hour)) || deref(u.EmailVerified) {
		t.Fatalf("invite: %d %+v", code, u)
	}
	if code := admin.do("POST", "/users", api.CreateUserRequest{Email: ptr("x@example.com"), Invite: ptr(true), Password: ptr("user password 12"),
		Role: "viewer"}, nil); code != 400 {
		t.Fatalf("invitation and password: %d", code)
	}
	first := mb.wait(t, "deniz@example.com", 1)[0]
	if !strings.Contains(first.body, "invite=1") || !strings.Contains(first.body, "deniz@example.com") {
		t.Fatalf("invitation mail:\n%s", first.body)
	}
	oldTok := mailToken(t, first)
	// Nobody signs in before the password is set.
	if code, _ := loginErr(e.client(), api.LoginRequest{Email: ptr("deniz@example.com"), Password: ""}); code != 401 {
		t.Fatalf("invited login: %d", code)
	}
	// Sent again: only the newest link works.
	if code := admin.do("POST", "/users/"+u.Id+"/invitation", nil, nil); code != 204 {
		t.Fatalf("resend: %d", code)
	}
	tok := mailToken(t, mb.wait(t, "deniz@example.com", 2)[1])
	anon := e.client()
	if code := anon.do("POST", "/auth/password/reset", api.ResetPasswordRequest{Token: oldTok, NewPassword: "deniz password 1"}, nil); code != 400 {
		t.Fatalf("replaced link: %d", code)
	}
	if code := anon.do("POST", "/auth/password/reset", api.ResetPasswordRequest{Token: tok, NewPassword: "short"}, nil); code != 400 {
		t.Fatalf("weak password: %d", code)
	}
	if code := anon.do("POST", "/auth/password/reset", api.ResetPasswordRequest{Token: tok, NewPassword: "deniz password 1"}, nil); code != 204 {
		t.Fatalf("accept: %d", code)
	}
	if code := anon.do("POST", "/auth/password/reset", api.ResetPasswordRequest{Token: tok, NewPassword: "deniz password 2"}, nil); code != 400 {
		t.Fatalf("second use: %d", code)
	}
	var got api.User
	admin.do("GET", "/users/"+u.Id, nil, &got)
	if !deref(got.PasswordSet) || got.InviteExpiresAt != nil || !deref(got.EmailVerified) {
		t.Fatalf("after accept: %+v", got)
	}
	if code, _ := loginErr(e.client(), api.LoginRequest{Email: ptr("Deniz@example.com"), Password: "deniz password 1"}); code != 200 {
		t.Fatalf("login: %d", code)
	}
	if code := admin.do("POST", "/users/"+u.Id+"/invitation", nil, nil); code != 409 {
		t.Fatalf("resend with password: %d", code)
	}
	// An expired invitation does not work.
	var v api.User
	admin.do("POST", "/users", api.CreateUserRequest{Email: ptr("late@example.com"), Invite: ptr(true), Role: "viewer"}, &v)
	late := mailToken(t, mb.wait(t, "late@example.com", 1)[0])
	if _, err := e.db.ExecContext(context.Background(), `UPDATE user_email_tokens SET expires_at = 1 WHERE purpose = 'invite'`); err != nil {
		t.Fatal(err)
	}
	if code := anon.do("POST", "/auth/password/reset", api.ResetPasswordRequest{Token: late, NewPassword: "late password 1"}, nil); code != 400 {
		t.Fatalf("expired invitation: %d", code)
	}
}

func TestEmailChangeRevert(t *testing.T) {
	e, admin, mb := mailEnv(t)
	lena := e.verifiedUser(admin, "lhoffmann", "lena@example.com", "operator")
	// The change needs the current password.
	if code := lena.do("PUT", "/auth/me/email", api.ChangeEmailRequest{Email: "lena@other.example", CurrentPassword: ptr("wrong")}, nil); code != 400 {
		t.Fatalf("wrong password: %d", code)
	}
	var prof api.Profile
	if code := lena.do("PUT", "/auth/me/email", api.ChangeEmailRequest{Email: "lena@other.example", CurrentPassword: ptr("user password 12")}, &prof); code != 200 ||
		deref(prof.User.PendingEmail) != "lena@other.example" {
		t.Fatalf("change: %d %+v", code, prof.User)
	}
	confirm := mailToken(t, mb.wait(t, "lena@other.example", 1)[0])
	// Until confirmed, the old address signs in; the new one does not.
	if code, _ := loginErr(e.client(), api.LoginRequest{Email: ptr("lena@other.example"), Password: "user password 12"}); code != 401 {
		t.Fatalf("pending address: %d", code)
	}
	if code, _ := loginErr(e.client(), api.LoginRequest{Email: ptr("lena@example.com"), Password: "user password 12"}); code != 200 {
		t.Fatalf("old address while pending: %d", code)
	}
	// The sign-in above sends a notice of its own, in any order.
	mails := mb.wait(t, "lena@example.com", 2)
	i := slices.IndexFunc(mails, func(m sentMail) bool { return strings.Contains(m.body, "Das war ich nicht") })
	if i < 0 {
		t.Fatalf("no notice of the change: %+v", mails)
	}
	notice := mails[i]
	revert := mailToken(t, notice)
	// "Das war ich nicht": the change is dropped and every session ends.
	var conf api.EmailConfirmed
	anon := e.client()
	if code := anon.do("POST", "/auth/email/revert", api.TokenRequest{Token: revert}, &conf); code != 200 || conf.Email != "lena@example.com" {
		t.Fatalf("revert: %d %+v", code, conf)
	}
	if code := lena.do("GET", "/auth/me/profile", nil, nil); code != 401 {
		t.Fatalf("session after revert: %d", code)
	}
	if code := anon.do("POST", "/auth/email/confirm", api.TokenRequest{Token: confirm}, nil); code != 400 {
		t.Fatalf("confirm after revert: %d", code)
	}
	if code := anon.do("POST", "/auth/email/revert", api.TokenRequest{Token: revert}, nil); code != 400 {
		t.Fatalf("revert twice: %d", code)
	}
	var page api.AuditPage
	admin.do("GET", "/audit?action=user.email.revert", nil, &page)
	ok := false
	for _, ev := range page.Items {
		ok = ok || ev.Outcome == "success" && ev.ActorName == "lena@example.com"
	}
	if !ok {
		t.Fatalf("audit: %+v", page.Items)
	}
}

func TestEmailLoginReport(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	ctx := context.Background()
	if err := e.db.SetSetting(ctx, store.SettingEmailLoginNotice, "pending"); err != nil {
		t.Fatal(err)
	}
	admin.do("PUT", "/auth/me/email", api.ChangeEmailRequest{Email: "admin@example.com", CurrentPassword: ptr("admin password 1")}, nil)
	var jonas, sabine, tim api.User
	admin.do("POST", "/users", api.CreateUserRequest{Username: ptr("jrichter"), Password: ptr("user password 12"), Role: "deployer"}, &jonas)
	admin.do("POST", "/users", api.CreateUserRequest{Username: ptr("skraus"), Password: ptr("user password 12"), Role: "viewer"}, &sabine)
	admin.do("POST", "/users", api.CreateUserRequest{Username: ptr("twolf"), Password: ptr("user password 12"), Role: "viewer"}, &tim)
	// Shared addresses: simulated without the unique index.
	if _, err := e.db.ExecContext(ctx, `DROP INDEX users_email`); err != nil {
		t.Fatal(err)
	}
	for id, addr := range map[string]string{sabine.Id: "info@example.com", tim.Id: "Info@example.com"} {
		if err := e.db.SetUserEmail(ctx, id, addr, nil, "", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	var r api.EmailLoginReport
	if code := admin.do("GET", "/auth/email-login", nil, &r); code != 200 || !r.Notice || r.Total != 4 || r.Ready != 1 ||
		len(r.WithoutEmail) != 1 || r.WithoutEmail[0].Username != "jrichter" || len(r.Shared) != 2 || r.Since == nil || r.UsernameUntil == nil {
		t.Fatalf("report: %d %+v", code, r)
	}
	// Both accounts with the shared address keep their username; the address signs nobody in.
	if code, _ := loginErr(e.client(), api.LoginRequest{Email: ptr("info@example.com"), Password: "user password 12"}); code != 401 {
		t.Fatalf("shared address: %d", code)
	}
	if code, _ := loginErr(e.client(), api.LoginRequest{Email: ptr("skraus"), Password: "user password 12"}); code != 200 {
		t.Fatalf("username of a shared address: %d", code)
	}
	var list []api.User
	admin.do("GET", "/users", nil, &list)
	for _, u := range list {
		if u.Id == tim.Id && (!deref(u.EmailShared) || !deref(u.UsernameLogin) || deref(u.LoginName) != "twolf") {
			t.Fatalf("list: %+v", u)
		}
	}
	// Dismissed once, the notice stays away; the report itself stays.
	if code := admin.do("DELETE", "/auth/email-login/notice", nil, nil); code != 204 {
		t.Fatalf("dismiss: %d", code)
	}
	r = api.EmailLoginReport{}
	if admin.do("GET", "/auth/email-login", nil, &r); r.Notice || len(r.Shared) != 2 {
		t.Fatalf("after dismiss: %+v", r)
	}
	// Not for users without user:manage.
	viewer := e.userWithRole(admin, "vera", "viewer")
	if code := viewer.do("GET", "/auth/email-login", nil, nil); code != 403 {
		t.Fatalf("viewer: %d", code)
	}
}

// The AI assistant does not see e-mail addresses in the audit log.
func TestHideAddressesInAudit(t *testing.T) {
	d := map[string]any{"email": "lena@example.com", "nested": map[string]any{"to": []any{"a@example.org", "x"}}, "n": 3.0}
	ev := hideAddresses(api.AuditEvent{ActorName: "lena@example.com", ResourceName: ptr("jrichter"), Details: &d})
	if ev.ActorName != hiddenEmail || deref(ev.ResourceName) != "jrichter" {
		t.Fatalf("names: %+v", ev)
	}
	got := *ev.Details
	if got["email"] != hiddenEmail || got["n"] != 3.0 ||
		got["nested"].(map[string]any)["to"].([]any)[0] != hiddenEmail || got["nested"].(map[string]any)["to"].([]any)[1] != "x" {
		t.Fatalf("details: %+v", got)
	}
}
