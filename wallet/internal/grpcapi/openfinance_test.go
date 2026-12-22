package grpcapi

import (
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"pixfake/wallet/internal/pix"
)

func TestOpenFinanceErrorsOfTheDICT(t *testing.T) {
	for err, want := range map[error]codes.Code{pix.ErrRateLimited: codes.ResourceExhausted, pix.ErrUnavailable: codes.Unavailable} {
		if got := status.Code(openFinanceError("create initiation", err)); got != want {
			t.Errorf("%v: %v, want %v", err, got, want)
		}
	}
}
