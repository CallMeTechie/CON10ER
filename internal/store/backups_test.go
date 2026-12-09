package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestBackups(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		testEnvironment(t, db, "e1")
		testEnvironment(t, db, "e2")
		now := time.Now().UTC().Truncate(time.Microsecond)

		r := BackupRepository{ID: "r1", Name: "nas", Kind: "local", Config: `{"path":"/srv/backup"}`, Secrets: nil, Password: []byte("sealed"),
			SecretFields: []string{"password"}, EnvironmentID: "e1", CreatedBy: "alice", CreatedAt: now, UpdatedBy: "alice", UpdatedAt: now}
		if err := db.CreateBackupRepository(ctx, r); err != nil {
			t.Fatal(err)
		}
		dup := r
		dup.ID = "r2"
		if err := db.CreateBackupRepository(ctx, dup); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate name: %v", err)
		}
		r2 := BackupRepository{ID: "r2", Name: "s3", Kind: "s3", Config: `{}`, Password: []byte("x"), CreatedBy: "bob", CreatedAt: now, UpdatedAt: now}
		if err := db.CreateBackupRepository(ctx, r2); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetBackupRepository(ctx, "r1")
		if err != nil || got.Name != "nas" || got.EnvironmentID != "e1" || string(got.Password) != "sealed" || !slices.Equal(got.SecretFields, []string{"password"}) ||
			got.InitializedAt != nil || !got.CreatedAt.Equal(now) {
			t.Fatalf("get: %+v %v", got, err)
		}
		if err := db.MarkBackupRepositoryInitialized(ctx, "r1", "abc123", now); err != nil {
			t.Fatal(err)
		}
		if err := db.RecordBackupRepositoryCheck(ctx, "r1", now, "ok", ""); err != nil {
			t.Fatal(err)
		}
		got.Name, got.EnvironmentID, got.UpdatedBy = "nas-1", "", "carol"
		if err := db.UpdateBackupRepository(ctx, got); err != nil {
			t.Fatal(err)
		}
		got, _ = db.GetBackupRepository(ctx, "r1")
		if got.Name != "nas-1" || got.EnvironmentID != "" || got.ResticID != "abc123" || got.InitializedAt == nil || got.LastCheckStatus != "ok" {
			t.Fatalf("after update: %+v", got)
		}
		if list, err := db.ListBackupRepositories(ctx); err != nil || len(list) != 2 || list[0].Name != "nas-1" {
			t.Fatalf("list: %+v %v", list, err)
		}

		p := BackupPolicy{ID: "p1", Name: "daily", EnvironmentID: "e1", RepositoryID: "r1", Sources: `[{"type":"volume","name":"data"}]`,
			Tags: []string{"x"}, Hooks: `[]`, Retention: `{"keepDaily":7}`, Prune: true, CreatedBy: "alice", CreatedAt: now, UpdatedAt: now}
		if err := db.CreateBackupPolicy(ctx, p); err != nil {
			t.Fatal(err)
		}
		p2 := p
		p2.ID, p2.Name, p2.RepositoryID, p2.EnvironmentID = "p2", "other", "r2", "e2"
		if err := db.CreateBackupPolicy(ctx, p2); err != nil {
			t.Fatal(err)
		}
		if err := db.RecordBackupPolicyRun(ctx, "p1", now, "succeeded", "", "j1", "snap1"); err != nil {
			t.Fatal(err)
		}
		if err := db.RecordBackupPolicyRun(ctx, "p1", now, "failed", "boom", "j2", ""); err != nil {
			t.Fatal(err)
		}
		gp, err := db.GetBackupPolicy(ctx, "p1")
		if err != nil || gp.LastStatus != "failed" || gp.LastSnapshotID != "snap1" || gp.LastJobID != "j2" || !gp.Prune || !slices.Equal(gp.Tags, []string{"x"}) {
			t.Fatalf("policy: %+v %v", gp, err)
		}
		gp.Name, gp.Prune, gp.Excludes = "daily-2", false, []string{"*.tmp"}
		if err := db.UpdateBackupPolicy(ctx, gp); err != nil {
			t.Fatal(err)
		}
		if list, _ := db.ListBackupPolicies(ctx, "r1"); len(list) != 1 || list[0].Name != "daily-2" || list[0].Prune || list[0].Excludes[0] != "*.tmp" {
			t.Fatalf("policies of r1: %+v", list)
		}
		if list, _ := db.ListBackupPolicies(ctx, ""); len(list) != 2 {
			t.Fatalf("all policies: %+v", list)
		}
		if err := db.DeleteBackupRepository(ctx, "r1"); !errors.Is(err, ErrConflict) {
			t.Fatalf("delete used repository: %v", err)
		}

		snaps := []BackupSnapshot{
			{ID: "aaaa1111", ShortID: "aaaa", Time: now.Add(-time.Hour), Hostname: "h", Paths: []string{"/data/x"}, Tags: []string{"con10er"}, PolicyID: "p1", EnvironmentID: "e1"},
			{ID: "bbbb2222", ShortID: "bbbb", Time: now, Hostname: "h", PolicyID: "p1", EnvironmentID: "e1", Summary: `{"files_new":1}`},
			{ID: "cccc3333", ShortID: "cccc", Time: now.Add(-2 * time.Hour), EnvironmentID: "e2"},
		}
		if err := db.ReplaceBackupSnapshots(ctx, "r1", snaps, now); err != nil {
			t.Fatal(err)
		}
		if err := db.ReplaceBackupSnapshots(ctx, "r1", snaps, now); err != nil {
			t.Fatal(err)
		}
		all, err := db.ListBackupSnapshots(ctx, BackupSnapshotFilter{RepositoryID: "r1"})
		if err != nil || len(all) != 3 || all[0].ID != "bbbb2222" || all[2].ID != "cccc3333" || all[1].Paths[0] != "/data/x" {
			t.Fatalf("snapshots: %+v %v", all, err)
		}
		if l, _ := db.ListBackupSnapshots(ctx, BackupSnapshotFilter{RepositoryID: "r1", EnvironmentIDs: []string{"e2"}}); len(l) != 1 {
			t.Fatalf("env filter: %+v", l)
		}
		if l, _ := db.ListBackupSnapshots(ctx, BackupSnapshotFilter{EnvironmentIDs: []string{}}); len(l) != 0 {
			t.Fatalf("empty env filter: %+v", l)
		}
		if l, _ := db.ListBackupSnapshots(ctx, BackupSnapshotFilter{PolicyID: "p1", Limit: 1}); len(l) != 1 || l[0].ID != "bbbb2222" {
			t.Fatalf("policy filter: %+v", l)
		}
		if s, err := db.GetBackupSnapshot(ctx, "r1", "aaaa"); err != nil || s.ID != "aaaa1111" {
			t.Fatalf("by short id: %+v %v", s, err)
		}
		if _, err := db.GetBackupSnapshot(ctx, "r1", "zzzz"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing snapshot: %v", err)
		}
		if got, _ := db.GetBackupRepository(ctx, "r1"); got.SnapshotsRefreshedAt == nil {
			t.Fatal("refresh time not recorded")
		}

		if err := db.DeleteBackupPolicy(ctx, "p1"); err != nil {
			t.Fatal(err)
		}
		if err := db.DeleteBackupRepository(ctx, "r1"); err != nil {
			t.Fatal(err)
		}
		if l, _ := db.ListBackupSnapshots(ctx, BackupSnapshotFilter{RepositoryID: "r1"}); len(l) != 0 {
			t.Fatalf("snapshots after delete: %+v", l)
		}
		if err := db.DeleteBackupRepository(ctx, "r1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete twice: %v", err)
		}
		// Deleting an environment removes its policies.
		if err := db.DeleteEnvironment(ctx, "e2"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetBackupPolicy(ctx, "p2"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("policy of deleted env: %v", err)
		}
	})
}
