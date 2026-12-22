-- +goose Up
-- CON10ER Cloud by stacks (0.12.0): the plan limits stacks instead of hosts,
-- and stacks may run on hosts of the operator.
ALTER TABLE cloud_tenants RENAME COLUMN limit_hosts TO limit_stacks;

-- Environments of the operator that carry CON10ER Cloud. isolation is how
-- customers are kept away from the host ('userns' or 'runsc').
CREATE TABLE cloud_hosts (
    env_id     TEXT PRIMARY KEY REFERENCES environments (id),
    max_stacks BIGINT NOT NULL DEFAULT 50,
    drain      BOOLEAN NOT NULL DEFAULT FALSE,
    isolation  TEXT NOT NULL,
    created_at BIGINT NOT NULL,
    created_by TEXT NOT NULL DEFAULT ''
);

-- The place of a customer on one cloud host: a hidden environment of kind
-- 'cloud' that belongs to the customer. prefix starts the name of everything
-- the customer has on the host.
CREATE TABLE cloud_slots (
    env_id      TEXT PRIMARY KEY REFERENCES environments (id) ON DELETE CASCADE,
    host_env_id TEXT NOT NULL REFERENCES cloud_hosts (env_id),
    tenant_id   TEXT NOT NULL,
    prefix      TEXT NOT NULL,
    created_at  BIGINT NOT NULL,
    UNIQUE (tenant_id, host_env_id),
    UNIQUE (host_env_id, prefix)
);

-- Images a customer pulled in a slot: only these may be used there.
CREATE TABLE cloud_images (
    slot_env_id TEXT NOT NULL REFERENCES cloud_slots (env_id) ON DELETE CASCADE,
    ref         TEXT NOT NULL,
    image_id    TEXT NOT NULL,
    pulled_at   BIGINT NOT NULL,
    PRIMARY KEY (slot_env_id, ref, image_id)
);

-- Images that customers brought to a host. They stay on record when the
-- customer is gone, until they are removed from the host.
CREATE TABLE cloud_host_images (
    host_env_id TEXT NOT NULL REFERENCES cloud_hosts (env_id) ON DELETE CASCADE,
    image_id    TEXT NOT NULL,
    PRIMARY KEY (host_env_id, image_id)
);

-- What a customer takes on the disk of a host, as last measured.
CREATE TABLE cloud_usage (
    slot_env_id TEXT PRIMARY KEY REFERENCES cloud_slots (env_id) ON DELETE CASCADE,
    disk_mb     BIGINT NOT NULL,
    measured_at BIGINT NOT NULL
);

-- What still has to be removed: objects on a cloud host (kind 'objects',
-- project '' = everything with the prefix) or backups (kind 'backups').
-- Tried again until it is gone; survives the tenant.
CREATE TABLE cloud_cleanups (
    id            TEXT PRIMARY KEY,
    kind          TEXT NOT NULL,
    host_env_id   TEXT NOT NULL DEFAULT '',
    repository_id TEXT NOT NULL DEFAULT '',
    tenant_id     TEXT NOT NULL,
    label         TEXT NOT NULL,
    prefix        TEXT NOT NULL DEFAULT '',
    project       TEXT NOT NULL DEFAULT '',
    created_at    BIGINT NOT NULL,
    attempts      BIGINT NOT NULL DEFAULT 0,
    last_try_at   BIGINT,
    last_error    TEXT NOT NULL DEFAULT ''
);

-- Daily backups of the stacks in CON10ER Cloud.
CREATE TABLE cloud_backups (
    id            TEXT PRIMARY KEY,
    stack_id      TEXT NOT NULL,
    tenant_id     TEXT NOT NULL,
    repository_id TEXT NOT NULL,
    snapshot_id   TEXT NOT NULL DEFAULT '',
    volumes       TEXT NOT NULL DEFAULT '[]',
    status        TEXT NOT NULL,
    message       TEXT NOT NULL DEFAULT '',
    created_at    BIGINT NOT NULL
);
CREATE INDEX cloud_backups_stack ON cloud_backups (stack_id, created_at);
CREATE INDEX cloud_backups_tenant ON cloud_backups (tenant_id);

-- Every customer has a repository of their own in the operator's backup
-- target, with a random password (sealed). Kept until the backups are gone.
CREATE TABLE cloud_repos (
    tenant_id      TEXT NOT NULL,
    repository_id  TEXT NOT NULL,
    password       BYTEA NOT NULL,
    created_at     BIGINT NOT NULL,
    initialized_at BIGINT,
    PRIMARY KEY (tenant_id, repository_id)
);

-- Stacks that reached the upper limit of a stack.
CREATE TABLE cloud_notices (
    stack_id    TEXT NOT NULL REFERENCES stacks (id) ON DELETE CASCADE,
    kind        TEXT NOT NULL,
    value       DOUBLE PRECISION NOT NULL,
    limit_value DOUBLE PRECISION NOT NULL,
    since       BIGINT NOT NULL,
    seen_at     BIGINT NOT NULL,
    PRIMARY KEY (stack_id, kind)
);

-- Stacks in CON10ER Cloud whose owner wants no automatic address.
CREATE TABLE cloud_no_address (
    stack_id TEXT PRIMARY KEY REFERENCES stacks (id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE cloud_no_address;
DROP TABLE cloud_notices;
DROP TABLE cloud_repos;
DROP TABLE cloud_backups;
DROP TABLE cloud_cleanups;
DROP TABLE cloud_usage;
DROP TABLE cloud_host_images;
DROP TABLE cloud_images;
DELETE FROM environments WHERE kind = 'cloud';
DROP TABLE cloud_slots;
DROP TABLE cloud_hosts;
ALTER TABLE cloud_tenants RENAME COLUMN limit_stacks TO limit_hosts;
