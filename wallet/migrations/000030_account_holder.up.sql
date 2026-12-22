-- The holder of an account is the customer that names it to the world: the DICT owner of its keys, the name on its QR codes and
-- statements. A joint account has two owners and one holder. One per account, always an OWNER (the module keeps it so).
ALTER TABLE account_access ADD COLUMN is_holder boolean NOT NULL DEFAULT false;
UPDATE account_access x SET is_holder = true
WHERE x.role = 'OWNER' AND (x.account_id, x.customer_id) IN (
    SELECT DISTINCT ON (account_id) account_id, customer_id FROM account_access WHERE role = 'OWNER' ORDER BY account_id, created_at, customer_id);
CREATE UNIQUE INDEX account_access_one_holder ON account_access (account_id) WHERE is_holder;
