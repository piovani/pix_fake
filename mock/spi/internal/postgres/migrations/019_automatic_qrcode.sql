-- Pix Automático by composite QR code (journeys 2 to 4): recurrences offered before their payer is known.
ALTER TABLE automatic_recurrences
    ADD COLUMN journey             smallint NOT NULL DEFAULT 0 CHECK (journey IN (0, 2, 3, 4)),
    ADD COLUMN location_token      text     NOT NULL DEFAULT '',
    ADD COLUMN charge_txid         text     NOT NULL DEFAULT '',
    ADD COLUMN static_key          text     NOT NULL DEFAULT '',
    ADD COLUMN static_amount_cents bigint   NOT NULL DEFAULT 0 CHECK (static_amount_cents >= 0),
    ADD COLUMN debtor_name         text     NOT NULL DEFAULT '',
    ADD COLUMN debtor_tax_id       text     NOT NULL DEFAULT '';
ALTER TABLE automatic_recurrences DROP CONSTRAINT automatic_recurrences_status_check;
ALTER TABLE automatic_recurrences ADD CONSTRAINT automatic_recurrences_status_check
    CHECK (status IN ('OFFERED', 'SENT', 'RECEIVED', 'APPROVED', 'REJECTED', 'CANCELLED'));
CREATE UNIQUE INDEX automatic_recurrences_token ON automatic_recurrences (location_token) WHERE location_token <> '';
