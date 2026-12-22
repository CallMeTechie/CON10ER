package store

import (
	"context"
	"time"
)

// CloudUse is what a customer takes on the disk of one cloud host.
type CloudUse struct {
	SlotEnvID, TenantID string
	DiskMB              int64
	MeasuredAt          time.Time
}

// SetCloudUse stores the measurement of a slot.
func (d *DB) SetCloudUse(ctx context.Context, slotEnvID string, mb int64, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO cloud_usage (slot_env_id, disk_mb, measured_at)
		SELECT env_id, ?, ? FROM cloud_slots WHERE env_id = ?
		ON CONFLICT (slot_env_id) DO UPDATE SET disk_mb = excluded.disk_mb, measured_at = excluded.measured_at`), mb, micros(at), slotEnvID)
	return err
}

// ListCloudUse returns the measurements of a tenant ("" = of all).
func (d *DB) ListCloudUse(ctx context.Context, tenantID string) ([]CloudUse, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT u.slot_env_id, s.tenant_id, u.disk_mb, u.measured_at FROM cloud_usage u
		JOIN cloud_slots s ON s.env_id = u.slot_env_id WHERE ? = '' OR s.tenant_id = ? ORDER BY u.slot_env_id`), tenantID, tenantID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CloudUse
	for rows.Next() {
		var u CloudUse
		var at int64
		if err := rows.Scan(&u.SlotEnvID, &u.TenantID, &u.DiskMB, &at); err != nil {
			return nil, err
		}
		u.MeasuredAt = fromMicros(at)
		out = append(out, u)
	}
	return out, rows.Err()
}

// CloudImage is an image that a customer pulled in a slot.
type CloudImage struct {
	SlotEnvID, Ref, ImageID string
	PulledAt                time.Time
}

// ListCloudImages returns what the customers of a host pulled there.
func (d *DB) ListCloudImages(ctx context.Context, hostEnvID string) ([]CloudImage, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT i.slot_env_id, i.ref, i.image_id, i.pulled_at FROM cloud_images i
		JOIN cloud_slots s ON s.env_id = i.slot_env_id WHERE s.host_env_id = ? ORDER BY i.slot_env_id, i.ref, i.image_id`), hostEnvID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CloudImage
	for rows.Next() {
		var i CloudImage
		var at int64
		if err := rows.Scan(&i.SlotEnvID, &i.Ref, &i.ImageID, &at); err != nil {
			return nil, err
		}
		i.PulledAt = fromMicros(at)
		out = append(out, i)
	}
	return out, rows.Err()
}

// DropCloudImage forgets an image of a slot, unless it was pulled again.
func (d *DB) DropCloudImage(ctx context.Context, i CloudImage) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM cloud_images WHERE slot_env_id = ? AND ref = ? AND image_id = ? AND pulled_at = ?`),
		i.SlotEnvID, i.Ref, i.ImageID, micros(i.PulledAt))
	return err
}

// UnusedHostImages are the images on a host that customers brought and that
// none of them has any more.
func (d *DB) UnusedHostImages(ctx context.Context, hostEnvID string) ([]string, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT image_id FROM cloud_host_images h WHERE host_env_id = ? AND NOT EXISTS (
		SELECT 1 FROM cloud_images i JOIN cloud_slots s ON s.env_id = i.slot_env_id
		WHERE s.host_env_id = h.host_env_id AND i.image_id = h.image_id) ORDER BY image_id`), hostEnvID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DropHostImage forgets an image that is gone from a host.
func (d *DB) DropHostImage(ctx context.Context, hostEnvID, imageID string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM cloud_host_images WHERE host_env_id = ? AND image_id = ?`), hostEnvID, imageID)
	return err
}
