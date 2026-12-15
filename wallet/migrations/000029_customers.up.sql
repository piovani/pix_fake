CREATE TABLE customers (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    kind       text        NOT NULL CHECK (kind IN ('PERSON', 'COMPANY')),
    name       text        NOT NULL,
    tax_id     text        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE account_access (
    account_id       uuid        NOT NULL REFERENCES accounts (id),
    customer_id      uuid        NOT NULL REFERENCES customers (id),
    role             text        NOT NULL CHECK (role IN ('OWNER', 'DELEGATE', 'READ_ONLY')),
    max_amount_cents bigint      CHECK (max_amount_cents IS NULL OR (role = 'DELEGATE' AND max_amount_cents > 0)),
    created_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id, customer_id)
);

CREATE INDEX account_access_customer ON account_access (customer_id);

INSERT INTO customers (id, kind, name, tax_id, created_at)
SELECT id, CASE WHEN length(tax_id) = 14 THEN 'COMPANY' ELSE 'PERSON' END, holder_name, tax_id, created_at FROM accounts;

INSERT INTO account_access (account_id, customer_id, role, created_at)
SELECT id, id, 'OWNER', created_at FROM accounts;
