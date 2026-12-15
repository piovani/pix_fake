package seed_test

import (
	"context"
	"testing"

	"pixfake/mock/sta/internal/memstore"
	"pixfake/mock/sta/internal/seed"
)

func TestApplyIsIdempotent(t *testing.T) {
	store := memstore.New()
	ctx := context.Background()
	total := 0
	for _, ips := range seed.AllowedIPs {
		total += len(ips)
	}
	first, err := seed.Apply(ctx, store)
	if err != nil || first != total {
		t.Fatalf("first run added %d, %v; want %d", first, err, total)
	}
	second, err := seed.Apply(ctx, store)
	if err != nil || second != 0 {
		t.Fatalf("second run added %d, %v; want 0", second, err)
	}
	for ispb, want := range seed.AllowedIPs {
		got, _ := store.ListIPs(ctx, ispb)
		if len(got) != len(want) {
			t.Fatalf("%s has %v, want %v", ispb, got, want)
		}
	}
}

func TestSeedCoversTheBacenAndTheProjectParticipants(t *testing.T) {
	for _, ispb := range []string{"00038166", "99000001", "99000002", "99000003"} {
		if len(seed.AllowedIPs[ispb]) == 0 {
			t.Fatalf("no allowed IPs for %s", ispb)
		}
	}
}
