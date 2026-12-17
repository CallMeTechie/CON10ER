-- +goose Up
-- User profile (0.4.2): e-mail address, language, time zone, avatar and
-- e-mail notification choices. email is unique per installation
-- (case-insensitive, '' = none); email_verified_at is set once the owner
-- confirmed it (or an administrator or the directory vouched for it).
-- pending_email is a new address that waits for confirmation: until then
-- the old one stays in force. notify_prefs is JSON ('' = defaults).
-- avatar_at is the time of the last avatar upload (NULL = initials).
ALTER TABLE users ADD COLUMN email TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN email_verified_at INTEGER;
ALTER TABLE users ADD COLUMN pending_email TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN locale TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN timezone TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN notify_prefs TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN avatar_at INTEGER;
CREATE UNIQUE INDEX users_email ON users (lower(email)) WHERE email <> '';

-- Avatars, re-encoded by the server (PNG, at most 256 × 256 pixels).
CREATE TABLE user_avatars (
    user_id      TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    content_type TEXT NOT NULL,
    data         BLOB NOT NULL,
    updated_at   INTEGER NOT NULL
);

-- One-time tokens sent by e-mail: purpose verify (confirm a new address,
-- 24 h) or reset (forgotten password, 1 h). Only the SHA-256 hash of the
-- token is stored; used_at makes it single-use.
CREATE TABLE user_email_tokens (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    purpose    TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    email      TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    used_at    INTEGER
);
CREATE INDEX user_email_tokens_user ON user_email_tokens (user_id, purpose);

-- Devices a user signed in from (hash of the browser signature), to warn
-- about sign-ins from unknown devices.
CREATE TABLE user_known_devices (
    user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    fingerprint TEXT NOT NULL,
    label       TEXT NOT NULL DEFAULT '',
    first_seen  INTEGER NOT NULL,
    last_seen   INTEGER NOT NULL,
    PRIMARY KEY (user_id, fingerprint)
);

-- +goose Down
DROP TABLE user_known_devices;
DROP INDEX user_email_tokens_user;
DROP TABLE user_email_tokens;
DROP TABLE user_avatars;
DROP INDEX users_email;
ALTER TABLE users DROP COLUMN avatar_at;
ALTER TABLE users DROP COLUMN notify_prefs;
ALTER TABLE users DROP COLUMN timezone;
ALTER TABLE users DROP COLUMN locale;
ALTER TABLE users DROP COLUMN pending_email;
ALTER TABLE users DROP COLUMN email_verified_at;
ALTER TABLE users DROP COLUMN email;
