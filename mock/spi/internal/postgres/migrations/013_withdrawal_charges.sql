-- Pix Saque and Pix Troco of the simulated banks: valor.retirada of a charge, as JSON ('' for none).
ALTER TABLE charges ADD COLUMN withdrawal text NOT NULL DEFAULT '';
