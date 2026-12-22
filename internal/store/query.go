package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"modernc.org/sqlite"

	"github.com/callmetechie/con10er/internal/config"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

// ErrConflict is returned when a unique constraint would be violated.
var ErrConflict = errors.New("already exists")

// querier is implemented by *sql.DB and *sql.Tx.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// q rewrites "?" placeholders to "$n" for PostgreSQL. Queries in this package
// never contain literal question marks.
func (d *DB) q(query string) string {
	if d.Driver != config.DriverPostgres {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 0
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		}
		b.WriteByte(query[i])
	}
	return b.String()
}

// isUniqueViolation reports whether err is a unique constraint error of either dialect.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "UNIQUE constraint failed") || strings.Contains(s, "SQLSTATE 23505")
}

// micros converts a time to the stored representation (Unix microseconds, UTC).
func micros(t time.Time) int64 { return t.UnixMicro() }

// fromMicros converts the stored representation back to a UTC time.
func fromMicros(v int64) time.Time { return time.UnixMicro(v).UTC() }

func nullMicros(t *time.Time) sql.NullInt64 {
	if t == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: micros(*t), Valid: true}
}

func fromNullMicros(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := fromMicros(v.Int64)
	return &t
}

// InTx runs fn in a write transaction. On SQLite it takes the write lock at
// BEGIN (BEGIN IMMEDIATE, see sqliteDSN) and holds it until fn returns, so fn
// must only run statements on tx: no network or Docker calls, no queries on
// d itself.
func (d *DB) InTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	return d.inTx(ctx, nil, fn)
}

// InReadTx runs fn in a read-only transaction: one consistent snapshot for
// several queries. On SQLite it starts with a deferred BEGIN and takes no
// write lock, so it neither waits for nor blocks writers.
func (d *DB) InReadTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	return d.inTx(ctx, &sql.TxOptions{ReadOnly: true}, fn)
}

func (d *DB) inTx(ctx context.Context, opts *sql.TxOptions, fn func(tx *sql.Tx) error) error {
	if tx := txOf(ctx); tx != nil {
		return fn(tx) // part of the running transaction
	}
	tx, err := d.BeginTx(ctx, opts)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// isBusy reports whether err is SQLite's SQLITE_BUSY or SQLITE_LOCKED: the
// write lock stayed taken for longer than busy_timeout.
func isBusy(err error) bool {
	var se *sqlite.Error
	if !errors.As(err, &se) {
		return false
	}
	switch se.Code() & 0xff { // primary result code
	case 5, 6: // SQLITE_BUSY, SQLITE_LOCKED
		return true
	}
	return false
}

// retryBusy runs fn again while it fails with SQLITE_BUSY, until ctx is done.
// For writes that must not get lost (audit events, the end of a terminal
// session): each attempt already waits busy_timeout for the lock.
func retryBusy(ctx context.Context, fn func() error) error {
	delay := 50 * time.Millisecond
	for {
		err := fn()
		if err == nil || !isBusy(err) {
			return err
		}
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return err
		case <-t.C:
		}
		delay = min(2*delay, time.Second)
	}
}
