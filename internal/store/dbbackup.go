package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/callmetechie/con10er/internal/config"
)

// Backup of CON10ER's own database (M12). SQLite is copied online with
// VACUUM INTO, which writes a consistent, compacted copy while the server
// keeps running; PostgreSQL is dumped with pg_dump by the caller.

// EngineVersion returns the version of the database engine, e.g. "3.46.0"
// for SQLite or "17.2" for PostgreSQL.
func (d *DB) EngineVersion(ctx context.Context) (string, error) {
	var v string
	q := `SELECT sqlite_version()`
	if d.Driver == config.DriverPostgres {
		q = `SHOW server_version`
	}
	err := d.QueryRowContext(ctx, q).Scan(&v)
	return v, err
}

// PostgresMajorVersion returns the major version of the PostgreSQL server.
func (d *DB) PostgresMajorVersion(ctx context.Context) (int, error) {
	if d.Driver != config.DriverPostgres {
		return 0, errors.New("not a PostgreSQL database")
	}
	var num int
	if err := d.QueryRowContext(ctx, `SELECT current_setting('server_version_num')::int`).Scan(&num); err != nil {
		return 0, err
	}
	return num / 10000, nil
}

// SchemaVersion returns the migration version the database is at.
func (d *DB) SchemaVersion(ctx context.Context) (int64, error) {
	p, err := d.migrationProvider()
	if err != nil {
		return 0, err
	}
	return p.GetDBVersion(ctx)
}

// BackupSQLite writes a consistent copy of the SQLite database to path,
// which must not exist yet. The server keeps running meanwhile.
func (d *DB) BackupSQLite(ctx context.Context, path string) error {
	if d.Driver != config.DriverSQLite {
		return errors.New("not a SQLite database")
	}
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s exists already", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if _, err := d.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("vacuum into: %w", err)
	}
	return os.Chmod(path, 0o600)
}

// SQLiteFile returns the absolute path of a SQLite database DSN.
func SQLiteFile(dsn string) (string, error) {
	return filepath.Abs(sqlitePath(dsn))
}
