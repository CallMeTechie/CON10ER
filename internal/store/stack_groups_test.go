package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestStackGroups(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		for _, id := range []string{"e1", "e2"} {
			if err := db.CreateEnvironment(ctx, Environment{ID: id, Name: id, Kind: EnvironmentLocal, CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
		}
		g, prev, err := db.SetStackGroup(ctx, "", "e1", "con10er", " CON10ER-Plattform ", "admin", now)
		if err != nil || g.Name != "CON10ER-Plattform" || g.TenantID != DefaultTenantID || prev.ID != "" {
			t.Fatalf("set: %+v %+v %v", g, prev, err)
		}
		// Same name in other case: the same group, also across hosts.
		g2, _, err := db.SetStackGroup(ctx, DefaultTenantID, "e2", "con10er-relay", "con10er-plattform", "admin", now)
		if err != nil || g2.ID != g.ID || g2.Name != "CON10ER-Plattform" {
			t.Fatalf("join: %+v %v", g2, err)
		}
		if _, _, err := db.SetStackGroup(ctx, "", "e1", "shop", "Shops", "admin", now); err != nil {
			t.Fatal(err)
		}
		list, err := db.ListStackGroups(ctx)
		if err != nil || len(list) != 2 || list[0].Name != "CON10ER-Plattform" || len(list[0].Members) != 2 || len(list[1].Members) != 1 {
			t.Fatalf("list: %+v %v", list, err)
		}
		of, err := db.StackGroupsOf(ctx, "e1")
		if err != nil || of["con10er"].ID != g.ID || of["shop"].Name != "Shops" || len(of) != 2 {
			t.Fatalf("of: %+v %v", of, err)
		}

		// Moving the only member of Shops removes that group.
		moved, prev, err := db.SetStackGroup(ctx, "", "e1", "shop", "CON10ER-Plattform", "admin", now)
		if err != nil || moved.ID != g.ID || prev.Name != "Shops" {
			t.Fatalf("move: %+v %+v %v", moved, prev, err)
		}
		if list, _ := db.ListStackGroups(ctx); len(list) != 1 || len(list[0].Members) != 3 {
			t.Fatalf("after move: %+v", list)
		}

		// Rename, conflicts.
		if _, _, err := db.SetStackGroup(ctx, "", "e2", "other", "Andere", "admin", now); err != nil {
			t.Fatal(err)
		}
		if err := db.RenameStackGroup(ctx, g.ID, "andere"); !errors.Is(err, ErrConflict) {
			t.Fatalf("rename conflict: %v", err)
		}
		if err := db.RenameStackGroup(ctx, g.ID, "Plattform"); err != nil {
			t.Fatal(err)
		}
		if got, err := db.GetStackGroup(ctx, g.ID); err != nil || got.Name != "Plattform" || len(got.Members) != 3 {
			t.Fatalf("get: %+v %v", got, err)
		}
		if err := db.RenameStackGroup(ctx, "missing", "x"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("rename missing: %v", err)
		}

		// Clear.
		cleared, err := db.ClearStackGroup(ctx, "e2", "other")
		if err != nil || cleared.Name != "Andere" {
			t.Fatalf("clear: %+v %v", cleared, err)
		}
		if _, err := db.ClearStackGroup(ctx, "e2", "other"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("clear again: %v", err)
		}
		if list, _ := db.ListStackGroups(ctx); len(list) != 1 {
			t.Fatalf("empty group kept: %+v", list)
		}

		// Tenant scope: a group of another tenant is not visible.
		other := WithTenant(ctx, "t2")
		if list, err := db.ListStackGroups(other); err != nil || len(list) != 0 {
			t.Fatalf("other tenant: %+v %v", list, err)
		}
		if _, err := db.GetStackGroup(other, g.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("other tenant get: %v", err)
		}

		// Deleting the host removes its memberships; deleting the group the rest.
		if err := db.DeleteEnvironment(ctx, "e2"); err != nil {
			t.Fatal(err)
		}
		if got, _ := db.GetStackGroup(ctx, g.ID); len(got.Members) != 2 {
			t.Fatalf("after host delete: %+v", got)
		}
		if err := db.DeleteStackGroup(ctx, g.ID); err != nil {
			t.Fatal(err)
		}
		if of, _ := db.StackGroupsOf(ctx, "e1"); len(of) != 0 {
			t.Fatalf("members left: %+v", of)
		}
		if err := db.DeleteStackGroup(ctx, g.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete again: %v", err)
		}
	})
}
