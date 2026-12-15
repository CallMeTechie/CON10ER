-- +goose Up
-- Certificates (M27): GateControl obtains one certificate per hostname
-- (Let's Encrypt, HTTP-01); CON10ER keeps the last state it read
-- (GET certificates) for the overview, expiry warnings and notifications.
-- notified remembers the warning already sent (e.g. "expiring:2027-01-05").
CREATE TABLE proxy_certificates (
    name         TEXT PRIMARY KEY,
    status       TEXT NOT NULL DEFAULT 'pending',
    issuer       TEXT NOT NULL DEFAULT '',
    not_after    INTEGER,
    last_error   TEXT NOT NULL DEFAULT '',
    last_attempt INTEGER,
    notified     TEXT NOT NULL DEFAULT '',
    updated_at   INTEGER NOT NULL
);

-- +goose Down
DROP TABLE proxy_certificates;
