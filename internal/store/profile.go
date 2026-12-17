package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// UserProfile holds the fields a user changes on their own profile.
type UserProfile struct {
	DisplayName string
	Locale      string
	Timezone    string
	NotifyPrefs string
}

// UpdateUserProfile writes display name, language, time zone and e-mail
// notification choices of a user.
func (d *DB) UpdateUserProfile(ctx context.Context, id string, p UserProfile, at time.Time) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE users SET display_name = ?, locale = ?, timezone = ?, notify_prefs = ?, updated_at = ?
		WHERE id = ?`), p.DisplayName, p.Locale, p.Timezone, p.NotifyPrefs, micros(at), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// SetUserEmail sets the address in force, whether it is confirmed and the
// address waiting for confirmation. It returns ErrConflict when another
// account already uses the address.
func (d *DB) SetUserEmail(ctx context.Context, id, email string, verifiedAt *time.Time, pending string, at time.Time) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE users SET email = ?, email_verified_at = ?, pending_email = ?, updated_at = ? WHERE id = ?`),
		email, nullMicros(verifiedAt), pending, micros(at), id)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// GetUserByEmail returns the account whose address in force is email
// (case-insensitive), in every tenant.
func (d *DB) GetUserByEmail(ctx context.Context, email string) (User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return User{}, ErrNotFound
	}
	return scanUser(d.QueryRowContext(ctx, d.q(`SELECT `+userColumns+` FROM users WHERE lower(email) = ? AND email <> ''`), email))
}

// EmailInUse reports whether another account than exceptID uses email as
// its address in force.
func (d *DB) EmailInUse(ctx context.Context, email, exceptID string) (bool, error) {
	var n int
	err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM users WHERE lower(email) = ? AND email <> '' AND id <> ?`),
		strings.ToLower(strings.TrimSpace(email)), exceptID).Scan(&n)
	return n > 0, err
}

// ListUsersWithEmail returns the enabled people of every tenant that have a
// confirmed address.
func (d *DB) ListUsersWithEmail(ctx context.Context) ([]User, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+userColumns+` FROM users
		WHERE email <> '' AND email_verified_at IS NOT NULL AND disabled = ? AND kind = ? ORDER BY lower(username)`), false, UserKindUser)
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

// Purposes of e-mail tokens.
const (
	EmailTokenVerify = "verify"
	EmailTokenReset  = "reset"
)

// EmailToken is a one-time token sent by e-mail.
type EmailToken struct {
	ID        string
	UserID    string
	Purpose   string
	TokenHash string
	Email     string
	CreatedAt time.Time
	ExpiresAt time.Time
	UsedAt    *time.Time
}

// ReplaceEmailToken stores t and removes earlier tokens of the same user
// and purpose, so only the newest link works.
func (d *DB) ReplaceEmailToken(ctx context.Context, t EmailToken) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM user_email_tokens WHERE user_id = ? AND purpose = ?`), t.UserID, t.Purpose); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO user_email_tokens (id, user_id, purpose, token_hash, email, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`), t.ID, t.UserID, t.Purpose, t.TokenHash, t.Email, micros(t.CreatedAt), micros(t.ExpiresAt))
		return err
	})
}

// ConsumeEmailToken marks the unused, unexpired token with the hash and
// purpose as used and returns it. Any other case is ErrNotFound, so a
// token works exactly once.
func (d *DB) ConsumeEmailToken(ctx context.Context, hash, purpose string, now time.Time) (EmailToken, error) {
	var t EmailToken
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		var created, expires int64
		err := tx.QueryRowContext(ctx, d.q(`SELECT id, user_id, purpose, token_hash, email, created_at, expires_at
			FROM user_email_tokens WHERE token_hash = ? AND purpose = ? AND used_at IS NULL`), hash, purpose).
			Scan(&t.ID, &t.UserID, &t.Purpose, &t.TokenHash, &t.Email, &created, &expires)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		t.CreatedAt, t.ExpiresAt = fromMicros(created), fromMicros(expires)
		if !now.Before(t.ExpiresAt) {
			return ErrNotFound
		}
		res, err := tx.ExecContext(ctx, d.q(`UPDATE user_email_tokens SET used_at = ? WHERE id = ? AND used_at IS NULL`), micros(now), t.ID)
		if err != nil {
			return err
		}
		t.UsedAt = &now
		return mustAffect(res)
	})
	return t, err
}

// PeekEmailToken returns the unused, unexpired token with the hash and
// purpose without using it up.
func (d *DB) PeekEmailToken(ctx context.Context, hash, purpose string, now time.Time) (EmailToken, error) {
	var (
		t                EmailToken
		created, expires int64
	)
	err := d.QueryRowContext(ctx, d.q(`SELECT id, user_id, purpose, token_hash, email, created_at, expires_at
		FROM user_email_tokens WHERE token_hash = ? AND purpose = ? AND used_at IS NULL AND expires_at > ?`), hash, purpose, micros(now)).
		Scan(&t.ID, &t.UserID, &t.Purpose, &t.TokenHash, &t.Email, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	t.CreatedAt, t.ExpiresAt = fromMicros(created), fromMicros(expires)
	return t, err
}

// DeleteEmailTokens removes the tokens of a user and purpose ("" = all).
func (d *DB) DeleteEmailTokens(ctx context.Context, userID, purpose string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM user_email_tokens WHERE user_id = ? AND (purpose = ? OR ? = '')`), userID, purpose, purpose)
	return err
}

// DeleteExpiredEmailTokens removes tokens that ran out or were used before cutoff.
func (d *DB) DeleteExpiredEmailTokens(ctx context.Context, now time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM user_email_tokens WHERE expires_at <= ? OR used_at IS NOT NULL`), micros(now))
	return err
}

// Avatar is the stored profile picture of a user.
type Avatar struct {
	ContentType string
	Data        []byte
	UpdatedAt   time.Time
}

// SetUserAvatar stores (or with nil data removes) the avatar of a user.
func (d *DB) SetUserAvatar(ctx context.Context, userID string, a *Avatar, at time.Time) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM user_avatars WHERE user_id = ?`), userID); err != nil {
			return err
		}
		var avatarAt *time.Time
		if a != nil {
			if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO user_avatars (user_id, content_type, data, updated_at) VALUES (?, ?, ?, ?)`),
				userID, a.ContentType, a.Data, micros(at)); err != nil {
				return err
			}
			avatarAt = &at
		}
		res, err := tx.ExecContext(ctx, d.q(`UPDATE users SET avatar_at = ?, updated_at = ? WHERE id = ?`), nullMicros(avatarAt), micros(at), userID)
		if err != nil {
			return err
		}
		return mustAffect(res)
	})
}

// GetUserAvatar returns the avatar of a user.
func (d *DB) GetUserAvatar(ctx context.Context, userID string) (Avatar, error) {
	var (
		a  Avatar
		at int64
	)
	err := d.QueryRowContext(ctx, d.q(`SELECT content_type, data, updated_at FROM user_avatars WHERE user_id = ?`), userID).
		Scan(&a.ContentType, &a.Data, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	a.UpdatedAt = fromMicros(at)
	return a, err
}

// SeenDevice records a sign-in of a user from a device. It reports whether
// the device was new and whether the user had signed in from any device
// before.
func (d *DB) SeenDevice(ctx context.Context, userID, fingerprint, label string, at time.Time) (isNew, hadOthers bool, err error) {
	err = d.InTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM user_known_devices WHERE user_id = ?`), userID).Scan(&n); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, d.q(`UPDATE user_known_devices SET last_seen = ?, label = ? WHERE user_id = ? AND fingerprint = ?`),
			micros(at), label, userID, fingerprint)
		if err != nil {
			return err
		}
		if k, _ := res.RowsAffected(); k > 0 {
			return nil
		}
		isNew, hadOthers = true, n > 0
		_, err = tx.ExecContext(ctx, d.q(`INSERT INTO user_known_devices (user_id, fingerprint, label, first_seen, last_seen)
			VALUES (?, ?, ?, ?, ?)`), userID, fingerprint, label, micros(at), micros(at))
		return err
	})
	return isNew, hadOthers, err
}
