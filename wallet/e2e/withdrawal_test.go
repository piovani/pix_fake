package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/brcode"
	"pixfake/wallet/internal/seed"
)

// Pix Saque and Pix Troco. The cash stays at or under R$ 100, the wallet's night limit, so the tests pass at any hour.

// alfaWithdrawal has Banco Alfa make a charge of a saque (amount "0.00") or a troco (amount the purchase) for Carlos,
// an agent of the bank.
func (e env) alfaWithdrawal(t *testing.T, amount string, withdrawal map[string]any) mockCharge {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"participant": bankAlfa, "account": carlosAccount, "key": carlosPhone, "amount": amount,
		"tx_id": uniqueTxID("alfaret"), "expiration": 3600, "withdrawal": withdrawal,
	})
	req, err := http.NewRequestWithContext(ctx(t), http.MethodPost, e.spi+"/mock/charges", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var c mockCharge
	if resp.StatusCode != http.StatusCreated || json.NewDecoder(resp.Body).Decode(&c) != nil || c.Payload == "" {
		t.Fatalf("Banco Alfa could not make the charge: status %d", resp.StatusCode)
	}
	return c
}

// Ana withdraws R$ 80 at a store, agent of Banco Alfa: a Pix Saque of a dynamic QR code, settled, the charge concluded.
func TestWithdrawAtAnotherBanksAgent(t *testing.T) {
	e := needSPI(t)
	c := e.alfaWithdrawal(t, "0.00", map[string]any{"kind": "saque", "amount": "80.00", "agent_mode": "AGTEC"})
	before := e.balance(t).AvailableCents

	r := e.resolveQR(t, c.Payload)
	w := r.GetWithdrawal()
	if r.BookTransfer || r.AmountCents != 8000 || r.AmountEditable || w.GetKind() != walletv1.WithdrawalKind_WITHDRAWAL_KIND_SAQUE ||
		w.GetCashCents() != 8000 || w.GetPurchaseCents() != 0 || w.GetAgentMode() != "AGTEC" || w.GetFacilitator() != bankAlfa {
		t.Fatalf("resolution: %v", r)
	}
	p, err := e.pay(t, r.ResolutionId, 8000, "")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	done := e.waitFinished(t, p.Id, 60*time.Second)
	if done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || done.GetWithdrawal().GetCashCents() != 8000 ||
		done.GetWithdrawal().GetKind() != walletv1.WithdrawalKind_WITHDRAWAL_KIND_SAQUE {
		t.Fatalf("finished: %v", done)
	}
	if after := e.balance(t).AvailableCents; after != before-8000 {
		t.Errorf("balance %d, want %d", after, before-8000)
	}
	eventually(t, "the charge concluding", func() bool { return e.alfaChargeStatus(t, c.TxID).Status == "CONCLUIDA" })
}

// Ana buys R$ 30 at a store, agent of Banco Alfa, and takes R$ 50 back in cash, an amount she types: a Pix Troco of R$ 80.
func TestChangeAtAnotherBanksAgent(t *testing.T) {
	e := needSPI(t)
	c := e.alfaWithdrawal(t, "30.00", map[string]any{"kind": "troco", "amount": "20.00", "editable": true, "agent_mode": "AGTOT"})

	r := e.resolveQR(t, c.Payload)
	w := r.GetWithdrawal()
	if !r.AmountEditable || r.AmountCents != 5000 || w.GetKind() != walletv1.WithdrawalKind_WITHDRAWAL_KIND_TROCO ||
		!w.GetCashEditable() || w.GetPurchaseCents() != 3000 || w.GetAgentMode() != "AGTOT" {
		t.Fatalf("resolution: %v", r)
	}
	if _, err := e.pay(t, r.ResolutionId, 3000, ""); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("the purchase only, no cash: %v", err)
	}
	p, err := e.pay(t, r.ResolutionId, 8000, "")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	done := e.waitFinished(t, p.Id, 60*time.Second)
	if done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || done.GetWithdrawal().GetCashCents() != 5000 ||
		done.GetWithdrawal().GetPurchaseCents() != 3000 {
		t.Fatalf("finished: %v", done)
	}
	eventually(t, "the charge concluding", func() bool { return e.alfaChargeStatus(t, c.TxID).Status == "CONCLUIDA" })
}

// Cash above both of the wallet's limits is refused when the code is read.
func TestWithdrawalAboveTheLimit(t *testing.T) {
	e := needSPI(t)
	c := e.alfaWithdrawal(t, "0.00", map[string]any{"kind": "saque", "amount": "600.00", "agent_mode": "AGPSS"})
	_, err := e.payments.ResolveQRCode(ctx(t), &walletv1.ResolveQRCodeRequest{AccountId: seed.AnaID, Payload: c.Payload})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("ResolveQRCode: %v", err)
	}
}

type withdrawalPix struct {
	EndToEndID       string `json:"endToEndId"`
	Valor            string `json:"valor"`
	ComponentesValor struct {
		Original struct {
			Valor string `json:"valor"`
		} `json:"original"`
		Troco struct {
			Valor            string `json:"valor"`
			ModalidadeAgente string `json:"modalidadeAgente"`
		} `json:"troco"`
	} `json:"componentesValor"`
}

// Bruno, a store and agent of the wallet, charges a purchase of R$ 25 with R$ 40 of change; Ana pays it by book
// transfer. A troco paid as a plain payment is refused.
func TestChangeAtTheWalletsAgent(t *testing.T) {
	e := needPixAPI(t)
	txID := uniqueTxID("brunotroco")
	body := fmt.Sprintf(`{"calendario":{"expiracao":3600},"valor":{"original":"25.00","retirada":{"troco":{"valor":"40.00",
		"modalidadeAlteracao":0,"modalidadeAgente":"AGTEC","prestadorDoServicoDeSaque":%q}}},"chave":%q}`, walletISPB, brunoPhone)
	var c walletCob
	if st := e.pixAPIDo(t, http.MethodPut, "/api/v2/cob/"+txID, seed.BrunoID, body, &c); st != http.StatusCreated {
		t.Fatalf("PUT /cob/%s: status %d", txID, st)
	}
	other := strings.Replace(body, walletISPB, bankAlfa, 1)
	if st := e.pixAPIDo(t, http.MethodPut, "/api/v2/cob/"+uniqueTxID("brunotroco"), seed.BrunoID, other, nil); st != http.StatusBadRequest {
		t.Errorf("another facilitator: status %d", st)
	}

	r := e.resolveQR(t, c.PixCopiaECola)
	if !r.BookTransfer || r.AmountCents != 6500 || r.GetWithdrawal().GetKind() != walletv1.WithdrawalKind_WITHDRAWAL_KIND_TROCO ||
		r.GetWithdrawal().GetFacilitator() != walletISPB {
		t.Fatalf("resolution: %v", r)
	}
	p, err := e.pay(t, r.ResolutionId, 6500, "")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if p.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || p.GetWithdrawal().GetCashCents() != 4000 {
		t.Fatalf("payment: %v", p)
	}
	done := e.waitCobConcluded(t, seed.BrunoID, txID)
	if len(done.Pix) != 1 || done.Pix[0].EndToEndID != p.EndToEndId {
		t.Fatalf("concluded: %+v", done)
	}
	var got withdrawalPix
	if st := e.pixAPIDo(t, http.MethodGet, "/api/v2/pix/"+p.EndToEndId, seed.BrunoID, "", &got); st != http.StatusOK {
		t.Fatalf("GET /pix: status %d", st)
	}
	if got.Valor != "65.00" || got.ComponentesValor.Original.Valor != "25.00" || got.ComponentesValor.Troco.Valor != "40.00" ||
		got.ComponentesValor.Troco.ModalidadeAgente != "AGTEC" {
		t.Fatalf("pix: %+v", got)
	}
}

// Ana withdraws with static codes (fss): at a store of Banco Alfa, typing the cash, through the SPI; and at Bruno, an
// agent of the wallet, whose code the wallet makes, by book transfer.
func TestWithdrawByStaticQRCode(t *testing.T) {
	e := needSPI(t)
	code, err := brcode.Encode(brcode.Code{Key: carlosPhone, FSS: bankAlfa, Name: "Carlos Mendes", City: "Recife"})
	if err != nil {
		t.Fatal(err)
	}
	r := e.resolveQR(t, code)
	w := r.GetWithdrawal()
	if r.BookTransfer || !r.AmountEditable || w.GetKind() != walletv1.WithdrawalKind_WITHDRAWAL_KIND_SAQUE || !w.GetCashEditable() ||
		w.GetAgentMode() != "AGTEC" || w.GetFacilitator() != bankAlfa {
		t.Fatalf("resolution: %v", r)
	}
	p, err := e.pay(t, r.ResolutionId, 4000, "")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	done := e.waitFinished(t, p.Id, 60*time.Second)
	if done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || done.Initiation != "QRES" || done.GetWithdrawal().GetCashCents() != 4000 {
		t.Fatalf("finished: %v", done)
	}

	made, err := e.payments.CreateStaticQRCode(ctx(t), &walletv1.CreateStaticQRCodeRequest{
		AccountId: seed.BrunoID, Key: brunoPhone, AmountCents: 2000, Withdrawal: true,
	})
	if err != nil {
		t.Fatalf("CreateStaticQRCode: %v", err)
	}
	r = e.resolveQR(t, made.Payload)
	if !r.BookTransfer || r.AmountCents != 2000 || r.GetWithdrawal().GetFacilitator() != walletISPB {
		t.Fatalf("resolution at the wallet's agent: %v", r)
	}
	p, err = e.pay(t, r.ResolutionId, 2000, "")
	if err != nil || p.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || p.GetWithdrawal().GetCashCents() != 2000 {
		t.Fatalf("payment: %v, %v", p, err)
	}
}

// Returns with reason SL02, both ways: Bruno, an agent of the wallet, returns a saque of a customer of Banco Alfa; Banco
// Alfa returns one Ana made at its agent.
func TestReturnOfWithdrawal(t *testing.T) {
	e := needSPI(t)
	id := e.bankPays(t, fmt.Sprintf(`{"from":%q,"to":%q,"to_account":"00234567","to_tax_id":"11144477735","to_type":"SVGS",
		"amount":"30.00","key":%q,"initiation":"QRES","withdrawal":{}}`, bankAlfa, walletISPB, brunoPhone))
	var received *walletv1.Payment
	eventually(t, "Bruno receiving the saque", func() bool {
		received = e.receivedBy(t, seed.BrunoID, id)
		return received.GetStatus() == walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED
	})
	if received.GetWithdrawal().GetCashCents() != 3000 {
		t.Fatalf("received: %v", received)
	}
	res, err := e.payments.ReturnPayment(ctx(t), &walletv1.ReturnPaymentRequest{
		PaymentId: received.Id, AmountCents: 3000, RequestId: requestID(t),
	})
	if err != nil {
		t.Fatalf("ReturnPayment: %v", err)
	}
	if done := e.waitFinished(t, res.Payment.Id, 60*time.Second); done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED {
		t.Fatalf("return: %v", done)
	}
	e.mockPayment(t, res.Payment.EndToEndId, func(p map[string]any) bool { return p["return_reason"] == "SL02" && p["status"] == "SETTLED" })

	c := e.alfaWithdrawal(t, "0.00", map[string]any{"kind": "saque", "amount": "50.00", "agent_mode": "AGTEC"})
	r := e.resolveQR(t, c.Payload)
	p, err := e.pay(t, r.ResolutionId, 5000, "")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if done := e.waitFinished(t, p.Id, 60*time.Second); done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED {
		t.Fatalf("finished: %v", done)
	}
	resp, err := http.Post(e.spi+"/mock/inbound/returns", "application/json",
		strings.NewReader(fmt.Sprintf(`{"end_to_end_id":%q,"reason":"SL02"}`, p.EndToEndId)))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("the simulated bank could not return: status %d", resp.StatusCode)
	}
	eventually(t, "Ana getting the saque back", func() bool {
		got, err := e.payments.GetPayment(ctx(t), &walletv1.GetPaymentRequest{PaymentId: p.Id})
		return err == nil && got.Payment.ReturnedCents == 5000
	})
}
