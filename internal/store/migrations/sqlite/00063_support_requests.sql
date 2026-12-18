-- +goose Up
-- Support-Anfragen (0.6.0): a person asks for help inside the installation.
-- A request travels up level by level (Mandanten-Admin, Provider, Betreiber)
-- and, from the operator, to the vendor. Every message carries the level it
-- was written on and who may read it (audience): "all" (everyone on the
-- request), "up" (its level and the levels above) or "level" (an internal
-- note: only its level). Closed requests are deleted after two years,
-- uploads after 90 days, support bundles after 30 days (only the content;
-- the line stays so the thread can say so).
CREATE TABLE support_tickets (
    id             TEXT PRIMARY KEY,
    number         INTEGER NOT NULL UNIQUE,
    tenant_id      TEXT NOT NULL,
    provider_id    TEXT NOT NULL DEFAULT '',
    requester_id   TEXT NOT NULL,
    requester_name TEXT NOT NULL DEFAULT '',
    subject        TEXT NOT NULL,
    topic          TEXT NOT NULL DEFAULT 'other',
    urgency        TEXT NOT NULL DEFAULT 'normal',
    refs           TEXT NOT NULL DEFAULT '[]',
    context        TEXT NOT NULL DEFAULT '{}',
    level          TEXT NOT NULL,
    status         TEXT NOT NULL,
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL,
    closed_at      INTEGER
);
CREATE INDEX support_tickets_tenant ON support_tickets (tenant_id, updated_at);
CREATE INDEX support_tickets_requester ON support_tickets (requester_id, updated_at);

CREATE TABLE support_ticket_messages (
    id          TEXT PRIMARY KEY,
    ticket_id   TEXT NOT NULL,
    kind        TEXT NOT NULL,
    level       TEXT NOT NULL,
    audience    TEXT NOT NULL,
    author_id   TEXT NOT NULL DEFAULT '',
    author_name TEXT NOT NULL DEFAULT '',
    body        TEXT NOT NULL DEFAULT '',
    data        TEXT NOT NULL DEFAULT '{}',
    created_at  INTEGER NOT NULL
);
CREATE INDEX support_ticket_messages_ticket ON support_ticket_messages (ticket_id, created_at);

-- Attachments and support bundles, encrypted with the server's secret key.
CREATE TABLE support_ticket_files (
    id           TEXT PRIMARY KEY,
    ticket_id    TEXT NOT NULL,
    message_id   TEXT NOT NULL DEFAULT '',
    kind         TEXT NOT NULL,
    name         TEXT NOT NULL,
    content_type TEXT NOT NULL DEFAULT '',
    size         INTEGER NOT NULL,
    data         BLOB,
    created_by   TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    purged_at    INTEGER
);
CREATE INDEX support_ticket_files_ticket ON support_ticket_files (ticket_id);

-- +goose Down
DROP TABLE support_ticket_files;
DROP TABLE support_ticket_messages;
DROP TABLE support_tickets;
