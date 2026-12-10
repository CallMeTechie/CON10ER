-- +goose Up
-- Assistent-Ausbau (M13): approval of single steps, execution at a later
-- time (maintenance windows), a daily action limit and safety nets. The
-- rules themselves (limit, backup before changes, …) live in the settings
-- table under assistant.rules.

-- schedule_mode is chosen by the first approver: immediate, window or at
-- ('' = not decided yet). scheduled_at is when the plan runs, run_until
-- the latest start (end of the window); a plan that cannot start by then
-- expires. selection is the JSON list of the approved step indices
-- (0-based) while further approvals are missing. parent_id links the
-- steps left open by a partial approval to the request they came from;
-- job_id is the job that runs a scheduled plan.
ALTER TABLE approval_requests ADD COLUMN schedule_mode TEXT NOT NULL DEFAULT '';
ALTER TABLE approval_requests ADD COLUMN scheduled_at INTEGER;
ALTER TABLE approval_requests ADD COLUMN run_until INTEGER;
ALTER TABLE approval_requests ADD COLUMN window_id TEXT NOT NULL DEFAULT '';
ALTER TABLE approval_requests ADD COLUMN selection TEXT NOT NULL DEFAULT '';
ALTER TABLE approval_requests ADD COLUMN parent_id TEXT NOT NULL DEFAULT '';
ALTER TABLE approval_requests ADD COLUMN job_id TEXT NOT NULL DEFAULT '';
CREATE INDEX approval_requests_parent ON approval_requests (parent_id);

-- Maintenance windows: start and end in minutes after midnight in the
-- time zone of the assistant rules; weekdays is a bit set (bit 0 =
-- Monday); week_of_month 0 = every week, 1–4 = nth weekday, 5 = last.
-- labels is the JSON list of "key=value" an environment must carry (empty
-- = all environments).
CREATE TABLE maintenance_windows (
    id            TEXT PRIMARY KEY,
    name          TEXT NOT NULL UNIQUE,
    start_minute  INTEGER NOT NULL,
    end_minute    INTEGER NOT NULL,
    weekdays      INTEGER NOT NULL,
    week_of_month INTEGER NOT NULL DEFAULT 0,
    labels        TEXT NOT NULL DEFAULT '[]',
    enabled       BOOLEAN NOT NULL DEFAULT 1,
    created_by    TEXT NOT NULL,
    created_at    INTEGER NOT NULL,
    updated_by    TEXT NOT NULL DEFAULT '',
    updated_at    INTEGER NOT NULL
);

-- Actions the assistant executed per calendar day (server time zone).
CREATE TABLE assistant_usage (
    day     TEXT PRIMARY KEY,
    actions INTEGER NOT NULL DEFAULT 0
);

-- +goose Down
DELETE FROM settings WHERE key = 'assistant.rules';
DROP TABLE assistant_usage;
DROP TABLE maintenance_windows;
DROP INDEX approval_requests_parent;
ALTER TABLE approval_requests DROP COLUMN job_id;
ALTER TABLE approval_requests DROP COLUMN parent_id;
ALTER TABLE approval_requests DROP COLUMN selection;
ALTER TABLE approval_requests DROP COLUMN window_id;
ALTER TABLE approval_requests DROP COLUMN run_until;
ALTER TABLE approval_requests DROP COLUMN scheduled_at;
ALTER TABLE approval_requests DROP COLUMN schedule_mode;
