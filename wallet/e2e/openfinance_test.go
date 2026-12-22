package e2e

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/seed"
)

// holderControl plays the user and the processing at the account holder (mock/openfinance).
func holderControl(t *testing.T, path, body string) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx(t), http.MethodPost, os.Getenv("WALLET_E2E_OPENFINANCE_URL")+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if out, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusOK {
		t.Fatalf("POST %s = %d %s", path, res.StatusCode, out)
	}
}

// The wallet initiates a payment from an account at another institution: consent, authorisation, payment, settlement.
func TestInitiateAPaymentThroughOpenFinance(t *testing.T) {
	needSPI(t)
	if os.Getenv("WALLET_E2E_OPENFINANCE_URL") == "" {
		t.Skip("WALLET_E2E_OPENFINANCE_URL is needed")
	}
	of := walletv1.NewOpenFinanceServiceClient(dialWallet(t, operator))
	// a key of the DICT seed held by another participant, and one of the wallet's own: a top-up
	for name, key := range map[string]string{"carlos": "+5521999990003", "ana": "52998224725"} {
		t.Run(name, func(t *testing.T) {
			create := &walletv1.CreateInitiationRequest{AccountId: seed.AnaID, RequestId: "e2e-" + name, Key: key, AmountCents: 250}
			res, err := of.CreateInitiation(ctx(t), create)
			if err != nil {
				t.Fatalf("CreateInitiation: %v", err)
			}
			i := res.GetInitiation()
			if i.GetConsentStatus() != "AWAITING_AUTHORISATION" {
				t.Fatalf("initiation = %v", i)
			}
			submit := &walletv1.SubmitInitiationRequest{AccountId: seed.AnaID, InitiationId: i.GetId(), AmountCents: 250}
			_, err = of.SubmitInitiation(ctx(t), submit)
			wantCode(t, "before the authorisation", err, codes.FailedPrecondition)

			holderControl(t, "/mock/consents/authorise", `{"consentId":"`+i.GetConsentId()+`"}`)
			paid, err := of.SubmitInitiation(ctx(t), submit)
			if err != nil || paid.GetInitiation().GetPaymentStatus() != "RCVD" {
				t.Fatalf("SubmitInitiation = %v, %v", paid, err)
			}
			holderControl(t, "/mock/payments/status", `{"paymentId":"`+paid.GetInitiation().GetPaymentId()+`","status":"ACSC"}`)
			got, err := of.GetInitiation(ctx(t), &walletv1.GetInitiationRequest{AccountId: seed.AnaID, InitiationId: i.GetId()})
			if err != nil || got.GetInitiation().GetPaymentStatus() != "ACSC" {
				t.Errorf("GetInitiation = %v, %v", got, err)
			}
		})
	}
}
