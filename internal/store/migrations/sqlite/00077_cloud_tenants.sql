-- +goose Up
-- CON10ER Cloud (0.11.0, switch CON10ER_CLOUD): tenants the shop creates for
-- cloud subscriptions. tenants.kind tells them apart ('standard' for every
-- tenant before, 'cloud'). cloud_tenants holds the plan, the limits (-1 =
-- unlimited; limits_overridden when the operator set them instead of the
-- plan), the state of the subscription and its dates (micro seconds) and
-- when reminders went out. The row stays after the tenant is deleted
-- (state deleted, tenant_id no longer in tenants), so the shop can still
-- read what happened to an external reference.
ALTER TABLE tenants ADD COLUMN kind TEXT NOT NULL DEFAULT 'standard';

CREATE TABLE cloud_tenants (
    tenant_id         TEXT PRIMARY KEY,
    slug              TEXT NOT NULL,
    name              TEXT NOT NULL,
    external_ref      TEXT NOT NULL UNIQUE,
    plan              TEXT NOT NULL,
    limit_hosts       INTEGER NOT NULL,
    limit_users       INTEGER NOT NULL,
    limits_overridden BOOLEAN NOT NULL DEFAULT 0,
    state             TEXT NOT NULL,
    state_since       INTEGER NOT NULL,
    trial_ends_at     INTEGER,
    read_only_until   INTEGER,
    delete_at         INTEGER,
    admin_user_id     TEXT NOT NULL DEFAULT '',
    admin_email       TEXT NOT NULL DEFAULT '',
    reminded_7d_at    INTEGER,
    reminded_1d_at    INTEGER,
    trial_noticed_at  INTEGER,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL
);
CREATE INDEX cloud_tenants_state ON cloud_tenants (state);

-- Answers of the cloud API to requests with an Idempotency-Key: the same
-- key with the same body gets the same answer (kept one day).
CREATE TABLE cloud_idempotency (
    key        TEXT PRIMARY KEY,
    body_hash  TEXT NOT NULL,
    status     INTEGER NOT NULL,
    response   TEXT NOT NULL,
    created_at INTEGER NOT NULL
);

-- +goose Down
DROP TABLE cloud_idempotency;
DROP INDEX cloud_tenants_state;
DROP TABLE cloud_tenants;
ALTER TABLE tenants DROP COLUMN kind;
