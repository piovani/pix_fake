DROP TABLE limit_usage;
DROP TABLE limit_changes;
ALTER TABLE accounts DROP COLUMN per_transaction_limit_cents, DROP COLUMN daily_limit_cents, DROP COLUMN night_limit_cents;
