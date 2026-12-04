DROP TABLE med_event_position;
DROP INDEX med_reports_recovery;
ALTER TABLE med_reports DROP COLUMN funds_recovery_id;
DROP INDEX med_contests_recovery;
ALTER TABLE med_contests DROP COLUMN funds_recovery_id;
ALTER TABLE med_contests DROP COLUMN track_funds;
