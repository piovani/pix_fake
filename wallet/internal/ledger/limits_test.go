package ledger_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"pixfake/wallet/internal/ledger"
)

// limited is a ledger with limits and a clock the test moves; times are in Brasília.
func limited(t *testing.T, limits ledger.Limits) (*ledger.Ledger, *time.Time) {
	t.Helper()
	now := at(t, 10, 12, 0)
	l := newLedger(t).WithLimits(ledger.LimitPolicy{Default: limits, NightStart: 20, NightEnd: 6, IncreaseDelay: 24 * time.Hour}).
		WithClock(func() time.Time { return now })
	return l, &now
}

func at(t *testing.T, day, hour, minute int) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(2026, 12, day, hour, minute, 0, 0, loc)
}

func spend(l *ledger.Ledger, id string, cents int64, ref string, s ledger.Spend) error {
	_, err := l.Reserve(context.Background(), id, cents, ref, s)
	return err
}

func TestLimitsPerTransactionAndDay(t *testing.T) {
	ctx := context.Background()
	l, now := limited(t, ledger.Limits{PerTransaction: 500, Daily: 800, Night: 800})
	id := account(t, l, "001", 10000)
	person := ledger.Spend{ToPerson: true}

	if err := spend(l, id, 501, "a", person); !errors.Is(err, ledger.ErrLimitExceeded) {
		t.Fatalf("over the transaction limit: %v", err)
	}
	if got := balance(t, l, id).ReservedCents; got != 0 {
		t.Fatalf("a refused payment held %d", got)
	}
	r, err := l.Reserve(ctx, id, 500, "b", person)
	if err != nil {
		t.Fatal(err)
	}
	if err := spend(l, id, 500, "b", person); err != nil {
		t.Fatalf("repeating a reservation counts it once: %v", err)
	}
	if err := spend(l, id, 301, "c", person); !errors.Is(err, ledger.ErrLimitExceeded) {
		t.Fatalf("over the day: %v", err)
	}
	if _, err := l.Reserve(ctx, id, 900, "return"); err != nil {
		t.Fatalf("a return is not limited: %v", err)
	}
	if err := l.Release(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := spend(l, id, 500, "d", person); err != nil {
		t.Fatalf("a released payment gives the limit back: %v", err)
	}
	*now = at(t, 11, 0, 0)
	if err := spend(l, id, 500, "e", person); err != nil {
		t.Fatalf("next day: %v", err)
	}
}

func TestLimitsNight(t *testing.T) {
	l, now := limited(t, ledger.Limits{PerTransaction: 1000, Daily: 100000, Night: 100})
	id := account(t, l, "001", 100000)
	person := ledger.Spend{ToPerson: true}
	n := 0
	try := func(when time.Time, cents int64, s ledger.Spend) error {
		*now = when
		n++
		return spend(l, id, cents, "r"+strconv.Itoa(n), s)
	}
	for _, c := range []struct {
		name  string
		when  time.Time
		cents int64
		s     ledger.Spend
		ok    bool
	}{
		{"19:59", at(t, 10, 19, 59), 500, person, true},
		{"20:00", at(t, 10, 20, 0), 101, person, false},
		{"first of the night", at(t, 10, 20, 0), 60, person, true},
		{"a company at night", at(t, 10, 23, 0), 500, ledger.Spend{}, true},
		{"an authorised debit", at(t, 10, 23, 0), 500, ledger.Spend{ToPerson: true, Unattended: true}, true},
		{"after midnight the night goes on", at(t, 11, 5, 59), 41, person, false},
		{"what is left of the night", at(t, 11, 5, 59), 40, person, true},
		{"06:00", at(t, 11, 6, 0), 500, person, true},
		{"the next night", at(t, 11, 20, 0), 100, person, true},
	} {
		if err := try(c.when, c.cents, c.s); (err == nil) != c.ok || err != nil && !errors.Is(err, ledger.ErrLimitExceeded) {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
}

func TestLimitsConcurrentPaymentsDoNotOvershoot(t *testing.T) {
	l, _ := limited(t, ledger.Limits{PerTransaction: 100, Daily: 500, Night: 500})
	id := account(t, l, "001", 10000)
	other := account(t, l, "002", 0)
	var wg sync.WaitGroup
	errs := make([]error, 12)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				errs[i] = spend(l, id, 100, "p"+strconv.Itoa(i), ledger.Spend{})
			} else {
				errs[i] = l.Transfer(context.Background(), id, other, 100, "t"+strconv.Itoa(i), ledger.Spend{})
			}
		}()
	}
	wg.Wait()
	passed := 0
	for _, err := range errs {
		if err == nil {
			passed++
		} else if !errors.Is(err, ledger.ErrLimitExceeded) {
			t.Fatal(err)
		}
	}
	if passed != 5 {
		t.Fatalf("%d payments passed, want 5", passed)
	}
}

func TestSetLimit(t *testing.T) {
	ctx := context.Background()
	l, now := limited(t, ledger.Limits{PerTransaction: 1000, Daily: 2000, Night: 100})
	id := account(t, l, "001", 0)
	check := func(want ledger.Limits, waiting int) {
		t.Helper()
		got, pending, err := l.Limits(ctx, id)
		if err != nil || got != want || len(pending) != waiting {
			t.Fatalf("limits = %+v, pending %+v, %v; want %+v and %d waiting", got, pending, err, want, waiting)
		}
	}
	set := func(k ledger.LimitKind, cents int64) {
		t.Helper()
		if err := l.SetLimit(ctx, id, k, cents); err != nil {
			t.Fatal(err)
		}
	}
	check(ledger.Limits{PerTransaction: 1000, Daily: 2000, Night: 100}, 0)
	set(ledger.LimitDaily, 0)
	check(ledger.Limits{PerTransaction: 1000, Night: 100}, 0)
	set(ledger.LimitNight, 300)
	check(ledger.Limits{PerTransaction: 1000, Night: 100}, 1)
	set(ledger.LimitNight, 50) // a decrease drops the increase that waited
	check(ledger.Limits{PerTransaction: 1000, Night: 50}, 0)
	set(ledger.LimitNight, 300)

	for _, want := range []int{0, 1, 0} { // early, due, once
		if n, err := l.ApplyLimits(ctx); err != nil || n != want {
			t.Fatalf("applied %d, %v; want %d", n, err, want)
		}
		*now = now.Add(24 * time.Hour)
	}
	check(ledger.Limits{PerTransaction: 1000, Night: 300}, 0)
	if err := l.SetLimit(ctx, "5c1f3a52-6b7d-4e0a-9c11-2d5a7b3e9f01", ledger.LimitDaily, 1); !errors.Is(err, ledger.ErrAccountNotFound) {
		t.Fatalf("unknown account: %v", err)
	}
}
