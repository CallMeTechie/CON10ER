package store

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/callmetechie/con10er/internal/config"
)

// eachEmptyDB runs fn against an unmigrated SQLite database and, when
// CON10ER_TEST_POSTGRES_DSN is set, against an unmigrated PostgreSQL schema.
func eachEmptyDB(t *testing.T, fn func(t *testing.T, db *DB)) {
	t.Run("sqlite", func(t *testing.T) {
		db, err := Open(context.Background(), config.DriverSQLite, filepath.Join(t.TempDir(), "c.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		fn(t, db)
	})
	dsn := os.Getenv("CON10ER_TEST_POSTGRES_DSN")
	if dsn == "" {
		return
	}
	t.Run("postgres", func(t *testing.T) {
		fn(t, emptyPostgres(t, dsn))
	})
}

func migrationVersions(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := fs.ReadDir(migrations, dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			out = append(out, e.Name())
		}
	}
	return out
}

// Both dialects must ship the same migrations so an installation can move
// between them and the schema version means the same everywhere.
func TestMigrationsMatchAcrossDialects(t *testing.T) {
	sqlite := migrationVersions(t, "migrations/sqlite")
	pg := migrationVersions(t, "migrations/postgres")
	if !slices.Equal(sqlite, pg) {
		t.Fatalf("migration files differ:\nsqlite:   %v\npostgres: %v", sqlite, pg)
	}
	if len(sqlite) == 0 {
		t.Fatal("no migrations found")
	}
}

// Every migration applies on its own, in order, starting from an empty
// database, and the version advances exactly to that migration.
func TestMigrateStepByStep(t *testing.T) {
	eachEmptyDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		p, err := db.migrationProvider()
		if err != nil {
			t.Fatal(err)
		}
		sources := p.ListSources()
		if len(sources) == 0 {
			t.Fatal("no migrations")
		}
		for _, src := range sources {
			res, err := p.UpByOne(ctx)
			if err != nil {
				t.Fatalf("migration %d (%s): %v", src.Version, filepath.Base(src.Path), err)
			}
			if res.Source.Version != src.Version {
				t.Fatalf("applied %d, want %d", res.Source.Version, src.Version)
			}
			if v, err := p.GetDBVersion(ctx); err != nil || v != src.Version {
				t.Fatalf("version after %d = %d, err %v", src.Version, v, err)
			}
		}
		if _, err := p.UpByOne(ctx); !errors.Is(err, goose.ErrNoNextVersion) {
			t.Fatalf("after the last migration: %v, want ErrNoNextVersion", err)
		}
		latest, err := db.LatestSchemaVersion()
		if err != nil || latest != sources[len(sources)-1].Version {
			t.Fatalf("LatestSchemaVersion = %d, %v", latest, err)
		}
		// Migrate on an up-to-date database changes nothing.
		if v, err := db.Migrate(ctx, quiet); err != nil || v != latest {
			t.Fatalf("Migrate on current schema: %d, %v", v, err)
		}
	})
}

// A database left at an older release (here: right after the users table
// was introduced) is upgraded by Migrate on start and keeps its data.
func TestMigrateUpgradesOlderDatabase(t *testing.T) {
	eachEmptyDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		p, err := db.migrationProvider()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.UpTo(ctx, 2); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO users (id, username, display_name, password_hash, role, created_at, updated_at)
			VALUES ('u-old', 'olduser', 'Old User', 'hash', 'administrator', 1700000000000, 1700000000000)`); err != nil {
			t.Fatal(err)
		}
		v, err := db.Migrate(ctx, quiet)
		if err != nil {
			t.Fatal(err)
		}
		latest, _ := db.LatestSchemaVersion()
		if v != latest {
			t.Fatalf("version = %d, want %d", v, latest)
		}
		u, err := db.GetUserByUsername(ctx, "olduser")
		if err != nil {
			t.Fatalf("user from the old schema: %v", err)
		}
		if u.ID != "u-old" || u.DisplayName != "Old User" || u.Kind != UserKindUser || u.AuthSource != AuthSourceLocal {
			t.Fatalf("user after upgrade = %+v", u)
		}
		n, err := db.CountUsers(ctx)
		if err != nil || n != 1 {
			t.Fatalf("CountUsers = %d, %v", n, err)
		}
	})
}

// A binary must not run against a schema written by a newer release.
func TestMigrateRefusesNewerSchema(t *testing.T) {
	eachEmptyDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		if _, err := db.Migrate(ctx, quiet); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, TRUE)`); err != nil {
			t.Fatal(err)
		}
		_, err := db.Migrate(ctx, quiet)
		if !errors.Is(err, ErrSchemaTooNew) {
			t.Fatalf("Migrate = %v, want ErrSchemaTooNew", err)
		}
		if !strings.Contains(err.Error(), "99999") {
			t.Fatalf("error does not name the version: %v", err)
		}
	})
}
