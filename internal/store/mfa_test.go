package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMFAStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateUser(ctx, User{ID: "u1", Username: "me", Role: "viewer", Kind: UserKindUser, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if tt, n, err := db.SecondFactors(ctx, "u1"); err != nil || tt || n != 0 {
			t.Fatalf("factors: %v %d %v", tt, n, err)
		}
		if err := db.SetTOTP(ctx, "u1", TOTP{Secret: "sealed", EnabledAt: &now, LastStep: 10}); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetTOTP(ctx, "u1")
		if err != nil || got.Secret != "sealed" || !got.EnabledAt.Equal(now) || got.LastStep != 10 {
			t.Fatalf("totp: %+v %v", got, err)
		}
		if err := db.AdvanceTOTPStep(ctx, "u1", 10); !errors.Is(err, ErrConflict) {
			t.Fatalf("replay step: %v", err)
		}
		if err := db.AdvanceTOTPStep(ctx, "u1", 11); err != nil {
			t.Fatal(err)
		}

		if err := db.ReplaceRecoveryCodes(ctx, "u1", []string{"a", "b"}); err != nil {
			t.Fatal(err)
		}
		if err := db.UseRecoveryCode(ctx, "u1", "a", now); err != nil {
			t.Fatal(err)
		}
		if err := db.UseRecoveryCode(ctx, "u1", "a", now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("reuse: %v", err)
		}
		if n, _ := db.CountRecoveryCodes(ctx, "u1"); n != 1 {
			t.Fatalf("count: %d", n)
		}

		c := WebAuthnCredential{ID: "c1", UserID: "u1", CredentialID: "cid", Name: "key", Data: "{}", CreatedAt: now}
		if err := db.CreateWebAuthnCredential(ctx, c); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateWebAuthnCredential(ctx, WebAuthnCredential{ID: "c2", UserID: "u1", CredentialID: "cid", Data: "{}", CreatedAt: now}); err == nil {
			t.Fatal("duplicate credential id accepted")
		}
		c.Name, c.LastUsedAt = "renamed", &now
		if err := db.UpdateWebAuthnCredential(ctx, c); err != nil {
			t.Fatal(err)
		}
		list, err := db.ListWebAuthnCredentials(ctx, "u1")
		if err != nil || len(list) != 1 || list[0].Name != "renamed" || list[0].LastUsedAt == nil {
			t.Fatalf("list: %+v %v", list, err)
		}
		if tt, n, _ := db.SecondFactors(ctx, "u1"); !tt || n != 1 {
			t.Fatalf("factors: %v %d", tt, n)
		}
		if err := db.ResetMFA(ctx, "u1"); err != nil {
			t.Fatal(err)
		}
		if tt, n, _ := db.SecondFactors(ctx, "u1"); tt || n != 0 {
			t.Fatalf("after reset: %v %d", tt, n)
		}
		if n, _ := db.CountRecoveryCodes(ctx, "u1"); n != 0 {
			t.Fatalf("codes after reset: %d", n)
		}

		ch := Challenge{ID: "x", Kind: "login", UserID: "u1", ExpiresAt: now.Add(time.Minute)}
		if err := db.PutChallenge(ctx, ch); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetChallenge(ctx, "x", "other", now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("wrong kind: %v", err)
		}
		ch.Attempts, ch.Data = 2, "d"
		if err := db.UpdateChallenge(ctx, ch); err != nil {
			t.Fatal(err)
		}
		if g, err := db.GetChallenge(ctx, "x", "login", now); err != nil || g.Attempts != 2 || g.Data != "d" {
			t.Fatalf("challenge: %+v %v", g, err)
		}
		if _, err := db.GetChallenge(ctx, "x", "login", now.Add(2*time.Minute)); !errors.Is(err, ErrNotFound) {
			t.Fatalf("expired: %v", err)
		}
		if err := db.DeleteChallenge(ctx, "x"); err != nil {
			t.Fatal(err)
		}
		if err := db.DeleteChallenge(ctx, "x"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("second delete: %v", err)
		}
		_ = db.PutChallenge(ctx, Challenge{ID: "y", Kind: "k", ExpiresAt: now})
		if n, err := db.DeleteExpiredChallenges(ctx, now); err != nil || n != 1 {
			t.Fatalf("cleanup: %d %v", n, err)
		}

		sess := Session{ID: "s1", TokenHash: "th", UserID: "u1", CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := db.CreateSession(ctx, sess); err != nil {
			t.Fatal(err)
		}
		if err := db.SetSessionMFA(ctx, "s1", now); err != nil {
			t.Fatal(err)
		}
		if s, err := db.GetSessionByTokenHash(ctx, "th"); err != nil || s.MFAAt == nil || !s.MFAAt.Equal(now) {
			t.Fatalf("session mfa: %+v %v", s, err)
		}
	})
}
