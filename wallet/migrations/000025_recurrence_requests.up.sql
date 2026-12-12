-- The requests for the payer to confirm a recurrence (solicrec, sent as a pain.009).
CREATE TABLE recurrence_requests (
    id            text        PRIMARY KEY,
    recurrence_id text        NOT NULL REFERENCES recurrences (id),
    data          jsonb       NOT NULL,
    created_at    timestamptz NOT NULL
);
CREATE INDEX recurrence_requests_recurrence ON recurrence_requests (recurrence_id, created_at);
