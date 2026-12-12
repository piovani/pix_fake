-- Pix Automático by composite QR code (journeys 2, 3 and 4): what a code offered a customer, and how each authorization
-- was given.
ALTER TABLE automatic_mandates
    ADD COLUMN journey        smallint NOT NULL DEFAULT 1 CHECK (journey BETWEEN 1 AND 4),
    ADD COLUMN debtor_name    text     NOT NULL DEFAULT '',
    ADD COLUMN debtor_tax_id  text     NOT NULL DEFAULT '',
    ADD COLUMN rec_created_at timestamptz,
    ADD COLUMN authorized_at  timestamptz;

CREATE TABLE automatic_offers (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id    uuid        NOT NULL REFERENCES accounts (id),
    journey       smallint    NOT NULL CHECK (journey IN (2, 3, 4)),
    terms         jsonb       NOT NULL,
    jws           text        NOT NULL,
    resolution_id uuid        REFERENCES resolutions (id),
    charge_cents  bigint      NOT NULL CHECK (charge_cents >= 0),
    status        text        NOT NULL CHECK (status IN ('OPEN', 'ACCEPTED', 'COMPLETED', 'FAILED')),
    max_cents     bigint      NOT NULL DEFAULT 0 CHECK (max_cents >= 0),
    amount_cents  bigint      NOT NULL DEFAULT 0 CHECK (amount_cents >= 0),
    message       text        NOT NULL DEFAULT '',
    authorized_at timestamptz,
    payment_id    uuid,
    reason        text        NOT NULL DEFAULT '',
    expires_at    timestamptz NOT NULL,
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL
);
CREATE INDEX automatic_offers_accepted ON automatic_offers (updated_at) WHERE status = 'ACCEPTED';
