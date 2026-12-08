-- +goose Up
ALTER TABLE environments ADD COLUMN agent_cert_serial TEXT NOT NULL DEFAULT '';
ALTER TABLE environments ADD COLUMN agent_cert_expires_at INTEGER;
ALTER TABLE environments ADD COLUMN enroll_token_hash TEXT;
ALTER TABLE environments ADD COLUMN enroll_expires_at INTEGER;
ALTER TABLE environments ADD COLUMN last_seen_at INTEGER;
ALTER TABLE environments ADD COLUMN agent_version TEXT NOT NULL DEFAULT '';
ALTER TABLE environments ADD COLUMN hostname TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX environments_enroll_token ON environments (enroll_token_hash) WHERE enroll_token_hash IS NOT NULL;

CREATE TABLE terminal_sessions (
    id             TEXT PRIMARY KEY,
    user_id        TEXT NOT NULL,
    username       TEXT NOT NULL,
    environment_id TEXT NOT NULL,
    container_id   TEXT NOT NULL,
    container_name TEXT NOT NULL DEFAULT '',
    command        TEXT NOT NULL DEFAULT '',
    started_at     INTEGER NOT NULL,
    ended_at       INTEGER,
    exit_code      INTEGER,
    recording      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX terminal_sessions_started ON terminal_sessions (started_at);

-- +goose Down
DROP TABLE terminal_sessions;
DROP INDEX environments_enroll_token;
ALTER TABLE environments DROP COLUMN hostname;
ALTER TABLE environments DROP COLUMN agent_version;
ALTER TABLE environments DROP COLUMN last_seen_at;
ALTER TABLE environments DROP COLUMN enroll_expires_at;
ALTER TABLE environments DROP COLUMN enroll_token_hash;
ALTER TABLE environments DROP COLUMN agent_cert_expires_at;
ALTER TABLE environments DROP COLUMN agent_cert_serial;
