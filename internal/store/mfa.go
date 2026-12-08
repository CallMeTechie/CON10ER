package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// TOTP is the TOTP state of a user.
type TOTP struct {
	Secret    string // sealed and base64-encoded; "" when not set up
	EnabledAt *time.Time
	LastStep  int64
}

// GetTOTP returns the TOTP state of a user.
func (d *DB) GetTOTP(ctx context.Context, userID string) (TOTP, error) {
	var (
		t       TOTP
		enabled sql.NullInt64
	)
	err := d.QueryRowContext(ctx, d.q(`SELECT totp_secret, totp_enabled_at, totp_last_step FROM users WHERE id = ?`), userID).
		Scan(&t.Secret, &enabled, &t.LastStep)
	if errors.Is(err, sql.ErrNoRows) {
		return TOTP{}, ErrNotFound
	}
	t.EnabledAt = fromNullMicros(enabled)
	return t, err
}

// SetTOTP stores the TOTP state of a user.
func (d *DB) SetTOTP(ctx context.Context, userID string, t TOTP) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE users SET totp_secret = ?, totp_enabled_at = ?, totp_last_step = ? WHERE id = ?`),
		t.Secret, nullMicros(t.EnabledAt), t.LastStep, userID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// AdvanceTOTPStep records a used time step; it fails with ErrConflict when
// the step (or a later one) was already used.
func (d *DB) AdvanceTOTPStep(ctx context.Context, userID string, step int64) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_last_step < ?`), step, userID, step)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrConflict
	}
	return nil
}

// SecondFactors counts the second factors of a user.
func (d *DB) SecondFactors(ctx context.Context, userID string) (totp bool, webauthn int, err error) {
	err = d.QueryRowContext(ctx, d.q(`SELECT totp_enabled_at IS NOT NULL,
		(SELECT COUNT(*) FROM webauthn_credentials WHERE user_id = ?) FROM users WHERE id = ?`), userID, userID).Scan(&totp, &webauthn)
	if errors.Is(err, sql.ErrNoRows) {
		return false, 0, ErrNotFound
	}
	return totp, webauthn, err
}

// ReplaceRecoveryCodes deletes all recovery codes of a user and stores new hashes.
func (d *DB) ReplaceRecoveryCodes(ctx context.Context, userID string, hashes []string) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM recovery_codes WHERE user_id = ?`), userID); err != nil {
			return err
		}
		for _, h := range hashes {
			if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)`), userID, h); err != nil {
				return err
			}
		}
		return nil
	})
}

// UseRecoveryCode marks an unused code as used; ErrNotFound if there is none.
func (d *DB) UseRecoveryCode(ctx context.Context, userID, hash string, at time.Time) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`),
		micros(at), userID, hash)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// CountRecoveryCodes returns the number of unused recovery codes.
func (d *DB) CountRecoveryCodes(ctx context.Context, userID string) (int, error) {
	var n int
	err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM recovery_codes WHERE user_id = ? AND used_at IS NULL`), userID).Scan(&n)
	return n, err
}

// WebAuthnCredential is a registered passkey or security key.
type WebAuthnCredential struct {
	ID           string
	UserID       string
	CredentialID string // base64url
	Name         string
	Data         string // JSON of the library's credential record
	CreatedAt    time.Time
	LastUsedAt   *time.Time
}

const waColumns = `id, user_id, credential_id, name, data, created_at, last_used_at`

func scanWebAuthn(row interface{ Scan(...any) error }) (WebAuthnCredential, error) {
	var (
		c       WebAuthnCredential
		created int64
		used    sql.NullInt64
	)
	err := row.Scan(&c.ID, &c.UserID, &c.CredentialID, &c.Name, &c.Data, &created, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return WebAuthnCredential{}, ErrNotFound
	}
	if err != nil {
		return WebAuthnCredential{}, err
	}
	c.CreatedAt, c.LastUsedAt = fromMicros(created), fromNullMicros(used)
	return c, nil
}

// CreateWebAuthnCredential stores a credential.
func (d *DB) CreateWebAuthnCredential(ctx context.Context, c WebAuthnCredential) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO webauthn_credentials (`+waColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		c.ID, c.UserID, c.CredentialID, c.Name, c.Data, micros(c.CreatedAt), nullMicros(c.LastUsedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// ListWebAuthnCredentials returns the credentials of a user, oldest first.
func (d *DB) ListWebAuthnCredentials(ctx context.Context, userID string) ([]WebAuthnCredential, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+waColumns+` FROM webauthn_credentials WHERE user_id = ? ORDER BY created_at, id`), userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []WebAuthnCredential{}
	for rows.Next() {
		c, err := scanWebAuthn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetWebAuthnCredential returns one credential of a user.
func (d *DB) GetWebAuthnCredential(ctx context.Context, userID, id string) (WebAuthnCredential, error) {
	return scanWebAuthn(d.QueryRowContext(ctx, d.q(`SELECT `+waColumns+` FROM webauthn_credentials WHERE user_id = ? AND id = ?`), userID, id))
}

// UpdateWebAuthnCredential writes name, data and last use.
func (d *DB) UpdateWebAuthnCredential(ctx context.Context, c WebAuthnCredential) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE webauthn_credentials SET name = ?, data = ?, last_used_at = ? WHERE id = ? AND user_id = ?`),
		c.Name, c.Data, nullMicros(c.LastUsedAt), c.ID, c.UserID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteWebAuthnCredential removes a credential of a user.
func (d *DB) DeleteWebAuthnCredential(ctx context.Context, userID, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM webauthn_credentials WHERE user_id = ? AND id = ?`), userID, id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// ResetMFA removes TOTP, WebAuthn credentials and recovery codes of a user.
func (d *DB) ResetMFA(ctx context.Context, userID string) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`UPDATE users SET totp_secret = '', totp_enabled_at = NULL WHERE id = ?`,
			`DELETE FROM webauthn_credentials WHERE user_id = ?`,
			`DELETE FROM recovery_codes WHERE user_id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, d.q(q), userID); err != nil {
				return err
			}
		}
		return nil
	})
}

// Challenge is short-lived server-side state of a sign-in step or ceremony.
type Challenge struct {
	ID        string
	Kind      string
	UserID    string
	Data      string
	Attempts  int
	ExpiresAt time.Time
}

// PutChallenge stores (or replaces) a challenge.
func (d *DB) PutChallenge(ctx context.Context, c Challenge) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM auth_challenges WHERE id = ?`), c.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO auth_challenges (id, kind, user_id, data, attempts, expires_at)
			VALUES (?, ?, ?, ?, ?, ?)`), c.ID, c.Kind, c.UserID, c.Data, c.Attempts, micros(c.ExpiresAt))
		return err
	})
}

// GetChallenge returns a challenge that has not expired at now.
func (d *DB) GetChallenge(ctx context.Context, id, kind string, now time.Time) (Challenge, error) {
	var (
		c   Challenge
		exp int64
	)
	err := d.QueryRowContext(ctx, d.q(`SELECT id, kind, user_id, data, attempts, expires_at FROM auth_challenges
		WHERE id = ? AND kind = ? AND expires_at > ?`), id, kind, micros(now)).Scan(&c.ID, &c.Kind, &c.UserID, &c.Data, &c.Attempts, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return Challenge{}, ErrNotFound
	}
	c.ExpiresAt = fromMicros(exp)
	return c, err
}

// UpdateChallenge writes data and attempts of a challenge.
func (d *DB) UpdateChallenge(ctx context.Context, c Challenge) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE auth_challenges SET data = ?, attempts = ? WHERE id = ?`), c.Data, c.Attempts, c.ID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteChallenge removes a challenge; ErrNotFound if it was already gone,
// so a challenge can be consumed only once.
func (d *DB) DeleteChallenge(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM auth_challenges WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteExpiredChallenges removes challenges that expired before now.
func (d *DB) DeleteExpiredChallenges(ctx context.Context, now time.Time) (int64, error) {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM auth_challenges WHERE expires_at <= ?`), micros(now))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
