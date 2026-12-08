package grpcapi

import (
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
)

func TestWithdrawalMapping(t *testing.T) {
	troco := pix.Withdrawal{Purpose: pix.PurposeChange, AgentMode: "AGTEC", Facilitator: "99000002", PurchaseCents: 3000}
	f := &fakePayments{qrResolution: payment.QRResolution{
		Resolution: payment.Resolution{ID: "res-w", Withdrawal: &troco, CashEditable: true}, SuggestedCents: 5000,
	}}
	client := walletv1.NewPaymentServiceClient(dialAll(t, fakeLedger{}, nil, f))
	r, err := client.ResolveQRCode(ctx5(t), &walletv1.ResolveQRCodeRequest{AccountId: "acc", Payload: "000201"})
	w := r.GetWithdrawal()
	if err != nil || w.GetKind() != walletv1.WithdrawalKind_WITHDRAWAL_KIND_TROCO || !w.GetCashEditable() ||
		w.GetPurchaseCents() != 3000 || w.GetAgentMode() != "AGTEC" || w.GetFacilitator() != "99000002" ||
		!r.GetAmountEditable() || r.GetAmountCents() != 5000 {
		t.Fatalf("resolution = %v, %v", r, err)
	}

	saque := pix.Withdrawal{Purpose: pix.PurposeWithdrawal, AgentMode: "AGPSS", Facilitator: "99000002", CashCents: 10000}
	f.payment = payment.Payment{ID: "pay-w", Withdrawal: &saque}
	p, err := client.GetPayment(ctx5(t), &walletv1.GetPaymentRequest{PaymentId: "pay-w"})
	if w := p.GetPayment().GetWithdrawal(); err != nil || w.GetKind() != walletv1.WithdrawalKind_WITHDRAWAL_KIND_SAQUE ||
		w.GetCashCents() != 10000 || w.GetCashEditable() {
		t.Fatalf("payment = %v, %v", p, err)
	}
	f.payment = payment.Payment{ID: "pay-x"}
	if p, err := client.GetPayment(ctx5(t), &walletv1.GetPaymentRequest{PaymentId: "pay-x"}); err != nil || p.GetPayment().GetWithdrawal() != nil {
		t.Fatalf("a payment without withdrawal: %v, %v", p, err)
	}

	f.err = payment.ErrWithdrawalLimit
	_, err = client.ResolveQRCode(ctx5(t), &walletv1.ResolveQRCodeRequest{AccountId: "acc", Payload: "000201"})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("limit: %v", err)
	}
}
