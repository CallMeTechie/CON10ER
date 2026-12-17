package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Git credential kinds.
const (
	GitCredentialHTTPS = "https"
	GitCredentialSSH   = "ssh"
)

// GitCredential authenticates against Git repositories. Secret holds the
// encrypted token/password or SSH private key.
type GitCredential struct {
	ID         string
	Name       string
	Kind       string
	Username   string
	Secret     []byte
	PublicKey  string // SSH only, authorized_keys format
	KnownHosts string // SSH only, pinned host keys
	CreatedBy  string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

const gitCredentialColumns = `id, name, kind, username, secret, public_key, known_hosts, created_by, created_at, updated_at` //nolint:gosec // G101: column list, not a credential

func scanGitCredential(row interface{ Scan(...any) error }) (GitCredential, error) {
	var (
		c                GitCredential
		created, updated int64
	)
	err := row.Scan(&c.ID, &c.Name, &c.Kind, &c.Username, &c.Secret, &c.PublicKey, &c.KnownHosts, &c.CreatedBy, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	c.CreatedAt, c.UpdatedAt = fromMicros(created), fromMicros(updated)
	return c, err
}

// CreateGitCredential inserts a credential.
func (d *DB) CreateGitCredential(ctx context.Context, c GitCredential) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO git_credentials (`+gitCredentialColumns+`, tenant_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		c.ID, c.Name, c.Kind, c.Username, c.Secret, c.PublicKey, c.KnownHosts, c.CreatedBy, micros(c.CreatedAt), micros(c.UpdatedAt), tenantOf(ctx))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// GetGitCredential returns one credential.
func (d *DB) GetGitCredential(ctx context.Context, id string) (GitCredential, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanGitCredential(d.QueryRowContext(ctx, d.q(`SELECT `+gitCredentialColumns+` FROM git_credentials WHERE id = ?`+cond), append([]any{id}, args...)...))
}

// ListGitCredentials returns all credentials ordered by name.
func (d *DB) ListGitCredentials(ctx context.Context) ([]GitCredential, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+gitCredentialColumns+` FROM git_credentials WHERE 1 = 1`+cond+` ORDER BY name`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []GitCredential
	for rows.Next() {
		c, err := scanGitCredential(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpdateGitCredential replaces the editable fields (name, username, secret,
// public key, known hosts, updated_at).
func (d *DB) UpdateGitCredential(ctx context.Context, c GitCredential) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE git_credentials SET name = ?, username = ?, secret = ?, public_key = ?, known_hosts = ?,
		updated_at = ? WHERE id = ?`), c.Name, c.Username, c.Secret, c.PublicKey, c.KnownHosts, micros(c.UpdatedAt), c.ID)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteGitCredential removes a credential; stacks using it lose the reference.
func (d *DB) DeleteGitCredential(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM git_credentials WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// GitCredentialUsage returns how many stacks use each credential.
func (d *DB) GitCredentialUsage(ctx context.Context) (map[string]int, error) {
	rows, err := d.QueryContext(ctx, `SELECT credential_id, COUNT(*) FROM stack_git WHERE credential_id IS NOT NULL GROUP BY credential_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var (
			id string
			n  int
		)
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// StackGit is the Git source of a stack together with its sync state.
type StackGit struct {
	StackID             string
	RepoURL             string
	Ref                 string // branch or tag; "" = default branch
	ComposePath         string
	EnvPath             string // "" = the .env stays local
	CredentialID        string // "" = anonymous
	AutoDeploy          bool
	PollIntervalSeconds int
	WebhookSecret       []byte // encrypted; nil = webhook disabled

	LastCommit        string // last commit seen on the remote
	LastCommitMessage string
	LastCheckedAt     *time.Time
	LastError         string
	PendingCommit     string // fetched commit not taken into the draft (local changes)
	SyncedCommit      string // commit the draft was last written from
	SyncedComposeHash string
	SyncedEnvHash     string
	DeployedCommit    string // commit of the last deploy started from Git

	CreatedAt time.Time
	CreatedBy string
	UpdatedAt time.Time
	UpdatedBy string
}

const stackGitColumns = `stack_id, repo_url, ref, compose_path, env_path, credential_id, auto_deploy, poll_interval_seconds,
	webhook_secret, last_commit, last_commit_message, last_checked_at, last_error, pending_commit, synced_commit,
	synced_compose_hash, synced_env_hash, deployed_commit, created_at, created_by, updated_at, updated_by`

func scanStackGit(row interface{ Scan(...any) error }) (StackGit, error) {
	var (
		g                StackGit
		cred             sql.NullString
		checked          sql.NullInt64
		created, updated int64
	)
	err := row.Scan(&g.StackID, &g.RepoURL, &g.Ref, &g.ComposePath, &g.EnvPath, &cred, &g.AutoDeploy, &g.PollIntervalSeconds,
		&g.WebhookSecret, &g.LastCommit, &g.LastCommitMessage, &checked, &g.LastError, &g.PendingCommit, &g.SyncedCommit,
		&g.SyncedComposeHash, &g.SyncedEnvHash, &g.DeployedCommit, &created, &g.CreatedBy, &updated, &g.UpdatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	if err != nil {
		return g, err
	}
	g.CredentialID = cred.String
	g.LastCheckedAt, g.CreatedAt, g.UpdatedAt = fromNullMicros(checked), fromMicros(created), fromMicros(updated)
	if len(g.WebhookSecret) == 0 {
		g.WebhookSecret = nil
	}
	return g, nil
}

func nullString(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

// GetStackGit returns the Git source of a stack.
func (d *DB) GetStackGit(ctx context.Context, stackID string) (StackGit, error) {
	return scanStackGit(d.QueryRowContext(ctx, d.q(`SELECT `+stackGitColumns+` FROM stack_git WHERE stack_id = ?`), stackID))
}

// PutStackGit creates or replaces the configuration of a stack's Git source.
// When reset is set, the sync state (commits, errors) is cleared, e.g.
// because the repository or ref changed. The webhook secret is kept.
func (d *DB) PutStackGit(ctx context.Context, g StackGit, reset bool) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO stack_git (stack_id, repo_url, ref, compose_path, env_path, credential_id, auto_deploy,
		poll_interval_seconds, created_at, created_by, updated_at, updated_by) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (stack_id) DO UPDATE SET repo_url = excluded.repo_url, ref = excluded.ref, compose_path = excluded.compose_path,
		env_path = excluded.env_path, credential_id = excluded.credential_id, auto_deploy = excluded.auto_deploy,
		poll_interval_seconds = excluded.poll_interval_seconds, updated_at = excluded.updated_at, updated_by = excluded.updated_by`),
		g.StackID, g.RepoURL, g.Ref, g.ComposePath, g.EnvPath, nullString(g.CredentialID), g.AutoDeploy, g.PollIntervalSeconds,
		micros(g.UpdatedAt), g.UpdatedBy, micros(g.UpdatedAt), g.UpdatedBy)
	if err != nil || !reset {
		return err
	}
	_, err = d.ExecContext(ctx, d.q(`UPDATE stack_git SET last_commit = '', last_commit_message = '', last_error = '', pending_commit = '',
		last_checked_at = NULL WHERE stack_id = ?`), g.StackID)
	return err
}

// DeleteStackGit disconnects a stack from Git.
func (d *DB) DeleteStackGit(ctx context.Context, stackID string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM stack_git WHERE stack_id = ?`), stackID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// SetStackGitWebhookSecret stores (or with nil removes) the encrypted webhook secret.
func (d *DB) SetStackGitWebhookSecret(ctx context.Context, stackID string, secret []byte, at time.Time, by string) error {
	var v any = secret
	if secret == nil {
		v = nil
	}
	res, err := d.ExecContext(ctx, d.q(`UPDATE stack_git SET webhook_secret = ?, updated_at = ?, updated_by = ? WHERE stack_id = ?`),
		v, micros(at), by, stackID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// GitCheck is the result of looking at the remote.
type GitCheck struct {
	Commit        string // "" keeps the stored last commit (failed check)
	Message       string // "" keeps the stored message
	Error         string
	PendingCommit *string // nil keeps the stored value
	At            time.Time
}

// RecordStackGitCheck stores the outcome of a remote check or fetch.
func (d *DB) RecordStackGitCheck(ctx context.Context, stackID string, c GitCheck) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE stack_git SET
		last_commit = CASE WHEN ? = '' THEN last_commit ELSE ? END,
		last_commit_message = CASE WHEN ? = '' THEN last_commit_message ELSE ? END,
		last_error = ?, last_checked_at = ?,
		pending_commit = COALESCE(?, pending_commit) WHERE stack_id = ?`),
		c.Commit, c.Commit, c.Message, c.Message, c.Error, micros(c.At), nullStringPtr(c.PendingCommit), stackID)
	return err
}

func nullStringPtr(s *string) sql.NullString {
	if s == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *s, Valid: true}
}

// MarkStackGitSynced records that the draft now holds the content of commit.
func (d *DB) MarkStackGitSynced(ctx context.Context, stackID, commit, composeHash, envHash string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE stack_git SET synced_commit = ?, synced_compose_hash = ?, synced_env_hash = ?,
		pending_commit = '' WHERE stack_id = ?`), commit, composeHash, envHash, stackID)
	return err
}

// SetStackGitDeployed records the commit of a deploy started from Git.
func (d *DB) SetStackGitDeployed(ctx context.Context, stackID, commit string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE stack_git SET deployed_commit = ? WHERE stack_id = ?`), commit, stackID)
	return err
}

// ListDueStackGit returns Git sources with polling enabled whose interval
// has passed at now.
func (d *DB) ListDueStackGit(ctx context.Context, now time.Time) ([]StackGit, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+stackGitColumns+` FROM stack_git WHERE poll_interval_seconds > 0
		AND (last_checked_at IS NULL OR last_checked_at + poll_interval_seconds * 1000000 <= ?) ORDER BY last_checked_at`), micros(now))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []StackGit
	for rows.Next() {
		g, err := scanStackGit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
