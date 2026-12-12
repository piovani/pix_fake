-- The charges (pain.013) the simulated banks got for their customers, paid on their date.
CREATE TABLE automatic_charges (
    end_to_end_id text        PRIMARY KEY,
    mandate_id    text        NOT NULL REFERENCES automatic_authorizations (id),
    status        text        NOT NULL,
    date          text        NOT NULL,
    data          jsonb       NOT NULL,
    created_at    timestamptz NOT NULL
);
CREATE INDEX automatic_charges_mandate ON automatic_charges (mandate_id, created_at);
CREATE INDEX automatic_charges_due ON automatic_charges (date) WHERE status = 'SCHEDULED';
