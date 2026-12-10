-- +goose Up
-- Scan policies, exceptions and registry credentials (M17).

-- A scan policy decides per finding class whether a deploy only shows,
-- warns or is blocked. scope is "stack" (stack_id set), "label" (label is a
-- JSON array of selector terms) or "default" (exactly one). The most
-- specific enabled policy applies: stack before label before default.
-- Actions: show, warn, block. rescan_hours: scan again before a deploy when
-- the newest result is older (0 = never).
CREATE TABLE scan_policies (
    id               TEXT PRIMARY KEY,
    scope            TEXT NOT NULL,
    stack_id         TEXT REFERENCES stacks(id) ON DELETE CASCADE,
    label            TEXT NOT NULL DEFAULT '[]',
    enabled          BOOLEAN NOT NULL DEFAULT TRUE,
    critical_fixed   TEXT NOT NULL DEFAULT 'warn',
    critical_unfixed TEXT NOT NULL DEFAULT 'show',
    high_fixed       TEXT NOT NULL DEFAULT 'show',
    high_threshold   BIGINT NOT NULL DEFAULT 1,
    rescan_hours     BIGINT NOT NULL DEFAULT 24,
    admin_override   BOOLEAN NOT NULL DEFAULT TRUE,
    created_by       TEXT NOT NULL,
    created_at       BIGINT NOT NULL,
    updated_by       TEXT NOT NULL DEFAULT '',
    updated_at       BIGINT NOT NULL
);
CREATE UNIQUE INDEX scan_policies_stack ON scan_policies (stack_id) WHERE scope = 'stack';
CREATE UNIQUE INDEX scan_policies_label ON scan_policies (label) WHERE scope = 'label';
CREATE UNIQUE INDEX scan_policies_default ON scan_policies (scope) WHERE scope = 'default';

INSERT INTO scan_policies (id, scope, critical_fixed, critical_unfixed, high_fixed, high_threshold, rescan_hours,
    admin_override, created_by, created_at, updated_at)
VALUES ('default', 'default', 'warn', 'show', 'warn', 10, 0, TRUE, 'system', 0, 0);

-- An exception removes a finding (CVE in an image, optionally only in one
-- package) from the evaluation until expires_at. image is a reference; one
-- without tag covers every tag of the repository.
CREATE TABLE scan_exceptions (
    id         TEXT PRIMARY KEY,
    vuln_id    TEXT NOT NULL,
    image      TEXT NOT NULL,
    package    TEXT NOT NULL DEFAULT '',
    severity   TEXT NOT NULL DEFAULT '',
    reason     TEXT NOT NULL,
    expires_at BIGINT NOT NULL,
    created_by TEXT NOT NULL,
    created_at BIGINT NOT NULL,
    updated_by TEXT NOT NULL DEFAULT '',
    updated_at BIGINT NOT NULL
);
CREATE INDEX scan_exceptions_vuln ON scan_exceptions (vuln_id);

-- Registry credentials for image pulls and scanners. host may carry a path
-- prefix (ghcr.io/acme); the longest matching prefix wins. secret is
-- encrypted with the server's secret key; label scopes them to hosts (JSON
-- array of selector terms, empty = all hosts).
CREATE TABLE registry_credentials (
    id                TEXT PRIMARY KEY,
    host              TEXT NOT NULL UNIQUE,
    username          TEXT NOT NULL,
    secret            BYTEA NOT NULL,
    description       TEXT NOT NULL DEFAULT '',
    use_pulls         BOOLEAN NOT NULL DEFAULT TRUE,
    use_scans         BOOLEAN NOT NULL DEFAULT TRUE,
    label             TEXT NOT NULL DEFAULT '[]',
    ca_cert           TEXT NOT NULL DEFAULT '',
    ca_name           TEXT NOT NULL DEFAULT '',
    last_test_at      BIGINT,
    last_test_ok      BOOLEAN NOT NULL DEFAULT FALSE,
    last_test_message TEXT NOT NULL DEFAULT '',
    created_by        TEXT NOT NULL,
    created_at        BIGINT NOT NULL,
    updated_by        TEXT NOT NULL DEFAULT '',
    updated_at        BIGINT NOT NULL
);

-- +goose Down
DROP TABLE registry_credentials;
DROP TABLE scan_exceptions;
DROP TABLE scan_policies;
DELETE FROM role_permissions WHERE permission IN ('scan:policy', 'scan:override', 'registry:manage');
