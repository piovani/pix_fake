package invariant_test

import (
	"context"
	"strings"
	"testing"

	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/invariant"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/platform/db/dbtest"
)

func TestCheck(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPool(t)
	l := customer.Ledger(pool)
	a, err := l.Open(ctx, ledger.Account{Branch: "0001", Number: "001", HolderName: "Ana", TaxID: "52998224725"})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Credit(ctx, a.ID, 1000, "deposit"); err != nil {
		t.Fatal(err)
	}
	found := func(want ...string) {
		t.Helper()
		got, err := invariant.Check(ctx, pool)
		if err != nil || len(got) != len(want) {
			t.Fatalf("findings = %q, %v; want %d", got, err, len(want))
		}
		for i := range want {
			if !strings.Contains(got[i], want[i]) {
				t.Errorf("finding %q does not say %q", got[i], want[i])
			}
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	found()

	r, err := l.Reserve(ctx, a.ID, 100, "payment-1")
	if err != nil {
		t.Fatal(err)
	}
	found() // too young to be an orphan
	exec(`UPDATE reservations SET created_at = now() - interval '1 hour' WHERE id = $1`, r.ID)
	found("holds money with no payment")

	exec(`ALTER TABLE accounts DROP CONSTRAINT accounts_available_cents_check`)
	exec(`UPDATE accounts SET available_cents = -1 WHERE id = $1`, a.ID)
	found("negative balance", "holds money with no payment")

	exec(`INSERT INTO payments (account_id, direction, type, status, amount_cents, end_to_end_id, counterparty)
		VALUES ($1, 'OUTBOUND', 'PIX', 'SETTLED', 100, 'E1', '{}')`, a.ID)
	found("negative balance", "settled without a debit", "holds money with no payment")
}
