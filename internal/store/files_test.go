package store

import (
	"context"
	"io/fs"
	"path/filepath"
	"slices"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/callmetechie/con10er/internal/config"
)

func TestFilesMigrationGrantsBuiltinRoles(t *testing.T) {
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
	if _, err := p.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"operator", "deployer", "viewer", "auditor", "custom"} {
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
	if p := perms("operator"); !slices.Contains(p, "file:read") || !slices.Contains(p, "file:write") {
		t.Fatalf("operator: %v", p)
	}
	if p := perms("deployer"); !slices.Contains(p, "file:read") || slices.Contains(p, "file:write") {
		t.Fatalf("deployer: %v", p)
	}
	for _, r := range []string{"viewer", "auditor", "custom"} {
		if p := perms(r); slices.Contains(p, "file:read") || slices.Contains(p, "file:write") {
			t.Fatalf("%s: %v", r, p)
		}
	}
}
