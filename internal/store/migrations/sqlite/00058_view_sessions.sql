-- +goose Up
-- "Ansicht übernehmen" (0.6.0): an operator (or a provider administrator)
-- sees the installation as a tenant administrator, a user or a provider for
-- a limited time. A view is bound to the operator's own session: it only
-- takes effect on requests of that session and ends with it.
CREATE TABLE view_sessions (
    id                  TEXT PRIMARY KEY,
    operator_id         TEXT NOT NULL,
    operator_name       TEXT NOT NULL DEFAULT '',
    operator_session_id TEXT NOT NULL,
    kind                TEXT NOT NULL,
    tenant_id           TEXT NOT NULL,
    active_tenant_id    TEXT NOT NULL DEFAULT '',
    target_user_id      TEXT NOT NULL DEFAULT '',
    target_name         TEXT NOT NULL DEFAULT '',
    mode                TEXT NOT NULL,
    reason              TEXT NOT NULL DEFAULT '',
    notify_user         BOOLEAN NOT NULL DEFAULT 0,
    notify_admins       BOOLEAN NOT NULL DEFAULT 0,
    started_at          INTEGER NOT NULL,
    expires_at          INTEGER NOT NULL,
    confirmed_at        INTEGER,
    ended_at            INTEGER,
    end_reason          TEXT NOT NULL DEFAULT '',
    ended_by            TEXT NOT NULL DEFAULT ''
);
CREATE INDEX view_sessions_session ON view_sessions (operator_session_id);
CREATE INDEX view_sessions_open ON view_sessions (ended_at, expires_at);

-- +goose Down
DROP TABLE view_sessions;
