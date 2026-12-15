package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestStackDomainStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateEnvironment(ctx, Environment{ID: "e1", Name: "lokal", Kind: EnvironmentLocal, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateStack(ctx, Stack{ID: "s1", EnvironmentID: "e1", Name: "shop", CreatedAt: now, DraftCompose: "services: {}"}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetStackDomain(ctx, "s1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing: %v", err)
		}
		d := StackDomain{StackID: "s1", Domain: "shop.example.de", Choices: `[{"service":"web","mode":"main"}]`, ServicesHash: "h1"}
		if err := db.PutStackDomain(ctx, d); err != nil {
			t.Fatal(err)
		}
		d.Domain, d.AppliedAt, d.AppliedBy = "nextshop.de", &now, "admin"
		if err := db.PutStackDomain(ctx, d); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetStackDomain(ctx, "s1")
		if err != nil || got.Domain != "nextshop.de" || got.KeepPorts != "[]" || got.AppliedAt == nil || !got.AppliedAt.Equal(now) ||
			got.AppliedBy != "admin" || got.ServicesHash != "h1" {
			t.Fatalf("got %+v %v", got, err)
		}
		list, err := db.ListStackDomains(ctx)
		if err != nil || len(list) != 1 {
			t.Fatalf("list %+v %v", list, err)
		}

		// Deleting the stack removes its domain.
		if err := db.DeleteStack(ctx, "s1"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetStackDomain(ctx, "s1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("after delete: %v", err)
		}
		if err := db.DeleteStackDomain(ctx, "s1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete missing: %v", err)
		}
	})
}
