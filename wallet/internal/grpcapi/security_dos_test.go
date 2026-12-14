package grpcapi

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/ledger"
)

func TestIDefense_AMessageOverTheDefaultLimitIsRefused(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := walletv1.NewAccountServiceClient(dial(t, fakeLedger{}))

	_, err := client.GetBalance(ctx, &walletv1.GetBalanceRequest{AccountId: strings.Repeat("a", 5<<20)})

	if status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("a message of 5 MiB: %v; want ResourceExhausted", err)
	}
}

func TestIDefense_ALargeButAllowedFieldIsAnAnswerNotACrash(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := walletv1.NewAccountServiceClient(dial(t, fakeLedger{}))

	_, err := client.GetBalance(ctx, &walletv1.GetBalanceRequest{AccountId: strings.Repeat("a", 3<<20)})

	if code := status.Code(err); code != codes.NotFound && code != codes.InvalidArgument {
		t.Fatalf("an account id of 3 MiB: %v; want NotFound or InvalidArgument", err)
	}
	if _, err := client.GetBalance(ctx, &walletv1.GetBalanceRequest{AccountId: accountA}); status.Code(err) != codes.NotFound {
		t.Fatalf("the server stopped answering after the large message: %v", err)
	}
}

func TestJDefense_AStorageErrorNeverReachesTheCaller(t *testing.T) {
	secret := `pq: relation "payments" does not exist at /var/lib/postgres/data for tax_id 52998224725 password=hunter2`
	client := walletv1.NewAccountServiceClient(dial(t, fakeLedger{err: errors.New(secret)}))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := client.GetBalance(ctx, &walletv1.GetBalanceRequest{AccountId: accountA})

	st, _ := status.FromError(err)
	if st.Code() != codes.Internal || strings.Contains(st.Message(), "payments") || strings.Contains(st.Message(), "52998224725") ||
		strings.Contains(st.Message(), "hunter2") || strings.Contains(st.Message(), "/var/lib") {
		t.Fatalf("GetBalance: %v; want Internal with no detail of the failure", err)
	}
}

func TestJDefense_ANotFoundAccountSaysNothingAboutOthers(t *testing.T) {
	client := walletv1.NewAccountServiceClient(dial(t, fakeLedger{balances: map[string]ledger.Balance{accountA: {AvailableCents: 1}}}))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := client.GetBalance(ctx, &walletv1.GetBalanceRequest{AccountId: accountB})

	st, _ := status.FromError(err)
	if st.Code() != codes.NotFound || strings.Contains(st.Message(), accountA) {
		t.Fatalf("GetBalance(unknown) = %v; want NotFound that names no other account", err)
	}
}
