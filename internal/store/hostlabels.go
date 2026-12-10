package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// HostLabels are the location and labels of an environment.
type HostLabels struct {
	EnvironmentID string
	Location      string
	Labels        []string
	UpdatedBy     string
	UpdatedAt     time.Time
}

// AllHostLabels returns the labels of every environment that has any, keyed
// by environment ID.
func (d *DB) AllHostLabels(ctx context.Context) (map[string]HostLabels, error) {
	rows, err := d.QueryContext(ctx, `SELECT environment_id, location, labels, updated_by, updated_at FROM environment_labels`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]HostLabels{}
	for rows.Next() {
		var (
			h       HostLabels
			raw     string
			updated int64
		)
		if err := rows.Scan(&h.EnvironmentID, &h.Location, &raw, &h.UpdatedBy, &updated); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(raw), &h.Labels)
		h.UpdatedAt = fromMicros(updated)
		out[h.EnvironmentID] = h
	}
	return out, rows.Err()
}

// GetHostLabels returns the labels of one environment (zero value if none).
func (d *DB) GetHostLabels(ctx context.Context, envID string) (HostLabels, error) {
	h := HostLabels{EnvironmentID: envID}
	var (
		raw     string
		updated int64
	)
	err := d.QueryRowContext(ctx, d.q(`SELECT location, labels, updated_by, updated_at FROM environment_labels WHERE environment_id = ?`),
		envID).Scan(&h.Location, &raw, &h.UpdatedBy, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return h, nil
	}
	if err != nil {
		return h, err
	}
	_ = json.Unmarshal([]byte(raw), &h.Labels)
	h.UpdatedAt = fromMicros(updated)
	return h, nil
}

// SetHostLabels stores location and labels of an environment. The labels
// must already be normalized.
func (d *DB) SetHostLabels(ctx context.Context, h HostLabels) error {
	if h.Labels == nil {
		h.Labels = []string{}
	}
	raw, err := json.Marshal(h.Labels)
	if err != nil {
		return err
	}
	_, err = d.ExecContext(ctx, d.q(`INSERT INTO environment_labels (environment_id, location, labels, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (environment_id) DO UPDATE SET location = excluded.location, labels = excluded.labels,
			updated_by = excluded.updated_by, updated_at = excluded.updated_at`),
		h.EnvironmentID, h.Location, string(raw), h.UpdatedBy, micros(h.UpdatedAt))
	return err
}
