-- Immediate charges of the simulated banks' customers, read by the payer of a dynamic QR code at their location.
CREATE TABLE charges (
    participant   text        NOT NULL,
    tx_id         text        NOT NULL,
    token         text        NOT NULL UNIQUE,
    account       text        NOT NULL,
    name          text        NOT NULL,
    key           text        NOT NULL,
    amount_cents  bigint      NOT NULL CHECK (amount_cents >= 0),
    editable      boolean     NOT NULL,
    expiration    integer     NOT NULL,
    payer_request text        NOT NULL DEFAULT '',
    status        text        NOT NULL CHECK (status IN ('ATIVA', 'CONCLUIDA', 'REMOVIDA_PELO_USUARIO_RECEBEDOR')),
    end_to_end_id text        NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL,
    concluded_at  timestamptz,
    PRIMARY KEY (participant, tx_id)
);
