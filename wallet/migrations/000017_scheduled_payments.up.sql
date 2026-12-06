-- Scheduled payments (Pix Agendado) and their occurrences. A series of another product (the Pix Automático) uses the same
-- tables with its own kind, and adds its occurrences one by one (frequency MANUAL).
CREATE TABLE scheduled_payments (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id   uuid        NOT NULL REFERENCES accounts (id),
    kind         text        NOT NULL,
    key          text        NOT NULL DEFAULT '',
    amount_cents bigint      NOT NULL CHECK (amount_cents >= 0),
    message      text        NOT NULL DEFAULT '',
    frequency    text        NOT NULL CHECK (frequency IN ('ONCE', 'WEEKLY', 'MONTHLY', 'MANUAL')),
    reference    text        NOT NULL DEFAULT '',
    request_id   text        UNIQUE,
    created_at   timestamptz NOT NULL,
    cancelled_at timestamptz
);

CREATE INDEX scheduled_payments_account ON scheduled_payments (account_id, created_at DESC);

CREATE TABLE scheduled_occurrences (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    schedule_id    uuid        NOT NULL REFERENCES scheduled_payments (id),
    seq            integer     NOT NULL,
    due_date       date        NOT NULL,
    amount_cents   bigint      NOT NULL CHECK (amount_cents > 0),
    external_id    text        NOT NULL DEFAULT '',
    status         text        NOT NULL CHECK (status IN ('SCHEDULED', 'EXECUTED', 'FAILED', 'CANCELLED')),
    payment_id     uuid        UNIQUE,
    failure_reason text        NOT NULL DEFAULT '',
    -- what the executor recorded before paying (the resolution of a key), so a run cut short pays the same payment
    progress       text        NOT NULL DEFAULT '',
    attempts       integer     NOT NULL DEFAULT 0,
    claim_token    uuid,
    claimed_until  timestamptz,
    updated_at     timestamptz NOT NULL,
    UNIQUE (schedule_id, seq)
);

CREATE UNIQUE INDEX scheduled_occurrences_external ON scheduled_occurrences (schedule_id, external_id) WHERE external_id <> '';
CREATE INDEX scheduled_occurrences_due ON scheduled_occurrences (due_date) WHERE status = 'SCHEDULED';
