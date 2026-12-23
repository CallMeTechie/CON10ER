-- +goose Up
-- Assessments of scan results by the configured language model, one per scan,
-- language and state of the exceptions (a hash of the findings they exclude, '' =
-- none): an answer never shows for another state. The fixed rules are computed on every request and not stored.
-- A row with status 'running' is the claim of the one request that asks the
-- model. Exactly one of scan_run_id and module_run_id is set.
-- facts is the state of the container the answer was given for.
CREATE TABLE scan_assessments (
    id            TEXT PRIMARY KEY,
    scan_run_id   TEXT REFERENCES scan_runs(id) ON DELETE CASCADE,
    module_run_id TEXT REFERENCES module_scan_runs(id) ON DELETE CASCADE,
    lang          TEXT NOT NULL,
    exceptions    TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL,
    verdict       TEXT NOT NULL DEFAULT '',
    answer        TEXT NOT NULL DEFAULT '{}',
    facts         TEXT NOT NULL DEFAULT '{}',
    error         TEXT NOT NULL DEFAULT '',
    started_at    INTEGER NOT NULL,
    finished_at   INTEGER,
    created_by    TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX scan_assessments_scan ON scan_assessments (scan_run_id, lang, exceptions);
CREATE UNIQUE INDEX scan_assessments_module ON scan_assessments (module_run_id, lang, exceptions);

-- +goose Down
DROP TABLE scan_assessments;
