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
    limit_hosts       BIGINT NOT NULL,
    limit_users       BIGINT NOT NULL,
    limits_overridden BOOLEAN NOT NULL DEFAULT FALSE,
    state             TEXT NOT NULL,
    state_since       BIGINT NOT NULL,
    trial_ends_at     BIGINT,
    read_only_until   BIGINT,
    delete_at         BIGINT,
    admin_user_id     TEXT NOT NULL DEFAULT '',
    admin_email       TEXT NOT NULL DEFAULT '',
    reminded_7d_at    BIGINT,
    reminded_1d_at    BIGINT,
    trial_noticed_at  BIGINT,
    created_at        BIGINT NOT NULL,
    updated_at        BIGINT NOT NULL
);
CREATE INDEX cloud_tenants_state ON cloud_tenants (state);

-- Answers of the cloud API to requests with an Idempotency-Key: the same
-- key with the same body gets the same answer (kept one day).
CREATE TABLE cloud_idempotency (
    key        TEXT PRIMARY KEY,
    body_hash  TEXT NOT NULL,
    status     BIGINT NOT NULL,
    response   TEXT NOT NULL,
    created_at BIGINT NOT NULL
);

-- +goose Down
DROP TABLE cloud_idempotency;
DROP INDEX cloud_tenants_state;
DROP TABLE cloud_tenants;
ALTER TABLE tenants DROP COLUMN kind;
