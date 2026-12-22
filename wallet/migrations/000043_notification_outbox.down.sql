DROP TRIGGER payments_notify ON payments;
DROP TRIGGER med_contests_notify ON med_contests;
DROP TRIGGER med_reports_notify ON med_reports;
DROP FUNCTION notify_payment();
DROP FUNCTION notify_contest();
DROP FUNCTION notify_block();
DROP TABLE notification_outbox;
