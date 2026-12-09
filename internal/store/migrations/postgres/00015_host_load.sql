-- +goose Up
-- Dashboard: CPU and memory usage of every online host, sampled by the
-- server about once a minute and kept for 30 days. Longer ranges are
-- aggregated when read. sampled_at is Unix microseconds (UTC).
CREATE TABLE host_load_samples (
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    sampled_at     BIGINT NOT NULL,
    cpu_percent    DOUBLE PRECISION NOT NULL,
    memory_used    BIGINT NOT NULL,
    memory_total   BIGINT NOT NULL,
    PRIMARY KEY (environment_id, sampled_at)
);
CREATE INDEX host_load_samples_at ON host_load_samples (sampled_at);

-- +goose Down
DROP TABLE host_load_samples;
