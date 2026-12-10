package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// TLSEvent is an entry in the history of the server certificate.
type TLSEvent struct {
	ID      string
	At      time.Time
	Kind    string
	Message string
}

// TLS event kinds.
const (
	TLSEventConfigured = "configured"
	TLSEventIssued     = "issued"
	TLSEventRenewed    = "renewed"
	TLSEventFailed     = "failed"
	TLSEventUploaded   = "uploaded"
)

// AddTLSEvent records an event and keeps the newest 200.
func (d *DB) AddTLSEvent(ctx context.Context, e TLSEvent) error {
	if e.ID == "" {
		e.ID = uuid.NewString()
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO tls_events (id, at, kind, message) VALUES (?, ?, ?, ?)`),
			e.ID, micros(e.At), e.Kind, e.Message); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`DELETE FROM tls_events WHERE id NOT IN
			(SELECT id FROM (SELECT id FROM tls_events ORDER BY at DESC LIMIT 200) AS keep)`))
		return err
	})
}

// ListTLSEvents returns the newest events first.
func (d *DB) ListTLSEvents(ctx context.Context, limit int) ([]TLSEvent, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := d.QueryContext(ctx, d.q(`SELECT id, at, kind, message FROM tls_events ORDER BY at DESC LIMIT ?`), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []TLSEvent
	for rows.Next() {
		var (
			e  TLSEvent
			at int64
		)
		if err := rows.Scan(&e.ID, &at, &e.Kind, &e.Message); err != nil {
			return nil, err
		}
		e.At = fromMicros(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

// GetACMECache returns a cache entry or ErrNotFound.
func (d *DB) GetACMECache(ctx context.Context, key string) (string, error) {
	var v string
	err := d.QueryRowContext(ctx, d.q(`SELECT data FROM tls_acme_cache WHERE key = ?`), key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return v, err
}

// PutACMECache stores a cache entry.
func (d *DB) PutACMECache(ctx context.Context, key, data string) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO tls_acme_cache (key, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET data = excluded.data, updated_at = excluded.updated_at`),
		key, data, micros(time.Now()))
	return err
}

// DeleteACMECache removes a cache entry.
func (d *DB) DeleteACMECache(ctx context.Context, key string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM tls_acme_cache WHERE key = ?`), key)
	return err
}
