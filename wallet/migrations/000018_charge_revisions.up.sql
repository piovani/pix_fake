-- A charge can lose its location (DELETE /loc/{id}/txid) and be given another (PATCH /cob/{txid} with loc).
ALTER TABLE charges ALTER COLUMN location_id DROP NOT NULL;

CREATE INDEX charges_created_at ON charges (account_id, created_at);

-- Each revision of a charge as PUT, POST or PATCH left it, for GET /cob/{txid}?revisao=N. Charges made before this
-- table have only their current revision.
CREATE TABLE charge_revisions (
    account_id    uuid        NOT NULL,
    tx_id         text        NOT NULL,
    revision      integer     NOT NULL,
    status        text        NOT NULL,
    location_id   bigint      REFERENCES charge_locations (id),
    key           text        NOT NULL,
    amount_cents  bigint      NOT NULL,
    editable      boolean     NOT NULL,
    expiration    integer     NOT NULL,
    payer_request text        NOT NULL,
    info          jsonb       NOT NULL,
    debtor        jsonb,
    revised_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id, tx_id, revision),
    FOREIGN KEY (account_id, tx_id) REFERENCES charges (account_id, tx_id)
);

INSERT INTO charge_revisions (account_id, tx_id, revision, status, location_id, key, amount_cents, editable, expiration,
    payer_request, info, debtor, revised_at)
SELECT account_id, tx_id, revision, CASE WHEN status = 'REMOVIDA_PELO_PSP' THEN 'ATIVA' ELSE status END, location_id, key,
    amount_cents, editable, expiration, payer_request, info, debtor, created_at
FROM charges;
