CREATE TABLE webhooks (
    chave      text PRIMARY KEY,
    account_id uuid        NOT NULL REFERENCES accounts (id),
    url        text        NOT NULL,
    cnpj       text        NOT NULL,
    created_at timestamptz NOT NULL
);
CREATE INDEX webhooks_account ON webhooks (account_id);

-- one notification of a Pix: of its arrival (event_id is the payment) or of a devolution that ended (the return)
CREATE TABLE webhook_deliveries (
    event_id     uuid PRIMARY KEY,
    payment_id   uuid        NOT NULL REFERENCES payments (id),
    chave        text        NOT NULL REFERENCES webhooks (chave) ON DELETE CASCADE,
    attempts     integer     NOT NULL DEFAULT 0,
    next_at      timestamptz NOT NULL,
    delivered_at timestamptz,
    failed_at    timestamptz
);
CREATE INDEX webhook_deliveries_due ON webhook_deliveries (next_at) WHERE delivered_at IS NULL AND failed_at IS NULL;
