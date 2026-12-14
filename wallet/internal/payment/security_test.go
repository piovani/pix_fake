package payment

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestEDefense_WithdrawalLimitIsCheckedAgainWhenTheNightFallsBetweenResolveAndPay(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.clock = time.Date(2026, 11, 21, 22, 59, 59, 0, time.UTC)
	f.withdrawalCharge("0.00", "300.00", false, false)
	r, err := f.svc.ResolveQRCode(ctx, anaID, dynamicCode)
	if err != nil {
		t.Fatalf("resolving at 19:59:59 in Brasília: %v", err)
	}

	f.clock = time.Date(2026, 11, 21, 23, 0, 0, 0, time.UTC)
	_, err = f.svc.Pay(ctx, PayInput{ResolutionID: r.ID, AmountCents: 30000})

	if !errors.Is(err, ErrWithdrawalLimit) {
		t.Fatalf("Pay at 20:00 of a cash resolved by day: %v; want ErrWithdrawalLimit", err)
	}
}

func TestEDefense_EditableCashAboveTheLimitIsRefusedAtPay(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.clock = time.Date(2026, 11, 21, 23, 30, 0, 0, time.UTC)
	f.withdrawalCharge("0.00", "0.00", false, true)
	r, err := f.svc.ResolveQRCode(ctx, anaID, dynamicCode)
	if err != nil {
		t.Fatal(err)
	}

	for name, cents := range map[string]int64{"one centavo above": 10001, "far above": 5000000, "negative": -10000, "zero": 0} {
		if _, err := f.svc.Pay(ctx, PayInput{ResolutionID: r.ID, AmountCents: cents}); err == nil {
			t.Errorf("%s: cash of %d at night was accepted", name, cents)
		}
	}
}

func TestEDefense_ATrocoCannotHaveMoreCashThanThePurchasePlusTheLimit(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.clock = time.Date(2026, 11, 21, 23, 30, 0, 0, time.UTC)
	f.withdrawalCharge("30.00", "0.00", true, true)
	r, err := f.svc.ResolveQRCode(ctx, anaID, dynamicCode)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.Pay(ctx, PayInput{ResolutionID: r.ID, AmountCents: 3000 + 10001}); !errors.Is(err, ErrWithdrawalLimit) {
		t.Fatalf("troco of 100.01 at night: %v; want ErrWithdrawalLimit", err)
	}
	if _, err := f.svc.Pay(ctx, PayInput{ResolutionID: r.ID, AmountCents: 2999}); err == nil {
		t.Fatal("an amount below the purchase left a negative cash")
	}
}

func TestExploitE2_NothingAddsUpTheCashOfADay(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.clock = time.Date(2026, 11, 21, 15, 0, 0, 0, time.UTC)
	f.svc.WithWithdrawalLimits(1000, 0)

	paid := 0
	for range 3 {
		f.withdrawalCharge("0.00", "10.00", false, false)
		r, err := f.svc.ResolveQRCode(ctx, anaID, dynamicCode)
		if err != nil {
			t.Fatalf("resolving the %dth saque of the day: %v", paid+1, err)
		}
		if _, err := f.svc.Pay(ctx, PayInput{ResolutionID: r.ID, AmountCents: 1000}); err != nil {
			t.Fatalf("paying the %dth saque of the day: %v", paid+1, err)
		}
		paid++
	}

	if paid != 3 {
		t.Fatalf("%d saques of the day were paid; the finding is that every one is, each at the limit, with no sum over the day", paid)
	}
}
