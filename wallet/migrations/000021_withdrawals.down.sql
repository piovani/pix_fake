ALTER TABLE charge_revisions DROP COLUMN withdrawal;
ALTER TABLE charges DROP CONSTRAINT charges_withdrawal_kind_check;
ALTER TABLE charges DROP COLUMN withdrawal;
ALTER TABLE resolutions DROP COLUMN cash_editable, DROP COLUMN withdrawal;
ALTER TABLE payments DROP COLUMN withdrawal;
