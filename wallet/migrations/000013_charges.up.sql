-- The wallet as the receiver's PSP of dynamic QR codes: immediate charges (cob) and their locations, of the API Pix.
-- A charge is concluded by a settled payment received with its txid; that is read from payments, not kept here.
CREATE TABLE charge_locations (
    id         bigserial   PRIMARY KEY,
    token      text        NOT NULL UNIQUE,
    account_id uuid        NOT NULL REFERENCES accounts (id),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE charges (
    account_id    uuid        NOT NULL REFERENCES accounts (id),
    tx_id         text        NOT NULL,
    location_id   bigint      NOT NULL UNIQUE REFERENCES charge_locations (id),
    revision      integer     NOT NULL DEFAULT 0,
    status        text        NOT NULL CHECK (status IN ('ATIVA', 'REMOVIDA_PELO_USUARIO_RECEBEDOR')),
    key           text        NOT NULL,
    amount_cents  bigint      NOT NULL CHECK (amount_cents >= 0),
    editable      boolean     NOT NULL DEFAULT false,
    expiration    integer     NOT NULL,
    payer_request text        NOT NULL DEFAULT '',
    info          jsonb       NOT NULL DEFAULT '[]',
    debtor        jsonb,
    created_at    timestamptz NOT NULL,
    PRIMARY KEY (account_id, tx_id)
);

CREATE INDEX payments_received_tx_id ON payments (account_id, tx_id) WHERE direction = 'INBOUND' AND tx_id <> '';
