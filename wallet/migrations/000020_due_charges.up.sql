-- Charges with a due date (cobv of the API Pix) live with the immediate ones (cob): the txid is unique per receiver
-- across both. A cobv has no expiration (0) but a due date, the days it can still be paid after it, and the terms
-- (multa, juros, abatimento, desconto) valor.final is computed from on the day of payment.
ALTER TABLE charge_locations ADD COLUMN kind text NOT NULL DEFAULT 'cob' CHECK (kind IN ('cob', 'cobv'));

ALTER TABLE charges
    ADD COLUMN kind               text    NOT NULL DEFAULT 'cob' CHECK (kind IN ('cob', 'cobv')),
    ADD COLUMN due_date           date,
    ADD COLUMN validity_after_due integer NOT NULL DEFAULT 0,
    ADD COLUMN due_terms          jsonb   NOT NULL DEFAULT '{}';
ALTER TABLE charges DROP CONSTRAINT charges_expiration_check;
ALTER TABLE charges ADD CONSTRAINT charges_kind_fields_check CHECK (
    (kind = 'cob' AND expiration > 0 AND due_date IS NULL) OR
    (kind = 'cobv' AND due_date IS NOT NULL AND validity_after_due >= 0));

ALTER TABLE charge_revisions
    ADD COLUMN due_date           date,
    ADD COLUMN validity_after_due integer NOT NULL DEFAULT 0,
    ADD COLUMN due_terms          jsonb   NOT NULL DEFAULT '{}';

CREATE INDEX charges_kind_created_at ON charges (account_id, kind, created_at);
