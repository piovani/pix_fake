package grpcapi

import (
	"context"
	"testing"
	"time"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/ledger"
)

const (
	accountA = "0a1b2c3d-0001-4000-8000-000000000001"
	accountB = "0a1b2c3d-0002-4000-8000-000000000002"
)

func TestExploitA1_GetBalanceOfAnotherAccountWithNoCredential(t *testing.T) {
	l := fakeLedger{balances: map[string]ledger.Balance{
		accountA: {AvailableCents: 100000},
		accountB: {AvailableCents: 50000, ReservedCents: 700},
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res, err := walletv1.NewAccountServiceClient(dial(t, l)).GetBalance(ctx, &walletv1.GetBalanceRequest{AccountId: accountB})

	if err != nil || res.AvailableCents != 50000 || res.ReservedCents != 700 {
		t.Fatalf("GetBalance(B) = %v, %v; the finding is that any caller reads it", res, err)
	}
}
