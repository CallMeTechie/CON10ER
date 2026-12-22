package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// User is a local user account.
type User struct {
	ID           string
	Username     string
	DisplayName  string
	PasswordHash string
	Role         string
	Kind         string // UserKindUser or UserKindService
	Disabled     bool
	FailedLogins int
	LockedUntil  *time.Time
	LastLoginAt  *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
	// AuthSource is AuthSourceLocal or AuthSourceExternal (created on first
	// sign-in through an identity provider, without password).
	AuthSource string
	// TenantID is the home tenant of the user.
	TenantID string
	// CanApprove allows the user to grant four-eyes approvals (set by an administrator).
	CanApprove bool

	// Profile (0.4.2). Email is the address in force ("" = none);
	// EmailVerifiedAt is set once it was confirmed. PendingEmail waits for
	// confirmation. Locale is "de", "en" or "" (browser), Timezone an IANA
	// name or "". NotifyPrefs is JSON ("" = defaults). AvatarAt is the time
	// of the last avatar upload (nil = initials).
	Email           string
	EmailVerifiedAt *time.Time
	PendingEmail    string
	Locale          string
	Timezone        string
	NotifyPrefs     string
	AvatarAt        *time.Time

	// PasswordChangeRequired asks for a new password at the next sign-in (0.10.0).
	PasswordChangeRequired bool
}

// LoginName returns the name the user signs in with: the address in force,
// or the old username for accounts without one.
func (u User) LoginName() string {
	if u.Email != "" {
		return u.Email
	}
	return u.Username
}

// EmailVerified reports whether the user has a confirmed address.
func (u User) EmailVerified() bool { return u.Email != "" && u.EmailVerifiedAt != nil }

// Authentication sources of users.
const (
	AuthSourceLocal    = "local"
	AuthSourceExternal = "external"
)

// User kinds.
const (
	UserKindUser    = "user"
	UserKindService = "service"
)

const userInsertColumns = `id, username, display_name, password_hash, role, kind, disabled, failed_logins,
	locked_until, last_login_at, created_at, updated_at, auth_source, tenant_id, can_approve, password_change_required`

const userColumns = userInsertColumns + `, email, email_verified_at, pending_email, locale, timezone, notify_prefs, avatar_at`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var (
		u                 User
		locked, lastLogin sql.NullInt64
		verified, avatar  sql.NullInt64
		created, updated  int64
	)
	err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.PasswordHash, &u.Role, &u.Kind, &u.Disabled,
		&u.FailedLogins, &locked, &lastLogin, &created, &updated, &u.AuthSource, &u.TenantID, &u.CanApprove, &u.PasswordChangeRequired,
		&u.Email, &verified, &u.PendingEmail, &u.Locale, &u.Timezone, &u.NotifyPrefs, &avatar)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	u.LockedUntil = fromNullMicros(locked)
	u.LastLoginAt = fromNullMicros(lastLogin)
	u.EmailVerifiedAt = fromNullMicros(verified)
	u.AvatarAt = fromNullMicros(avatar)
	u.CreatedAt = fromMicros(created)
	u.UpdatedAt = fromMicros(updated)
	return u, nil
}

// CountUsers returns the number of users.
func (d *DB) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := d.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// CreateUser inserts a user. ID, CreatedAt and UpdatedAt must be set.
func (d *DB) CreateUser(ctx context.Context, u User) error {
	return d.createUser(ctx, d.DB, u)
}

func (d *DB) createUser(ctx context.Context, x querier, u User) error {
	tenant := u.TenantID
	if tenant == "" {
		tenant = tenantOf(ctx)
	}
	_, err := x.ExecContext(ctx, d.q(`INSERT INTO users (`+userInsertColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		u.ID, u.Username, u.DisplayName, u.PasswordHash, u.Role, kindOrDefault(u.Kind), u.Disabled, u.FailedLogins,
		nullMicros(u.LockedUntil), nullMicros(u.LastLoginAt), micros(u.CreatedAt), micros(u.UpdatedAt), authSourceOrDefault(u.AuthSource),
		tenant, u.CanApprove, u.PasswordChangeRequired)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// CreateFirstUser inserts u only if no user exists yet. It returns ErrConflict otherwise.
func (d *DB) CreateFirstUser(ctx context.Context, u User) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrConflict
		}
		return d.createUser(ctx, tx, u)
	})
}

// GetUser returns the user with the given ID (in a tenant scope only users of that tenant).
func (d *DB) GetUser(ctx context.Context, id string) (User, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanUser(d.QueryRowContext(ctx, d.q(`SELECT `+userColumns+` FROM users WHERE id = ?`+cond), append([]any{id}, args...)...))
}

// GetUserByUsername returns the user with the given name (case-insensitive).
func (d *DB) GetUserByUsername(ctx context.Context, username string) (User, error) {
	return scanUser(d.QueryRowContext(ctx, d.q(`SELECT `+userColumns+` FROM users WHERE lower(username) = ?`),
		strings.ToLower(username)))
}

func authSourceOrDefault(s string) string {
	if s == "" {
		return AuthSourceLocal
	}
	return s
}

func kindOrDefault(k string) string {
	if k == "" {
		return UserKindUser
	}
	return k
}

// ListUsers returns all users of a kind ("" for all) ordered by username.
func (d *DB) ListUsers(ctx context.Context, kind string) ([]User, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+userColumns+` FROM users WHERE (kind = ? OR ? = '')`+cond+` ORDER BY lower(username)`),
		append([]any{kind, kind}, args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UpdateUser writes the mutable fields of u.
func (d *DB) UpdateUser(ctx context.Context, u User) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`UPDATE users SET display_name = ?, password_hash = ?, role = ?,
		disabled = ?, failed_logins = ?, locked_until = ?, last_login_at = ?, updated_at = ?, password_change_required = ?
		WHERE id = ?`+cond),
		append([]any{u.DisplayName, u.PasswordHash, u.Role, u.Disabled, u.FailedLogins, nullMicros(u.LockedUntil),
			nullMicros(u.LastLoginAt), micros(u.UpdatedAt), u.PasswordChangeRequired, u.ID}, args...)...)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteUser removes a user, their role bindings and, through foreign keys,
// their sessions and group memberships.
func (d *DB) DeleteUser(ctx context.Context, id string) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM role_bindings WHERE subject_type = ? AND subject_id = ?`), SubjectUser, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM user_notices WHERE user_id = ?`), id); err != nil {
			return err
		}
		cond, args := tenantCond(ctx, "tenant_id")
		res, err := tx.ExecContext(ctx, d.q(`DELETE FROM users WHERE id = ?`+cond), append([]any{id}, args...)...)
		if err != nil {
			return err
		}
		return mustAffect(res)
	})
}

// SetUserCanApprove sets whether a user may grant four-eyes approvals.
func (d *DB) SetUserCanApprove(ctx context.Context, id string, on bool, at time.Time) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`UPDATE users SET can_approve = ?, updated_at = ? WHERE id = ?`+cond),
		append([]any{on, micros(at), id}, args...)...)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// SetUserTenant moves a user to another home tenant. Bindings of the user
// in the old tenant and links to its sign-in providers are removed, global
// bindings stay.
func (d *DB) SetUserTenant(ctx context.Context, id, tenantID string, at time.Time) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, d.q(`UPDATE users SET tenant_id = ?, updated_at = ? WHERE id = ?`), tenantID, micros(at), id)
		if err != nil {
			return err
		}
		if err := mustAffect(res); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM user_group_members WHERE user_id = ?
			AND group_id IN (SELECT id FROM user_groups WHERE tenant_id <> ?)`), id, tenantID); err != nil {
			return err
		}
		// The sign-in provider of the old tenant no longer signs this person in.
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM user_identities WHERE user_id = ?
			AND provider_id IN (SELECT id FROM identity_providers WHERE tenant_id <> '' AND tenant_id <> ?)`), id, tenantID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, d.q(`DELETE FROM role_bindings WHERE subject_type = ? AND subject_id = ? AND tenant_id <> '' AND tenant_id <> ?`),
			SubjectUser, id, tenantID)
		return err
	})
}

// ListApprovers returns the enabled people of a tenant who may grant four-eyes approvals.
func (d *DB) ListApprovers(ctx context.Context, tenantID string) ([]User, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+userColumns+` FROM users WHERE can_approve = ? AND disabled = ? AND kind = ?
		AND (tenant_id = ? OR id IN (SELECT subject_id FROM role_bindings WHERE subject_type = 'user' AND tenant_id = '' AND environment_id = ''))
		ORDER BY lower(username)`), true, false, UserKindUser, tenantID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CountActiveRole returns the number of enabled users with the given role.
func (d *DB) CountActiveRole(ctx context.Context, role string) (int, error) {
	var n int
	err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM users WHERE role = ? AND disabled = ? AND kind = ?`), role, false, UserKindUser).Scan(&n)
	return n, err
}

func mustAffect(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
