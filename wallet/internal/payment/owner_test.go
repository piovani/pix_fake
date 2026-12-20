package payment

import (
	"context"
	"errors"
	"testing"
)

func TestResolutionAccountIsTheAccountThatResolved(t *testing.T) {
	f := newFixture(t)
	res := f.resolve(t)

	got, err := f.svc.ResolutionAccount(context.Background(), res.ID)

	if err != nil || got != anaID {
		t.Fatalf("ResolutionAccount = %q, %v; want %q", got, err, anaID)
	}
}

func TestResolutionAccountOfNothingIsNotFound(t *testing.T) {
	f := newFixture(t)

	for _, id := range []string{"", "0a1b2c3d-ffff-4000-8000-00000000ffff"} {
		if got, err := f.svc.ResolutionAccount(context.Background(), id); !errors.Is(err, ErrResolutionNotFound) || got != "" {
			t.Errorf("ResolutionAccount(%q) = %q, %v; want ErrResolutionNotFound", id, got, err)
		}
	}
}
