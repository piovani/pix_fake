-- Pix Automático: the cancellation of one charge (camt.055, answered with a camt.029).
ALTER TABLE automatic_instructions
    ADD COLUMN cancellation_id        text NOT NULL DEFAULT '',
    ADD COLUMN cancellation_by        text NOT NULL DEFAULT '',
    ADD COLUMN cancellation_reason    text NOT NULL DEFAULT '',
    ADD COLUMN cancellation_status    text NOT NULL DEFAULT '' CHECK (cancellation_status IN ('', 'PENDING', 'ACCEPTED', 'REJECTED')),
    ADD COLUMN cancellation_rejection text NOT NULL DEFAULT '';
