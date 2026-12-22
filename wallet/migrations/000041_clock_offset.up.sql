-- development only: how far the controlled clock is from the real one
CREATE TABLE clock_offset (
    singleton boolean PRIMARY KEY CHECK (singleton),
    offset_ns bigint  NOT NULL
);
