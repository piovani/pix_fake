-- what a user is to be told, written by the same transaction as the event, whatever code path made it (phase 17)
CREATE TABLE notification_outbox (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id uuid        NOT NULL,
    event      text        NOT NULL,
    ref_id     text        NOT NULL,
    status     text        NOT NULL,
    data       jsonb       NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    -- due at once: the sweep compares it with the wallet's clock, not the database's
    next_at    timestamptz NOT NULL DEFAULT '-infinity',
    attempts   integer     NOT NULL DEFAULT 0,
    sent_at    timestamptz,
    failed_at  timestamptz,
    -- each thing is told once
    UNIQUE (event, ref_id, status)
);
CREATE INDEX notification_outbox_pending ON notification_outbox (next_at) WHERE sent_at IS NULL AND failed_at IS NULL;

CREATE FUNCTION notify_payment() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE kind text;
BEGIN
    IF TG_OP = 'UPDATE' AND OLD.status = NEW.status THEN RETURN NEW; END IF;
    IF NEW.status = 'SETTLED' THEN
        kind := CASE WHEN NEW.type = 'RETURN' THEN 'pix.returned' WHEN NEW.direction = 'INBOUND' THEN 'pix.received' ELSE 'pix.sent' END;
    ELSIF NEW.status = 'REJECTED' AND NEW.direction = 'OUTBOUND' THEN
        kind := 'pix.failed';
    ELSE
        RETURN NEW;
    END IF;
    INSERT INTO notification_outbox (account_id, event, ref_id, status, data)
    VALUES (NEW.account_id, kind, NEW.id::text, NEW.status,
        jsonb_build_object('paymentId', NEW.id, 'amountCents', NEW.amount_cents, 'direction', NEW.direction))
    ON CONFLICT DO NOTHING;
    RETURN NEW;
END $$;
CREATE TRIGGER payments_notify AFTER INSERT OR UPDATE OF status ON payments FOR EACH ROW EXECUTE FUNCTION notify_payment();

CREATE FUNCTION notify_contest() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND OLD.status = NEW.status THEN RETURN NEW; END IF;
    INSERT INTO notification_outbox (account_id, event, ref_id, status, data)
    VALUES (NEW.account_id, 'contest.updated', NEW.id::text, NEW.status,
        jsonb_build_object('contestId', NEW.id, 'paymentId', NEW.payment_id, 'status', NEW.status))
    ON CONFLICT DO NOTHING;
    RETURN NEW;
END $$;
CREATE TRIGGER med_contests_notify AFTER INSERT OR UPDATE OF status ON med_contests FOR EACH ROW EXECUTE FUNCTION notify_contest();

CREATE FUNCTION notify_block() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.account_id IS NULL OR NEW.block_status <> 'HELD' OR NEW.blocked_cents <= 0 THEN RETURN NEW; END IF;
    -- only the change that blocks is told: the old outbox row is deleted after some time, so it cannot be the only guard
    IF TG_OP = 'UPDATE' AND OLD.block_status = 'HELD' AND OLD.blocked_cents > 0 THEN RETURN NEW; END IF;
    INSERT INTO notification_outbox (account_id, event, ref_id, status, data)
    VALUES (NEW.account_id, 'money.blocked', NEW.id, '', jsonb_build_object('reportId', NEW.id, 'amountCents', NEW.blocked_cents))
    ON CONFLICT DO NOTHING;
    RETURN NEW;
END $$;
CREATE TRIGGER med_reports_notify AFTER INSERT OR UPDATE ON med_reports FOR EACH ROW EXECUTE FUNCTION notify_block();
