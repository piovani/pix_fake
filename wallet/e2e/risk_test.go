package e2e

import (
	"slices"
	"testing"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/seed"
)

// unmark cancels the fraud markers an earlier test left on Carlos, the payee most tests use: an infraction report closed
// as agreed leaves one, and the wallet refuses to pay him while it stands.
func (e env) unmark(t *testing.T) {
	t.Helper()
	for _, bank := range []*pix.DictClient{e.bank, e.wallet} {
		ids, err := bank.ListFraudMarkers(ctx(t), "39053344705")
		if err != nil {
			t.Fatalf("list fraud markers: %v", err)
		}
		for _, id := range ids {
			if err := bank.CancelFraudMarker(ctx(t), id); err != nil {
				t.Fatalf("cancel fraud marker: %v", err)
			}
		}
	}
}

// A payee with a fraud marker in the DICT is not paid, until the marker is cancelled.
func TestFraudMarkerRefusesThePayment(t *testing.T) {
	e := needSPI(t)
	const carlos = "+5521999990003"

	id, err := e.bank.CreateFraudMarker(ctx(t), "39053344705", carlos, "SCAMMER_ACCOUNT", requestID(t))
	if err != nil {
		t.Fatalf("mark: %v", err)
	}
	cancelled := false
	t.Cleanup(func() {
		if !cancelled {
			_ = e.bank.CancelFraudMarker(ctx(t), id)
		}
	})

	res, err := e.payments.ResolveKey(ctx(t), &walletv1.ResolveKeyRequest{AccountId: seed.AnaID, Key: carlos})
	if err != nil {
		t.Fatalf("ResolveKey: %v", err)
	}
	if res.GetRisk().GetLevel() != walletv1.RiskLevel_RISK_LEVEL_REFUSE || !slices.Contains(res.GetRisk().GetReasons(), "FRAUD_MARKER") {
		t.Fatalf("risk = %v", res.GetRisk())
	}
	_, err = e.payments.CreatePayment(ctx(t), &walletv1.CreatePaymentRequest{ResolutionId: res.GetResolutionId(), AmountCents: 1, AcknowledgeRisk: true})
	wantCode(t, "paying a marked payee", err, codes.FailedPrecondition)
	if d := status.Convert(err).Details(); len(d) != 1 || d[0].(*errdetails.ErrorInfo).GetReason() != "RISK_REFUSED" {
		t.Errorf("details = %v", d)
	}

	if err := e.bank.CancelFraudMarker(ctx(t), id); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	cancelled = true
	if _, err := e.pay(t, e.resolve(t, carlos).GetResolutionId(), 1, "after the marker"); err != nil {
		t.Fatalf("paying after the marker was cancelled: %v", err)
	}
}
