-- MED funds recovery. A contest can follow the money through the accounts it went on to: a funds recovery in the DICT
-- instead of a single report.
ALTER TABLE med_contests ADD COLUMN track_funds boolean NOT NULL DEFAULT false;
ALTER TABLE med_contests ADD COLUMN funds_recovery_id text NOT NULL DEFAULT '';
CREATE INDEX med_contests_recovery ON med_contests (funds_recovery_id) WHERE funds_recovery_id <> '';

-- A report against the wallet made by a funds recovery of another participant.
ALTER TABLE med_reports ADD COLUMN funds_recovery_id text NOT NULL DEFAULT '';
CREATE INDEX med_reports_recovery ON med_reports (funds_recovery_id) WHERE funds_recovery_id <> '';

-- How far the wallet has read its event notifications: the cursor of the page to read from, and the last event acted on.
CREATE TABLE med_event_position (
    name    text   PRIMARY KEY,
    cursor  text   NOT NULL DEFAULT '',
    last_id bigint NOT NULL DEFAULT 0
);
