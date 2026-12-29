package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// CON10ER Cloud by stacks (0.12.0): environments of the operator carry the
// stacks of cloud tenants. Every tenant has at most one slot per cloud host,
// a hidden environment of kind "cloud".

// EnvironmentCloud is the place of a cloud tenant on a host of the operator.
// It is reached through the filter in front of that host and never shows
// anything about it.
const EnvironmentCloud = "cloud"

// CloudSlotName is the name of every slot, for customers and in every list.
const CloudSlotName = "CON10ER Cloud"

// Isolation of the customers of a cloud host.
const (
	CloudIsolationUserns = "userns"
	CloudIsolationRunsc  = "runsc"
)

// ErrCloudFull means that no cloud host has a free place.
var ErrCloudFull = errors.New("no free place on a cloud host")

// StackLimitError means that a cloud tenant used up the stacks of its plan.
type StackLimitError struct {
	Tenant CloudTenant
	Used   int
}

func (e *StackLimitError) Error() string { return "stack limit of the plan reached" }

// CloudPrefix starts the name of everything a tenant has on a cloud host.
func CloudPrefix(tenantID string) string {
	sum := sha256.Sum256([]byte("con10er-cloud/" + tenantID))
	return "c" + strings.ToLower(base32.StdEncoding.EncodeToString(sum[:]))[:10] + "-"
}

// CloudHost is an environment of the operator that carries CON10ER Cloud.
type CloudHost struct {
	EnvID     string
	Name      string
	MaxStacks int
	Drain     bool
	Isolation string
	CreatedAt time.Time
	CreatedBy string
	// Stacks and Tenants are what is on it now.
	Stacks  int
	Tenants int
}

// ListCloudHosts returns the cloud hosts with their load, by name.
func (d *DB) ListCloudHosts(ctx context.Context) ([]CloudHost, error) {
	rows, err := d.QueryContext(ctx, `SELECT h.env_id, e.name, h.max_stacks, h.drain, h.isolation, h.created_at, h.created_by,
		(SELECT COUNT(*) FROM stacks s JOIN cloud_slots c ON c.env_id = s.environment_id WHERE c.host_env_id = h.env_id),
		(SELECT COUNT(DISTINCT c.tenant_id) FROM stacks s JOIN cloud_slots c ON c.env_id = s.environment_id WHERE c.host_env_id = h.env_id)
		FROM cloud_hosts h JOIN environments e ON e.id = h.env_id ORDER BY e.name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CloudHost
	for rows.Next() {
		var (
			c  CloudHost
			at int64
		)
		if err := rows.Scan(&c.EnvID, &c.Name, &c.MaxStacks, &c.Drain, &c.Isolation, &at, &c.CreatedBy, &c.Stacks, &c.Tenants); err != nil {
			return nil, err
		}
		c.CreatedAt = fromMicros(at)
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetCloudHost returns one cloud host.
func (d *DB) GetCloudHost(ctx context.Context, envID string) (CloudHost, error) {
	list, err := d.ListCloudHosts(ctx)
	if err != nil {
		return CloudHost{}, err
	}
	for _, c := range list {
		if c.EnvID == envID {
			return c, nil
		}
	}
	return CloudHost{}, ErrNotFound
}

// IsCloudHost reports whether an environment carries CON10ER Cloud.
func (d *DB) IsCloudHost(ctx context.Context, envID string) (bool, error) {
	var n int
	err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM cloud_hosts WHERE env_id = ?`), envID).Scan(&n)
	return n > 0, err
}

// AddCloudHost marks an environment. ErrConflict when it is one already.
func (d *DB) AddCloudHost(ctx context.Context, c CloudHost) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO cloud_hosts (env_id, max_stacks, drain, isolation, created_at, created_by) VALUES (?, ?, ?, ?, ?, ?)`),
		c.EnvID, c.MaxStacks, c.Drain, c.Isolation, micros(c.CreatedAt), c.CreatedBy)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateCloudHost writes the places and the drain switch.
func (d *DB) UpdateCloudHost(ctx context.Context, envID string, maxStacks int, drain bool) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE cloud_hosts SET max_stacks = ?, drain = ? WHERE env_id = ?`), maxStacks, drain, envID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// ErrCloudHostInUse means that customers still have something on a cloud host.
var ErrCloudHostInUse = errors.New("cloud host is in use")

// RemoveCloudHost ends the use of an environment as a cloud host together
// with its empty slots (their IDs are returned). It is refused while a stack,
// a move or an unfinished removal is on it. With gone, for a host that does
// not answer, removals stay and are done should it come back.
func (d *DB) RemoveCloudHost(ctx context.Context, envID string, gone bool) (slots []string, err error) {
	err = d.InTx(ctx, func(tx *sql.Tx) error {
		// The row is locked: a stack being placed waits or is seen.
		res, err := tx.ExecContext(ctx, d.q(`UPDATE cloud_hosts SET drain = drain WHERE env_id = ?`), envID)
		if err != nil {
			return err
		}
		if err := mustAffect(res); err != nil {
			return err
		}
		var n, away int
		if gone {
			away = 1
		}
		if err := tx.QueryRowContext(ctx, d.q(`SELECT (SELECT COUNT(*) FROM stacks s JOIN cloud_slots c ON c.env_id = s.environment_id WHERE c.host_env_id = ?)
			+ (SELECT COUNT(*) FROM cloud_cleanups WHERE host_env_id = ? AND ? = 0)
			+ (SELECT COUNT(*) FROM cloud_move_items WHERE phase IN ('prepare', 'stop', 'start', 'undo')
				AND (target_host_id = ? OR source_env_id IN (SELECT env_id FROM cloud_slots WHERE host_env_id = ?)))`),
			envID, envID, away, envID, envID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrCloudHostInUse
		}
		rows, err := tx.QueryContext(ctx, d.q(`SELECT env_id FROM cloud_slots WHERE host_env_id = ?`), envID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return err
			}
			slots = append(slots, id)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, id := range slots {
			for _, q := range []string{`DELETE FROM group_mappings WHERE environment_id = ?`, `DELETE FROM role_bindings WHERE environment_id = ?`,
				`DELETE FROM environments WHERE id = ?`} {
				if _, err := tx.ExecContext(ctx, d.q(q), id); err != nil {
					return err
				}
			}
		}
		_, err = tx.ExecContext(ctx, d.q(`DELETE FROM cloud_hosts WHERE env_id = ?`), envID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return slots, nil
}

// CloudSlot is the place of a tenant on a cloud host.
type CloudSlot struct {
	EnvID     string
	HostEnvID string
	TenantID  string
	Prefix    string
}

const slotColumns = `env_id, host_env_id, tenant_id, prefix`

func scanSlot(row interface{ Scan(...any) error }) (CloudSlot, error) {
	var s CloudSlot
	err := row.Scan(&s.EnvID, &s.HostEnvID, &s.TenantID, &s.Prefix)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	return s, err
}

// ListCloudSlots returns every slot (tenantID "" = of all tenants).
func (d *DB) ListCloudSlots(ctx context.Context, tenantID string) ([]CloudSlot, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+slotColumns+` FROM cloud_slots WHERE ? = '' OR tenant_id = ? ORDER BY created_at, env_id`),
		tenantID, tenantID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CloudSlot
	for rows.Next() {
		s, err := scanSlot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetCloudSlot returns the slot of an environment.
func (d *DB) GetCloudSlot(ctx context.Context, envID string) (CloudSlot, error) {
	return scanSlot(d.QueryRowContext(ctx, d.q(`SELECT `+slotColumns+` FROM cloud_slots WHERE env_id = ?`), envID))
}

// PlaceCloudStack picks the cloud host for n new stacks of a tenant among
// online (environment IDs of the hosts that answer): the one with the
// smallest share of used places that has room and takes new stacks. The slot
// of the tenant on it is created when it is missing. ErrCloudFull without a
// host. The place itself is taken by CreateStack, which checks again.
func (d *DB) PlaceCloudStack(ctx context.Context, tenantID string, online []string, n int, now time.Time) (CloudSlot, error) {
	var out CloudSlot
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		// One placement at a time; PostgreSQL keeps the rows locked.
		if _, err := tx.ExecContext(ctx, `UPDATE cloud_hosts SET drain = drain`); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, d.q(`SELECT h.env_id, h.max_stacks, `+cloudUsed+` FROM cloud_hosts h WHERE h.drain = ? ORDER BY h.env_id`), false)
		if err != nil {
			return err
		}
		best, share := "", 0.0
		for rows.Next() {
			var (
				id         string
				limit, use int
			)
			if err := rows.Scan(&id, &limit, &use); err != nil {
				_ = rows.Close()
				return err
			}
			if !contains(online, id) || use+n > limit {
				continue
			}
			if s := float64(use) / float64(limit); best == "" || s < share {
				best, share = id, s
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if best == "" {
			return ErrCloudFull
		}
		out, err = scanSlot(tx.QueryRowContext(ctx, d.q(`SELECT `+slotColumns+` FROM cloud_slots WHERE tenant_id = ? AND host_env_id = ?`), tenantID, best))
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		out = CloudSlot{EnvID: uuid.NewString(), HostEnvID: best, TenantID: tenantID, Prefix: CloudPrefix(tenantID)}
		// Names of environments are unique; the stored one is never shown
		// (scanEnvironment) and says nothing about the host.
		if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO environments (id, name, kind, docker_host, created_at, runtime, connection, tenant_id, assigned_at)
			VALUES (?, ?, ?, '', ?, 'docker', 'cloud', ?, ?)`), out.EnvID, CloudSlotName+" "+out.EnvID, EnvironmentCloud, micros(now), tenantID,
			micros(now)); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, d.q(`INSERT INTO cloud_slots (env_id, host_env_id, tenant_id, prefix, created_at) VALUES (?, ?, ?, ?, ?)`),
			out.EnvID, out.HostEnvID, out.TenantID, out.Prefix, micros(now))
		return err
	})
	return out, err
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// CheckStackRoom locks what limits the stacks of an environment and refuses
// extra more: the plan of its cloud tenant (StackLimitError) and the places
// of the cloud host (ErrCloudFull). Every way to a new stack goes through it
// in the transaction that writes the row; extra 0 checks what is there.
func (d *DB) CheckStackRoom(ctx context.Context, tx *sql.Tx, envID string, extra int) error {
	var tenant string
	err := tx.QueryRowContext(ctx, d.q(`SELECT tenant_id FROM environments WHERE id = ?`), envID).Scan(&tenant)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // the foreign key refuses the row
	}
	if err != nil {
		return err
	}
	if err := d.CheckTenantStacks(ctx, tx, tenant, extra); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, d.q(`UPDATE cloud_hosts SET drain = drain WHERE env_id = (SELECT host_env_id FROM cloud_slots WHERE env_id = ?)`), envID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	var limit, used int
	if err := tx.QueryRowContext(ctx, d.q(`SELECT h.max_stacks, `+cloudUsed+` FROM cloud_hosts h WHERE h.env_id = (SELECT host_env_id FROM cloud_slots WHERE env_id = ?)`), envID).
		Scan(&limit, &used); err != nil {
		return err
	}
	if used+extra > limit {
		return ErrCloudFull
	}
	return nil
}

// CheckTenantStacks locks the plan of a cloud tenant and refuses extra more
// stacks above it. Other tenants pass.
func (d *DB) CheckTenantStacks(ctx context.Context, tx *sql.Tx, tenantID string, extra int) error {
	if tenantID == "" || tenantID == DefaultTenantID {
		return nil
	}
	res, err := tx.ExecContext(ctx, d.q(`UPDATE cloud_tenants SET limit_stacks = limit_stacks WHERE tenant_id = ? AND state <> ?`), tenantID, CloudDeleted)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	c, err := scanCloud(tx.QueryRowContext(ctx, d.q(`SELECT `+cloudColumns+` FROM cloud_tenants WHERE tenant_id = ?`), tenantID))
	if err != nil || c.LimitStacks < 0 {
		return err
	}
	var used int
	if err := tx.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM stacks WHERE tenant_id = ?`), tenantID).Scan(&used); err != nil {
		return err
	}
	if used+extra > c.LimitStacks {
		return &StackLimitError{Tenant: c, Used: used}
	}
	return nil
}

// CloudImageAllowed reports whether a slot pulled an image, by reference or ID.
func (d *DB) CloudImageAllowed(ctx context.Context, slotEnvID, ref string) (bool, error) {
	var n int
	err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM cloud_images WHERE slot_env_id = ? AND (ref = ? OR image_id = ?)`), slotEnvID, ref, ref).Scan(&n)
	return n > 0, err
}

// AddCloudImage records an image a slot pulled. Earlier images of the same
// name stay: containers may still use them.
func (d *DB) AddCloudImage(ctx context.Context, slotEnvID, ref, imageID string, at time.Time) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO cloud_host_images (host_env_id, image_id)
			SELECT host_env_id, ? FROM cloud_slots WHERE env_id = ? ON CONFLICT (host_env_id, image_id) DO NOTHING`), imageID, slotEnvID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO cloud_images (slot_env_id, ref, image_id, pulled_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (slot_env_id, ref, image_id) DO UPDATE SET pulled_at = excluded.pulled_at`), slotEnvID, ref, imageID, micros(at))
		return err
	})
}

// CloudCleanup is something that still has to be removed.
type CloudCleanup struct {
	ID           string
	Kind         string
	HostEnvID    string
	RepositoryID string
	TenantID     string
	// Label is the name of the customer or stack, for the operator.
	Label     string
	Prefix    string
	Project   string
	CreatedAt time.Time
	Attempts  int
	LastTryAt *time.Time
	LastError string
	// Detail is a CloudCleanupDetail (JSON), "" for removals of a project.
	Detail string
}

// Kinds of CloudCleanup.
const (
	CloudCleanupObjects = "objects"
	// CloudCleanupKeep leaves the volumes: the customer wanted to keep them.
	CloudCleanupKeep = "containers"
	// CloudCleanupOrphan leaves all volumes, also those without a name.
	CloudCleanupOrphan  = "orphan"
	CloudCleanupBackups = "backups"
	// CloudCleanupMoved takes what a move left on one side: exactly what its
	// detail names, also the volumes.
	CloudCleanupMoved = "moved"
	// CloudCleanupLost is for a host that was given up and may come back: the
	// containers go, the volumes may be newer than the backup. Then it becomes
	// CloudCleanupLeft, which waits for the operator.
	CloudCleanupLost = "lost"
	CloudCleanupLeft = "left"
)

const cleanupColumns = `id, kind, host_env_id, repository_id, tenant_id, label, prefix, project, created_at, attempts, last_try_at, last_error, detail`

func insertCleanup(ctx context.Context, d *DB, x interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, c CloudCleanup,
) error {
	_, err := x.ExecContext(ctx, d.q(`INSERT INTO cloud_cleanups (`+cleanupColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, NULL, '', ?)`),
		c.ID, c.Kind, c.HostEnvID, c.RepositoryID, c.TenantID, c.Label, c.Prefix, c.Project, micros(c.CreatedAt), c.Detail)
	return err
}

// AddCloudCleanup records something to remove.
func (d *DB) AddCloudCleanup(ctx context.Context, c CloudCleanup) error {
	return insertCleanup(ctx, d, d, c)
}

// planTenantCleanups records, in the transaction that deletes a tenant, what
// it leaves behind on cloud hosts and in backup targets.
func (d *DB) planTenantCleanups(ctx context.Context, tx *sql.Tx, tenantID string, at time.Time) error {
	collect := func(q string) ([]string, error) {
		args := make([]any, strings.Count(q, "?"))
		for i := range args {
			args[i] = tenantID
		}
		rows, err := tx.QueryContext(ctx, d.q(q), args...)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				return nil, err
			}
			out = append(out, s)
		}
		return out, rows.Err()
	}
	name := DeletedCloudName(tenantID)
	// Also hosts the stacks left, and those a move is under way to.
	hosts, err := collect(`SELECT host_env_id FROM cloud_slots WHERE tenant_id = ?
		UNION SELECT host_env_id FROM cloud_cleanups WHERE tenant_id = ? AND host_env_id <> ''
		UNION SELECT target_host_id FROM cloud_move_items WHERE tenant_id = ? AND target_host_id <> '' AND phase IN ('prepare', 'stop', 'start', 'undo')`)
	if err != nil {
		return err
	}
	// Everything goes: single removals are part of it.
	if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM cloud_cleanups WHERE tenant_id = ? AND host_env_id <> ''`), tenantID); err != nil {
		return err
	}
	for _, id := range hosts {
		if err := insertCleanup(ctx, d, tx, CloudCleanup{ID: uuid.NewString(), Kind: CloudCleanupObjects, HostEnvID: id, TenantID: tenantID,
			Label: name, Prefix: CloudPrefix(tenantID), CreatedAt: at}); err != nil {
			return err
		}
	}
	repos, err := collect(`SELECT repository_id FROM cloud_repos WHERE tenant_id = ?`)
	if err != nil {
		return err
	}
	for _, id := range repos {
		if err := insertCleanup(ctx, d, tx, CloudCleanup{ID: uuid.NewString(), Kind: CloudCleanupBackups, RepositoryID: id, TenantID: tenantID,
			Label: name, CreatedAt: at}); err != nil {
			return err
		}
	}
	return nil
}

// ListCloudCleanups returns what is still to be removed, the oldest first.
func (d *DB) ListCloudCleanups(ctx context.Context) ([]CloudCleanup, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+cleanupColumns+` FROM cloud_cleanups ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CloudCleanup
	for rows.Next() {
		var (
			c   CloudCleanup
			at  int64
			try sql.NullInt64
		)
		if err := rows.Scan(&c.ID, &c.Kind, &c.HostEnvID, &c.RepositoryID, &c.TenantID, &c.Label, &c.Prefix, &c.Project, &at, &c.Attempts, &try,
			&c.LastError, &c.Detail); err != nil {
			return nil, err
		}
		c.CreatedAt, c.LastTryAt = fromMicros(at), fromNullMicros(try)
		out = append(out, c)
	}
	return out, rows.Err()
}

// FailCloudCleanup records an attempt that did not work.
func (d *DB) FailCloudCleanup(ctx context.Context, id, msg string, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE cloud_cleanups SET attempts = attempts + 1, last_try_at = ?, last_error = ? WHERE id = ?`), micros(at), msg, id)
	return err
}

// DeleteCloudCleanup removes a finished one.
func (d *DB) DeleteCloudCleanup(ctx context.Context, id string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM cloud_cleanups WHERE id = ?`), id)
	return err
}

// CloudBackup is a daily backup of a stack in CON10ER Cloud.
type CloudBackup struct {
	ID           string
	StackID      string
	TenantID     string
	RepositoryID string
	SnapshotID   string
	// Volumes are the names of the volumes in it, without the prefix.
	Volumes   []string
	Status    string
	Message   string
	CreatedAt time.Time
}

// States of CloudBackup.
const (
	CloudBackupOK     = "ok"
	CloudBackupFailed = "failed"
)

const cloudBackupColumns = `id, stack_id, tenant_id, repository_id, snapshot_id, volumes, status, message, created_at`

// AddCloudBackup records a backup.
func (d *DB) AddCloudBackup(ctx context.Context, b CloudBackup) error {
	if b.Volumes == nil {
		b.Volumes = []string{}
	}
	raw, err := json.Marshal(b.Volumes)
	if err != nil {
		return err
	}
	_, err = d.ExecContext(ctx, d.q(`INSERT INTO cloud_backups (`+cloudBackupColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		b.ID, b.StackID, b.TenantID, b.RepositoryID, b.SnapshotID, string(raw), b.Status, b.Message, micros(b.CreatedAt))
	return err
}

func (d *DB) cloudBackups(ctx context.Context, where string, args ...any) ([]CloudBackup, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+cloudBackupColumns+` FROM cloud_backups WHERE `+where+` ORDER BY created_at DESC, id`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CloudBackup
	for rows.Next() {
		var (
			b   CloudBackup
			raw string
			at  int64
		)
		if err := rows.Scan(&b.ID, &b.StackID, &b.TenantID, &b.RepositoryID, &b.SnapshotID, &raw, &b.Status, &b.Message, &at); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &b.Volumes); err != nil {
			return nil, err
		}
		b.CreatedAt = fromMicros(at)
		out = append(out, b)
	}
	return out, rows.Err()
}

// ListCloudBackups returns the backups of a stack, the newest first.
func (d *DB) ListCloudBackups(ctx context.Context, stackID string) ([]CloudBackup, error) {
	return d.cloudBackups(ctx, `stack_id = ?`, stackID)
}

// GetCloudBackup returns one backup of a stack.
func (d *DB) GetCloudBackup(ctx context.Context, stackID, id string) (CloudBackup, error) {
	list, err := d.cloudBackups(ctx, `stack_id = ? AND id = ?`, stackID, id)
	if err == nil && len(list) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return CloudBackup{}, err
	}
	return list[0], nil
}

// CloudBackupsSince returns the backups made since t, also failed ones.
func (d *DB) CloudBackupsSince(ctx context.Context, t time.Time) ([]CloudBackup, error) {
	return d.cloudBackups(ctx, `created_at >= ?`, micros(t))
}

// ListOldCloudBackups returns the backups made before t. The newest one that
// can be restored stays as long as there is the stack: perhaps all later ones
// failed.
func (d *DB) ListOldCloudBackups(ctx context.Context, t time.Time) ([]CloudBackup, error) {
	return d.cloudBackups(ctx, `created_at < ? AND NOT (status = ? AND snapshot_id <> ''
		AND EXISTS (SELECT 1 FROM stacks s WHERE s.id = cloud_backups.stack_id)
		AND NOT EXISTS (SELECT 1 FROM cloud_backups n WHERE n.stack_id = cloud_backups.stack_id AND n.status = cloud_backups.status
			AND n.snapshot_id <> '' AND n.created_at > cloud_backups.created_at))`, micros(t), CloudBackupOK)
}

// DeleteCloudBackup removes the record of a backup.
func (d *DB) DeleteCloudBackup(ctx context.Context, id string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM cloud_backups WHERE id = ?`), id)
	return err
}

// LastCloudBackups returns the time of the newest successful backup per
// stack of a tenant ("" = of all tenants).
func (d *DB) LastCloudBackups(ctx context.Context, tenantID string) (map[string]time.Time, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT stack_id, MAX(created_at) FROM cloud_backups WHERE status = ? AND (? = '' OR tenant_id = ?) GROUP BY stack_id`),
		CloudBackupOK, tenantID, tenantID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]time.Time{}
	for rows.Next() {
		var (
			id string
			at int64
		)
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = fromMicros(at)
	}
	return out, rows.Err()
}

// CloudNotice is a stack that reached an upper limit.
type CloudNotice struct {
	StackID    string
	StackName  string
	TenantID   string
	TenantName string
	EnvID      string
	Kind       string
	Value      float64
	Limit      float64
	Since      time.Time
}

// SetCloudNotice records that a stack is at a limit; first tells whether it
// was not before.
func (d *DB) SetCloudNotice(ctx context.Context, stackID, kind string, value, limit float64, at time.Time) (first bool, err error) {
	err = d.InTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, d.q(`UPDATE cloud_notices SET value = ?, limit_value = ?, seen_at = ? WHERE stack_id = ? AND kind = ?`),
			value, limit, micros(at), stackID, kind)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n > 0 {
			return err
		}
		first = true
		_, err = tx.ExecContext(ctx, d.q(`INSERT INTO cloud_notices (stack_id, kind, value, limit_value, since, seen_at) VALUES (?, ?, ?, ?, ?, ?)`),
			stackID, kind, value, limit, micros(at), micros(at))
		return err
	})
	return first && err == nil, err
}

// ClearCloudNotice forgets that a stack is at a limit.
func (d *DB) ClearCloudNotice(ctx context.Context, stackID, kind string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM cloud_notices WHERE stack_id = ? AND kind = ?`), stackID, kind)
	return err
}

// ListCloudNotices returns the stacks at a limit (tenantID "" = of all tenants).
func (d *DB) ListCloudNotices(ctx context.Context, tenantID string) ([]CloudNotice, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT n.stack_id, s.name, s.tenant_id, COALESCE(t.name, ''), s.environment_id, n.kind, n.value, n.limit_value, n.since
		FROM cloud_notices n JOIN stacks s ON s.id = n.stack_id LEFT JOIN tenants t ON t.id = s.tenant_id
		WHERE ? = '' OR s.tenant_id = ? ORDER BY n.since DESC, s.name, n.kind`), tenantID, tenantID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CloudNotice
	for rows.Next() {
		var (
			n  CloudNotice
			at int64
		)
		if err := rows.Scan(&n.StackID, &n.StackName, &n.TenantID, &n.TenantName, &n.EnvID, &n.Kind, &n.Value, &n.Limit, &at); err != nil {
			return nil, err
		}
		n.Since = fromMicros(at)
		out = append(out, n)
	}
	return out, rows.Err()
}

// SetCloudNoAddress records that a stack gets no automatic address.
func (d *DB) SetCloudNoAddress(ctx context.Context, stackID string) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO cloud_no_address (stack_id) VALUES (?) ON CONFLICT (stack_id) DO NOTHING`), stackID)
	return err
}

// CloudNoAddress reports whether a stack gets no automatic address.
func (d *DB) CloudNoAddress(ctx context.Context, stackID string) (bool, error) {
	var n int
	err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM cloud_no_address WHERE stack_id = ?`), stackID).Scan(&n)
	return n > 0, err
}
