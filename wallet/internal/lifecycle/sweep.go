// Package lifecycle applies docs/security/data-retention.md: how long personal data stays, what is anonymized after,
// and the export a customer may ask for.
package lifecycle

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// RecordYears is the minimum of Circular BCB 3.978, art. 67, counted from the first day of the year after the
	// operation or after the end of the relationship.
	RecordYears = 10
	// ConvenienceDays is how long what is not a record of anything stays: a project choice.
	ConvenienceDays = 90

	anonymized = "ANONYMIZED"
)

// Cutoffs returns the instant before which a record, and before which a convenience, is no longer kept at now.
func Cutoffs(now time.Time) (records, convenience time.Time) {
	return time.Date(now.UTC().Year()-RecordYears, 1, 1, 0, 0, 0, 0, time.UTC), now.AddDate(0, 0, -ConvenienceDays)
}

// openCase is true while a MED case still needs the payment $p and the report of the payment that was disputed.
const openCase = `(
	EXISTS (SELECT 1 FROM med_reports m WHERE m.payment_id = p.id AND (m.status IN ('OPEN','ACKNOWLEDGED') OR m.block_status = 'HELD'))
	OR EXISTS (SELECT 1 FROM med_contests c WHERE c.payment_id = p.id AND c.status NOT IN ('REFUNDED','REJECTED','CANCELLED'))
	OR EXISTS (SELECT 1 FROM med_refunds r WHERE r.payment_id = p.id AND r.status <> 'CLOSED'))`

// closedAccounts are those closed before the given argument.
func closedAccounts(arg string) string {
	return `(SELECT id FROM accounts WHERE status = 'CLOSED' AND closed_at < ` + arg + `)`
}

type step struct {
	table string
	// sql takes the records cutoff as $1, or the convenience cutoff when short is set. Each statement leaves alone
	// what it has already done, so a second sweep changes nothing.
	sql   string
	short bool
}

var steps = []step{
	{table: "contacts", short: true, sql: `DELETE FROM contacts WHERE account_id IN ` + closedAccounts("$1")},
	{table: "webhooks", short: true, sql: `DELETE FROM webhooks WHERE account_id IN ` + closedAccounts("$1")},
	{table: "notification_outbox", short: true, sql: `DELETE FROM notification_outbox
		WHERE created_at < $1 AND (sent_at IS NOT NULL OR failed_at IS NOT NULL)`},
	{table: "openfinance_initiations", sql: `UPDATE openfinance_initiations SET creditor = '{}', payer_tax_id = '', key = '', description = ''
		WHERE created_at < $1 AND (creditor <> '{}' OR payer_tax_id <> '' OR key <> '' OR description <> '')`},
	{table: "pix_keys", sql: `DELETE FROM pix_keys WHERE account_id IN ` + closedAccounts("$1")},
	{table: "customers", sql: `UPDATE customers c SET name = '` + anonymized + `', tax_id = ''
		WHERE (c.name <> '` + anonymized + `' OR c.tax_id <> '')
		AND EXISTS (SELECT 1 FROM account_access a WHERE a.customer_id = c.id AND a.is_holder)
		AND NOT EXISTS (SELECT 1 FROM account_access a JOIN accounts acc ON acc.id = a.account_id
			WHERE a.customer_id = c.id AND (acc.status <> 'CLOSED' OR acc.closed_at IS NULL OR acc.closed_at >= $1))`},
	{table: "payments", sql: `UPDATE payments p SET counterparty = redact_personal(counterparty), message = '', received_key = ''
		WHERE p.created_at < $1 AND p.status <> 'PENDING'
		AND (counterparty <> redact_personal(counterparty) OR message <> '' OR received_key <> '')
		AND NOT (p.type = 'BOOK_TRANSFER' AND p.direction = 'OUTBOUND' AND p.report_status <> 'ACCEPTED')
		AND NOT EXISTS (SELECT 1 FROM webhook_deliveries w WHERE w.payment_id = p.id AND w.delivered_at IS NULL AND w.failed_at IS NULL)
		AND NOT ` + openCase},
	// a resolution goes with its payment, which was anonymized just above; one never paid is only a convenience
	{table: "resolutions", sql: `UPDATE resolutions r SET payee = redact_personal(payee), key = '', charge_jws = '', signals = NULL
		WHERE (payee <> redact_personal(payee) OR key <> '' OR charge_jws <> '' OR signals IS NOT NULL)
		AND EXISTS (SELECT 1 FROM payments p WHERE p.resolution_id = r.id AND p.created_at < $1
			AND p.counterparty = redact_personal(p.counterparty) AND p.message = '' AND p.received_key = ''
			AND p.status <> 'PENDING' AND NOT (p.type = 'BOOK_TRANSFER' AND p.direction = 'OUTBOUND' AND p.report_status <> 'ACCEPTED')
			AND NOT ` + openCase + `)`},
	{table: "resolutions", short: true, sql: `UPDATE resolutions r SET payee = redact_personal(payee), key = '', charge_jws = '', signals = NULL
		WHERE r.expires_at < $1 AND (payee <> redact_personal(payee) OR key <> '' OR charge_jws <> '' OR signals IS NOT NULL)
		AND NOT EXISTS (SELECT 1 FROM payments p WHERE p.resolution_id = r.id)
		AND NOT EXISTS (SELECT 1 FROM automatic_offers o WHERE o.resolution_id = r.id AND o.status IN ('OPEN','ACCEPTED'))`},
	{table: "charges", sql: `UPDATE charges c SET debtor = NULL, payer_request = '', info = '[]'
		WHERE c.created_at < $1 AND (debtor IS NOT NULL OR payer_request <> '' OR info <> '[]')
		AND (c.status <> 'ATIVA'
			OR (c.kind = 'cob' AND c.created_at + make_interval(secs => c.expiration) < $1)
			OR (c.kind = 'cobv' AND c.due_date + c.validity_after_due < $1::date))`},
	{table: "charge_revisions", sql: `UPDATE charge_revisions r SET debtor = NULL, payer_request = '', info = '[]'
		WHERE r.revised_at < $1 AND (debtor IS NOT NULL OR payer_request <> '' OR info <> '[]')
		AND EXISTS (SELECT 1 FROM charges c WHERE c.account_id = r.account_id AND c.tx_id = r.tx_id
			AND c.debtor IS NULL AND c.payer_request = '' AND c.info = '[]' AND c.created_at < $1)`},
	{table: "recurrences", sql: `UPDATE recurrences SET data = redact_personal(data), debtor_tax_id = ''
		WHERE updated_at < $1 AND status NOT IN ('CRIADA','APROVADA') AND (data <> redact_personal(data) OR debtor_tax_id <> '')`},
	{table: "recurrence_requests", sql: `UPDATE recurrence_requests q SET data = redact_personal(data)
		WHERE q.created_at < $1 AND data <> redact_personal(data)
		AND EXISTS (SELECT 1 FROM recurrences r WHERE r.id = q.recurrence_id AND r.debtor_tax_id = '')`},
	{table: "recurring_charges", sql: `UPDATE recurring_charges SET data = redact_personal(data), debtor_tax_id = ''
		WHERE updated_at < $1 AND status NOT IN ('CRIADA','ATIVA') AND (data <> redact_personal(data) OR debtor_tax_id <> '')`},
	{table: "automatic_mandates", sql: `UPDATE automatic_mandates SET creditor_name = '', creditor_tax_id = '', payer_tax_id = '',
		payer_branch = '', payer_account = '', debtor_name = '', debtor_tax_id = '', contract = '', description = ''
		WHERE updated_at < $1 AND status IN ('REJECTED','CANCELLED')
		AND (creditor_name <> '' OR creditor_tax_id <> '' OR payer_tax_id <> '' OR payer_branch <> '' OR payer_account <> ''
			OR debtor_name <> '' OR debtor_tax_id <> '' OR contract <> '' OR description <> '')`},
	{table: "automatic_instructions", sql: `UPDATE automatic_instructions SET receiver = redact_personal(receiver), message = ''
		WHERE updated_at < $1 AND status <> 'SCHEDULED' AND (receiver <> redact_personal(receiver) OR message <> '')`},
	{table: "automatic_offers", sql: `UPDATE automatic_offers SET terms = redact_personal(terms), jws = '', message = ''
		WHERE updated_at < $1 AND status NOT IN ('OPEN','ACCEPTED') AND (terms <> redact_personal(terms) OR jws <> '' OR message <> '')`},
	{table: "automatic_cancellations", sql: `UPDATE automatic_cancellations SET counterparty = '', originator = ''
		WHERE updated_at < $1 AND status <> 'PENDING' AND (counterparty <> '' OR originator <> '')`},
	{table: "scheduled_payments", sql: `UPDATE scheduled_payments s SET key = '', message = ''
		WHERE s.created_at < $1 AND (key <> '' OR message <> '')
		AND (s.cancelled_at IS NOT NULL OR s.frequency <> 'MANUAL')
		AND NOT EXISTS (SELECT 1 FROM scheduled_occurrences o WHERE o.schedule_id = s.id AND (o.status = 'SCHEDULED' OR o.updated_at >= $1))
		AND NOT EXISTS (SELECT 1 FROM automatic_mandates m WHERE m.schedule_id = s.id AND m.status IN ('PENDING','ACTIVE'))`},
	{table: "med_reports", sql: `UPDATE med_reports SET details = ''
		WHERE updated_at < $1 AND status IN ('CLOSED','CANCELLED') AND block_status <> 'HELD' AND details <> ''`},
	{table: "med_contests", sql: `UPDATE med_contests SET details = ''
		WHERE updated_at < $1 AND status IN ('REFUNDED','REJECTED','CANCELLED') AND details <> ''`},
}

// Sweep anonymizes what the policy no longer keeps at now, and counts the rows changed by table.
func Sweep(ctx context.Context, pool *pgxpool.Pool, now time.Time) (map[string]int64, error) {
	records, convenience := Cutoffs(now)
	changed := map[string]int64{}
	for _, s := range steps {
		cutoff := records
		if s.short {
			cutoff = convenience
		}
		tag, err := pool.Exec(ctx, s.sql, cutoff)
		if err != nil {
			return changed, fmt.Errorf("retention of %s: %w", s.table, err)
		}
		if n := tag.RowsAffected(); n > 0 {
			changed[s.table] += n
		}
	}
	return changed, nil
}
