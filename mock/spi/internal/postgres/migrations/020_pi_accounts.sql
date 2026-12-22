-- The balances set for PI accounts. base_cents is what added to everything settled gives the balance, so the dates of
-- the payments (the clock can be moved) do not matter.
CREATE TABLE pi_accounts (
    ispb       text   PRIMARY KEY,
    base_cents bigint NOT NULL
);
CREATE INDEX payments_payer ON payments (payer_ispb);
CREATE INDEX payments_payee ON payments (payee_ispb);
