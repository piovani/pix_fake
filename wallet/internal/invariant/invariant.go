// Package invariant checks that the money of the wallet adds up, whatever stopped halfway.
package invariant

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A reservation this young may still be waiting for its payment to be written.
const grace = "1 minute"

const query = `
	SELECT 'account ' || id || ' has a negative balance' FROM accounts WHERE available_cents < 0 OR reserved_cents < 0
	UNION ALL
	SELECT 'reservation ' || r.id || ' holds money with no payment in progress' FROM reservations r
	WHERE r.status = 'HELD' AND r.purpose = 'PAYMENT' AND r.created_at < now() - $1::interval
		AND NOT EXISTS (SELECT 1 FROM payments p WHERE p.reservation_id = r.id AND p.status = 'PENDING')
	UNION ALL
	SELECT 'payment ' || p.id || ' settled without a debit' FROM payments p
	WHERE p.direction = 'OUTBOUND' AND p.status = 'SETTLED'
		AND NOT EXISTS (SELECT 1 FROM reservations r WHERE r.id = p.reservation_id AND r.status = 'SETTLED')
		AND NOT EXISTS (SELECT 1 FROM ledger_entries e
			WHERE e.account_id = p.account_id AND e.kind = 'DEBIT' AND e.reference = p.end_to_end_id)
	ORDER BY 1`

// Check returns what does not add up; nothing when all does.
func Check(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	rows, err := pool.Query(ctx, query, grace)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
