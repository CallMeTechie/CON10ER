package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Komplettsicherung (0.7.0): backup keys, files, import runs and schedules.

// FullBackupServerScope is the scope of the server's own key, files and schedule.
const FullBackupServerScope = "server"

// FullBackupTenantScope returns the scope of a tenant.
func FullBackupTenantScope(tenantID string) string { return "tenant:" + tenantID }

// FullBackupKey is the stored backup key of a scope.
type FullBackupKey struct {
	Scope           string
	PublicKey       []byte
	Fingerprint     string
	Slots           string // JSON []fullbackup.KeySlot
	PassphraseSetAt time.Time
	PassphraseSetBy string
	RecoverySetAt   time.Time
	RecoveryMask    string
	CreatedAt       time.Time
}

const fbKeyColumns = `scope, public_key, fingerprint, slots, passphrase_set_at, passphrase_set_by, recovery_set_at, recovery_mask, created_at`

// GetFullBackupKey returns the key of a scope or ErrNotFound.
func (d *DB) GetFullBackupKey(ctx context.Context, scope string) (FullBackupKey, error) {
	var (
		k                FullBackupKey
		pass, rec, creat int64
	)
	err := d.QueryRowContext(ctx, d.q(`SELECT `+fbKeyColumns+` FROM fullbackup_keys WHERE scope = ?`), scope).Scan(&k.Scope, &k.PublicKey,
		&k.Fingerprint, &k.Slots, &pass, &k.PassphraseSetBy, &rec, &k.RecoveryMask, &creat)
	if errors.Is(err, sql.ErrNoRows) {
		return k, ErrNotFound
	}
	k.PassphraseSetAt, k.RecoverySetAt, k.CreatedAt = fromMicros(pass), fromMicros(rec), fromMicros(creat)
	return k, err
}

// PutFullBackupKey inserts or replaces the key of a scope.
func (d *DB) PutFullBackupKey(ctx context.Context, k FullBackupKey) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM fullbackup_keys WHERE scope = ?`), k.Scope); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO fullbackup_keys (`+fbKeyColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			k.Scope, k.PublicKey, k.Fingerprint, k.Slots, micros(k.PassphraseSetAt), k.PassphraseSetBy, micros(k.RecoverySetAt),
			k.RecoveryMask, micros(k.CreatedAt))
		return err
	})
}

// ListFullBackupKeys returns every stored key.
func (d *DB) ListFullBackupKeys(ctx context.Context) ([]FullBackupKey, error) {
	rows, err := d.QueryContext(ctx, `SELECT scope FROM fullbackup_keys ORDER BY scope`)
	if err != nil {
		return nil, err
	}
	var scopes []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			_ = rows.Close()
			return nil, err
		}
		scopes = append(scopes, s)
	}
	_ = rows.Close()
	out := []FullBackupKey{}
	for _, s := range scopes {
		k, err := d.GetFullBackupKey(ctx, s)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, nil
}

// File statuses of full backups.
const (
	FullBackupRunning = "running"
	FullBackupOK      = "ok"
	FullBackupFailed  = "failed"
)

// FullBackupFile is a written .c10backup file.
type FullBackupFile struct {
	ID             string
	Scope          string
	TenantID       string
	Kind           string // tenant, partial, server, checkpoint
	Origin         string // auto, manual, checkpoint
	Name           string
	Summary        string // JSON
	WithData       bool
	Size           int64
	SHA256         string
	KeyID          string
	WrapMode       string
	RepositoryID   string
	Location       string
	SnapshotID     string
	LocalPath      string
	LocalExpiresAt *time.Time
	Status         string
	Error          string
	CheckStatus    string
	CheckAt        *time.Time
	CheckDetail    string
	CreatedBy      string
	CreatedAt      time.Time
	FinishedAt     *time.Time
	DurationMS     int64
}

const fbFileColumns = `id, scope, tenant_id, kind, origin, name, summary, with_data, size, sha256, key_id, wrap_mode, repository_id,
	location, snapshot_id, local_path, local_expires_at, status, error, check_status, check_at, check_detail, created_by, created_at,
	finished_at, duration_ms`

func scanFBFile(row interface{ Scan(...any) error }) (FullBackupFile, error) {
	var (
		f                        FullBackupFile
		exp, checkAt, finishedAt sql.NullInt64
		created                  int64
	)
	err := row.Scan(&f.ID, &f.Scope, &f.TenantID, &f.Kind, &f.Origin, &f.Name, &f.Summary, &f.WithData, &f.Size, &f.SHA256, &f.KeyID,
		&f.WrapMode, &f.RepositoryID, &f.Location, &f.SnapshotID, &f.LocalPath, &exp, &f.Status, &f.Error, &f.CheckStatus, &checkAt,
		&f.CheckDetail, &f.CreatedBy, &created, &finishedAt, &f.DurationMS)
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrNotFound
	}
	f.LocalExpiresAt, f.CheckAt, f.FinishedAt = fromNullMicros(exp), fromNullMicros(checkAt), fromNullMicros(finishedAt)
	f.CreatedAt = fromMicros(created)
	return f, err
}

// CreateFullBackupFile inserts a file record.
func (d *DB) CreateFullBackupFile(ctx context.Context, f FullBackupFile) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO fullbackup_files (`+fbFileColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		f.ID, f.Scope, f.TenantID, f.Kind, f.Origin, f.Name, f.Summary, f.WithData, f.Size, f.SHA256, f.KeyID, f.WrapMode, f.RepositoryID,
		f.Location, f.SnapshotID, f.LocalPath, nullMicros(f.LocalExpiresAt), f.Status, f.Error, f.CheckStatus, nullMicros(f.CheckAt),
		f.CheckDetail, f.CreatedBy, micros(f.CreatedAt), nullMicros(f.FinishedAt), f.DurationMS)
	return err
}

// UpdateFullBackupFile replaces every field but id, scope and created_at.
func (d *DB) UpdateFullBackupFile(ctx context.Context, f FullBackupFile) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE fullbackup_files SET tenant_id = ?, kind = ?, origin = ?, name = ?, summary = ?, with_data = ?,
		size = ?, sha256 = ?, key_id = ?, wrap_mode = ?, repository_id = ?, location = ?, snapshot_id = ?, local_path = ?, local_expires_at = ?,
		status = ?, error = ?, check_status = ?, check_at = ?, check_detail = ?, created_by = ?, finished_at = ?, duration_ms = ? WHERE id = ?`),
		f.TenantID, f.Kind, f.Origin, f.Name, f.Summary, f.WithData, f.Size, f.SHA256, f.KeyID, f.WrapMode, f.RepositoryID, f.Location,
		f.SnapshotID, f.LocalPath, nullMicros(f.LocalExpiresAt), f.Status, f.Error, f.CheckStatus, nullMicros(f.CheckAt), f.CheckDetail,
		f.CreatedBy, nullMicros(f.FinishedAt), f.DurationMS, f.ID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// GetFullBackupFile returns one file record.
func (d *DB) GetFullBackupFile(ctx context.Context, id string) (FullBackupFile, error) {
	return scanFBFile(d.QueryRowContext(ctx, d.q(`SELECT `+fbFileColumns+` FROM fullbackup_files WHERE id = ?`), id))
}

// ListFullBackupFiles returns the files of a scope ("" for all), newest first.
func (d *DB) ListFullBackupFiles(ctx context.Context, scope string, limit int) ([]FullBackupFile, error) {
	q, args := `SELECT `+fbFileColumns+` FROM fullbackup_files`, []any{}
	if scope != "" {
		q, args = q+` WHERE scope = ?`, append(args, scope)
	}
	q += ` ORDER BY created_at DESC`
	if limit > 0 {
		q, args = q+` LIMIT ?`, append(args, limit)
	}
	rows, err := d.QueryContext(ctx, d.q(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []FullBackupFile{}
	for rows.Next() {
		f, err := scanFBFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// DeleteFullBackupFile removes a file record.
func (d *DB) DeleteFullBackupFile(ctx context.Context, id string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM fullbackup_files WHERE id = ?`), id)
	return err
}

// FailRunningFullBackups marks files and runs interrupted by a restart.
func (d *DB) FailRunningFullBackups(ctx context.Context, at time.Time) error {
	if _, err := d.ExecContext(ctx, d.q(`UPDATE fullbackup_files SET status = ?, error = ?, finished_at = ? WHERE status = ?`),
		FullBackupFailed, "durch einen Neustart des Servers abgebrochen", micros(at), FullBackupRunning); err != nil {
		return err
	}
	_, err := d.ExecContext(ctx, d.q(`UPDATE fullbackup_runs SET status = ?, error = ?, finished_at = ? WHERE status IN ('running', 'applying')`),
		FullBackupFailed, "durch einen Neustart des Servers abgebrochen", micros(at))
	return err
}

// FullBackupRun is an import, undo, test restore or server restore.
type FullBackupRun struct {
	ID           string
	Scope        string
	TenantID     string
	Kind         string
	Status       string
	FileName     string
	FileSHA256   string
	Mode         string
	CheckpointID string
	UndoUntil    *time.Time
	UndoneAt     *time.Time
	Steps        string // JSON
	Log          string
	Report       string // JSON
	Error        string
	CreatedBy    string
	CreatedByID  string
	CreatedAt    time.Time
	FinishedAt   *time.Time
}

const fbRunColumns = `id, scope, tenant_id, kind, status, file_name, file_sha256, mode, checkpoint_id, undo_until, undone_at, steps, log,
	report, error, created_by, created_by_id, created_at, finished_at`

func scanFBRun(row interface{ Scan(...any) error }) (FullBackupRun, error) {
	var (
		r                        FullBackupRun
		undo, undone, finishedAt sql.NullInt64
		created                  int64
	)
	err := row.Scan(&r.ID, &r.Scope, &r.TenantID, &r.Kind, &r.Status, &r.FileName, &r.FileSHA256, &r.Mode, &r.CheckpointID, &undo, &undone,
		&r.Steps, &r.Log, &r.Report, &r.Error, &r.CreatedBy, &r.CreatedByID, &created, &finishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	r.UndoUntil, r.UndoneAt, r.FinishedAt, r.CreatedAt = fromNullMicros(undo), fromNullMicros(undone), fromNullMicros(finishedAt), fromMicros(created)
	return r, err
}

// SaveFullBackupRun inserts or replaces a run.
func (d *DB) SaveFullBackupRun(ctx context.Context, r FullBackupRun) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM fullbackup_runs WHERE id = ?`), r.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO fullbackup_runs (`+fbRunColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			r.ID, r.Scope, r.TenantID, r.Kind, r.Status, r.FileName, r.FileSHA256, r.Mode, r.CheckpointID, nullMicros(r.UndoUntil),
			nullMicros(r.UndoneAt), r.Steps, r.Log, r.Report, r.Error, r.CreatedBy, r.CreatedByID, micros(r.CreatedAt), nullMicros(r.FinishedAt))
		return err
	})
}

// GetFullBackupRun returns one run.
func (d *DB) GetFullBackupRun(ctx context.Context, id string) (FullBackupRun, error) {
	return scanFBRun(d.QueryRowContext(ctx, d.q(`SELECT `+fbRunColumns+` FROM fullbackup_runs WHERE id = ?`), id))
}

// ListFullBackupRuns returns the runs of a scope ("" for all), newest first.
func (d *DB) ListFullBackupRuns(ctx context.Context, scope string, limit int) ([]FullBackupRun, error) {
	q, args := `SELECT `+fbRunColumns+` FROM fullbackup_runs`, []any{}
	if scope != "" {
		q, args = q+` WHERE scope = ?`, append(args, scope)
	}
	q += ` ORDER BY created_at DESC`
	if limit > 0 {
		q, args = q+` LIMIT ?`, append(args, limit)
	}
	rows, err := d.QueryContext(ctx, d.q(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []FullBackupRun{}
	for rows.Next() {
		r, err := scanFBRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// FullBackupSchedule is the automatic full backup of a scope.
type FullBackupSchedule struct {
	Scope              string
	TenantID           string
	Enabled            bool
	Frequency          string // daily, weekly
	MinuteOfDay        int
	Weekday            int // weekly: 0 = Sunday
	Timezone           string
	SkipWindowID       string
	KeepLast           int
	KeepMonthly        int
	RepositoryID       string
	SecondRepositoryID string
	Folder             string
	WithData           bool
	RunPoliciesFirst   bool
	IncludeAudit       bool
	IncludeSubtenants  bool
	CheckWeekday       int // -1 = no weekly check
	NotifyChannelID    string
	LastRunAt          *time.Time
	NextRunAt          *time.Time
	LastCheckAt        *time.Time
	UpdatedBy          string
	UpdatedAt          time.Time
}

const fbScheduleColumns = `scope, tenant_id, enabled, frequency, minute_of_day, weekday, timezone, skip_window_id, keep_last, keep_monthly,
	repository_id, second_repository_id, folder, with_data, run_policies_first, include_audit, include_subtenants, check_weekday,
	notify_channel_id, last_run_at, next_run_at, last_check_at, updated_by, updated_at`

func scanFBSchedule(row interface{ Scan(...any) error }) (FullBackupSchedule, error) {
	var (
		s                       FullBackupSchedule
		last, next, lastCheck   sql.NullInt64
		updated                 int64
		minute, wd, keep, keepM int64
		checkWD                 int64
	)
	err := row.Scan(&s.Scope, &s.TenantID, &s.Enabled, &s.Frequency, &minute, &wd, &s.Timezone, &s.SkipWindowID, &keep, &keepM,
		&s.RepositoryID, &s.SecondRepositoryID, &s.Folder, &s.WithData, &s.RunPoliciesFirst, &s.IncludeAudit, &s.IncludeSubtenants, &checkWD,
		&s.NotifyChannelID, &last, &next, &lastCheck, &s.UpdatedBy, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	s.MinuteOfDay, s.Weekday, s.KeepLast, s.KeepMonthly, s.CheckWeekday = int(minute), int(wd), int(keep), int(keepM), int(checkWD)
	s.LastRunAt, s.NextRunAt, s.LastCheckAt, s.UpdatedAt = fromNullMicros(last), fromNullMicros(next), fromNullMicros(lastCheck), fromMicros(updated)
	return s, err
}

// GetFullBackupSchedule returns the schedule of a scope or ErrNotFound.
func (d *DB) GetFullBackupSchedule(ctx context.Context, scope string) (FullBackupSchedule, error) {
	return scanFBSchedule(d.QueryRowContext(ctx, d.q(`SELECT `+fbScheduleColumns+` FROM fullbackup_schedules WHERE scope = ?`), scope))
}

// ListFullBackupSchedules returns every schedule.
func (d *DB) ListFullBackupSchedules(ctx context.Context) ([]FullBackupSchedule, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+fbScheduleColumns+` FROM fullbackup_schedules ORDER BY scope`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []FullBackupSchedule{}
	for rows.Next() {
		s, err := scanFBSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// PutFullBackupSchedule inserts or replaces a schedule.
func (d *DB) PutFullBackupSchedule(ctx context.Context, s FullBackupSchedule) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM fullbackup_schedules WHERE scope = ?`), s.Scope); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO fullbackup_schedules (`+fbScheduleColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			s.Scope, s.TenantID, s.Enabled, s.Frequency, s.MinuteOfDay, s.Weekday, s.Timezone, s.SkipWindowID, s.KeepLast, s.KeepMonthly,
			s.RepositoryID, s.SecondRepositoryID, s.Folder, s.WithData, s.RunPoliciesFirst, s.IncludeAudit, s.IncludeSubtenants, s.CheckWeekday,
			s.NotifyChannelID, nullMicros(s.LastRunAt), nullMicros(s.NextRunAt), nullMicros(s.LastCheckAt), s.UpdatedBy, micros(s.UpdatedAt))
		return err
	})
}

// MarkFullBackupScheduleRun stores the last and next run.
func (d *DB) MarkFullBackupScheduleRun(ctx context.Context, scope string, last, next *time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE fullbackup_schedules SET last_run_at = ?, next_run_at = ? WHERE scope = ?`),
		nullMicros(last), nullMicros(next), scope)
	return err
}

// MarkFullBackupScheduleCheck stores the last weekly check.
func (d *DB) MarkFullBackupScheduleCheck(ctx context.Context, scope string, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE fullbackup_schedules SET last_check_at = ? WHERE scope = ?`), micros(at), scope)
	return err
}
