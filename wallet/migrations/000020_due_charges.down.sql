-- Fails while a charge with a due date exists: they cannot become immediate charges.
DROP INDEX charges_kind_created_at;
ALTER TABLE charge_revisions DROP COLUMN due_terms, DROP COLUMN validity_after_due, DROP COLUMN due_date;
ALTER TABLE charges DROP CONSTRAINT charges_kind_fields_check;
ALTER TABLE charges ADD CONSTRAINT charges_expiration_check CHECK (expiration > 0);
ALTER TABLE charges DROP COLUMN due_terms, DROP COLUMN validity_after_due, DROP COLUMN due_date, DROP COLUMN kind;
ALTER TABLE charge_locations DROP COLUMN kind;
