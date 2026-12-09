-- Pix Automático, the wallet as the receiver's PSP: the recurrences its customers make (rec of the API Pix). Each is kept
-- whole in data; the columns are what the lists filter on.
CREATE TABLE recurrences (
    id            text        PRIMARY KEY,
    account_id    uuid        NOT NULL REFERENCES accounts (id),
    status        text        NOT NULL,
    debtor_tax_id text        NOT NULL,
    agreement     text        NOT NULL DEFAULT '',
    data          jsonb       NOT NULL,
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL
);
CREATE INDEX recurrences_account ON recurrences (account_id, created_at);
