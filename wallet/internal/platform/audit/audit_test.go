package audit_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/med"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/pixkey"
	"pixfake/wallet/internal/platform/audit"
	"pixfake/wallet/internal/platform/db/dbtest"
	"pixfake/wallet/internal/schedule"
)

func TestEveryAuditedChange(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "ana")
	pool := dbtest.NewPool(t)
	l := customer.Ledger(pool).WithLimits(ledger.LimitPolicy{Default: ledger.Limits{Daily: 100}, NightStart: 20, NightEnd: 6})
	a, err := l.Open(ctx, ledger.Account{Branch: "0001", Number: "001", HolderName: "Ana", TaxID: "52998224725"})
	if err != nil {
		t.Fatal(err)
	}
	actions := func() []string {
		t.Helper()
		trail, err := audit.Of(ctx, pool, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range trail {
			if e.Actor != "ana" {
				t.Errorf("actor of %s = %q", e.Action, e.Actor)
			}
			out = append(out, e.Action)
		}
		return out
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	keys := pixkey.NewPostgres(pool)
	_, err = keys.Insert(ctx, pixkey.Key{Key: "ana@example.com", Type: pix.KeyEmail, AccountID: a.ID, RequestID: "11111111-1111-4111-8111-111111111111"})
	must(err)
	must(keys.Delete(ctx, "ana@example.com"))
	must(keys.Delete(ctx, "ana@example.com")) // already gone: nothing happened

	must(l.SetLimit(ctx, a.ID, ledger.LimitDaily, 50))

	payments := payment.NewPostgres(pool)
	p := payment.Payment{AccountID: a.ID, Direction: payment.Outbound, Type: payment.TypePix, Status: payment.Settled, AmountCents: 10,
		EndToEndID: "E9900000120261201000000000000001", CreatedAt: time.Now(), FinishedAt: time.Now()}
	stored, created, err := payments.Insert(ctx, p)
	must(err)
	if _, again, err := payments.Insert(ctx, p); err != nil || again || !created {
		t.Fatalf("insert: %v %v %v", created, again, err)
	}

	p.EndToEndID, p.Status, p.FinishedAt = "E9900000120261201000000000000002", payment.Pending, time.Time{}
	refused, _, err := payments.Insert(ctx, p)
	must(err)
	must(payments.Discard(ctx, refused.ID))
	must(payments.Discard(ctx, refused.ID)) // already gone

	_, _, err = med.NewPostgres(pool).InsertContest(ctx, med.Contest{AccountID: a.ID, PaymentID: stored.ID, TransactionID: p.EndToEndID,
		RequestID: "22222222-2222-4222-8222-222222222222", Situation: "SCAM", AmountCents: 10, Status: med.ContestOpening,
		CreatedAt: time.Now(), UpdatedAt: time.Now()})
	must(err)

	schedules := schedule.NewPostgres(pool)
	s, _, err := schedules.Create(ctx, schedule.Schedule{AccountID: a.ID, Kind: schedule.KindKey, Key: "ana@example.com", AmountCents: 10,
		Frequency: schedule.Once, CreatedAt: time.Now(),
		Occurrences: []schedule.Occurrence{{Seq: 1, Date: time.Now().AddDate(0, 0, 1), AmountCents: 10, Status: schedule.Scheduled}}})
	must(err)
	for range 2 { // the second finds nothing left to cancel
		_, err = schedules.Cancel(ctx, s.ID, "", time.Now())
		must(err)
	}

	want := []string{audit.KeyRegistered, audit.KeyRemoved, audit.LimitChanged, audit.PaymentCreated, audit.PaymentCreated,
		audit.PaymentDiscarded, audit.ContestOpened,
		audit.ScheduleCreated, audit.ScheduleCancelled}
	if got := actions(); !slices.Equal(got, want) {
		t.Errorf("trail = %v, want %v", got, want)
	}

	// a change that is rolled back leaves no row
	boom := errors.New("boom")
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := audit.Record(ctx, tx, a.ID, audit.KeyRemoved, "x", nil); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) || len(actions()) != len(want) {
		t.Errorf("after a rollback: %v, %v", err, actions())
	}
}
