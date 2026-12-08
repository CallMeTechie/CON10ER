-- +goose Up
-- Git sources of stacks (M5). Secrets (tokens, private keys, webhook
-- secrets) are stored encrypted with the server's secret key.
CREATE TABLE git_credentials (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    kind        TEXT NOT NULL,
    username    TEXT NOT NULL DEFAULT '',
    secret      BLOB NOT NULL,
    public_key  TEXT NOT NULL DEFAULT '',
    known_hosts TEXT NOT NULL DEFAULT '',
    created_by  TEXT NOT NULL,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

-- synced_*_hash: SHA-256 of the draft as written by the last sync; a draft
-- that no longer matches has local changes that a sync must not overwrite.
CREATE TABLE stack_git (
    stack_id              TEXT PRIMARY KEY REFERENCES stacks(id) ON DELETE CASCADE,
    repo_url              TEXT NOT NULL,
    ref                   TEXT NOT NULL DEFAULT '',
    compose_path          TEXT NOT NULL DEFAULT 'compose.yaml',
    env_path              TEXT NOT NULL DEFAULT '',
    credential_id         TEXT REFERENCES git_credentials(id) ON DELETE SET NULL,
    auto_deploy           BOOLEAN NOT NULL DEFAULT 0,
    poll_interval_seconds INTEGER NOT NULL DEFAULT 0,
    webhook_secret        BLOB,
    last_commit           TEXT NOT NULL DEFAULT '',
    last_commit_message   TEXT NOT NULL DEFAULT '',
    last_checked_at       INTEGER,
    last_error            TEXT NOT NULL DEFAULT '',
    pending_commit        TEXT NOT NULL DEFAULT '',
    synced_commit         TEXT NOT NULL DEFAULT '',
    synced_compose_hash   TEXT NOT NULL DEFAULT '',
    synced_env_hash       TEXT NOT NULL DEFAULT '',
    deployed_commit       TEXT NOT NULL DEFAULT '',
    created_at            INTEGER NOT NULL,
    created_by            TEXT NOT NULL,
    updated_at            INTEGER NOT NULL,
    updated_by            TEXT NOT NULL DEFAULT ''
);
CREATE INDEX stack_git_credential ON stack_git (credential_id);
CREATE INDEX stack_git_poll ON stack_git (poll_interval_seconds);

-- Existing built-in roles get the new permissions (new installations get
-- them from auth.EnsureRoles).
INSERT INTO role_permissions (role, permission)
    SELECT name, 'git:read' FROM roles WHERE builtin AND name IN ('operator', 'deployer', 'viewer', 'auditor', 'assistant')
    ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
    SELECT name, 'git:manage' FROM roles WHERE builtin AND name IN ('operator', 'deployer')
    ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission IN ('git:read', 'git:manage');
DROP TABLE stack_git;
DROP TABLE git_credentials;
