package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestStackEditorStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateEnvironment(ctx, Environment{ID: "e1", Name: "local", Kind: EnvironmentLocal, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateStack(ctx, Stack{ID: "s1", EnvironmentID: "e1", Name: "shop", CreatedAt: now, CreatedBy: "admin", DraftCompose: "x"}); err != nil {
			t.Fatal(err)
		}

		// Layout
		if l, err := db.GetStackLayout(ctx, "s1"); err != nil || l != "" {
			t.Fatalf("empty layout: %q %v", l, err)
		}
		if err := db.SetStackLayout(ctx, "s1", `{"service:web":{"x":1,"y":2}}`); err != nil {
			t.Fatal(err)
		}
		if l, _ := db.GetStackLayout(ctx, "s1"); l != `{"service:web":{"x":1,"y":2}}` {
			t.Fatalf("layout %q", l)
		}
		if _, err := db.GetStackLayout(ctx, "nope"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing stack: %v", err)
		}
		if err := db.SetStackLayout(ctx, "nope", "{}"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("set missing stack: %v", err)
		}

		// Requests
		r := GitRequest{ID: "r1", StackID: "s1", Provider: "gitea", Branch: "con10er/x", TargetBranch: "main", Commit: "abc", Number: 7,
			URL: "https://example.org/pulls/7", Draft: true, DeployAfterMerge: true, ComposeHash: "h1", EnvHash: "h2",
			CreatedAt: now, CreatedBy: "admin"}
		if err := db.CreateGitRequest(ctx, r); err != nil {
			t.Fatal(err)
		}
		r2 := r
		r2.ID, r2.Branch, r2.CreatedAt = "r2", "con10er/y", now.Add(time.Second)
		if err := db.CreateGitRequest(ctx, r2); err != nil {
			t.Fatal(err)
		}
		open, err := db.ListGitRequests(ctx, "s1", true)
		if err != nil || len(open) != 2 || open[0].ID != "r2" || open[1].Number != 7 || !open[1].Draft || !open[1].DeployAfterMerge ||
			open[1].State != GitRequestOpen || !open[1].CreatedAt.Equal(now) || open[1].ClosedAt != nil {
			t.Fatalf("open requests: %+v %v", open, err)
		}
		if ok, err := db.CloseGitRequest(ctx, "r1", GitRequestMerged, "def", now); err != nil || !ok {
			t.Fatalf("close: %v %v", ok, err)
		}
		if ok, _ := db.CloseGitRequest(ctx, "r1", GitRequestMerged, "def", now); ok {
			t.Fatal("closed twice")
		}
		open, _ = db.ListGitRequests(ctx, "s1", true)
		all, _ := db.ListGitRequests(ctx, "s1", false)
		if len(open) != 1 || len(all) != 2 || all[1].State != GitRequestMerged || all[1].MergedCommit != "def" || all[1].ClosedAt == nil {
			t.Fatalf("after close: open=%+v all=%+v", open, all)
		}
		// Requests go with their stack.
		if err := db.DeleteStack(ctx, "s1"); err != nil {
			t.Fatal(err)
		}
		if all, _ := db.ListGitRequests(ctx, "s1", false); len(all) != 0 {
			t.Fatalf("requests of deleted stack: %+v", all)
		}
	})
}
