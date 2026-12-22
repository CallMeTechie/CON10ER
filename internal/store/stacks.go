package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Stack is a managed Compose project on one environment.
type Stack struct {
	ID             string
	EnvironmentID  string
	Name           string
	CreatedAt      time.Time
	CreatedBy      string
	DraftCompose   string
	DraftEnv       string
	DraftVersion   int64
	DraftUpdatedAt time.Time
	DraftUpdatedBy string
	ActiveRevision *int64
	DeployedAt     *time.Time
}

// StackRevision is a deployed version.
type StackRevision struct {
	StackID   string
	Revision  int64
	Compose   string
	Env       string
	Comment   string
	CreatedAt time.Time
	CreatedBy string
}

// StackSecret is an encrypted value of a stack, or a reference to a vault
// entry (VaultEntryID set, Value empty; VaultField picks value, username
// or password). ValueHash is a keyed hash of an own value ("" = unknown).
type StackSecret struct {
	StackID      string
	Name         string
	Value        []byte
	VaultEntryID string
	VaultField   string
	ValueHash    string
	UpdatedAt    time.Time
	UpdatedBy    string
}

// StackOperation is one compose run.
type StackOperation struct {
	ID         string
	StackID    string
	Kind       string
	Status     string
	Revision   *int64
	StartedAt  time.Time
	FinishedAt *time.Time
	StartedBy  string
	Log        string
}

// ErrVersionConflict is returned when a draft was saved in between.
var ErrVersionConflict = errors.New("draft was changed in the meantime")

const stackColumns = `id, environment_id, name, created_at, created_by, draft_compose, draft_env, draft_version,
	draft_updated_at, draft_updated_by, active_revision, deployed_at`

func scanStack(row interface{ Scan(...any) error }) (Stack, error) {
	var (
		s                Stack
		created, updated int64
		active, deployed sql.NullInt64
	)
	err := row.Scan(&s.ID, &s.EnvironmentID, &s.Name, &created, &s.CreatedBy, &s.DraftCompose, &s.DraftEnv, &s.DraftVersion,
		&updated, &s.DraftUpdatedBy, &active, &deployed)
	if errors.Is(err, sql.ErrNoRows) {
		return Stack{}, ErrNotFound
	}
	if err != nil {
		return Stack{}, err
	}
	s.CreatedAt, s.DraftUpdatedAt, s.DeployedAt = fromMicros(created), fromMicros(updated), fromNullMicros(deployed)
	if active.Valid {
		s.ActiveRevision = &active.Int64
	}
	return s, nil
}

// CreateStack inserts a stack. In CON10ER Cloud it is refused above the plan
// of the tenant (StackLimitError) and on a full cloud host (ErrCloudFull).
func (d *DB) CreateStack(ctx context.Context, s Stack) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if err := d.CheckStackRoom(ctx, tx, s.EnvironmentID, 1); err != nil {
			return err
		}
		return d.insertStack(ctx, tx, s)
	})
}

func (d *DB) insertStack(ctx context.Context, tx *sql.Tx, s Stack) error {
	_, err := tx.ExecContext(ctx, d.q(`INSERT INTO stacks (id, environment_id, name, created_at, created_by, draft_compose, draft_env,
		draft_version, draft_updated_at, draft_updated_by) VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`),
		s.ID, s.EnvironmentID, s.Name, micros(s.CreatedAt), s.CreatedBy, s.DraftCompose, s.DraftEnv, micros(s.CreatedAt), s.CreatedBy)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// GetStack returns one stack.
func (d *DB) GetStack(ctx context.Context, id string) (Stack, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanStack(d.QueryRowContext(ctx, d.q(`SELECT `+stackColumns+` FROM stacks WHERE id = ?`+cond), append([]any{id}, args...)...))
}

// ListStacks returns the stacks of an environment.
func (d *DB) ListStacks(ctx context.Context, envID string) ([]Stack, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+stackColumns+` FROM stacks WHERE environment_id = ? ORDER BY name`), envID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Stack
	for rows.Next() {
		s, err := scanStack(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SaveStackDraft updates the draft if version matches and returns the new version.
func (d *DB) SaveStackDraft(ctx context.Context, id, compose, env string, version int64, by string, at time.Time) (int64, error) {
	res, err := d.ExecContext(ctx, d.q(`UPDATE stacks SET draft_compose = ?, draft_env = ?, draft_version = draft_version + 1,
		draft_updated_at = ?, draft_updated_by = ? WHERE id = ? AND draft_version = ?`), compose, env, micros(at), by, id, version)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := d.GetStack(ctx, id); err != nil {
			return 0, err
		}
		return 0, ErrVersionConflict
	}
	return version + 1, nil
}

// DeleteStack removes a stack with revisions, secrets and operations.
func (d *DB) DeleteStack(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM stacks WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// AddStackRevision stores a new revision, makes it active and returns its number.
func (d *DB) AddStackRevision(ctx context.Context, r StackRevision) (int64, error) {
	var next int64
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		var maxRev sql.NullInt64
		if err := tx.QueryRowContext(ctx, d.q(`SELECT MAX(revision) FROM stack_revisions WHERE stack_id = ?`), r.StackID).Scan(&maxRev); err != nil {
			return err
		}
		next = maxRev.Int64 + 1
		if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO stack_revisions (stack_id, revision, compose, env, comment, created_at, created_by)
			VALUES (?, ?, ?, ?, ?, ?, ?)`), r.StackID, next, r.Compose, r.Env, r.Comment, micros(r.CreatedAt), r.CreatedBy); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`UPDATE stacks SET active_revision = ?, deployed_at = ? WHERE id = ?`), next, micros(r.CreatedAt), r.StackID)
		return err
	})
	return next, err
}

// ListStackRevisions returns revisions newest first (without content when brief).
func (d *DB) ListStackRevisions(ctx context.Context, stackID string) ([]StackRevision, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT stack_id, revision, compose, env, comment, created_at, created_by
		FROM stack_revisions WHERE stack_id = ? ORDER BY revision DESC`), stackID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []StackRevision
	for rows.Next() {
		var (
			r  StackRevision
			at int64
		)
		if err := rows.Scan(&r.StackID, &r.Revision, &r.Compose, &r.Env, &r.Comment, &at, &r.CreatedBy); err != nil {
			return nil, err
		}
		r.CreatedAt = fromMicros(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetStackRevision returns one revision.
func (d *DB) GetStackRevision(ctx context.Context, stackID string, rev int64) (StackRevision, error) {
	var (
		r  StackRevision
		at int64
	)
	err := d.QueryRowContext(ctx, d.q(`SELECT stack_id, revision, compose, env, comment, created_at, created_by
		FROM stack_revisions WHERE stack_id = ? AND revision = ?`), stackID, rev).
		Scan(&r.StackID, &r.Revision, &r.Compose, &r.Env, &r.Comment, &at, &r.CreatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	r.CreatedAt = fromMicros(at)
	return r, err
}

// SetStackSecret creates or replaces a secret.
func (d *DB) SetStackSecret(ctx context.Context, s StackSecret) error {
	if s.Value == nil {
		s.Value = []byte{}
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO stack_secrets (stack_id, name, value, vault_entry_id, vault_field, value_hash, updated_at,
		updated_by) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (stack_id, name) DO UPDATE SET value = excluded.value, vault_entry_id = excluded.vault_entry_id,
		vault_field = excluded.vault_field, value_hash = excluded.value_hash, updated_at = excluded.updated_at, updated_by = excluded.updated_by`),
		s.StackID, s.Name, s.Value, nullString(s.VaultEntryID), s.VaultField, s.ValueHash, micros(s.UpdatedAt), s.UpdatedBy)
	return err
}

// DeleteStackSecret removes a secret.
func (d *DB) DeleteStackSecret(ctx context.Context, stackID, name string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM stack_secrets WHERE stack_id = ? AND name = ?`), stackID, name)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// ListStackSecrets returns all secrets of a stack (encrypted values included).
func (d *DB) ListStackSecrets(ctx context.Context, stackID string) ([]StackSecret, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT stack_id, name, value, vault_entry_id, vault_field, value_hash, updated_at, updated_by
		FROM stack_secrets WHERE stack_id = ? ORDER BY name`), stackID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []StackSecret
	for rows.Next() {
		var (
			s     StackSecret
			entry sql.NullString
			at    int64
		)
		if err := rows.Scan(&s.StackID, &s.Name, &s.Value, &entry, &s.VaultField, &s.ValueHash, &at, &s.UpdatedBy); err != nil {
			return nil, err
		}
		s.VaultEntryID, s.UpdatedAt = entry.String, fromMicros(at)
		out = append(out, s)
	}
	return out, rows.Err()
}

// CreateStackOperation records a started operation.
func (d *DB) CreateStackOperation(ctx context.Context, o StackOperation) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO stack_operations (id, stack_id, kind, status, revision, started_at, started_by)
		VALUES (?, ?, ?, ?, ?, ?, ?)`), o.ID, o.StackID, o.Kind, o.Status, nullInt(o.Revision), micros(o.StartedAt), o.StartedBy)
	return err
}

// FinishStackOperation stores the result.
func (d *DB) FinishStackOperation(ctx context.Context, id, status, log string, revision *int64, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE stack_operations SET status = ?, log = ?, revision = COALESCE(?, revision), finished_at = ? WHERE id = ?`),
		status, log, nullInt(revision), micros(at), id)
	return err
}

// FailRunningOperations marks operations interrupted by a restart.
func (d *DB) FailRunningOperations(ctx context.Context, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE stack_operations SET status = 'failed', finished_at = ?,
		log = log || ? WHERE status = 'running'`), micros(at), "\n[abgebrochen: Server wurde neu gestartet]\n")
	return err
}

// ListStackOperations returns recent operations without logs.
func (d *DB) ListStackOperations(ctx context.Context, stackID string, limit int) ([]StackOperation, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT id, stack_id, kind, status, revision, started_at, finished_at, started_by, ''
		FROM stack_operations WHERE stack_id = ? ORDER BY started_at DESC LIMIT ?`), stackID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []StackOperation
	for rows.Next() {
		o, err := scanOperation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// GetStackOperation returns one operation with log.
func (d *DB) GetStackOperation(ctx context.Context, stackID, id string) (StackOperation, error) {
	return scanOperation(d.QueryRowContext(ctx, d.q(`SELECT id, stack_id, kind, status, revision, started_at, finished_at, started_by, log
		FROM stack_operations WHERE stack_id = ? AND id = ?`), stackID, id))
}

func scanOperation(row interface{ Scan(...any) error }) (StackOperation, error) {
	var (
		o        StackOperation
		rev, fin sql.NullInt64
		started  int64
	)
	err := row.Scan(&o.ID, &o.StackID, &o.Kind, &o.Status, &rev, &started, &fin, &o.StartedBy, &o.Log)
	if errors.Is(err, sql.ErrNoRows) {
		return o, ErrNotFound
	}
	if err != nil {
		return o, err
	}
	o.StartedAt, o.FinishedAt = fromMicros(started), fromNullMicros(fin)
	if rev.Valid {
		o.Revision = &rev.Int64
	}
	return o, nil
}

func nullInt(v *int64) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *v, Valid: true}
}
