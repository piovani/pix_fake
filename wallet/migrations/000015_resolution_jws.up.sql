-- The signed charge the payer read at the location, kept to settle disputes with the receiver's PSP (manual, §2.7.1.1).
ALTER TABLE resolutions
    ADD COLUMN charge_jws text NOT NULL DEFAULT '',
    ADD COLUMN charge_revision integer NOT NULL DEFAULT 0;
