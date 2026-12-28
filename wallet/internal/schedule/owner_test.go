package schedule

import (
	"context"
	"errors"
	"testing"
)

func TestOccurrenceAccountIsTheAccountOfItsSeries(t *testing.T) {
	f := newFixture(t)
	sch := f.schedule(t, ScheduleInput{})
	if len(sch.Occurrences) == 0 {
		t.Fatal("the series has no occurrence")
	}

	got, err := f.svc.OccurrenceAccount(context.Background(), sch.Occurrences[0].ID)

	if err != nil || got != anaID {
		t.Fatalf("OccurrenceAccount = %q, %v; want %q", got, err, anaID)
	}
}

func TestOccurrenceAccountOfNothingIsNotFound(t *testing.T) {
	f := newFixture(t)

	for _, id := range []string{"", "not-an-id", "0a1b2c3d-ffff-4000-8000-00000000ffff"} {
		if got, err := f.svc.OccurrenceAccount(context.Background(), id); !errors.Is(err, ErrNotFound) || got != "" {
			t.Errorf("OccurrenceAccount(%q) = %q, %v; want ErrNotFound", id, got, err)
		}
	}
}
