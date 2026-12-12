-- Pix Automático: the cancellations of one charge (camt.055, answered with a camt.029), sent or got by the wallet. The
-- charge may be one the wallet pays (automatic_instructions) or one it sends as the receiver's PSP, so no foreign key.
CREATE TABLE automatic_cancellations (
    id            text        PRIMARY KEY,
    end_to_end_id text        NOT NULL,
    tx_id         text        NOT NULL,
    initiator     text        NOT NULL CHECK (initiator IN ('PAYER', 'RECEIVER')),
    sent          boolean     NOT NULL,
    counterparty  text        NOT NULL,
    originator    text        NOT NULL,
    reason        text        NOT NULL,
    status        text        NOT NULL CHECK (status IN ('PENDING', 'ACCEPTED', 'REJECTED')),
    rejection     text        NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL
);
CREATE INDEX automatic_cancellations_charge ON automatic_cancellations (end_to_end_id, created_at);
