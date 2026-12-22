-- the id an API Pix client gives a devolution
ALTER TABLE payments ADD COLUMN client_id text;
CREATE UNIQUE INDEX payments_client_return ON payments (original_payment_id, client_id) WHERE client_id IS NOT NULL;
