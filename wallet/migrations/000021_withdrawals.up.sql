-- Pix Saque and Pix Troco. A payment keeps its purpose (OTHR or GSCB), the agent's modality, the facilitator and the
-- cash and purchase amounts as the pacs.008 carries them; NULL for any other payment. A resolution keeps what the
-- charge fixes, and whether the payer chooses the cash. A charge keeps valor.retirada as the API Pix writes it.
ALTER TABLE payments ADD COLUMN withdrawal jsonb;

ALTER TABLE resolutions
    ADD COLUMN withdrawal    jsonb,
    ADD COLUMN cash_editable boolean NOT NULL DEFAULT false;

ALTER TABLE charges ADD COLUMN withdrawal jsonb;
ALTER TABLE charges ADD CONSTRAINT charges_withdrawal_kind_check CHECK (withdrawal IS NULL OR kind = 'cob');
ALTER TABLE charge_revisions ADD COLUMN withdrawal jsonb;
