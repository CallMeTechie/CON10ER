package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func profileUser(t *testing.T, db *DB, id, name string) User {
	t.Helper()
	now := time.Now().UTC()
	u := User{ID: id, Username: name, DisplayName: name, PasswordHash: "h", Role: "viewer", CreatedAt: now, UpdatedAt: now}
	if err := db.CreateUser(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return u
}

func TestUserEmailUniqueAndProfile(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		a := profileUser(t, db, "u-a", "alice")
		b := profileUser(t, db, "u-b", "bob")
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.SetUserEmail(ctx, a.ID, "Alice@Example.com", &now, "", now); err != nil {
			t.Fatal(err)
		}
		// Unique per installation, case-insensitive.
		if err := db.SetUserEmail(ctx, b.ID, "alice@example.COM", nil, "", now); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate address: %v", err)
		}
		// Several accounts without an address are fine.
		if err := db.SetUserEmail(ctx, b.ID, "", nil, "new@example.com", now); err != nil {
			t.Fatal(err)
		}
		profileUser(t, db, "u-c", "carol")
		if inUse, err := db.EmailInUse(ctx, "ALICE@example.com", b.ID); err != nil || !inUse {
			t.Fatalf("EmailInUse = %v, %v", inUse, err)
		}
		if inUse, _ := db.EmailInUse(ctx, "alice@example.com", a.ID); inUse {
			t.Fatal("own address counts as in use")
		}
		got, err := db.GetUserByEmail(ctx, "alice@EXAMPLE.com")
		if err != nil || got.ID != a.ID || !got.EmailVerified() || !got.EmailVerifiedAt.Equal(now) {
			t.Fatalf("GetUserByEmail = %+v, %v", got, err)
		}
		if _, err := db.GetUserByEmail(ctx, ""); !errors.Is(err, ErrNotFound) {
			t.Fatalf("empty address: %v", err)
		}
		gb, _ := db.GetUser(ctx, b.ID)
		if gb.Email != "" || gb.PendingEmail != "new@example.com" || gb.EmailVerified() {
			t.Fatalf("bob = %+v", gb)
		}
		if err := db.UpdateUserProfile(ctx, a.ID, UserProfile{DisplayName: "Alice A.", Locale: "en", Timezone: "Europe/Berlin",
			NotifyPrefs: `{"alerts":false}`}, now); err != nil {
			t.Fatal(err)
		}
		ga, _ := db.GetUser(ctx, a.ID)
		if ga.DisplayName != "Alice A." || ga.Locale != "en" || ga.Timezone != "Europe/Berlin" || ga.NotifyPrefs != `{"alerts":false}` {
			t.Fatalf("profile = %+v", ga)
		}
		list, err := db.ListUsersWithEmail(ctx)
		if err != nil || len(list) != 1 || list[0].ID != a.ID {
			t.Fatalf("ListUsersWithEmail = %v, %v", list, err)
		}
	})
}

func TestEmailTokensSingleUse(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		u := profileUser(t, db, "u-t", "tom")
		now := time.Now().UTC()
		tok := EmailToken{ID: "t1", UserID: u.ID, Purpose: EmailTokenVerify, TokenHash: "hash1", Email: "tom@example.com",
			CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := db.ReplaceEmailToken(ctx, tok); err != nil {
			t.Fatal(err)
		}
		// A newer token replaces the older one of the same purpose.
		tok2 := tok
		tok2.ID, tok2.TokenHash = "t2", "hash2"
		if err := db.ReplaceEmailToken(ctx, tok2); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ConsumeEmailToken(ctx, "hash1", EmailTokenVerify, now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("replaced token still works: %v", err)
		}
		// Wrong purpose does not match.
		if _, err := db.ConsumeEmailToken(ctx, "hash2", EmailTokenReset, now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("wrong purpose: %v", err)
		}
		if _, err := db.PeekEmailToken(ctx, "hash2", EmailTokenVerify, now); err != nil {
			t.Fatalf("peek: %v", err)
		}
		got, err := db.ConsumeEmailToken(ctx, "hash2", EmailTokenVerify, now)
		if err != nil || got.UserID != u.ID || got.Email != "tom@example.com" {
			t.Fatalf("consume = %+v, %v", got, err)
		}
		if _, err := db.ConsumeEmailToken(ctx, "hash2", EmailTokenVerify, now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("second use: %v", err)
		}
		// Expired tokens do not work.
		exp := EmailToken{ID: "t3", UserID: u.ID, Purpose: EmailTokenReset, TokenHash: "hash3", CreatedAt: now.Add(-2 * time.Hour),
			ExpiresAt: now.Add(-time.Hour)}
		if err := db.ReplaceEmailToken(ctx, exp); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ConsumeEmailToken(ctx, "hash3", EmailTokenReset, now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("expired token: %v", err)
		}
		if err := db.DeleteExpiredEmailTokens(ctx, now); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_email_tokens`).Scan(&n); err != nil || n != 0 {
			t.Fatalf("tokens left = %d, %v", n, err)
		}
	})
}

func TestAvatarAndDevices(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		u := profileUser(t, db, "u-v", "vera")
		now := time.Now().UTC()
		if err := db.SetUserAvatar(ctx, u.ID, &Avatar{ContentType: "image/png", Data: []byte{1, 2, 3}}, now); err != nil {
			t.Fatal(err)
		}
		a, err := db.GetUserAvatar(ctx, u.ID)
		if err != nil || len(a.Data) != 3 {
			t.Fatalf("avatar = %+v, %v", a, err)
		}
		if g, _ := db.GetUser(ctx, u.ID); g.AvatarAt == nil {
			t.Fatal("avatar_at not set")
		}
		if err := db.SetUserAvatar(ctx, u.ID, nil, now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetUserAvatar(ctx, u.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("removed avatar: %v", err)
		}
		if g, _ := db.GetUser(ctx, u.ID); g.AvatarAt != nil {
			t.Fatal("avatar_at kept")
		}
		isNew, had, err := db.SeenDevice(ctx, u.ID, "fp1", "Firefox · Linux", now)
		if err != nil || !isNew || had {
			t.Fatalf("first device: %v %v %v", isNew, had, err)
		}
		if isNew, _, _ := db.SeenDevice(ctx, u.ID, "fp1", "Firefox · Linux", now); isNew {
			t.Fatal("known device counted as new")
		}
		if isNew, had, _ := db.SeenDevice(ctx, u.ID, "fp2", "Chrome · Windows", now); !isNew || !had {
			t.Fatalf("second device: %v %v", isNew, had)
		}
	})
}

// Users created before the profile migration keep their data and get the
// profile columns with empty values.
func TestMigrateUsersToProfile(t *testing.T) {
	eachEmptyDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		p, err := db.migrationProvider()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.UpTo(ctx, 53); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"u-1", "u-2"} {
			if _, err := db.ExecContext(ctx, db.q(`INSERT INTO users (id, username, display_name, password_hash, role, created_at, updated_at)
				VALUES (?, ?, 'Old', 'hash', 'administrator', 1700000000000, 1700000000000)`), id, "user"+id); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.Migrate(ctx, quiet); err != nil {
			t.Fatal(err)
		}
		u, err := db.GetUser(ctx, "u-1")
		if err != nil || u.Email != "" || u.EmailVerifiedAt != nil || u.Locale != "" || u.AvatarAt != nil || u.DisplayName != "Old" {
			t.Fatalf("migrated user = %+v, %v", u, err)
		}
		// Both accounts without address do not collide on the unique index.
		now := time.Now().UTC()
		if err := db.SetUserEmail(ctx, "u-2", "two@example.com", nil, "", now); err != nil {
			t.Fatal(err)
		}
	})
}
