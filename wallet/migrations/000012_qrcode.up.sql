-- A payment of a QR code carries its initiation form (QRES, QRDN) and the receiver's txid; a resolution of one, the
-- amount the code fixes.
ALTER TABLE resolutions
    ADD COLUMN initiation   text   NOT NULL DEFAULT '',
    ADD COLUMN tx_id        text   NOT NULL DEFAULT '',
    ADD COLUMN amount_cents bigint NOT NULL DEFAULT 0;

ALTER TABLE payments
    ADD COLUMN initiation text NOT NULL DEFAULT '',
    ADD COLUMN tx_id      text NOT NULL DEFAULT '';
