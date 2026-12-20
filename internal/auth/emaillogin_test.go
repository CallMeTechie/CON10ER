package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/store"
)

// setSince stores the time of the switch to sign-in with the e-mail address.
func setSince(t *testing.T, db *store.DB, at time.Time) {
	t.Helper()
	if err := db.SetSetting(context.Background(), store.SettingEmailLoginSince, at.UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

func setEmail(t *testing.T, db *store.DB, id, email string) {
	t.Helper()
	if err := db.SetUserEmail(context.Background(), id, email, nil, "", time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestLoginWithEmail(t *testing.T) {
	s, db, c := newTestService(t)
	ctx := context.Background()
	const pw = "long enough password"
	// An account from before the switch, with an address of its own.
	old, err := s.CreateUser(ctx, "lhoffmann", "Lena Hoffmann", pw, RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	setEmail(t, db, old.ID, "Lena.Hoffmann@Example.com")
	since := c.t.Add(time.Hour)
	setSince(t, db, since)
	c.t = since.Add(time.Minute)

	login := func(name string, ip string) error {
		_, err := s.Login(ctx, name, pw, ClientMeta{IP: ip})
		return err
	}
	// The address signs in, whatever the case.
	for i, name := range []string{"lena.hoffmann@example.com", "LENA.HOFFMANN@EXAMPLE.COM", "  Lena.Hoffmann@Example.com "} {
		if err := login(name, "ip-a"+string(rune('0'+i))); err != nil {
			t.Fatalf("login %q: %v", name, err)
		}
	}
	// The old username still works during the transition…
	if err := login("lhoffmann", "ip-b"); err != nil {
		t.Fatalf("username within 90 days: %v", err)
	}
	u, _ := db.GetUser(store.Unscoped(ctx), old.ID)
	if until, ok, err := s.UsernameLoginUntil(ctx, u); err != nil || !ok || !until.Equal(since.Add(UsernameLoginWindow)) {
		t.Fatalf("until: %v %v %v", until, ok, err)
	}
	// …and no longer after 90 days: the same answer as for an unknown name.
	c.t = since.Add(UsernameLoginWindow + time.Minute)
	if err := login("lhoffmann", "ip-c"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("username after 90 days: %v", err)
	}
	if err := login("nobody@example.com", "ip-c"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown address: %v", err)
	}
	if err := login("lena.hoffmann@example.com", "ip-d"); err != nil {
		t.Fatalf("address after 90 days: %v", err)
	}
	// A failed sign-in by address counts towards the lockout of the account.
	for i := range 5 {
		_, _ = s.Login(ctx, "LENA.hoffmann@example.com", "wrong password!!", ClientMeta{IP: "ip-e" + string(rune('0'+i))})
	}
	var le *LockedError
	if _, err := s.Login(ctx, "lena.hoffmann@example.com", pw, ClientMeta{IP: "ip-f"}); !errors.As(err, &le) {
		t.Fatalf("lockout by address: %v", err)
	}
}

func TestLoginWithoutEmailAndShared(t *testing.T) {
	s, db, c := newTestService(t)
	ctx := context.Background()
	const pw = "long enough password"
	noMail, err := s.CreateUser(ctx, "jrichter", "", pw, RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.CreateUser(ctx, "skraus", "", pw, RoleViewer)
	b, _ := s.CreateUser(ctx, "twolf", "", pw, RoleViewer)
	setSince(t, db, c.t.Add(time.Hour))
	// Two accounts with the same address: possible only from before the
	// unique index or with letters that SQLite folds differently. Simulated
	// by dropping the index.
	if _, err := db.ExecContext(ctx, `DROP INDEX users_email`); err != nil {
		t.Fatal(err)
	}
	setEmail(t, db, a.ID, "info@example.com")
	setEmail(t, db, b.ID, "INFO@example.com")
	dup, err := db.DuplicateEmails(ctx)
	if err != nil || len(dup) != 2 || dup[a.ID] != "info@example.com" {
		t.Fatalf("duplicates: %v %v", dup, err)
	}
	// Long after the transition: no address and shared addresses keep the username, without deadline.
	c.t = c.t.Add(2 * UsernameLoginWindow)
	for _, name := range []string{"jrichter", "skraus", "twolf"} {
		if _, err := s.Login(ctx, name, pw, ClientMeta{IP: "ip-" + name}); err != nil {
			t.Fatalf("username %s: %v", name, err)
		}
	}
	// The shared address signs nobody in.
	if _, err := s.Login(ctx, "info@example.com", pw, ClientMeta{IP: "ip-x"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("shared address: %v", err)
	}
	u, _ := db.GetUser(store.Unscoped(ctx), noMail.ID)
	if until, ok, _ := s.UsernameLoginUntil(ctx, u); !ok || !until.IsZero() {
		t.Fatalf("no address: %v %v", until, ok)
	}
	// Once an administrator fixes it, the address signs in.
	setEmail(t, db, b.ID, "tim.wolf@example.com")
	if _, err := s.Login(ctx, "info@example.com", pw, ClientMeta{IP: "ip-y"}); err != nil {
		t.Fatalf("fixed address: %v", err)
	}
}

func TestCreateAccountWithEmail(t *testing.T) {
	s, db, c := newTestService(t)
	ctx := context.Background()
	setSince(t, db, c.t.Add(-time.Hour))
	u, err := s.CreateAccount(ctx, NewAccount{Email: "Deniz.Arslan@example.com", DisplayName: "Deniz", Password: "long enough password", Role: RoleOperator,
		PasswordChangeRequired: true})
	if err != nil {
		t.Fatal(err)
	}
	if u.Username != "deniz.arslan@example.com" || !u.PasswordChangeRequired {
		t.Fatalf("account: %+v", u)
	}
	setEmail(t, db, u.ID, u.Email)
	// The internal username of a new account is not a second login name.
	setEmail(t, db, u.ID, "deniz@example.org")
	if _, err := s.Login(ctx, "deniz.arslan@example.com", "long enough password", ClientMeta{IP: "a"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old address as username: %v", err)
	}
	r, err := s.Login(ctx, "deniz@example.org", "long enough password", ClientMeta{IP: "b"})
	if err != nil || !r.User.PasswordChangeRequired {
		t.Fatalf("login: %v %+v", err, r.User)
	}
	// A new password clears the request.
	if err := s.ChangePassword(ctx, r.User, "", "long enough password", "another long password"); err != nil {
		t.Fatal(err)
	}
	if fresh, _ := db.GetUser(store.Unscoped(ctx), u.ID); fresh.PasswordChangeRequired {
		t.Fatal("password change still required")
	}
	// The address is taken as username: a second account gets a generated one.
	v, err := s.CreateAccount(ctx, NewAccount{Email: "deniz.arslan@example.com", Role: RoleViewer})
	if err != nil || v.Username == "deniz.arslan@example.com" || v.PasswordHash != "" || v.DisplayName != "deniz.arslan@example.com" {
		t.Fatalf("second account: %v %+v", err, v)
	}
	// Without password (invitation) nobody signs in yet.
	setEmail(t, db, v.ID, v.Email)
	if _, err := s.Login(ctx, "deniz.arslan@example.com", "", ClientMeta{IP: "c"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("invited account: %v", err)
	}
	if _, err := s.CreateAccount(ctx, NewAccount{Role: RoleViewer, Password: "long enough password"}); !errors.Is(err, ErrEmailRequired) {
		t.Fatalf("no address: %v", err)
	}
}
