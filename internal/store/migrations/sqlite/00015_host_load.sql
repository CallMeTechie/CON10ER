-- +goose Up
-- Dashboard: CPU and memory usage of every online host, sampled by the
-- server about once a minute and kept for 30 days. Longer ranges are
-- aggregated when read. sampled_at is Unix microseconds (UTC).
CREATE TABLE host_load_samples (
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    sampled_at     INTEGER NOT NULL,
    cpu_percent    REAL NOT NULL,
    memory_used    INTEGER NOT NULL,
    memory_total   INTEGER NOT NULL,
    PRIMARY KEY (environment_id, sampled_at)
);
CREATE INDEX host_load_samples_at ON host_load_samples (sampled_at);

-- +goose Down
DROP TABLE host_load_samples;
