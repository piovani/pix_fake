-- The charges of the recurrences (cobr, sent as a pain.013), each with its tries (tentativas) in data; the tries are
-- found by EndToEndId, which is what the pain.014 and the pacs.008 carry.
CREATE TABLE recurring_charges (
    tx_id         text        PRIMARY KEY,
    recurrence_id text        NOT NULL REFERENCES recurrences (id),
    account_id    uuid        NOT NULL REFERENCES accounts (id),
    status        text        NOT NULL,
    debtor_tax_id text        NOT NULL,
    agreement     text        NOT NULL DEFAULT '',
    due_date      date        NOT NULL,
    data          jsonb       NOT NULL,
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL
);
CREATE INDEX recurring_charges_account ON recurring_charges (account_id, created_at);
CREATE INDEX recurring_charges_recurrence ON recurring_charges (recurrence_id, due_date);

CREATE TABLE recurring_charge_attempts (
    end_to_end_id text PRIMARY KEY,
    tx_id         text NOT NULL REFERENCES recurring_charges (tx_id)
);
CREATE INDEX recurring_charge_attempts_charge ON recurring_charge_attempts (tx_id);
