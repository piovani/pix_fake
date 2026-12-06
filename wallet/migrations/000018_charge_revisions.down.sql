DROP TABLE charge_revisions;
DROP INDEX charges_created_at;
-- Fails while a charge has no location: bind one first.
ALTER TABLE charges ALTER COLUMN location_id SET NOT NULL;
