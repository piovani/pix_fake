-- Pix Automático, the wallet as the payer's PSP: the authorizations its customers were asked for, and the charges
-- (pain.013) of each. The charges are paid by a scheduled series of kind AUTOMATIC (scheduled_payments).
CREATE TABLE automatic_mandates (
    id              text        PRIMARY KEY,
    account_id      uuid        NOT NULL REFERENCES accounts (id),
    request_id      text        NOT NULL,
    status          text        NOT NULL CHECK (status IN ('PENDING', 'ACTIVE', 'REJECTED', 'CANCELLED')),
    creditor_name   text        NOT NULL,
    creditor_tax_id text        NOT NULL,
    creditor_ispb   text        NOT NULL,
    payer_tax_id    text        NOT NULL,
    payer_branch    text        NOT NULL,
    payer_account   text        NOT NULL,
    frequency       text        NOT NULL,
    first_date      text        NOT NULL,
    final_date      text        NOT NULL DEFAULT '',
    amount_cents    bigint      NOT NULL CHECK (amount_cents >= 0),
    floor_cents     bigint      NOT NULL CHECK (floor_cents >= 0),
    max_cents       bigint      NOT NULL CHECK (max_cents >= 0),
    contract        text        NOT NULL,
    description     text        NOT NULL DEFAULT '',
    retries         boolean     NOT NULL,
    expires_at      timestamptz,
    reason          text        NOT NULL DEFAULT '',
    cancelled_by    text        NOT NULL DEFAULT '',
    schedule_id     uuid        REFERENCES scheduled_payments (id),
    confirmation_id text        NOT NULL DEFAULT '',
    confirmed_at    timestamptz,
    created_at      timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL
);
CREATE INDEX automatic_mandates_account ON automatic_mandates (account_id, created_at DESC);

CREATE TABLE automatic_instructions (
    end_to_end_id    text        PRIMARY KEY,
    mandate_id       text        NOT NULL REFERENCES automatic_mandates (id),
    account_id       uuid        NOT NULL REFERENCES accounts (id),
    tx_id            text        NOT NULL,
    due_date         date        NOT NULL,
    amount_cents     bigint      NOT NULL CHECK (amount_cents > 0),
    purpose          text        NOT NULL,
    message          text        NOT NULL DEFAULT '',
    receiver         jsonb       NOT NULL,
    status           text        NOT NULL CHECK (status IN ('SCHEDULED', 'REFUSED', 'PAID', 'FAILED', 'CANCELLED')),
    reason           text        NOT NULL DEFAULT '',
    occurrence_id    uuid        REFERENCES scheduled_occurrences (id),
    payment_id       uuid,
    received_at      timestamptz NOT NULL,
    updated_at       timestamptz NOT NULL
);
CREATE INDEX automatic_instructions_mandate ON automatic_instructions (mandate_id, received_at);
CREATE INDEX automatic_instructions_unfinished ON automatic_instructions (updated_at)
    WHERE status = 'SCHEDULED' AND payment_id IS NOT NULL;
