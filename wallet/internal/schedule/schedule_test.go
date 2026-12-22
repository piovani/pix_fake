package schedule

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
)

func day(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

func formatted(ds []time.Time) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.Format(time.DateOnly))
	}
	return out
}

func TestDates(t *testing.T) {
	tests := []struct {
		name  string
		first string
		f     Frequency
		count int
		until string
		want  []string
	}{
		{"once", "2026-12-10", Once, 0, "", []string{"2026-12-10"}},
		{"once with count 1", "2026-12-10", Once, 1, "", []string{"2026-12-10"}},
		{"weekly by count", "2026-12-28", Weekly, 3, "", []string{"2026-12-28", "2027-01-04", "2027-01-11"}},
		{"weekly until", "2026-12-10", Weekly, 0, "2026-12-24", []string{"2026-12-10", "2026-12-17", "2026-12-24"}},
		{"monthly keeps the day, or the last of a shorter month", "2027-01-31", Monthly, 4, "",
			[]string{"2027-01-31", "2027-02-28", "2027-03-31", "2027-04-30"}},
		{"monthly in a leap year", "2028-01-30", Monthly, 2, "", []string{"2028-01-30", "2028-02-29"}},
		{"monthly until", "2026-12-15", Monthly, 0, "2027-02-14", []string{"2026-12-15", "2027-01-15"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var until time.Time
			if tt.until != "" {
				until = day(tt.until)
			}
			got, err := Dates(day(tt.first), tt.f, tt.count, until)
			if err != nil || !slices.Equal(formatted(got), tt.want) {
				t.Fatalf("got %v, %v; want %v", formatted(got), err, tt.want)
			}
		})
	}

	if got, err := Dates(day("2026-12-10"), Weekly, MaxOccurrences, time.Time{}); err != nil || len(got) != MaxOccurrences {
		t.Fatalf("60 payments: %d, %v", len(got), err)
	}
	bad := []struct {
		name  string
		f     Frequency
		count int
		until string
	}{
		{"once with a count", Once, 2, ""},
		{"once with an end", Once, 0, "2027-01-01"},
		{"repeated without count or end", Weekly, 0, ""},
		{"repeated with both", Monthly, 2, "2027-06-01"},
		{"over 60", Weekly, 61, ""},
		{"over 60 up to the end", Weekly, 0, "2028-12-31"},
		{"end before the start", Monthly, 0, "2026-12-01"},
		{"unknown frequency", "DAILY", 2, ""},
		{"manual", Manual, 2, ""},
	}
	for _, tt := range bad {
		var until time.Time
		if tt.until != "" {
			until = day(tt.until)
		}
		if _, err := Dates(day("2026-12-10"), tt.f, tt.count, until); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", tt.name, err)
		}
	}
}

func TestState(t *testing.T) {
	occ := func(st ...Status) []Occurrence {
		var out []Occurrence
		for _, s := range st {
			out = append(out, Occurrence{Status: s})
		}
		return out
	}
	tests := []struct {
		s    Schedule
		want State
	}{
		{Schedule{Frequency: Weekly, Occurrences: occ(Executed, Scheduled)}, Active},
		{Schedule{Frequency: Weekly, Occurrences: occ(Executed, Failed, Cancelled)}, Finished},
		{Schedule{Frequency: Weekly, Occurrences: occ(Cancelled, Cancelled)}, SeriesCanceled},
		{Schedule{Frequency: Weekly, Occurrences: occ(Executed), CancelledAt: time.Now()}, SeriesCanceled},
		{Schedule{Frequency: Manual}, Active},
	}
	for i, tt := range tests {
		if got := tt.s.State(); got != tt.want {
			t.Errorf("%d: got %s, want %s", i, got, tt.want)
		}
	}
}

func TestDateInBrasilia(t *testing.T) {
	s := New(nil, nil)
	// 01:30 UTC is still the day before in Brasília (UTC-3)
	s.now = func() time.Time { return time.Date(2026, 12, 5, 1, 30, 0, 0, time.UTC) }
	if got := s.Today().Format(time.DateOnly); got != "2026-12-04" {
		t.Fatalf("today: %s", got)
	}
	if _, err := New(nil, nil).WithRunAt("6am"); err == nil {
		t.Fatal("6am must be refused")
	}
}

type fakePayments struct {
	resolved []string
	paid     []payment.PayInput
	resolve  error
	pay      map[string]error // by resolution
	n        int
}

func (f *fakePayments) ResolveKey(_ context.Context, accountID, key string) (payment.Resolution, error) {
	if f.resolve != nil {
		return payment.Resolution{}, f.resolve
	}
	f.n++
	id := "res-" + string(rune('0'+f.n))
	f.resolved = append(f.resolved, id)
	return payment.Resolution{ID: id, AccountID: accountID, Key: key}, nil
}

func (f *fakePayments) Pay(_ context.Context, in payment.PayInput) (payment.Payment, error) {
	f.paid = append(f.paid, in)
	if err := f.pay[in.ResolutionID]; err != nil {
		return payment.Payment{}, err
	}
	return payment.Payment{ID: "pay-" + in.ResolutionID}, nil
}

func keyRun(progress string, checkpoints *[]string) Run {
	return Run{
		Schedule:   Schedule{AccountID: "acc", Key: "+5521999990003", Message: "rent"},
		Occurrence: Occurrence{AmountCents: 900, Progress: progress},
		Checkpoint: func(_ context.Context, p string) error { *checkpoints = append(*checkpoints, p); return nil },
	}
}

func TestPayKey(t *testing.T) {
	ctx := context.Background()

	t.Run("resolves on the day and records the resolution before paying", func(t *testing.T) {
		f := &fakePayments{}
		var cps []string
		id, err := PayKey(f).Execute(ctx, keyRun("", &cps))
		if err != nil || id != "pay-res-1" || !slices.Equal(cps, []string{"res-1"}) ||
			len(f.paid) != 1 || f.paid[0] != (payment.PayInput{ResolutionID: "res-1", AmountCents: 900, Message: "rent", AcknowledgeRisk: true}) {
			t.Fatalf("got %q, %v, checkpoints %v, paid %v", id, err, cps, f.paid)
		}
	})

	t.Run("a second run pays the recorded resolution", func(t *testing.T) {
		f := &fakePayments{}
		var cps []string
		id, err := PayKey(f).Execute(ctx, keyRun("res-9", &cps))
		if err != nil || id != "pay-res-9" || len(f.resolved) != 0 || len(cps) != 0 {
			t.Fatalf("got %q, %v, resolved %v", id, err, f.resolved)
		}
	})

	t.Run("a recorded resolution that expired with no payment is resolved again", func(t *testing.T) {
		f := &fakePayments{pay: map[string]error{"res-9": payment.ErrResolutionNotFound}}
		var cps []string
		id, err := PayKey(f).Execute(ctx, keyRun("res-9", &cps))
		if err != nil || id != "pay-res-1" || !slices.Equal(cps, []string{"res-1"}) {
			t.Fatalf("got %q, %v, checkpoints %v", id, err, cps)
		}
	})

	t.Run("a lost claim stops before paying", func(t *testing.T) {
		f := &fakePayments{}
		run := keyRun("", new([]string))
		run.Checkpoint = func(context.Context, string) error { return errLostClaim }
		if _, err := PayKey(f).Execute(ctx, run); !errors.Is(err, errLostClaim) || len(f.paid) != 0 {
			t.Fatalf("got %v, paid %v", err, f.paid)
		}
	})

	failures := []struct {
		name            string
		resolve, pay    error
		reason          string
		transientResult bool
	}{
		{"key not found", payment.ErrKeyNotFound, nil, ReasonKeyNotFound, false},
		{"own key", payment.ErrInvalid, nil, ReasonInvalid, false},
		{"no balance", nil, ledger.ErrInsufficientFunds, ReasonInsufficientFunds, false},
		{"blocked account", nil, ledger.ErrAccountNotActive, ReasonAccountNotActive, false},
		{"dict unavailable", errors.New("dict down"), nil, "", true},
	}
	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakePayments{resolve: tt.resolve, pay: map[string]error{"res-1": tt.pay}}
			_, err := PayKey(f).Execute(ctx, keyRun("", new([]string)))
			var fail *failure
			if tt.transientResult {
				if err == nil || errors.As(err, &fail) {
					t.Fatalf("want a transient error, got %v", err)
				}
				return
			}
			if !errors.As(err, &fail) || fail.reason != tt.reason || !fail.retryOn.IsZero() {
				t.Fatalf("want Fail(%s), got %v", tt.reason, err)
			}
		})
	}
}
