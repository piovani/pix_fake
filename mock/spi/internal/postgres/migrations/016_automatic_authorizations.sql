-- Pix Automático, the simulated banks as payers' PSPs: the recurrences their customers were asked to authorize, kept
-- whole in data.
CREATE TABLE automatic_authorizations (
    id          text        PRIMARY KEY,
    participant text        NOT NULL,
    data        jsonb       NOT NULL,
    created_at  timestamptz NOT NULL
);
