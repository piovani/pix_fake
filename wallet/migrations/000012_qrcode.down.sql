ALTER TABLE payments DROP COLUMN initiation, DROP COLUMN tx_id;
ALTER TABLE resolutions DROP COLUMN initiation, DROP COLUMN tx_id, DROP COLUMN amount_cents;
