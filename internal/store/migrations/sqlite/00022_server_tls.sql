-- +goose Up
-- HTTPS in the server (M18). The TLS settings themselves (mode, ports,
-- ACME account data, an uploaded certificate with its encrypted key) live
-- in the settings table under tls.settings.

-- History of the server certificate: issued, renewed, failed, configured.
-- kind: configured, issued, renewed, failed, uploaded, info.
CREATE TABLE tls_events (
    id      TEXT PRIMARY KEY,
    at      INTEGER NOT NULL,
    kind    TEXT NOT NULL,
    message TEXT NOT NULL
);
CREATE INDEX tls_events_at ON tls_events (at);

-- ACME cache (account key, certificates, issued by autocert). data is
-- encrypted with the server's secret key.
CREATE TABLE tls_acme_cache (
    key        TEXT PRIMARY KEY,
    data       TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);

-- +goose Down
DROP TABLE tls_acme_cache;
DROP TABLE tls_events;
DELETE FROM settings WHERE key LIKE 'tls.%';
