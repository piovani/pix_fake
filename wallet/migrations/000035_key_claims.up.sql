-- which accounts a claim of the DICT concerns
CREATE TABLE key_claims (
    claim_id   uuid        NOT NULL,
    account_id uuid        NOT NULL REFERENCES accounts (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (claim_id, account_id)
);
