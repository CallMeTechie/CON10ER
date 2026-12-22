package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// NotificationChannel is a configured notification target. Config holds
// the public configuration (JSON), Secrets the encrypted JSON object of the
// secret fields and SecretFields their names.
type NotificationChannel struct {
	ID             string
	Name           string
	Kind           string
	Config         string
	Secrets        []byte
	SecretFields   []string
	Enabled        bool
	LastDeliveryAt *time.Time
	LastError      string
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedBy      string
	UpdatedAt      time.Time
}

const channelColumns = `id, name, kind, config, secrets, secret_fields, enabled, last_delivery_at, last_error, created_by, created_at,
	updated_by, updated_at`

func scanChannel(row interface{ Scan(...any) error }) (NotificationChannel, error) {
	var (
		c                NotificationChannel
		fields           string
		last             sql.NullInt64
		created, updated int64
	)
	err := row.Scan(&c.ID, &c.Name, &c.Kind, &c.Config, &c.Secrets, &fields, &c.Enabled, &last, &c.LastError, &c.CreatedBy, &created,
		&c.UpdatedBy, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	_ = json.Unmarshal([]byte(fields), &c.SecretFields)
	c.LastDeliveryAt, c.CreatedAt, c.UpdatedAt = fromNullMicros(last), fromMicros(created), fromMicros(updated)
	return c, nil
}

func jsonList[T any](v []T) string {
	if v == nil {
		return "[]"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// CreateNotificationChannel inserts a channel.
func (d *DB) CreateNotificationChannel(ctx context.Context, c NotificationChannel) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO notification_channels (`+channelColumns+`, tenant_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		c.ID, c.Name, c.Kind, c.Config, c.Secrets, jsonList(c.SecretFields), c.Enabled, nullMicros(c.LastDeliveryAt), c.LastError,
		c.CreatedBy, micros(c.CreatedAt), c.UpdatedBy, micros(c.UpdatedAt), tenantOf(ctx))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// GetNotificationChannel returns one channel.
func (d *DB) GetNotificationChannel(ctx context.Context, id string) (NotificationChannel, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanChannel(d.QueryRowContext(ctx, d.q(`SELECT `+channelColumns+` FROM notification_channels WHERE id = ?`+cond), append([]any{id}, args...)...))
}

// ListNotificationChannels returns all channels ordered by name.
func (d *DB) ListNotificationChannels(ctx context.Context) ([]NotificationChannel, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+channelColumns+` FROM notification_channels WHERE 1 = 1`+cond+` ORDER BY name`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []NotificationChannel
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpdateNotificationChannel replaces name, config, secrets and enabled.
func (d *DB) UpdateNotificationChannel(ctx context.Context, c NotificationChannel) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE notification_channels SET name = ?, config = ?, secrets = ?, secret_fields = ?, enabled = ?,
		updated_by = ?, updated_at = ? WHERE id = ?`), c.Name, c.Config, c.Secrets, jsonList(c.SecretFields), c.Enabled, c.UpdatedBy,
		micros(c.UpdatedAt), c.ID)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// RecordNotificationDelivery stores the outcome of the last delivery.
func (d *DB) RecordNotificationDelivery(ctx context.Context, id string, at time.Time, errMsg string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE notification_channels SET last_delivery_at = ?, last_error = ? WHERE id = ?`),
		micros(at), errMsg, id)
	return err
}

// DeleteNotificationChannel removes a channel and its rules.
func (d *DB) DeleteNotificationChannel(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM notification_channels WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// NotificationRule routes events to a channel: event patterns ×
// environments × minimum severity. Empty lists match everything.
type NotificationRule struct {
	ID           string
	ChannelID    string
	Events       []string
	Environments []string
	MinSeverity  string
	Enabled      bool
	CreatedBy    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

const ruleColumns = `id, channel_id, events, environments, min_severity, enabled, created_by, created_at, updated_at`

func scanRule(row interface{ Scan(...any) error }) (NotificationRule, error) {
	var (
		r                NotificationRule
		events, envs     string
		created, updated int64
	)
	err := row.Scan(&r.ID, &r.ChannelID, &events, &envs, &r.MinSeverity, &r.Enabled, &r.CreatedBy, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	_ = json.Unmarshal([]byte(events), &r.Events)
	_ = json.Unmarshal([]byte(envs), &r.Environments)
	r.CreatedAt, r.UpdatedAt = fromMicros(created), fromMicros(updated)
	return r, nil
}

// CreateNotificationRule inserts a rule.
func (d *DB) CreateNotificationRule(ctx context.Context, r NotificationRule) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO notification_rules (`+ruleColumns+`, tenant_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?,
		COALESCE((SELECT tenant_id FROM notification_channels WHERE id = ?), ?))`),
		r.ID, r.ChannelID, jsonList(r.Events), jsonList(r.Environments), r.MinSeverity, r.Enabled, r.CreatedBy, micros(r.CreatedAt),
		micros(r.UpdatedAt), r.ChannelID, tenantOf(ctx))
	return err
}

// GetNotificationRule returns one rule.
func (d *DB) GetNotificationRule(ctx context.Context, id string) (NotificationRule, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanRule(d.QueryRowContext(ctx, d.q(`SELECT `+ruleColumns+` FROM notification_rules WHERE id = ?`+cond), append([]any{id}, args...)...))
}

// ListNotificationRules returns the rules of a channel ("" = all), oldest first.
func (d *DB) ListNotificationRules(ctx context.Context, channelID string) ([]NotificationRule, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	q := `SELECT ` + ruleColumns + ` FROM notification_rules WHERE 1 = 1` + cond
	if channelID != "" {
		q, args = q+` AND channel_id = ?`, append(args, channelID)
	}
	q += ` ORDER BY created_at, id`
	rows, err := d.QueryContext(ctx, d.q(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []NotificationRule
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateNotificationRule replaces the editable fields of a rule.
func (d *DB) UpdateNotificationRule(ctx context.Context, r NotificationRule) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE notification_rules SET channel_id = ?, events = ?, environments = ?, min_severity = ?,
		enabled = ?, updated_at = ? WHERE id = ?`), r.ChannelID, jsonList(r.Events), jsonList(r.Environments), r.MinSeverity, r.Enabled,
		micros(r.UpdatedAt), r.ID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteNotificationRule removes a rule.
func (d *DB) DeleteNotificationRule(ctx context.Context, id string) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM notification_rules WHERE id = ?`+cond), append([]any{id}, args...)...)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// ImageUpdateCheck is the latest registry check of an image reference.
type ImageUpdateCheck struct {
	EnvironmentID  string
	ImageRef       string
	ImageID        string
	LocalDigests   []string
	RemoteDigest   string
	Status         string // up-to-date, update-available, pinned, unknown, error
	Error          string
	CheckedAt      time.Time
	NotifiedDigest string // remote digest an update notification was sent for
}

// PutImageUpdateCheck inserts or replaces the check of an image.
func (d *DB) PutImageUpdateCheck(ctx context.Context, c ImageUpdateCheck) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO image_update_checks (environment_id, image_ref, image_id, local_digests, remote_digest,
		status, error, checked_at, notified_digest) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (environment_id, image_ref) DO UPDATE SET image_id = excluded.image_id, local_digests = excluded.local_digests,
		remote_digest = excluded.remote_digest, status = excluded.status, error = excluded.error, checked_at = excluded.checked_at,
		notified_digest = excluded.notified_digest`),
		c.EnvironmentID, c.ImageRef, c.ImageID, jsonList(c.LocalDigests), c.RemoteDigest, c.Status, c.Error, micros(c.CheckedAt),
		c.NotifiedDigest)
	return err
}

// ListImageUpdateChecks returns the checks of an environment ordered by image.
func (d *DB) ListImageUpdateChecks(ctx context.Context, envID string) ([]ImageUpdateCheck, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT environment_id, image_ref, image_id, local_digests, remote_digest, status, error,
		checked_at, notified_digest FROM image_update_checks WHERE environment_id = ? ORDER BY image_ref`), envID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ImageUpdateCheck
	for rows.Next() {
		var (
			c       ImageUpdateCheck
			digests string
			checked int64
		)
		if err := rows.Scan(&c.EnvironmentID, &c.ImageRef, &c.ImageID, &digests, &c.RemoteDigest, &c.Status, &c.Error, &checked,
			&c.NotifiedDigest); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(digests), &c.LocalDigests)
		c.CheckedAt = fromMicros(checked)
		out = append(out, c)
	}
	return out, rows.Err()
}
