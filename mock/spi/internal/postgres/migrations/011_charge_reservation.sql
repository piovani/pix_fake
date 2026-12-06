-- The EndToEndId of the payment in flight that holds a charge, so a second payment cannot pay it before the first settles.
ALTER TABLE charges ADD COLUMN reserved_by text;
