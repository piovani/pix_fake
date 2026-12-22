-- Payments the wallet initiated at another institution (Open Finance, phase 16). The money is not in this ledger.
CREATE TABLE openfinance_initiations (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id     uuid        NOT NULL REFERENCES accounts (id),
    request_id     text        NOT NULL,
    key            text        NOT NULL,
    creditor       jsonb       NOT NULL,
    payer_tax_id   text        NOT NULL,
    amount_cents   bigint      NOT NULL CHECK (amount_cents > 0),
    description    text        NOT NULL DEFAULT '',
    payment_date   text        NOT NULL,
    end_to_end_id  text        NOT NULL UNIQUE,
    consent_id     text        NOT NULL DEFAULT '',
    consent_status text        NOT NULL DEFAULT '',
    payment_id     text        NOT NULL DEFAULT '',
    payment_status text        NOT NULL DEFAULT '',
    rejection_code text        NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL,
    UNIQUE (account_id, request_id)
);
