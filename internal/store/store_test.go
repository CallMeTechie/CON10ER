package store

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/callmetechie/con10er/internal/config"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func testMigrate(t *testing.T, db *DB) {
	t.Helper()
	ctx := context.Background()
	v1, err := db.Migrate(ctx, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if v1 < 1 {
		t.Fatalf("version = %d, want >= 1", v1)
	}
	// Second run is a no-op.
	v2, err := db.Migrate(ctx, quiet)
	if err != nil || v2 != v1 {
		t.Fatalf("second migrate: version %d, err %v", v2, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('k', 'v')`); err != nil {
		t.Fatalf("settings table not usable: %v", err)
	}
}

func TestSQLite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "con10er.db")
	db, err := Open(context.Background(), config.DriverSQLite, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	testMigrate(t, db)

	var mode string
	if err := db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, err %v", mode, err)
	}
	var fk int
	if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, err %v", fk, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database file not created: %v", err)
	}
}

func TestPostgres(t *testing.T) {
	dsn := os.Getenv("CON10ER_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("CON10ER_TEST_POSTGRES_DSN not set")
	}
	db, err := Open(context.Background(), config.DriverPostgres, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	testMigrate(t, db)
}

func TestSQLiteDSN(t *testing.T) {
	cases := map[string]string{
		"/data/c.db":               "file:/data/c.db?",
		"file:/data/c.db?mode=rwc": "file:/data/c.db?mode=rwc&",
		"file:x.db?_pragma=foo(1)": "file:x.db?_pragma=foo(1)",
	}
	for in, prefix := range cases {
		got := sqliteDSN(in)
		if len(got) < len(prefix) || got[:len(prefix)] != prefix {
			t.Errorf("sqliteDSN(%q) = %q, want prefix %q", in, got, prefix)
		}
	}
	if got := sqlitePath("file:/a/b.db?x=1"); got != "/a/b.db" {
		t.Errorf("sqlitePath = %q", got)
	}
}
