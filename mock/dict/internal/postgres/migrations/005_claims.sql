CREATE TABLE claims (
    id            uuid        PRIMARY KEY,
    key           text        NOT NULL,
    type          text        NOT NULL,
    donor         text        NOT NULL,
    claimer       text        NOT NULL,
    status        text        NOT NULL,
    last_modified timestamptz NOT NULL,
    data          jsonb       NOT NULL
);
-- one claim of a key at a time
CREATE UNIQUE INDEX claims_open_key ON claims (key) WHERE status NOT IN ('CANCELLED', 'COMPLETED');
CREATE INDEX claims_donor ON claims (donor, last_modified);
CREATE INDEX claims_claimer ON claims (claimer, last_modified);
