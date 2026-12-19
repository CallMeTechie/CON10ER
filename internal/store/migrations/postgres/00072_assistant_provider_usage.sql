-- +goose Up
-- Usage of the assistant's model provider per tenant and month (0.8.0):
-- tokens from the provider's answers, the cost estimated with the
-- operator's prices at the time of each request (micro-euros), and which
-- of the operator's notifications (80 %, 100 % of the tenant's limit) were
-- sent. source is operator (the operator's shared key) or tenant (the
-- tenant's own key).
CREATE TABLE assistant_provider_usage (
    tenant_id     TEXT NOT NULL,
    month         TEXT NOT NULL,
    source        TEXT NOT NULL,
    requests      BIGINT NOT NULL DEFAULT 0,
    input_tokens  BIGINT NOT NULL DEFAULT 0,
    output_tokens BIGINT NOT NULL DEFAULT 0,
    cost_micros   BIGINT NOT NULL DEFAULT 0,
    notified      BIGINT NOT NULL DEFAULT 0,
    updated_at    BIGINT NOT NULL,
    PRIMARY KEY (tenant_id, month, source)
);

-- +goose Down
DROP TABLE assistant_provider_usage;
