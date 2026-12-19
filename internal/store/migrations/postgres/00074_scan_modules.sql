-- +goose Up
-- Sellable scanner modules (0.9.0): secret scan, configuration check,
-- host check (CIS Docker Benchmark) and SBOM with licences. The image
-- vulnerability scan (scan_runs) stays the base module.

-- One run of a module against one target: a stack, an image or a host.
-- status: running, succeeded, failed, unchecked (the quota was empty and
-- the deploy went on without a check). source: manual, deploy, schedule,
-- assistant. The counters are the findings by severity (host check: the
-- failed and warned checks).
CREATE TABLE module_scan_runs (
    id             TEXT PRIMARY KEY,
    tenant_id      TEXT NOT NULL DEFAULT 'default',
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    module         TEXT NOT NULL,
    target_kind    TEXT NOT NULL,
    target_id      TEXT NOT NULL DEFAULT '',
    target_name    TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL,
    source         TEXT NOT NULL DEFAULT 'manual',
    job_id         TEXT NOT NULL DEFAULT '',
    tool           TEXT NOT NULL DEFAULT '',
    tool_version   TEXT NOT NULL DEFAULT '',
    started_at     BIGINT NOT NULL,
    finished_at    BIGINT,
    total          BIGINT NOT NULL DEFAULT 0,
    critical       BIGINT NOT NULL DEFAULT 0,
    high           BIGINT NOT NULL DEFAULT 0,
    medium         BIGINT NOT NULL DEFAULT 0,
    low            BIGINT NOT NULL DEFAULT 0,
    summary        TEXT NOT NULL DEFAULT '{}',
    error          TEXT NOT NULL DEFAULT '',
    created_by     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX module_scan_runs_target ON module_scan_runs (environment_id, module, target_id, started_at);
CREATE INDEX module_scan_runs_tenant ON module_scan_runs (tenant_id, module, started_at);

-- A finding of a module run. Secret values are never stored: detail holds
-- only the start, the end and the length of a value. result is the outcome
-- of a host check (pass, warn, fail, info, na); fingerprint identifies the
-- same finding across runs (false alarms, exceptions).
CREATE TABLE module_findings (
    run_id        TEXT NOT NULL REFERENCES module_scan_runs(id) ON DELETE CASCADE,
    seq           BIGINT NOT NULL,
    rule_id       TEXT NOT NULL,
    severity      TEXT NOT NULL,
    severity_rank BIGINT NOT NULL,
    result        TEXT NOT NULL DEFAULT '',
    title         TEXT NOT NULL,
    section       TEXT NOT NULL DEFAULT '',
    service       TEXT NOT NULL DEFAULT '',
    location      TEXT NOT NULL DEFAULT '',
    line          BIGINT NOT NULL DEFAULT 0,
    fingerprint   TEXT NOT NULL DEFAULT '',
    detail        TEXT NOT NULL DEFAULT '{}',
    PRIMARY KEY (run_id, seq)
);
CREATE INDEX module_findings_rank ON module_findings (run_id, severity_rank);

-- Packages of an SBOM run with their licences; license_class is ok,
-- review (AGPL, SSPL, RSAL, BUSL …) or none (no licence given).
CREATE TABLE sbom_packages (
    run_id        TEXT NOT NULL REFERENCES module_scan_runs(id) ON DELETE CASCADE,
    seq           BIGINT NOT NULL,
    name          TEXT NOT NULL,
    version       TEXT NOT NULL DEFAULT '',
    pkg_type      TEXT NOT NULL DEFAULT '',
    purl          TEXT NOT NULL DEFAULT '',
    licenses      TEXT NOT NULL DEFAULT '',
    license_class TEXT NOT NULL DEFAULT 'ok',
    family        TEXT NOT NULL DEFAULT '',
    image         TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (run_id, seq)
);

-- Every counted scan of a module: the base of the quota of the licence
-- (all tenants together) and of what the operator bills a tenant.
-- billable: counts for the tenant's bill (per-scan modules); overdraft:
-- done after the quota of the licence was used up (up to +10 %);
-- free_reason: recheck (the check right after a fix by the assistant).
CREATE TABLE scan_module_usage (
    id             TEXT PRIMARY KEY,
    tenant_id      TEXT NOT NULL,
    module         TEXT NOT NULL,
    environment_id TEXT NOT NULL DEFAULT '',
    target_id      TEXT NOT NULL DEFAULT '',
    target_name    TEXT NOT NULL DEFAULT '',
    source         TEXT NOT NULL,
    run_id         TEXT NOT NULL DEFAULT '',
    billable       BOOLEAN NOT NULL DEFAULT TRUE,
    overdraft      BOOLEAN NOT NULL DEFAULT FALSE,
    free_reason    TEXT NOT NULL DEFAULT '',
    price_cents    BIGINT NOT NULL DEFAULT 0,
    created_at     BIGINT NOT NULL,
    created_by     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX scan_module_usage_tenant ON scan_module_usage (tenant_id, module, created_at);
CREATE INDEX scan_module_usage_module ON scan_module_usage (module, created_at);

-- What the operator offers a tenant per module and whether the tenant
-- booked it. mode: free, flat (price per month), per_scan (price per
-- scan), none (no access, the module is hidden). cancel_at: a cancelled
-- booking ends then (start of the next month).
CREATE TABLE scan_module_offers (
    tenant_id         TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    module            TEXT NOT NULL,
    mode              TEXT NOT NULL DEFAULT 'none',
    price_cents       BIGINT NOT NULL DEFAULT 0,
    booked            BOOLEAN NOT NULL DEFAULT FALSE,
    booked_at         BIGINT,
    booked_by         TEXT NOT NULL DEFAULT '',
    cancel_at         BIGINT,
    monthly_cap_cents BIGINT NOT NULL DEFAULT 0,
    updated_by        TEXT NOT NULL DEFAULT '',
    updated_at        BIGINT NOT NULL,
    PRIMARY KEY (tenant_id, module)
);

-- Deploy policies cover the configuration check and the secret scan of
-- stack files: config_actions maps rule IDs to show/warn/block (missing
-- rules use their default), secrets_action applies to secrets found in
-- compose and .env files, require_check blocks a deploy that could not be
-- checked because a quota was empty.
ALTER TABLE scan_policies ADD COLUMN config_actions TEXT NOT NULL DEFAULT '{}';
ALTER TABLE scan_policies ADD COLUMN secrets_action TEXT NOT NULL DEFAULT 'warn';
ALTER TABLE scan_policies ADD COLUMN require_check BOOLEAN NOT NULL DEFAULT FALSE;

-- Exceptions of the modules: module images (CVE in an image), config (rule
-- in a stack, package = service), secrets (fingerprint, false_positive),
-- host (check ID on a host).
ALTER TABLE scan_exceptions ADD COLUMN module TEXT NOT NULL DEFAULT 'images';
ALTER TABLE scan_exceptions ADD COLUMN false_positive BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE scan_exceptions DROP COLUMN false_positive;
ALTER TABLE scan_exceptions DROP COLUMN module;
ALTER TABLE scan_policies DROP COLUMN require_check;
ALTER TABLE scan_policies DROP COLUMN secrets_action;
ALTER TABLE scan_policies DROP COLUMN config_actions;
DROP TABLE scan_module_offers;
DROP TABLE scan_module_usage;
DROP TABLE sbom_packages;
DROP TABLE module_findings;
DROP TABLE module_scan_runs;
