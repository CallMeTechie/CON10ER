-- +goose Up
-- Tresor (0.5.0): every credential of a tenant in one place. Values are
-- write-only: secret is sealed with the server's secret key and no API
-- returns it. seal_aad is the additional data the value was sealed with
-- ('' = "vault/<id>"); entries taken over from the old tables keep the
-- binding they were sealed with until their value is replaced.
--
-- kind: token, userpass, ssh, registry, git or secret. auth_mode is
-- https or ssh for git. host is the registry host (optionally with a path
-- prefix) of registry entries. targets is a JSON array of host or
-- host:port the value may be sent to (enforced for the assistant and MCP,
-- not inside containers). ai_access: off, read or write. value_hash is a
-- keyed hash of the value (to find the same value in several places, ''
-- when unknown). origin names the table an entry was taken over from.
-- use_pulls, use_scans, host_label, ca_* and last_test_* are the registry
-- settings that used to live in registry_credentials.
CREATE TABLE vault_entries (
    id                   TEXT PRIMARY KEY,
    tenant_id            TEXT NOT NULL DEFAULT 'default',
    name                 TEXT NOT NULL,
    kind                 TEXT NOT NULL,
    auth_mode            TEXT NOT NULL DEFAULT '',
    username             TEXT NOT NULL DEFAULT '',
    secret               BLOB NOT NULL,
    seal_aad             TEXT NOT NULL DEFAULT '',
    value_hash           TEXT NOT NULL DEFAULT '',
    public_key           TEXT NOT NULL DEFAULT '',
    known_hosts          TEXT NOT NULL DEFAULT '',
    host                 TEXT NOT NULL DEFAULT '',
    description          TEXT NOT NULL DEFAULT '',
    targets              TEXT NOT NULL DEFAULT '[]',
    ai_access            TEXT NOT NULL DEFAULT 'off',
    write_needs_approval BOOLEAN NOT NULL DEFAULT 1,
    ai_for_builtin       BOOLEAN NOT NULL DEFAULT 1,
    ai_for_mcp           BOOLEAN NOT NULL DEFAULT 1,
    expires_at           INTEGER,
    remind_days          INTEGER NOT NULL DEFAULT 0,
    expiry_notified_at   INTEGER,
    use_pulls            BOOLEAN NOT NULL DEFAULT 1,
    use_scans            BOOLEAN NOT NULL DEFAULT 1,
    host_label           TEXT NOT NULL DEFAULT '[]',
    ca_cert              TEXT NOT NULL DEFAULT '',
    ca_name              TEXT NOT NULL DEFAULT '',
    last_test_at         INTEGER,
    last_test_ok         BOOLEAN NOT NULL DEFAULT 0,
    last_test_message    TEXT NOT NULL DEFAULT '',
    origin               TEXT NOT NULL DEFAULT '',
    value_changed_at     INTEGER NOT NULL,
    value_changed_by     TEXT NOT NULL DEFAULT '',
    last_used_at         INTEGER,
    created_by           TEXT NOT NULL,
    created_at           INTEGER NOT NULL,
    updated_by           TEXT NOT NULL DEFAULT '',
    updated_at           INTEGER NOT NULL
);
CREATE UNIQUE INDEX vault_entries_name ON vault_entries (tenant_id, name);
CREATE UNIQUE INDEX vault_entries_registry ON vault_entries (tenant_id, host) WHERE kind = 'registry';
CREATE INDEX vault_entries_kind ON vault_entries (tenant_id, kind);

-- Who used an entry for what. The value never appears here. actor_kind:
-- user, assistant, mcp, stack or system; mode: read, write or manage;
-- outcome: ok, blocked or failed.
CREATE TABLE vault_usage (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id     TEXT NOT NULL,
    entry_id      TEXT NOT NULL REFERENCES vault_entries(id) ON DELETE CASCADE,
    at            INTEGER NOT NULL,
    actor_kind    TEXT NOT NULL,
    actor_name    TEXT NOT NULL DEFAULT '',
    actor_detail  TEXT NOT NULL DEFAULT '',
    action        TEXT NOT NULL,
    mode          TEXT NOT NULL DEFAULT '',
    target        TEXT NOT NULL DEFAULT '',
    outcome       TEXT NOT NULL,
    reason        TEXT NOT NULL DEFAULT '',
    resource_type TEXT NOT NULL DEFAULT '',
    resource_id   TEXT NOT NULL DEFAULT '',
    resource_name TEXT NOT NULL DEFAULT ''
);
CREATE INDEX vault_usage_entry ON vault_usage (entry_id, at);
CREATE INDEX vault_usage_tenant ON vault_usage (tenant_id, at);

-- Git credentials become entries of kind git with the same id, so stacks
-- and app catalogs keep their reference.
INSERT INTO vault_entries (id, tenant_id, name, kind, auth_mode, username, secret, seal_aad, public_key, known_hosts,
    origin, value_changed_at, created_by, created_at, updated_at)
SELECT id, tenant_id, name, 'git', kind, username, secret, 'git-credential/' || id, public_key, known_hosts,
    'git', updated_at, created_by, created_at, updated_at
FROM git_credentials;

-- Registry credentials were instance-wide; entries belong to a tenant. The
-- tenant "default" gets them with the same id, every other tenant with
-- hosts a copy, so image pulls keep working everywhere. A name that a Git
-- entry already uses gets the suffix " (Registry)".
INSERT INTO vault_entries (id, tenant_id, name, kind, username, secret, seal_aad, host, description, targets,
    use_pulls, use_scans, host_label, ca_cert, ca_name, last_test_at, last_test_ok, last_test_message,
    origin, value_changed_at, created_by, created_at, updated_by, updated_at)
SELECT r.id || CASE WHEN t.id = 'default' THEN '' ELSE '-' || t.id END, t.id,
    CASE WHEN EXISTS (SELECT 1 FROM git_credentials g WHERE g.tenant_id = t.id AND g.name = r.host)
        THEN r.host || ' (Registry)' ELSE r.host END,
    'registry', r.username, r.secret, 'registry-credential/' || r.id, r.host, r.description,
    json_array(CASE WHEN instr(r.host, '/') > 0 THEN substr(r.host, 1, instr(r.host, '/') - 1) ELSE r.host END),
    r.use_pulls, r.use_scans, r.label, r.ca_cert, r.ca_name, r.last_test_at, r.last_test_ok, r.last_test_message,
    'registry', r.updated_at, r.created_by, r.created_at, r.updated_by, r.updated_at
FROM registry_credentials r
JOIN tenants t ON t.id = 'default' OR EXISTS (SELECT 1 FROM environments e WHERE e.tenant_id = t.id);

-- References to Git credentials now point to the vault. SQLite cannot
-- change a foreign key in place, so both tables are rebuilt.
CREATE TABLE stack_git_new (
    stack_id              TEXT PRIMARY KEY REFERENCES stacks(id) ON DELETE CASCADE,
    repo_url              TEXT NOT NULL,
    ref                   TEXT NOT NULL DEFAULT '',
    compose_path          TEXT NOT NULL DEFAULT 'compose.yaml',
    env_path              TEXT NOT NULL DEFAULT '',
    credential_id         TEXT REFERENCES vault_entries(id) ON DELETE SET NULL,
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
INSERT INTO stack_git_new SELECT stack_id, repo_url, ref, compose_path, env_path, credential_id, auto_deploy,
    poll_interval_seconds, webhook_secret, last_commit, last_commit_message, last_checked_at, last_error, pending_commit,
    synced_commit, synced_compose_hash, synced_env_hash, deployed_commit, created_at, created_by, updated_at, updated_by
FROM stack_git;
DROP TABLE stack_git;
ALTER TABLE stack_git_new RENAME TO stack_git;
CREATE INDEX stack_git_credential ON stack_git (credential_id);
CREATE INDEX stack_git_poll ON stack_git (poll_interval_seconds);

CREATE TABLE app_catalog_sources_new (
    id            TEXT PRIMARY KEY,
    tenant_id     TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name          TEXT NOT NULL,
    url           TEXT NOT NULL,
    ref           TEXT NOT NULL DEFAULT '',
    path          TEXT NOT NULL DEFAULT '',
    credential_id TEXT REFERENCES vault_entries(id) ON DELETE SET NULL,
    public_key    TEXT NOT NULL DEFAULT '',
    enabled       BOOLEAN NOT NULL DEFAULT 1,
    files         TEXT NOT NULL DEFAULT '',
    commit_id     TEXT NOT NULL DEFAULT '',
    fetched_at    INTEGER,
    signature     TEXT NOT NULL DEFAULT '',
    key_id        TEXT NOT NULL DEFAULT '',
    last_error    TEXT NOT NULL DEFAULT '',
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    updated_by    TEXT NOT NULL DEFAULT '',
    updated_at    INTEGER NOT NULL,
    UNIQUE (tenant_id, name)
);
INSERT INTO app_catalog_sources_new SELECT id, tenant_id, name, url, ref, path, credential_id, public_key, enabled, files,
    commit_id, fetched_at, signature, key_id, last_error, created_by, created_at, updated_by, updated_at
FROM app_catalog_sources;
DROP TABLE app_catalog_sources;
ALTER TABLE app_catalog_sources_new RENAME TO app_catalog_sources;

DROP TABLE git_credentials;
DROP TABLE registry_credentials;

-- +goose Down
-- Downgrades are not supported (restore the backup taken before the
-- upgrade); this restores the old tables for entries whose value is still
-- sealed the old way.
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
    updated_at  INTEGER NOT NULL,
    tenant_id   TEXT NOT NULL DEFAULT 'default'
);
INSERT INTO git_credentials (id, name, kind, username, secret, public_key, known_hosts, created_by, created_at, updated_at, tenant_id)
SELECT id, name, auth_mode, username, secret, public_key, known_hosts, created_by, created_at, updated_at, tenant_id
FROM vault_entries WHERE kind = 'git' AND seal_aad = 'git-credential/' || id;
CREATE TABLE registry_credentials (
    id                TEXT PRIMARY KEY,
    host              TEXT NOT NULL UNIQUE,
    username          TEXT NOT NULL,
    secret            BLOB NOT NULL,
    description       TEXT NOT NULL DEFAULT '',
    use_pulls         BOOLEAN NOT NULL DEFAULT 1,
    use_scans         BOOLEAN NOT NULL DEFAULT 1,
    label             TEXT NOT NULL DEFAULT '[]',
    ca_cert           TEXT NOT NULL DEFAULT '',
    ca_name           TEXT NOT NULL DEFAULT '',
    last_test_at      INTEGER,
    last_test_ok      BOOLEAN NOT NULL DEFAULT 0,
    last_test_message TEXT NOT NULL DEFAULT '',
    created_by        TEXT NOT NULL,
    created_at        INTEGER NOT NULL,
    updated_by        TEXT NOT NULL DEFAULT '',
    updated_at        INTEGER NOT NULL
);
INSERT INTO registry_credentials (id, host, username, secret, description, use_pulls, use_scans, label, ca_cert, ca_name,
    last_test_at, last_test_ok, last_test_message, created_by, created_at, updated_by, updated_at)
SELECT id, host, username, secret, description, use_pulls, use_scans, host_label, ca_cert, ca_name,
    last_test_at, last_test_ok, last_test_message, created_by, created_at, updated_by, updated_at
FROM vault_entries WHERE kind = 'registry' AND seal_aad = 'registry-credential/' || id;

CREATE TABLE stack_git_old (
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
INSERT INTO stack_git_old SELECT stack_id, repo_url, ref, compose_path, env_path,
    (SELECT id FROM git_credentials WHERE id = stack_git.credential_id), auto_deploy,
    poll_interval_seconds, webhook_secret, last_commit, last_commit_message, last_checked_at, last_error, pending_commit,
    synced_commit, synced_compose_hash, synced_env_hash, deployed_commit, created_at, created_by, updated_at, updated_by
FROM stack_git;
DROP TABLE stack_git;
ALTER TABLE stack_git_old RENAME TO stack_git;
CREATE INDEX stack_git_credential ON stack_git (credential_id);
CREATE INDEX stack_git_poll ON stack_git (poll_interval_seconds);

CREATE TABLE app_catalog_sources_old (
    id            TEXT PRIMARY KEY,
    tenant_id     TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name          TEXT NOT NULL,
    url           TEXT NOT NULL,
    ref           TEXT NOT NULL DEFAULT '',
    path          TEXT NOT NULL DEFAULT '',
    credential_id TEXT REFERENCES git_credentials(id) ON DELETE SET NULL,
    public_key    TEXT NOT NULL DEFAULT '',
    enabled       BOOLEAN NOT NULL DEFAULT 1,
    files         TEXT NOT NULL DEFAULT '',
    commit_id     TEXT NOT NULL DEFAULT '',
    fetched_at    INTEGER,
    signature     TEXT NOT NULL DEFAULT '',
    key_id        TEXT NOT NULL DEFAULT '',
    last_error    TEXT NOT NULL DEFAULT '',
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    updated_by    TEXT NOT NULL DEFAULT '',
    updated_at    INTEGER NOT NULL,
    UNIQUE (tenant_id, name)
);
INSERT INTO app_catalog_sources_old SELECT id, tenant_id, name, url, ref, path,
    (SELECT id FROM git_credentials WHERE id = app_catalog_sources.credential_id), public_key, enabled, files,
    commit_id, fetched_at, signature, key_id, last_error, created_by, created_at, updated_by, updated_at
FROM app_catalog_sources;
DROP TABLE app_catalog_sources;
ALTER TABLE app_catalog_sources_old RENAME TO app_catalog_sources;

DROP TABLE vault_usage;
DROP TABLE vault_entries;
