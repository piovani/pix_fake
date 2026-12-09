DROP TABLE automatic_offers;
ALTER TABLE automatic_mandates
    DROP COLUMN journey,
    DROP COLUMN debtor_name,
    DROP COLUMN debtor_tax_id,
    DROP COLUMN rec_created_at,
    DROP COLUMN authorized_at;
