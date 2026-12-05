-- Pix Automático: the recurrences the simulated banks ask payers to authorize, and the charges (pain.013) they send.
CREATE TABLE automatic_recurrences (
    id              text        PRIMARY KEY,
    participant     text        NOT NULL,
    request_id      text        NOT NULL,
    account         text        NOT NULL,
    branch          text        NOT NULL,
    account_type    text        NOT NULL,
    creditor_name   text        NOT NULL,
    creditor_tax_id text        NOT NULL,
    payer_ispb      text        NOT NULL,
    payer_branch    text        NOT NULL,
    payer_account   text        NOT NULL,
    payer_tax_id    text        NOT NULL,
    frequency       text        NOT NULL,
    first_date      text        NOT NULL,
    final_date      text        NOT NULL,
    amount_cents    bigint      NOT NULL CHECK (amount_cents >= 0),
    floor_cents     bigint      NOT NULL CHECK (floor_cents >= 0),
    contract        text        NOT NULL,
    description     text        NOT NULL,
    status          text        NOT NULL CHECK (status IN ('SENT', 'RECEIVED', 'APPROVED', 'REJECTED', 'CANCELLED')),
    reason          text        NOT NULL,
    cancelled_by    text        NOT NULL,
    confirmation_id text        NOT NULL,
    payer_city      text        NOT NULL,
    created_at      timestamptz NOT NULL,
    expires_at      timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL
);

CREATE TABLE automatic_instructions (
    end_to_end_id text        PRIMARY KEY,
    participant   text        NOT NULL,
    tx_id         text        NOT NULL,
    mandate_id    text        NOT NULL REFERENCES automatic_recurrences (id),
    date          text        NOT NULL,
    amount_cents  bigint      NOT NULL CHECK (amount_cents > 0),
    purpose       text        NOT NULL,
    message       text        NOT NULL,
    status        text        NOT NULL CHECK (status IN ('SENT', 'SCHEDULED', 'REFUSED', 'PAID', 'CANCELLED')),
    reason        text        NOT NULL,
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL
);
CREATE INDEX automatic_instructions_mandate ON automatic_instructions (mandate_id, created_at);
