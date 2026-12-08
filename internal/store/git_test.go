package store

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/callmetechie/con10er/internal/config"
)

func TestGit(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateEnvironment(ctx, Environment{ID: "e1", Name: "local", Kind: EnvironmentLocal, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateStack(ctx, Stack{ID: "s1", EnvironmentID: "e1", Name: "web", CreatedAt: now, CreatedBy: "admin", DraftCompose: "x"}); err != nil {
			t.Fatal(err)
		}
		c := GitCredential{ID: "c1", Name: "deploy", Kind: GitCredentialSSH, Secret: []byte{1, 2, 3}, PublicKey: "ssh-ed25519 AAA",
			CreatedBy: "admin", CreatedAt: now, UpdatedAt: now}
		if err := db.CreateGitCredential(ctx, c); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateGitCredential(ctx, GitCredential{ID: "c2", Name: "deploy", Kind: GitCredentialHTTPS, Secret: []byte{1},
			CreatedAt: now, UpdatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate name: %v", err)
		}
		c.Name, c.KnownHosts = "deploy-key", "github.com ssh-ed25519 AAA"
		if err := db.UpdateGitCredential(ctx, c); err != nil {
			t.Fatal(err)
		}
		if got, err := db.GetGitCredential(ctx, "c1"); err != nil || got.Name != "deploy-key" || len(got.Secret) != 3 || got.KnownHosts == "" {
			t.Fatalf("get credential: %+v %v", got, err)
		}

		if _, err := db.GetStackGit(ctx, "s1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("no git yet: %v", err)
		}
		g := StackGit{StackID: "s1", RepoURL: "https://example.com/r.git", Ref: "main", ComposePath: "compose.yaml", CredentialID: "c1",
			AutoDeploy: true, PollIntervalSeconds: 60, UpdatedAt: now, UpdatedBy: "admin"}
		if err := db.PutStackGit(ctx, g, false); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetStackGit(ctx, "s1")
		if err != nil || got.CredentialID != "c1" || !got.AutoDeploy || got.PollIntervalSeconds != 60 || got.WebhookSecret != nil || got.CreatedBy != "admin" {
			t.Fatalf("get: %+v %v", got, err)
		}
		if use, _ := db.GitCredentialUsage(ctx); use["c1"] != 1 {
			t.Fatalf("usage: %v", use)
		}
		// Due right away (never checked), then not before the interval passed.
		if due, err := db.ListDueStackGit(ctx, now); err != nil || len(due) != 1 {
			t.Fatalf("due: %v %v", due, err)
		}
		pending := "abc"
		if err := db.RecordStackGitCheck(ctx, "s1", GitCheck{Commit: "abc", Message: "msg", PendingCommit: &pending, At: now}); err != nil {
			t.Fatal(err)
		}
		if due, _ := db.ListDueStackGit(ctx, now.Add(59*time.Second)); len(due) != 0 {
			t.Fatalf("due too early: %v", due)
		}
		if due, _ := db.ListDueStackGit(ctx, now.Add(61*time.Second)); len(due) != 1 {
			t.Fatalf("not due: %v", due)
		}
		// A failed check keeps the last commit.
		if err := db.RecordStackGitCheck(ctx, "s1", GitCheck{Error: "boom", At: now}); err != nil {
			t.Fatal(err)
		}
		got, _ = db.GetStackGit(ctx, "s1")
		if got.LastCommit != "abc" || got.LastCommitMessage != "msg" || got.LastError != "boom" || got.PendingCommit != "abc" || got.LastCheckedAt == nil {
			t.Fatalf("after check: %+v", got)
		}
		if err := db.MarkStackGitSynced(ctx, "s1", "abc", "h1", "h2"); err != nil {
			t.Fatal(err)
		}
		if err := db.SetStackGitDeployed(ctx, "s1", "abc"); err != nil {
			t.Fatal(err)
		}
		if err := db.SetStackGitWebhookSecret(ctx, "s1", []byte{9, 9}, now, "admin"); err != nil {
			t.Fatal(err)
		}
		got, _ = db.GetStackGit(ctx, "s1")
		if got.SyncedCommit != "abc" || got.SyncedComposeHash != "h1" || got.PendingCommit != "" || got.DeployedCommit != "abc" || len(got.WebhookSecret) != 2 {
			t.Fatalf("after sync: %+v", got)
		}
		g.Ref = "dev"
		if err := db.PutStackGit(ctx, g, true); err != nil {
			t.Fatal(err)
		}
		got, _ = db.GetStackGit(ctx, "s1")
		if got.Ref != "dev" || got.LastCommit != "" || got.LastCheckedAt != nil || len(got.WebhookSecret) != 2 || got.SyncedCommit != "abc" {
			t.Fatalf("after reset: %+v", got)
		}
		if err := db.SetStackGitWebhookSecret(ctx, "s1", nil, now, "admin"); err != nil {
			t.Fatal(err)
		}
		// Deleting the credential clears the reference.
		if err := db.DeleteGitCredential(ctx, "c1"); err != nil {
			t.Fatal(err)
		}
		got, _ = db.GetStackGit(ctx, "s1")
		if got.CredentialID != "" || got.WebhookSecret != nil {
			t.Fatalf("after credential delete: %+v", got)
		}
		if list, _ := db.ListGitCredentials(ctx); len(list) != 0 {
			t.Fatalf("list: %v", list)
		}
		if err := db.DeleteStack(ctx, "s1"); err != nil {
			t.Fatal(err)
		}
		if err := db.DeleteStackGit(ctx, "s1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("cascade: %v", err)
		}
	})
}

func TestGitMigrationGrantsBuiltinRoles(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, config.DriverSQLite, filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	fsys, _ := fs.Sub(migrations, "migrations/sqlite")
	p, err := goose.NewProvider(goose.DialectSQLite3, db.DB, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 8); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"operator", "viewer", "custom"} {
		if _, err := db.ExecContext(ctx, `INSERT INTO roles (name, builtin, created_at, updated_at) VALUES (?, ?, 0, 0)`, r, r != "custom"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Migrate(ctx, quiet); err != nil {
		t.Fatal(err)
	}
	perms := func(role string) []string {
		r, err := db.GetRole(ctx, role)
		if err != nil {
			t.Fatal(err)
		}
		return r.Permissions
	}
	if p := perms("operator"); !slices.Contains(p, "git:manage") || !slices.Contains(p, "git:read") {
		t.Fatalf("operator: %v", p)
	}
	if p := perms("viewer"); slices.Contains(p, "git:manage") || !slices.Contains(p, "git:read") {
		t.Fatalf("viewer: %v", p)
	}
	if p := perms("custom"); len(p) != 0 {
		t.Fatalf("custom: %v", p)
	}
}
