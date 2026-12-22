package e2e

import (
	"testing"
	"time"

	walletv1 "pixfake/wallet/gen/wallet/v1"
)

// Banco Gama is an indirect participant: the SPI settles with Banco Alfa for it, in both directions, and the wallet
// sees the payment as one with Gama.
func TestPayAndReceiveFromAnIndirectParticipant(t *testing.T) {
	e := setup(t)
	if e.spi == "" {
		t.Skip("WALLET_E2E_SPI_URL is needed")
	}
	const gama = "99000004"
	res := e.resolve(t, "paula.gomes@example.com")
	before := e.balance(t).AvailableCents
	p, err := e.pay(t, res.ResolutionId, 123, "indirect")
	if err != nil {
		t.Fatal(err)
	}
	p = e.waitFinished(t, p.Id, 30*time.Second)
	if p.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || p.Counterparty.GetParticipant() != gama {
		t.Fatalf("paid: %v", p)
	}

	in := e.waitReceived(t, e.bankPays(t, `{"from":"99000004","to":"99000001","to_account":"00123456","amount":"1.23","key":"ana.souza@example.com"}`))
	if in == nil || in.Counterparty.GetParticipant() != gama || e.balance(t).AvailableCents != before {
		t.Fatalf("received: %v, balance %d, before %d", in, e.balance(t).AvailableCents, before)
	}
}
