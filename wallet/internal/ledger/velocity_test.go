package ledger_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/platform/db/dbtest"
)

// Payments made at the same time cannot all slip under the velocity limit.
func TestVelocityOfConcurrentPayments(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	many := int64(1_000_000)
	l := customer.Ledger(dbtest.NewPool(t)).WithLimits(ledger.LimitPolicy{
		Default: ledger.Limits{PerTransaction: many, Daily: many, Night: many}, NightStart: 20, NightEnd: 6,
		VelocityMax: 5, VelocityWindow: 10 * time.Minute,
	}).WithClock(func() time.Time { return now })
	a, err := l.Open(ctx, ledger.Account{Branch: "0001", Number: "001", HolderName: "Ana", TaxID: "52998224725"})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Credit(ctx, a.ID, 10000, "seed"); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := range 20 {
		wg.Go(func() {
			_, err := l.Reserve(ctx, a.ID, 1, fmt.Sprintf("p%d", i), ledger.Spend{})
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	made := 0
	for err := range errs {
		if err == nil {
			made++
		} else if !errors.Is(err, ledger.ErrLimitExceeded) {
			t.Fatal(err)
		}
	}
	if made != 5 {
		t.Fatalf("%d payments made, want 5", made)
	}

	if _, err := l.Reserve(ctx, a.ID, 1, "debit", ledger.Spend{Unattended: true}); err != nil {
		t.Errorf("an authorised debit: %v", err)
	}
	now = now.Add(11 * time.Minute)
	if _, err := l.Reserve(ctx, a.ID, 1, "later", ledger.Spend{}); err != nil {
		t.Errorf("after the window: %v", err)
	}
}
