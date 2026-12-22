-- The holder of an account is its customer (migrations 29 and 30), read through the customer module: the account's own copy of
-- the name and the tax id goes away. Migration 29 made a customer of every account that had none.
ALTER TABLE accounts DROP COLUMN holder_name, DROP COLUMN tax_id;
