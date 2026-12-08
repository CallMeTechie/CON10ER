// Package store opens the database and applies schema migrations.
//
// SQLite (pure Go, no CGO) is the default; PostgreSQL is supported for larger
// installations. Each dialect has its own migration directory.
package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" driver
	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"github.com/callmetechie/con10er/internal/config"
)

//go:embed migrations
var migrations embed.FS

// DB wraps the database handle together with its dialect.
type DB struct {
	*sql.DB
	Driver string

	// auditMu serialises appends to the audit hash chain within this process.
	auditMu sync.Mutex
}

// Open connects to the database. For SQLite the parent directory is created
// and the connection is configured for WAL mode and foreign keys.
func Open(ctx context.Context, driver, dsn string) (*DB, error) {
	var (
		db  *sql.DB
		err error
	)
	switch driver {
	case config.DriverSQLite:
		if dir := filepath.Dir(sqlitePath(dsn)); dir != "" {
			// dir comes from the operator's own configuration, not from a request.
			if err := os.MkdirAll(dir, 0o700); err != nil { //nolint:gosec // G703: trusted config path
				return nil, fmt.Errorf("create database directory: %w", err)
			}
		}
		db, err = sql.Open("sqlite", sqliteDSN(dsn))
		if err == nil {
			// One writer at a time; WAL lets readers proceed in parallel.
			db.SetMaxOpenConns(8)
		}
	case config.DriverPostgres:
		db, err = sql.Open("pgx", dsn)
		if err == nil {
			db.SetMaxOpenConns(20)
			db.SetConnMaxIdleTime(5 * time.Minute)
		}
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	return &DB{DB: db, Driver: driver}, nil
}

// Migrate applies all pending migrations and returns the resulting version.
func (d *DB) Migrate(ctx context.Context, log *slog.Logger) (int64, error) {
	dialect, dir := goose.DialectSQLite3, "migrations/sqlite"
	if d.Driver == config.DriverPostgres {
		dialect, dir = goose.DialectPostgres, "migrations/postgres"
	}
	fsys, err := fs.Sub(migrations, dir)
	if err != nil {
		return 0, err
	}
	p, err := goose.NewProvider(dialect, d.DB, fsys)
	if err != nil {
		return 0, fmt.Errorf("init migrations: %w", err)
	}
	results, err := p.Up(ctx)
	if err != nil {
		return 0, fmt.Errorf("apply migrations: %w", err)
	}
	for _, r := range results {
		log.Info("applied migration", "version", r.Source.Version, "file", r.Source.Path, "duration", r.Duration)
	}
	return p.GetDBVersion(ctx)
}

// sqlitePath extracts the file path from a SQLite DSN ("path" or "file:path?...").
func sqlitePath(dsn string) string {
	p := strings.TrimPrefix(dsn, "file:")
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	return p
}

// sqliteDSN adds the connection pragmas CON10ER relies on unless the DSN
// already sets pragmas itself.
func sqliteDSN(dsn string) string {
	if strings.Contains(dsn, "_pragma=") {
		return dsn
	}
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "synchronous(NORMAL)")
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	if !strings.HasPrefix(dsn, "file:") {
		dsn = "file:" + dsn
	}
	return dsn + sep + q.Encode()
}
