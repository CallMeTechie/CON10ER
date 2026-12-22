package server

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/config"
	"github.com/callmetechie/con10er/internal/store"
)

// openTestDB opens an empty database of its own for a test and returns it with
// its DSN. It is SQLite, or with CON10ER_TEST_DRIVER=postgres a new database
// on the server of CON10ER_TEST_POSTGRES_DSN, whose user may create databases.
func openTestDB(t *testing.T) (*store.DB, string) {
	t.Helper()
	ctx := context.Background()
	driver, dsn := config.DriverSQLite, filepath.Join(t.TempDir(), "c.db")
	switch v := os.Getenv("CON10ER_TEST_DRIVER"); v {
	case "", config.DriverSQLite:
	case config.DriverPostgres:
		driver, dsn = config.DriverPostgres, newPostgres(t)
	default:
		t.Fatalf("CON10ER_TEST_DRIVER: %q", v)
	}
	db, err := store.Open(ctx, driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, dsn
}

func newPostgres(t *testing.T) string {
	t.Helper()
	u, err := url.Parse(os.Getenv("CON10ER_TEST_POSTGRES_DSN"))
	if err != nil || u.Host == "" {
		t.Fatal("CON10ER_TEST_DRIVER=postgres needs CON10ER_TEST_POSTGRES_DSN as a URL")
	}
	name := "c10_" + strings.ReplaceAll(newUUID(), "-", "")
	admin := func(q string) error {
		a, err := sql.Open("pgx", u.String())
		if err != nil {
			return err
		}
		defer func() { _ = a.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, err = a.ExecContext(ctx, q)
		return err
	}
	if err := admin("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin("DROP DATABASE " + name + " WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	own := *u
	own.Path = "/" + name
	return own.String()
}

// onPostgres reports whether the tests run on PostgreSQL.
func onPostgres(db *store.DB) bool { return db.Driver == config.DriverPostgres }

// sqlFor turns the ? of a statement into the placeholders of the database.
func sqlFor(db *store.DB, query string) string {
	if !onPostgres(db) {
		return query
	}
	var b strings.Builder
	for i, part := range strings.Split(query, "?") {
		if i > 0 {
			b.WriteString("$" + strconv.Itoa(i))
		}
		b.WriteString(part)
	}
	return b.String()
}

// notNullColumn returns the column that err says must have a value, or "".
func notNullColumn(err error, table string) string {
	if _, rest, ok := strings.Cut(err.Error(), "NOT NULL constraint failed: "+table+"."); ok {
		col, _, _ := strings.Cut(rest, " ")
		return col
	}
	if _, rest, ok := strings.Cut(err.Error(), `null value in column "`); ok {
		col, rest, _ := strings.Cut(rest, `"`)
		if strings.HasPrefix(rest, fmt.Sprintf(" of relation %q", table)) {
			return col
		}
	}
	return ""
}
