-- the locations of the recurrences offered by composite QR code (/locrec)
CREATE TABLE rec_locations (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id uuid        NOT NULL REFERENCES accounts (id),
    token      text        NOT NULL UNIQUE,
    rec_id     text        UNIQUE REFERENCES recurrences (id),
    -- the charge of the code last made with the location, paid with it in journeys 3 and 4
    tx_id      text        NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL
);
CREATE INDEX rec_locations_account ON rec_locations (account_id, created_at);
