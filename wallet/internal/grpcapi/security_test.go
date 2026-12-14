package grpcapi

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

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

func TestADefense_GetBalanceWithAnEmptyUnknownOrMalformedAccountIDReturnsAnError(t *testing.T) {
	l := fakeLedger{balances: map[string]ledger.Balance{accountA: {AvailableCents: 1}}}
	client := walletv1.NewAccountServiceClient(dial(t, l))
	tests := map[string]struct {
		id   string
		want codes.Code
	}{
		"empty":        {"", codes.InvalidArgument},
		"unknown uuid": {"00000000-0000-0000-0000-000000000000", codes.NotFound},
		"not a uuid":   {"x", codes.NotFound},
		"sql-looking":  {"' OR '1'='1", codes.NotFound},
		"huge":         {strings.Repeat("a", 10<<10), codes.NotFound},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			res, err := client.GetBalance(ctx, &walletv1.GetBalanceRequest{AccountId: tt.id})

			if status.Code(err) != tt.want || res != nil {
				t.Fatalf("GetBalance(%.20q) = %v, %v; want %v and no balance", tt.id, res, err, tt.want)
			}
		})
	}
}
