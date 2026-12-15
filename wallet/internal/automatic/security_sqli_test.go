package automatic

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"pixfake/wallet/internal/platform/db/dbtest"
)

func TestHDefense_InjectionInTheReceiverFiltersNeverReachesTheSQL(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	rec := f.approved(t)
	if _, err := f.recv.CreateCharge(ctx, padariaID, "", chargeIn(rec, nil)); err != nil {
		t.Fatal(err)
	}
	from, to := start.Add(-time.Hour), start.Add(time.Hour)
	recurrences := map[string]func(string) RecurrenceQuery{
		"debtor":    func(p string) RecurrenceQuery { return RecurrenceQuery{DebtorTaxID: p} },
		"status":    func(p string) RecurrenceQuery { return RecurrenceQuery{Status: p} },
		"agreement": func(p string) RecurrenceQuery { return RecurrenceQuery{Agreement: p} },
	}
	charges := map[string]func(string) ChargeQuery{
		"debtor":     func(p string) ChargeQuery { return ChargeQuery{DebtorTaxID: p} },
		"status":     func(p string) ChargeQuery { return ChargeQuery{Status: p} },
		"agreement":  func(p string) ChargeQuery { return ChargeQuery{Agreement: p} },
		"recurrence": func(p string) ChargeQuery { return ChargeQuery{RecurrenceID: p} },
	}
	for name, build := range recurrences {
		for _, payload := range dbtest.InjectionPayloads {
			t.Run("recurrences/"+name+"/"+payload, func(t *testing.T) {
				q := build(payload)
				q.From, q.To, q.Limit = from, to, 10
				q.AccountID = padariaID

				list, total, err := f.recv.Recurrences(ctx, q)

				if err != nil && !errors.Is(err, ErrInvalid) {
					t.Fatalf("the filter reached the database as a storage error: %v", err)
				}
				if len(list) != 0 || total != 0 {
					t.Fatalf("the filter %q matched %d recurrences (total %d); want none", payload, len(list), total)
				}
			})
		}
	}
	for name, build := range charges {
		for _, payload := range dbtest.InjectionPayloads {
			t.Run("charges/"+name+"/"+payload, func(t *testing.T) {
				q := build(payload)
				q.From, q.To, q.Limit = from, to, 10
				q.AccountID = padariaID

				list, total, err := f.recv.Charges(ctx, q)

				if err != nil && !errors.Is(err, ErrInvalid) {
					t.Fatalf("the filter reached the database as a storage error: %v", err)
				}
				if len(list) != 0 || total != 0 {
					t.Fatalf("the filter %q matched %d charges (total %d); want none", payload, len(list), total)
				}
			})
		}
	}

	rs, rTotal, rErr := f.recv.Recurrences(ctx, RecurrenceQuery{AccountID: padariaID, From: from, To: to, Limit: 10})
	cs, cTotal, cErr := f.recv.Charges(ctx, ChargeQuery{AccountID: padariaID, From: from, To: to, Limit: 10})
	if rErr != nil || cErr != nil || rTotal != 1 || len(rs) != 1 || cTotal != 1 || len(cs) != 1 {
		t.Fatalf("after the payloads: %d recurrences (%v), %d charges (%v); want 1 and 1", rTotal, rErr, cTotal, cErr)
	}
}

func TestExploitH2_ANonUUIDAccountIsAStorageErrorInTheReceiverLists(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	f.approved(t)
	window := RecurrenceQuery{AccountID: "not-a-uuid", From: start.Add(-time.Hour), To: start.Add(time.Hour), Limit: 10}

	_, _, recurrencesErr := f.recv.Recurrences(ctx, window)
	_, _, chargesErr := f.recv.Charges(ctx, ChargeQuery{AccountID: window.AccountID, From: window.From, To: window.To, Limit: 10})

	for name, err := range map[string]error{"recurrences": recurrencesErr, "charges": chargesErr} {
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "22P02" {
			t.Fatalf("%s of a non-UUID account gave %v; the finding is SQLSTATE 22P02 where cob and payment answer an empty list", name, err)
		}
	}
}
