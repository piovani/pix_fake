-- The receiver's key an inbound payment was sent to ("chave" of the API Pix); empty when it was typed by account number.
ALTER TABLE payments ADD COLUMN received_key text NOT NULL DEFAULT '';
