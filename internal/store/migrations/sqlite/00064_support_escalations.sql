-- +goose Up
-- Weitergabe an den Hersteller (0.6.0): the operator hands a request to the
-- vendor's support at con10er.com. The installation sends it (again with
-- the same idempotency key until the shop has it) and then fetches the
-- vendor's answers every minute with the cursor of the last answer.
CREATE TABLE support_escalations (
    ticket_id       TEXT PRIMARY KEY,
    state           TEXT NOT NULL,
    idem_key        TEXT NOT NULL,
    payload         TEXT NOT NULL DEFAULT '',
    bundle_file_id  TEXT NOT NULL DEFAULT '',
    vendor_id       INTEGER NOT NULL DEFAULT 0,
    vendor_number   TEXT NOT NULL DEFAULT '',
    vendor_status   TEXT NOT NULL DEFAULT '',
    priority        TEXT NOT NULL DEFAULT 'normal',
    cursor          TEXT NOT NULL DEFAULT '',
    response_due_at INTEGER,
    escalated_by    TEXT NOT NULL,
    escalated_name  TEXT NOT NULL DEFAULT '',
    escalated_at    INTEGER NOT NULL,
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_at         INTEGER NOT NULL,
    error_code      TEXT NOT NULL DEFAULT '',
    last_error      TEXT NOT NULL DEFAULT '',
    last_poll_at    INTEGER
);
CREATE INDEX support_escalations_next ON support_escalations (next_at);

-- +goose Down
DROP TABLE support_escalations;
