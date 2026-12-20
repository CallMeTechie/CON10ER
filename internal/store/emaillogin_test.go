package store

import (
	"context"
	"testing"
	"time"
)

// Migration 00075 records the switch to sign-in with the e-mail address and,
// when local accounts existed, asks for the one-time notice.
func TestMigrateEmailLogin(t *testing.T) {
	eachEmptyDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		p, err := db.migrationProvider()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.UpTo(ctx, 74); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO users (id, username, display_name, password_hash, role, created_at, updated_at, email)
			VALUES ('u-old', 'jrichter', 'Jonas', 'hash', 'deployer', 1700000000000, 1700000000000, '')`); err != nil {
			t.Fatal(err)
		}
		before := time.Now().Add(-time.Minute)
		if _, err := db.Migrate(ctx, quiet); err != nil {
			t.Fatal(err)
		}
		since, err := db.EmailLoginSince(ctx)
		if err != nil || since.Before(before) || since.After(time.Now().Add(time.Minute)) {
			t.Fatalf("since = %v, %v", since, err)
		}
		if v, _, _ := db.LookupSetting(ctx, SettingEmailLoginNotice); v != "pending" {
			t.Fatalf("notice = %q", v)
		}
		u, err := db.GetUserByUsername(ctx, "jrichter")
		if err != nil || u.PasswordChangeRequired {
			t.Fatalf("user = %+v, %v", u, err)
		}
	})
}

// A new installation has no accounts: no notice.
func TestMigrateEmailLoginFresh(t *testing.T) {
	eachEmptyDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		if _, err := db.Migrate(ctx, quiet); err != nil {
			t.Fatal(err)
		}
		if _, ok, _ := db.LookupSetting(ctx, SettingEmailLoginNotice); ok {
			t.Fatal("notice on a new installation")
		}
		if since, _ := db.EmailLoginSince(ctx); since.IsZero() {
			t.Fatal("no switch time")
		}
	})
}
