-- +goose Up
-- Sign-in with the e-mail address (0.10.0): the address in force is the
-- login name. The username stays as internal column (set to the address
-- for new accounts) and, as a transition, still works in the same field:
-- for accounts created before this update until 90 days after
-- auth.email_login_since, for accounts without an address or with an
-- address shared by several accounts without a deadline.
-- password_change_required asks for a new password at the next sign-in
-- (set by an administrator who chose the first password).
ALTER TABLE users ADD COLUMN password_change_required BOOLEAN NOT NULL DEFAULT false;

-- Time of the switch (RFC 3339, UTC). Kept when it exists already.
INSERT INTO settings (key, value)
SELECT 'auth.email_login_since', to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
WHERE NOT EXISTS (SELECT 1 FROM settings WHERE key = 'auth.email_login_since');

-- Platform administrators get a one-time notice when local accounts existed.
INSERT INTO settings (key, value)
SELECT 'auth.email_login_notice', 'pending'
WHERE EXISTS (SELECT 1 FROM users WHERE kind = 'user' AND auth_source = 'local')
  AND NOT EXISTS (SELECT 1 FROM settings WHERE key = 'auth.email_login_notice');

-- +goose Down
DELETE FROM settings WHERE key LIKE 'auth.email_login_%';
ALTER TABLE users DROP COLUMN password_change_required;
