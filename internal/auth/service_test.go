package auth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/config"
	"github.com/callmetechie/con10er/internal/secrets"
	"github.com/callmetechie/con10er/internal/store"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newTestService(t *testing.T) (*Service, *store.DB, *clock) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, config.DriverSQLite, filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := db.Migrate(ctx, log); err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)}
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewService(Options{DB: db, Logger: log, Argon2: fast, IdleTimeout: time.Hour, MaxAge: 24 * time.Hour, Now: c.now, Secrets: box})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureRoles(ctx); err != nil {
		t.Fatal(err)
	}
	return s, db, c
}

func TestSetupAndLogin(t *testing.T) {
	s, _, c := newTestService(t)
	ctx := context.Background()
	meta := ClientMeta{IP: "10.0.0.1", UserAgent: "test"}

	if _, _, err := s.Setup(ctx, "x", "admin", "", "long enough password", meta); !errors.Is(err, ErrSetupDone) {
		t.Fatalf("setup without prepared token: %v", err)
	}
	if err := s.PrepareSetup(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Setup(ctx, "wrong", "admin", "", "long enough password", meta); !errors.Is(err, ErrBadSetupToken) {
		t.Fatalf("bad token: %v", err)
	}
	u, tok, err := s.Setup(ctx, s.setupToken, "admin", "", "long enough password", meta)
	if err != nil || u.Role != RoleAdministrator || tok == "" || u.DisplayName != "admin" {
		t.Fatalf("setup: %+v %q %v", u, tok, err)
	}
	if req, _ := s.SetupRequired(ctx); req {
		t.Fatal("setup still required")
	}
	if _, _, err := s.Setup(ctx, "", "admin2", "", "long enough password", meta); !errors.Is(err, ErrSetupDone) {
		t.Fatalf("second setup: %v", err)
	}

	if _, _, err := s.Authenticate(ctx, tok); err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	c.t = c.t.Add(2 * time.Hour) // idle timeout exceeded
	if _, _, err := s.Authenticate(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Fatalf("idle session accepted: %v", err)
	}

	if _, err := s.Login(ctx, "ADMIN", "long enough password", meta); err != nil {
		t.Fatalf("login (case-insensitive): %v", err)
	}
	if _, err := s.Login(ctx, "nobody", "long enough password", meta); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestLockout(t *testing.T) {
	s, db, c := newTestService(t)
	ctx := context.Background()
	if _, err := s.CreateUser(ctx, "op", "", "long enough password", RoleOperator); err != nil {
		t.Fatal(err)
	}
	for i := range lockThreshold {
		_, err := s.Login(ctx, "op", "wrong password!!", ClientMeta{IP: "ip" + string(rune('a'+i))})
		if !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	var le *LockedError
	if _, err := s.Login(ctx, "op", "long enough password", ClientMeta{IP: "other"}); !errors.As(err, &le) {
		t.Fatalf("expected lock, got %v", err)
	}
	c.t = c.t.Add(2 * time.Minute)
	if _, err := s.Login(ctx, "op", "long enough password", ClientMeta{IP: "other"}); err != nil {
		t.Fatalf("after lock expiry: %v", err)
	}
	u, _ := db.GetUserByUsername(ctx, "op")
	if u.FailedLogins != 0 || u.LockedUntil != nil || u.LastLoginAt == nil {
		t.Fatalf("counters not reset: %+v", u)
	}

	u.Disabled = true
	_ = db.UpdateUser(ctx, u)
	if _, err := s.Login(ctx, "op", "long enough password", ClientMeta{IP: "other"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("disabled user logged in: %v", err)
	}
}

func TestRateLimit(t *testing.T) {
	s, _, _ := newTestService(t)
	ctx := context.Background()
	var last error
	for range 11 {
		_, last = s.Login(ctx, "x", "y", ClientMeta{IP: "1.2.3.4"})
	}
	if !errors.Is(last, ErrRateLimited) {
		t.Fatalf("11th attempt: %v", last)
	}
}

func TestChangePasswordEndsOtherSessions(t *testing.T) {
	s, db, _ := newTestService(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, "me", "", "long enough password", RoleViewer)
	r1, _ := s.Login(ctx, "me", "long enough password", ClientMeta{IP: "a"})
	r2, _ := s.Login(ctx, "me", "long enough password", ClientMeta{IP: "b"})
	t1, t2 := r1.SessionToken, r2.SessionToken
	_, s1, _ := s.Authenticate(ctx, t1)
	u, _ = db.GetUser(ctx, u.ID)
	if err := s.ChangePassword(ctx, u, s1.ID, "wrong", "another long password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong current: %v", err)
	}
	if err := s.ChangePassword(ctx, u, s1.ID, "long enough password", "another long password"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Authenticate(ctx, t1); err != nil {
		t.Fatalf("current session ended: %v", err)
	}
	if _, _, err := s.Authenticate(ctx, t2); !errors.Is(err, ErrNoSession) {
		t.Fatalf("other session survived: %v", err)
	}
}
