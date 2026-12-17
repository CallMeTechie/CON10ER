package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// BackupRepository is a restic repository (backup target). Config is the
// JSON of the non-secret fields; Secrets and Password are encrypted.
type BackupRepository struct {
	ID                   string
	Name                 string
	Kind                 string
	Config               string
	Secrets              []byte
	Password             []byte
	SecretFields         []string
	EnvironmentID        string // "" = any host
	ResticID             string
	InitializedAt        *time.Time
	LastCheckAt          *time.Time
	LastCheckStatus      string
	LastCheckError       string
	SnapshotsRefreshedAt *time.Time
	CreatedBy            string
	CreatedAt            time.Time
	UpdatedBy            string
	UpdatedAt            time.Time

	// HostKeySeen is a host key an SFTP server presented that differs from
	// the pinned one, HostKeyChangedAt when that was noticed.
	HostKeySeen      string
	HostKeyChangedAt *time.Time
	// Usage is the cached storage usage of the target.
	Usage BackupUsage
}

// BackupUsage is the storage usage of a target as last measured. Nil
// fields are unknown (e.g. S3 reports no total).
type BackupUsage struct {
	Used        *int64
	Total       *int64
	Free        *int64
	RepoSize    *int64
	RefreshedAt *time.Time
	Error       string
}

const backupRepoColumns = `id, name, kind, config, secrets, password, secret_fields, environment_id, restic_id, initialized_at,
	last_check_at, last_check_status, last_check_error, snapshots_refreshed_at, created_by, created_at, updated_by, updated_at,
	host_key_seen, host_key_changed_at, usage_used, usage_total, usage_free, usage_repo_size, usage_refreshed_at, usage_error`

func intPtr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}

func scanBackupRepo(row interface{ Scan(...any) error }) (BackupRepository, error) {
	var (
		r                       BackupRepository
		fields                  string
		env                     sql.NullString
		initAt, checkAt, snapAt sql.NullInt64
		created, updated        int64
		keyAt, used, total      sql.NullInt64
		free, repoSize, usageAt sql.NullInt64
	)
	err := row.Scan(&r.ID, &r.Name, &r.Kind, &r.Config, &r.Secrets, &r.Password, &fields, &env, &r.ResticID, &initAt, &checkAt,
		&r.LastCheckStatus, &r.LastCheckError, &snapAt, &r.CreatedBy, &created, &r.UpdatedBy, &updated,
		&r.HostKeySeen, &keyAt, &used, &total, &free, &repoSize, &usageAt, &r.Usage.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	_ = json.Unmarshal([]byte(fields), &r.SecretFields)
	r.EnvironmentID = env.String
	r.InitializedAt, r.LastCheckAt, r.SnapshotsRefreshedAt = fromNullMicros(initAt), fromNullMicros(checkAt), fromNullMicros(snapAt)
	r.CreatedAt, r.UpdatedAt = fromMicros(created), fromMicros(updated)
	r.HostKeyChangedAt = fromNullMicros(keyAt)
	r.Usage.Used, r.Usage.Total, r.Usage.Free, r.Usage.RepoSize = intPtr(used), intPtr(total), intPtr(free), intPtr(repoSize)
	r.Usage.RefreshedAt = fromNullMicros(usageAt)
	return r, nil
}

// CreateBackupRepository inserts a repository.
func (d *DB) CreateBackupRepository(ctx context.Context, r BackupRepository) error {
	u := r.Usage
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO backup_repositories (`+backupRepoColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		r.ID, r.Name, r.Kind, r.Config, r.Secrets, r.Password, jsonList(r.SecretFields), nullString(r.EnvironmentID), r.ResticID,
		nullMicros(r.InitializedAt), nullMicros(r.LastCheckAt), r.LastCheckStatus, r.LastCheckError, nullMicros(r.SnapshotsRefreshedAt),
		r.CreatedBy, micros(r.CreatedAt), r.UpdatedBy, micros(r.UpdatedAt), r.HostKeySeen, nullMicros(r.HostKeyChangedAt),
		nullInt(u.Used), nullInt(u.Total), nullInt(u.Free), nullInt(u.RepoSize), nullMicros(u.RefreshedAt), u.Error)
	if err == nil {
		_, err = d.ExecContext(ctx, d.q(`UPDATE backup_repositories SET tenant_id = ? WHERE id = ?`), tenantOf(ctx), r.ID)
	}
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// GetBackupRepository returns one repository.
func (d *DB) GetBackupRepository(ctx context.Context, id string) (BackupRepository, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanBackupRepo(d.QueryRowContext(ctx, d.q(`SELECT `+backupRepoColumns+` FROM backup_repositories WHERE id = ?`+cond), append([]any{id}, args...)...))
}

// ListBackupRepositories returns all repositories ordered by name.
func (d *DB) ListBackupRepositories(ctx context.Context) ([]BackupRepository, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+backupRepoColumns+` FROM backup_repositories WHERE 1 = 1`+cond+` ORDER BY name`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []BackupRepository
	for rows.Next() {
		r, err := scanBackupRepo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateBackupRepository replaces name, configuration, secrets, host and
// the host key state.
func (d *DB) UpdateBackupRepository(ctx context.Context, r BackupRepository) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE backup_repositories SET name = ?, config = ?, secrets = ?, password = ?,
		secret_fields = ?, environment_id = ?, updated_by = ?, updated_at = ?, host_key_seen = ?, host_key_changed_at = ? WHERE id = ?`),
		r.Name, r.Config, r.Secrets, r.Password, jsonList(r.SecretFields), nullString(r.EnvironmentID), r.UpdatedBy, micros(r.UpdatedAt),
		r.HostKeySeen, nullMicros(r.HostKeyChangedAt), r.ID)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// MarkBackupRepositoryInitialized records a successful init (or the
// discovery of an existing repository).
func (d *DB) MarkBackupRepositoryInitialized(ctx context.Context, id, resticID string, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE backup_repositories SET restic_id = ?, initialized_at = ? WHERE id = ?`), resticID, micros(at), id)
	return err
}

// RecordBackupRepositoryCheck stores the outcome of a check or test.
func (d *DB) RecordBackupRepositoryCheck(ctx context.Context, id string, at time.Time, status, errMsg string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE backup_repositories SET last_check_at = ?, last_check_status = ?, last_check_error = ? WHERE id = ?`),
		micros(at), status, errMsg, id)
	return err
}

// RecordBackupHostKeyChange remembers a host key that differs from the
// pinned one ("" clears the state).
func (d *DB) RecordBackupHostKeyChange(ctx context.Context, id, seen string, at time.Time) error {
	var when sql.NullInt64
	if seen != "" {
		when = sql.NullInt64{Int64: micros(at), Valid: true}
	}
	_, err := d.ExecContext(ctx, d.q(`UPDATE backup_repositories SET host_key_seen = ?, host_key_changed_at = ? WHERE id = ?`), seen, when, id)
	return err
}

// RecordBackupUsage stores a usage measurement. On error only the error and
// time are updated; the last values are kept.
func (d *DB) RecordBackupUsage(ctx context.Context, id string, u BackupUsage) error {
	at := time.Now()
	if u.RefreshedAt != nil {
		at = *u.RefreshedAt
	}
	if u.Error != "" {
		_, err := d.ExecContext(ctx, d.q(`UPDATE backup_repositories SET usage_error = ?, usage_refreshed_at = ? WHERE id = ?`),
			u.Error, micros(at), id)
		return err
	}
	_, err := d.ExecContext(ctx, d.q(`UPDATE backup_repositories SET usage_used = ?, usage_total = ?, usage_free = ?, usage_repo_size = ?,
		usage_refreshed_at = ?, usage_error = '' WHERE id = ?`),
		nullInt(u.Used), nullInt(u.Total), nullInt(u.Free), nullInt(u.RepoSize), micros(at), id)
	return err
}

// DeleteBackupRepository removes a repository and its snapshot cache. It
// fails with ErrConflict while policies use it.
func (d *DB) DeleteBackupRepository(ctx context.Context, id string) error {
	var n int
	if err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM backup_policies WHERE repository_id = ?`), id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrConflict
	}
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM backup_repositories WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// BackupPolicy says what is backed up on one host into which repository.
// Sources, Tags, Excludes, Hooks and Retention are JSON.
type BackupPolicy struct {
	ID             string
	Name           string
	EnvironmentID  string
	RepositoryID   string
	Sources        string
	Tags           []string
	Excludes       []string
	Hooks          string
	Retention      string
	Prune          bool
	LastRunAt      *time.Time
	LastStatus     string
	LastError      string
	LastJobID      string
	LastSnapshotID string
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedBy      string
	UpdatedAt      time.Time
}

const backupPolicyColumns = `id, name, environment_id, repository_id, sources, tags, excludes, hooks, retention, prune, last_run_at,
	last_status, last_error, last_job_id, last_snapshot_id, created_by, created_at, updated_by, updated_at`

func scanBackupPolicy(row interface{ Scan(...any) error }) (BackupPolicy, error) {
	var (
		p                BackupPolicy
		tags, excludes   string
		lastRun          sql.NullInt64
		created, updated int64
	)
	err := row.Scan(&p.ID, &p.Name, &p.EnvironmentID, &p.RepositoryID, &p.Sources, &tags, &excludes, &p.Hooks, &p.Retention, &p.Prune,
		&lastRun, &p.LastStatus, &p.LastError, &p.LastJobID, &p.LastSnapshotID, &p.CreatedBy, &created, &p.UpdatedBy, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	_ = json.Unmarshal([]byte(tags), &p.Tags)
	_ = json.Unmarshal([]byte(excludes), &p.Excludes)
	p.LastRunAt, p.CreatedAt, p.UpdatedAt = fromNullMicros(lastRun), fromMicros(created), fromMicros(updated)
	return p, nil
}

// CreateBackupPolicy inserts a policy.
func (d *DB) CreateBackupPolicy(ctx context.Context, p BackupPolicy) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO backup_policies (`+backupPolicyColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		p.ID, p.Name, p.EnvironmentID, p.RepositoryID, p.Sources, jsonList(p.Tags), jsonList(p.Excludes), p.Hooks, p.Retention, p.Prune,
		nullMicros(p.LastRunAt), p.LastStatus, p.LastError, p.LastJobID, p.LastSnapshotID, p.CreatedBy, micros(p.CreatedAt), p.UpdatedBy,
		micros(p.UpdatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// GetBackupPolicy returns one policy.
func (d *DB) GetBackupPolicy(ctx context.Context, id string) (BackupPolicy, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanBackupPolicy(d.QueryRowContext(ctx, d.q(`SELECT `+backupPolicyColumns+` FROM backup_policies WHERE id = ?`+cond), append([]any{id}, args...)...))
}

// ListBackupPolicies returns the policies ordered by name, optionally only
// those of one repository.
func (d *DB) ListBackupPolicies(ctx context.Context, repositoryID string) ([]BackupPolicy, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	query := `SELECT ` + backupPolicyColumns + ` FROM backup_policies WHERE 1 = 1` + cond
	if repositoryID != "" {
		query, args = query+` AND repository_id = ?`, append(args, repositoryID)
	}
	query += ` ORDER BY name`
	rows, err := d.QueryContext(ctx, d.q(query), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []BackupPolicy
	for rows.Next() {
		p, err := scanBackupPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdateBackupPolicy replaces the definition of a policy (not its status).
func (d *DB) UpdateBackupPolicy(ctx context.Context, p BackupPolicy) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE backup_policies SET name = ?, repository_id = ?, sources = ?, tags = ?, excludes = ?,
		hooks = ?, retention = ?, prune = ?, updated_by = ?, updated_at = ? WHERE id = ?`),
		p.Name, p.RepositoryID, p.Sources, jsonList(p.Tags), jsonList(p.Excludes), p.Hooks, p.Retention, p.Prune, p.UpdatedBy,
		micros(p.UpdatedAt), p.ID)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// RecordBackupPolicyRun stores the outcome of the last backup of a policy.
// snapshotID is kept when empty.
func (d *DB) RecordBackupPolicyRun(ctx context.Context, id string, at time.Time, status, errMsg, jobID, snapshotID string) error {
	if snapshotID == "" {
		_, err := d.ExecContext(ctx, d.q(`UPDATE backup_policies SET last_run_at = ?, last_status = ?, last_error = ?, last_job_id = ?
			WHERE id = ?`), micros(at), status, errMsg, jobID, id)
		return err
	}
	_, err := d.ExecContext(ctx, d.q(`UPDATE backup_policies SET last_run_at = ?, last_status = ?, last_error = ?, last_job_id = ?,
		last_snapshot_id = ? WHERE id = ?`), micros(at), status, errMsg, jobID, snapshotID, id)
	return err
}

// DeleteBackupPolicy removes a policy. Its snapshots stay in the repository.
func (d *DB) DeleteBackupPolicy(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM backup_policies WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// BackupSnapshot is a cached snapshot of a repository. Summary is JSON or "".
type BackupSnapshot struct {
	RepositoryID  string
	ID            string
	ShortID       string
	Time          time.Time
	Hostname      string
	Paths         []string
	Tags          []string
	PolicyID      string
	EnvironmentID string
	Summary       string
}

const backupSnapshotColumns = `repository_id, id, short_id, time, hostname, paths, tags, policy_id, environment_id, summary`

func scanBackupSnapshot(row interface{ Scan(...any) error }) (BackupSnapshot, error) {
	var (
		s           BackupSnapshot
		at          int64
		paths, tags string
	)
	err := row.Scan(&s.RepositoryID, &s.ID, &s.ShortID, &at, &s.Hostname, &paths, &tags, &s.PolicyID, &s.EnvironmentID, &s.Summary)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	if err != nil {
		return s, err
	}
	_ = json.Unmarshal([]byte(paths), &s.Paths)
	_ = json.Unmarshal([]byte(tags), &s.Tags)
	s.Time = fromMicros(at)
	return s, nil
}

// ReplaceBackupSnapshots replaces the cached snapshots of a repository and
// records the refresh time.
func (d *DB) ReplaceBackupSnapshots(ctx context.Context, repositoryID string, list []BackupSnapshot, at time.Time) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM backup_snapshots WHERE repository_id = ?`), repositoryID); err != nil {
			return err
		}
		for _, s := range list {
			if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO backup_snapshots (`+backupSnapshotColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
				repositoryID, s.ID, s.ShortID, micros(s.Time), s.Hostname, jsonList(s.Paths), jsonList(s.Tags), s.PolicyID, s.EnvironmentID,
				s.Summary); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, d.q(`UPDATE backup_repositories SET snapshots_refreshed_at = ? WHERE id = ?`), micros(at), repositoryID)
		return err
	})
}

// BackupSnapshotFilter selects cached snapshots. Empty fields match all.
type BackupSnapshotFilter struct {
	RepositoryID string
	PolicyID     string
	// EnvironmentIDs limits the result to these environments; nil means no
	// limit, an empty slice nothing.
	EnvironmentIDs []string
	Limit          int
}

// ListBackupSnapshots returns cached snapshots, newest first.
func (d *DB) ListBackupSnapshots(ctx context.Context, f BackupSnapshotFilter) ([]BackupSnapshot, error) {
	if f.EnvironmentIDs != nil && len(f.EnvironmentIDs) == 0 {
		return []BackupSnapshot{}, nil
	}
	query := `SELECT ` + backupSnapshotColumns + ` FROM backup_snapshots WHERE 1 = 1`
	var args []any
	if f.RepositoryID != "" {
		query += ` AND repository_id = ?`
		args = append(args, f.RepositoryID)
	}
	if f.PolicyID != "" {
		query += ` AND policy_id = ?`
		args = append(args, f.PolicyID)
	}
	if f.EnvironmentIDs != nil {
		query += ` AND environment_id IN (` + placeholders(len(f.EnvironmentIDs)) + `)`
		for _, e := range f.EnvironmentIDs {
			args = append(args, e)
		}
	}
	query += ` ORDER BY time DESC, id`
	if f.Limit > 0 {
		query += ` LIMIT ?`
		args = append(args, f.Limit)
	}
	rows, err := d.QueryContext(ctx, d.q(query), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []BackupSnapshot{}
	for rows.Next() {
		s, err := scanBackupSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetBackupSnapshot returns a cached snapshot by full or short ID.
func (d *DB) GetBackupSnapshot(ctx context.Context, repositoryID, id string) (BackupSnapshot, error) {
	return scanBackupSnapshot(d.QueryRowContext(ctx, d.q(`SELECT `+backupSnapshotColumns+` FROM backup_snapshots
		WHERE repository_id = ? AND (id = ? OR short_id = ?) ORDER BY time DESC LIMIT 1`), repositoryID, id, id))
}
