package store

import (
	"context"
	"strings"
	"time"
)

// Sign-in with the e-mail address (0.10.0).

// Settings written by migration 00075.
const (
	// SettingEmailLoginSince is the time of the switch to sign-in with the
	// e-mail address (RFC 3339).
	SettingEmailLoginSince = "auth.email_login_since"
	// SettingEmailLoginNotice is "pending" while platform administrators
	// still get the one-time notice about the switch.
	SettingEmailLoginNotice = "auth.email_login_notice"
)

// EmailTokenInvite is the EmailToken purpose of invitations: the link sets the first password and
// confirms the address (7 days).
const EmailTokenInvite = "invite"

// EmailTokenRevert is the EmailToken purpose of the "Das war ich nicht" link sent to the old
// address after a change of the address (7 days).
const EmailTokenRevert = "revert"

// EmailLoginSince returns the time of the switch to sign-in with the
// e-mail address (zero when the setting is missing or broken).
func (d *DB) EmailLoginSince(ctx context.Context) (time.Time, error) {
	v, ok, err := d.LookupSetting(ctx, SettingEmailLoginSince)
	if err != nil || !ok {
		return time.Time{}, err
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(v))
	if err != nil {
		return time.Time{}, nil
	}
	return t.UTC(), nil
}

// UsersByLoginEmail returns the accounts of every tenant whose address in
// force equals email, ignoring case. More than one result means the
// address is shared and does not sign anybody in.
func (d *DB) UsersByLoginEmail(ctx context.Context, email string) ([]User, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return nil, nil
	}
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+userColumns+` FROM users WHERE email <> '' AND lower(email) = lower(?)`), email)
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

// UserEmail is the address of one account.
type UserEmail struct {
	ID       string
	TenantID string
	Email    string
}

// ListUserEmails returns the addresses in force of all people of every
// tenant (accounts without an address are left out).
func (d *DB) ListUserEmails(ctx context.Context) ([]UserEmail, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT id, tenant_id, email FROM users WHERE email <> '' AND kind = ?`), UserKindUser)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []UserEmail
	for rows.Next() {
		var e UserEmail
		if err := rows.Scan(&e.ID, &e.TenantID, &e.Email); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// FoldEmail is the form in which addresses are compared.
func FoldEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// DuplicateEmails returns the IDs of accounts that share their address with
// another account (compared without case), mapped to the folded address.
func (d *DB) DuplicateEmails(ctx context.Context) (map[string]string, error) {
	list, err := d.ListUserEmails(ctx)
	if err != nil {
		return nil, err
	}
	byMail := map[string][]string{}
	for _, e := range list {
		k := FoldEmail(e.Email)
		byMail[k] = append(byMail[k], e.ID)
	}
	out := map[string]string{}
	for k, ids := range byMail {
		if len(ids) > 1 {
			for _, id := range ids {
				out[id] = k
			}
		}
	}
	return out, nil
}

// UsernameTaken reports whether an account has the username (ignoring case).
func (d *DB) UsernameTaken(ctx context.Context, username string) (bool, error) {
	var n int
	err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM users WHERE lower(username) = lower(?)`), username).Scan(&n)
	return n > 0, err
}

// OpenEmailTokens returns, per user, the expiry of the newest unused token
// of a purpose (expired ones included).
func (d *DB) OpenEmailTokens(ctx context.Context, purpose string) (map[string]time.Time, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT user_id, expires_at FROM user_email_tokens WHERE purpose = ? AND used_at IS NULL`), purpose)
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
		if t := fromMicros(at); t.After(out[id]) {
			out[id] = t
		}
	}
	return out, rows.Err()
}
