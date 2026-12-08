-- The receiver's reconciliation id (idConciliacaoRecebedor) of a payment initiated by QR code.
ALTER TABLE payments ADD COLUMN tx_id text NOT NULL DEFAULT '';
