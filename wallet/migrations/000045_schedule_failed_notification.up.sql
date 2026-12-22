-- a scheduled Pix that fails before its payment exists leaves no payment to tell it
CREATE FUNCTION notify_schedule_failure() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO notification_outbox (account_id, event, ref_id, status, data)
    SELECT s.account_id, 'pix.schedule_failed', NEW.id::text, NEW.status,
        jsonb_build_object('scheduleId', s.id, 'occurrenceId', NEW.id, 'amountCents', NEW.amount_cents, 'reason', NEW.failure_reason)
    FROM scheduled_payments s WHERE s.id = NEW.schedule_id
        -- a run cut short may have left the payment unrecorded on the occurrence; progress is its resolution
        AND NOT EXISTS (SELECT 1 FROM payments p WHERE p.resolution_id::text = NEW.progress)
    ON CONFLICT DO NOTHING;
    RETURN NEW;
END $$;
CREATE TRIGGER scheduled_occurrences_notify AFTER UPDATE OF status ON scheduled_occurrences FOR EACH ROW
    WHEN (NEW.status = 'FAILED' AND OLD.status <> 'FAILED' AND NEW.payment_id IS NULL)
    EXECUTE FUNCTION notify_schedule_failure();
