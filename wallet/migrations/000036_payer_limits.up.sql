-- null is the wallet's default, 0 sends nothing
ALTER TABLE accounts
    ADD COLUMN per_transaction_limit_cents bigint CHECK (per_transaction_limit_cents >= 0),
    ADD COLUMN daily_limit_cents           bigint CHECK (daily_limit_cents >= 0),
    ADD COLUMN night_limit_cents           bigint CHECK (night_limit_cents >= 0);

-- increases waiting for their time
CREATE TABLE limit_changes (
    id           bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id   uuid        NOT NULL REFERENCES accounts (id),
    kind         text        NOT NULL CHECK (kind IN ('PER_TRANSACTION', 'DAILY', 'NIGHT')),
    cents        bigint      NOT NULL CHECK (cents >= 0),
    effective_at timestamptz NOT NULL,
    applied_at   timestamptz
);
CREATE UNIQUE INDEX limit_changes_waiting ON limit_changes (account_id, kind) WHERE applied_at IS NULL;

-- what counts towards the limits; a released reservation is removed
CREATE TABLE limit_usage (
    reference    text        PRIMARY KEY,
    account_id   uuid        NOT NULL REFERENCES accounts (id),
    amount_cents bigint      NOT NULL,
    night        boolean     NOT NULL,
    spent_at     timestamptz NOT NULL
);
CREATE INDEX limit_usage_account ON limit_usage (account_id, spent_at);
