package clock_test

import (
	"context"
	"testing"
	"time"

	"pixfake/wallet/internal/platform/clock"
	"pixfake/wallet/internal/platform/db/dbtest"
)

func TestStart(t *testing.T) {
	defer clock.Set(0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool := dbtest.NewPool(t)

	if err := clock.Start(ctx, pool, false, "1h"); err == nil {
		t.Fatal("an offset without the flag was accepted")
	}
	if err := clock.Start(ctx, pool, false, ""); err != nil || clock.Offset() != 0 {
		t.Fatalf("off: %v, %s", err, clock.Offset())
	}
	if err := clock.Start(ctx, pool, true, "24h"); err != nil || clock.Offset() != 24*time.Hour {
		t.Fatalf("on: %v, %s", err, clock.Offset())
	}
	// another process moves it, and this one follows
	if _, err := pool.Exec(ctx, `UPDATE clock_offset SET offset_ns = $1`, int64(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); clock.Offset() != 2*time.Hour; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("offset = %s", clock.Offset())
		}
	}
}
