-- +goose Up
-- Monitoring (M32): history of CPU, memory, disk, network and restarts per
-- host and per container, kept in this database and compacted by age.
-- A series is one host (container = '') or one container of a host,
-- identified by its name, so the history survives re-creating the
-- container. The tenant comes from the host (environments.tenant_id).
CREATE TABLE metric_series (
    id             INTEGER PRIMARY KEY,
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    container      TEXT NOT NULL DEFAULT '',
    stack          TEXT NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL,
    last_seen_at   INTEGER NOT NULL,
    UNIQUE (environment_id, container)
);

-- One point per series, resolution and bucket. res is the bucket width in
-- seconds: 60 (kept 48 hours), 900 (30 days) and 3600 (one year); the
-- coarser points are written by the job monitoring_rollup. ts is the start
-- of the bucket in Unix seconds. Values are integers to keep rows small:
-- cpu in tenths of a percent (of one CPU for containers, of the host for
-- hosts), memory and disk in bytes, network and block I/O in bytes per
-- second, restarts counted in the bucket. *_max is the highest minute.
CREATE TABLE metric_points (
    series_id  INTEGER NOT NULL REFERENCES metric_series(id) ON DELETE CASCADE,
    res        INTEGER NOT NULL,
    ts         INTEGER NOT NULL,
    samples    INTEGER NOT NULL,
    cpu        INTEGER NOT NULL,
    cpu_max    INTEGER NOT NULL,
    mem        INTEGER NOT NULL,
    mem_max    INTEGER NOT NULL,
    mem_limit  INTEGER NOT NULL,
    disk       INTEGER NOT NULL,
    disk_total INTEGER NOT NULL,
    rx         INTEGER NOT NULL,
    tx         INTEGER NOT NULL,
    net_max    INTEGER NOT NULL,
    io_read    INTEGER NOT NULL,
    io_write   INTEGER NOT NULL,
    restarts   INTEGER NOT NULL,
    PRIMARY KEY (series_id, res, ts)
) WITHOUT ROWID;

-- Events of the history: restarts (with reason, e.g. OOM) of containers.
-- at is Unix seconds; kept one year.
CREATE TABLE monitoring_events (
    id             TEXT PRIMARY KEY,
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    container      TEXT NOT NULL DEFAULT '',
    kind           TEXT NOT NULL,
    message        TEXT NOT NULL,
    at             INTEGER NOT NULL
);
CREATE INDEX monitoring_events_env ON monitoring_events (environment_id, container, at);

-- +goose Down
DROP INDEX monitoring_events_env;
DROP TABLE monitoring_events;
DROP TABLE metric_points;
DROP TABLE metric_series;
