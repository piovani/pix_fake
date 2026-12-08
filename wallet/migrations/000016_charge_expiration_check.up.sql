ALTER TABLE charges ADD CONSTRAINT charges_expiration_check CHECK (expiration > 0);
