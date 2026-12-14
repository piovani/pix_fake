package schedule

import (
	"context"
	"errors"
	"math"
	"testing"
)

func TestFDefense_ExtremeDatesAndAmountsAreAcceptedOrRefusedAsInvalid(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	tests := map[string]ScheduleInput{
		"last day of year 9999":         {Date: day("9999-12-31")},
		"monthly series over year 9999": {Date: day("9999-12-31"), Frequency: Monthly, Count: 3},
		"largest amount":                {Date: day("2026-12-05"), AmountCents: math.MaxInt64},
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			in.AccountID, in.Key = anaID, "+5521999990003"
			if in.AmountCents == 0 {
				in.AmountCents = 1000
			}
			_, err := f.svc.SchedulePayment(ctx, in)
			if err != nil && !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v; want success or ErrInvalid, never a storage error", err)
			}
		})
	}
}

func TestFDefense_ASeriesNeverHasMoreOccurrencesThanTheCap(t *testing.T) {
	f := newFixture(t)

	_, err := f.svc.SchedulePayment(context.Background(), ScheduleInput{
		AccountID: anaID, Key: "+5521999990003", AmountCents: 1, Date: day("2026-12-05"), Frequency: Weekly, Count: MaxOccurrences + 1,
	})

	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("a series of %d occurrences: %v; want ErrInvalid", MaxOccurrences+1, err)
	}
}

func TestFDefense_AnUntilDateFarAheadStopsAtTheCap(t *testing.T) {
	f := newFixture(t)

	_, err := f.svc.SchedulePayment(context.Background(), ScheduleInput{
		AccountID: anaID, Key: "+5521999990003", AmountCents: 1, Date: day("2026-12-05"), Frequency: Weekly, Until: day("9999-12-31"),
	})

	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("a weekly series up to year 9999: %v; want ErrInvalid", err)
	}
}
