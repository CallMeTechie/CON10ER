// Package store opens the database and applies schema migrations.
//
// SQLite (pure Go, no CGO) is the default; PostgreSQL is supported for larger
// installations. Each dialect has its own migration directory.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" driver
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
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
	// auditAnchored is set once the end of the old chain is
	// recorded (or there is none). convertMu admits one conversion.
	auditAnchored atomic.Bool
	convertMu     sync.Mutex

	// NamePolicyOf prepares the policy for hostnames of a tenant, outside of
	// a transaction. Set it before the first request; nil allows all.
	NamePolicyOf func(ctx context.Context, tenantID string) (NamePolicy, error)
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

// ErrSchemaTooNew is returned by Migrate when the database was already
// migrated by a newer CON10ER release. Downgrades are not supported: the
// database has to be restored from the backup taken before the upgrade.
var ErrSchemaTooNew = errors.New("database schema is newer than this release supports")

// migrationLockPollSeconds and migrationLockAttempts bound how long a server
// waits for another instance that migrates the same PostgreSQL database.
const (
	migrationLockPollSeconds = 1
	migrationLockAttempts    = 300
)

// migrationProvider returns the goose provider for the dialect of d. On
// PostgreSQL it holds an advisory lock while migrating, so several servers
// starting at the same time do not migrate concurrently. SQLite serialises
// writers on its own.
func (d *DB) migrationProvider() (*goose.Provider, error) {
	dialect, dir := goose.DialectSQLite3, "migrations/sqlite"
	var opts []goose.ProviderOption
	if d.Driver == config.DriverPostgres {
		dialect, dir = goose.DialectPostgres, "migrations/postgres"
		locker, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(migrationLockPollSeconds, migrationLockAttempts))
		if err != nil {
			return nil, err
		}
		opts = append(opts, goose.WithSessionLocker(locker))
	}
	fsys, err := fs.Sub(migrations, dir)
	if err != nil {
		return nil, err
	}
	p, err := goose.NewProvider(dialect, d.DB, fsys, opts...)
	if err != nil {
		return nil, fmt.Errorf("init migrations: %w", err)
	}
	return p, nil
}

// LatestSchemaVersion returns the newest migration this binary ships for
// the dialect of d.
func (d *DB) LatestSchemaVersion() (int64, error) {
	p, err := d.migrationProvider()
	if err != nil {
		return 0, err
	}
	return latestVersion(p), nil
}

func latestVersion(p *goose.Provider) int64 {
	var latest int64
	for _, s := range p.ListSources() {
		latest = max(latest, s.Version)
	}
	return latest
}

// Migrate applies all pending migrations in order and returns the resulting
// version. Every migration runs in its own transaction (goose's default),
// so an interrupted upgrade stops at the last complete step and continues
// on the next start. A database that is newer than this binary is refused
// with ErrSchemaTooNew instead of being used.
func (d *DB) Migrate(ctx context.Context, log *slog.Logger) (int64, error) {
	p, err := d.migrationProvider()
	if err != nil {
		return 0, err
	}
	latest := latestVersion(p)
	current, err := p.GetDBVersion(ctx)
	if err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	if current > latest {
		return 0, fmt.Errorf("%w: database is at version %d, this release knows up to %d; "+
			"start the newer release again or restore the backup taken before the upgrade", ErrSchemaTooNew, current, latest)
	}
	if current < latest {
		log.Info("migrating database", "from_version", current, "to_version", latest)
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
	// Deleted personal data must not stay readable in free pages.
	q.Add("_pragma", "secure_delete(1)")
	// Write transactions take the lock at BEGIN: a deferred transaction
	// that upgrades later fails at once (SQLITE_BUSY) while another writer
	// holds the lock, without waiting for busy_timeout.
	q.Add("_txlock", "immediate")
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	if !strings.HasPrefix(dsn, "file:") {
		dsn = "file:" + dsn
	}
	return dsn + sep + q.Encode()
}
