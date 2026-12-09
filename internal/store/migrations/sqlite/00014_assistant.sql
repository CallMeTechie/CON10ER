-- +goose Up
-- KI-Assistent (M9): approval requests (plans with steps, decisions,
-- expiry, execution result) and the conversations of the built-in chat.
-- Settings of the assistant (kill switch, levels, provider) live in the
-- settings table. 00013 is reserved for M10.

-- A request to run a plan of tool calls. plan is a JSON list of steps
-- ({tool, arguments, summary, category, permission, environmentId, diff,
-- status, result, error}). level is the highest category of the steps
-- (operate, change, critical); required is the number of distinct human
-- approvers (1 or 2). actor_kind is user, service or assistant;
-- connection is api, mcp or chat. token_id is set when the request came
-- with an API token: execution re-checks the token's scope.
CREATE TABLE approval_requests (
    id              TEXT PRIMARY KEY,
    requested_by_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    requested_by    TEXT NOT NULL,
    actor_kind      TEXT NOT NULL,
    connection      TEXT NOT NULL DEFAULT 'api',
    token_id        TEXT NOT NULL DEFAULT '',
    conversation_id TEXT NOT NULL DEFAULT '',
    title           TEXT NOT NULL,
    reason          TEXT NOT NULL DEFAULT '',
    plan            TEXT NOT NULL DEFAULT '[]',
    environments    TEXT NOT NULL DEFAULT '[]',
    level           TEXT NOT NULL,
    required        INTEGER NOT NULL,
    status          TEXT NOT NULL,
    created_at      INTEGER NOT NULL,
    expires_at      INTEGER NOT NULL,
    decided_at      INTEGER,
    executed_at     INTEGER,
    error           TEXT NOT NULL DEFAULT ''
);
CREATE INDEX approval_requests_status ON approval_requests (status, created_at);

-- One decision per person and request.
CREATE TABLE approval_decisions (
    request_id TEXT NOT NULL REFERENCES approval_requests(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL,
    username   TEXT NOT NULL,
    decision   TEXT NOT NULL,
    comment    TEXT NOT NULL DEFAULT '',
    at         INTEGER NOT NULL,
    PRIMARY KEY (request_id, user_id)
);

CREATE TABLE assistant_conversations (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title      TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX assistant_conversations_user ON assistant_conversations (user_id, updated_at);

-- content is the JSON array of content blocks as exchanged with the model
-- (text, tool_use, tool_result), stored verbatim so that it can be sent
-- back unchanged.
CREATE TABLE assistant_messages (
    conversation_id TEXT NOT NULL REFERENCES assistant_conversations(id) ON DELETE CASCADE,
    seq             INTEGER NOT NULL,
    role            TEXT NOT NULL,
    content         TEXT NOT NULL,
    created_at      INTEGER NOT NULL,
    PRIMARY KEY (conversation_id, seq)
);

-- Existing built-in roles get the new permissions (new installations get
-- them from auth.EnsureRoles; administrator is completed there).
INSERT INTO role_permissions (role, permission)
    SELECT name, 'approval:decide' FROM roles WHERE builtin AND name IN ('operator')
    ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
    SELECT name, 'assistant:use' FROM roles WHERE builtin AND name IN ('operator')
    ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission IN ('approval:decide', 'assistant:use', 'assistant:manage');
DELETE FROM settings WHERE key LIKE 'assistant.%';
DROP TABLE assistant_messages;
DROP TABLE assistant_conversations;
DROP TABLE approval_decisions;
DROP TABLE approval_requests;
