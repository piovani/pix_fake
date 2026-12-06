-- Charges with a due date (cobv) of the simulated banks: due_date is NULL for an immediate charge, whose expiration
-- does not apply to a cobv. terms holds multa, juros, abatimento and desconto as the API Pix writes them.
ALTER TABLE charges
    ADD COLUMN due_date           date,
    ADD COLUMN validity_after_due integer NOT NULL DEFAULT 0,
    ADD COLUMN terms              text    NOT NULL DEFAULT '',
    ADD COLUMN debtor_name        text    NOT NULL DEFAULT '',
    ADD COLUMN debtor_tax_id      text    NOT NULL DEFAULT '';
