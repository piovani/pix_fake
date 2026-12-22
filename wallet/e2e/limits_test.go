package e2e

import (
	"os"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/seed"
)

// The customer's own limits: over them a payment fails, lowering one is immediate and raising it waits.
func TestPayerLimits(t *testing.T) {
	// the run has to set a short WALLET_LIMIT_INCREASE_DELAY, or the account could not be given its limits back
	if os.Getenv("WALLET_E2E_SHORT_LIMIT_DELAY") == "" {
		t.Skip("WALLET_E2E_SHORT_LIMIT_DELAY is not set")
	}
	e := setup(t)
	key := uniqueEmail(t)
	if _, err := e.bank.CreateEntry(ctx(t), pix.Entry{Key: key, KeyType: pix.KeyEmail, Account: alfaAccount, Owner: alfaOwner("39053344705")},
		requestID(t)); err != nil {
		t.Fatal(err)
	}
	get := func() *walletv1.GetLimitsResponse {
		t.Helper()
		res, err := e.accounts.GetLimits(ctx(t), &walletv1.GetLimitsRequest{AccountId: seed.AnaID})
		if err != nil {
			t.Fatalf("GetLimits: %v", err)
		}
		return res
	}
	pay := func(cents int64) error {
		t.Helper()
		res, err := e.payments.ResolveKey(ctx(t), &walletv1.ResolveKeyRequest{AccountId: seed.AnaID, Key: key})
		if err != nil {
			t.Fatalf("ResolveKey: %v", err)
		}
		_, err = e.payments.CreatePayment(ctx(t), &walletv1.CreatePaymentRequest{ResolutionId: res.GetResolutionId(), AmountCents: cents})
		return err
	}
	before := get().GetLimits().GetPerTransactionCents()

	low := int64(100)
	res, err := e.accounts.SetLimits(ctx(t), &walletv1.SetLimitsRequest{AccountId: seed.AnaID, PerTransactionCents: &low})
	if err != nil || res.GetLimits().GetPerTransactionCents() != low {
		t.Fatalf("lowering = %v, %v", res, err)
	}
	if err := pay(101); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("paying over the limit: %v", err)
	}
	if err := pay(100); err != nil {
		t.Fatalf("paying the limit: %v", err)
	}

	res, err = e.accounts.SetLimits(ctx(t), &walletv1.SetLimitsRequest{AccountId: seed.AnaID, PerTransactionCents: &before})
	if err != nil || res.GetLimits().GetPerTransactionCents() != low || len(res.GetPending()) != 1 {
		t.Fatalf("raising = %v, %v", res, err)
	}
	for deadline := time.Now().Add(20 * time.Second); get().GetLimits().GetPerTransactionCents() != before; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the increase was not applied")
		}
	}
	if err := pay(101); err != nil {
		t.Fatalf("paying after the increase: %v", err)
	}
}
