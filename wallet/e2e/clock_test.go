package e2e

import (
	"context"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	walletv1 "pixfake/wallet/gen/wallet/v1"
)

// moveClock takes the wallet ahead of the real time until the returned function is called, or the test ends.
func moveClock(t *testing.T, ahead time.Duration) (back func()) {
	t.Helper()
	clocks := walletv1.NewClockServiceClient(dialWallet(t, operator))
	set := &walletv1.SetClockRequest{To: &walletv1.SetClockRequest_Instant{Instant: timestamppb.New(time.Now().Add(ahead))}}
	if _, err := clocks.SetClock(ctx(t), set); err != nil {
		t.Fatalf("SetClock (needs WALLET_CLOCK_CONTROL=true): %v", err)
	}
	back = sync.OnceFunc(func() {
		if _, err := clocks.SetClock(context.Background(), &walletv1.SetClockRequest{}); err != nil {
			t.Errorf("reset the clock: %v", err)
		}
		// the worker polls the clock; what it writes before the next poll would be dated ahead
		time.Sleep(time.Second)
	})
	t.Cleanup(back)
	return back
}
