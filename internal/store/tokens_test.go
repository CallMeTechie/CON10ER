package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestAPITokenStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateUser(ctx, User{ID: "u1", Username: "bot", Role: "viewer", Kind: UserKindService, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		exp := now.Add(time.Hour)
		tok := APIToken{ID: "t1", UserID: "u1", Name: "ci", Prefix: "c10t_abc", TokenHash: "h1", Permissions: []string{"a:b", "c:d"},
			ExpiresAt: &exp, CreatedAt: now, CreatedBy: "admin"}
		if err := db.CreateAPIToken(ctx, tok); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateAPIToken(ctx, APIToken{ID: "t2", UserID: "u1", Name: "x", Prefix: "p", TokenHash: "h1", CreatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate hash: %v", err)
		}
		got, err := db.GetAPITokenByHash(ctx, "h1")
		if err != nil || got.OwnerName != "bot" || got.OwnerKind != UserKindService || !slices.Equal(got.Permissions, tok.Permissions) ||
			!got.ExpiresAt.Equal(exp) || got.LastUsedAt != nil {
			t.Fatalf("get: %+v %v", got, err)
		}
		if err := db.TouchAPIToken(ctx, "t1", now, "10.0.0.1"); err != nil {
			t.Fatal(err)
		}
		list, err := db.ListAPITokens(ctx, "")
		if err != nil || len(list) != 1 || list[0].LastUsedIP != "10.0.0.1" || list[0].LastUsedAt == nil {
			t.Fatalf("list: %+v %v", list, err)
		}
		if list, _ := db.ListAPITokens(ctx, "other"); len(list) != 0 {
			t.Fatalf("list other: %+v", list)
		}
		if err := db.DeleteUser(ctx, "u1"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetAPIToken(ctx, "t1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("token should cascade: %v", err)
		}
	})
}
