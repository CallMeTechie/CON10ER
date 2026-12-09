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
}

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

const userColumns = `id, username, display_name, password_hash, role, kind, disabled, failed_logins,
	locked_until, last_login_at, created_at, updated_at, auth_source`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var (
		u                 User
		locked, lastLogin sql.NullInt64
		created, updated  int64
	)
	err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.PasswordHash, &u.Role, &u.Kind, &u.Disabled,
		&u.FailedLogins, &locked, &lastLogin, &created, &updated, &u.AuthSource)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	u.LockedUntil = fromNullMicros(locked)
	u.LastLoginAt = fromNullMicros(lastLogin)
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
	_, err := x.ExecContext(ctx, d.q(`INSERT INTO users (`+userColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		u.ID, u.Username, u.DisplayName, u.PasswordHash, u.Role, kindOrDefault(u.Kind), u.Disabled, u.FailedLogins,
		nullMicros(u.LockedUntil), nullMicros(u.LastLoginAt), micros(u.CreatedAt), micros(u.UpdatedAt), authSourceOrDefault(u.AuthSource))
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

// GetUser returns the user with the given ID.
func (d *DB) GetUser(ctx context.Context, id string) (User, error) {
	return scanUser(d.QueryRowContext(ctx, d.q(`SELECT `+userColumns+` FROM users WHERE id = ?`), id))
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
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+userColumns+` FROM users WHERE kind = ? OR ? = '' ORDER BY lower(username)`), kind, kind)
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
	res, err := d.ExecContext(ctx, d.q(`UPDATE users SET display_name = ?, password_hash = ?, role = ?,
		disabled = ?, failed_logins = ?, locked_until = ?, last_login_at = ?, updated_at = ? WHERE id = ?`),
		u.DisplayName, u.PasswordHash, u.Role, u.Disabled, u.FailedLogins, nullMicros(u.LockedUntil),
		nullMicros(u.LastLoginAt), micros(u.UpdatedAt), u.ID)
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
		res, err := tx.ExecContext(ctx, d.q(`DELETE FROM users WHERE id = ?`), id)
		if err != nil {
			return err
		}
		return mustAffect(res)
	})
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
