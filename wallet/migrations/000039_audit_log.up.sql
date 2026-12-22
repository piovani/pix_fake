-- what was done to an account: only inserted, in the transaction of the change, and without personal data
CREATE TABLE audit_log (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id uuid        NOT NULL,
    actor      text        NOT NULL,
    action     text        NOT NULL,
    subject_id text        NOT NULL,
    details    jsonb       NOT NULL,
    at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_log_account ON audit_log (account_id, id);
