package ledger

import (
	"context"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/platform/db/dbtest"
)

func TestMovementsByDateUseTheIndex(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPool(t)
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	// a long history, of which a range of dates is a small part
	for _, sql := range []string{
		`INSERT INTO accounts (id, branch, number, account_type) VALUES ('0a1b2c3d-0001-4000-8000-000000000001', '0001', '1', 'CACC')`,
		`INSERT INTO ledger_entries (account_id, kind, amount_cents, reference, created_at)
			SELECT '0a1b2c3d-0001-4000-8000-000000000001', 'CREDIT', 1, 'r' || n, now() - n * interval '1 hour'
			FROM generate_series(1, 20000) n`,
		"ANALYZE ledger_entries",
	} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	args := movementsArgs("0a1b2c3d-0001-4000-8000-000000000001", 0, 50, []MovementFilter{{From: time.Now().Add(-time.Hour), To: time.Now()}})
	rows, err := conn.Query(ctx, "EXPLAIN "+movementsQuery, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(line + "\n")
	}
	if !strings.Contains(plan.String(), "ledger_entries_account_date") {
		t.Errorf("the date index is not used:\n%s", plan.String())
	}
}
