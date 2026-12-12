package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/seed"
)

// Pix Automático by composite QR code: Ana reads a code Banco Beta made for Mercadinho do Zé and authorizes the
// recurrence, with no pain.009.

const mercadinhoCNPJ = "45678912000155"

type bankQR struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Journey int    `json:"journey"`
	Payload string `json:"payload"`
}

// betaQR has Banco Beta offer a recurrence by QR code; extra adds the payment to the request.
func (e env) betaQR(t *testing.T, extra map[string]any) bankQR {
	t.Helper()
	body := map[string]any{
		"participant": bankBeta, "account": mercadinhoAccount, "firstDate": brasiliaDay(t, 0), "minimumAmount": "5.00",
		"contract": "E2EQR-" + requestID(t)[:8], "description": "Plano mensal", "retries": true, "debtorName": "Ana Souza",
		"debtorTaxId": anaCPF,
	}
	for k, v := range extra {
		body[k] = v
	}
	raw, _ := json.Marshal(body)
	var r bankQR
	e.mockAutomatic(t, http.MethodPost, "/qr-recurrences", string(raw), http.StatusCreated, &r)
	if r.Status != "OFFERED" || r.Payload == "" {
		t.Fatalf("Banco Beta's offer: %+v", r)
	}
	return r
}

func (e env) betaCharge(t *testing.T, amount string) mockCharge {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"participant": bankBeta, "account": mercadinhoAccount, "key": mercadinhoCNPJ, "amount": amount,
		"tx_id": uniqueTxID("betarec"), "expiration": 3600,
	})
	resp, err := http.Post(e.spi+"/mock/charges", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var c mockCharge
	if resp.StatusCode != http.StatusCreated || json.NewDecoder(resp.Body).Decode(&c) != nil {
		t.Fatalf("Banco Beta could not make the charge: status %d", resp.StatusCode)
	}
	return c
}

func (e env) readQR(t *testing.T, payload string) *walletv1.ResolveQRCodeResponse {
	t.Helper()
	r, err := e.payments.ResolveQRCode(ctx(t), &walletv1.ResolveQRCodeRequest{AccountId: seed.AnaID, Payload: payload})
	if err != nil {
		t.Fatalf("ResolveQRCode: %v", err)
	}
	return r
}

// bothConfirmed waits for the authorization of journey to be active on both sides.
func (e env) bothConfirmed(t *testing.T, c walletv1.AutomaticServiceClient, id string, journey int32) {
	t.Helper()
	e.waitBank(t, id, func(r bankRecurrence) bool { return r.Status == "APPROVED" })
	res := waitAuthorization(t, c, id, func(res *walletv1.GetAuthorizationResponse) bool { return res.Authorization.ConfirmedAt != nil })
	if a := res.Authorization; a.Status != walletv1.AuthorizationStatus_AUTHORIZATION_STATUS_ACTIVE || a.Journey != journey ||
		a.ReceiverParticipant != bankBeta {
		t.Fatalf("authorization: %v", a)
	}
}

func TestAutomaticQRCodeJourney2(t *testing.T) {
	e := needSPI(t)
	c := automaticClient(t)
	r := e.betaQR(t, nil)

	read := e.readQR(t, r.Payload)
	o := read.Recurrence
	if read.ResolutionId != "" || o == nil || o.Journey != 2 || o.AuthorizationId != r.ID || o.ReceiverTaxId != mercadinhoCNPJ ||
		o.MinimumAmountCents != 500 || o.Frequency != "MNTH" || !o.RetriesAllowed {
		t.Fatalf("ResolveQRCode: %v", read)
	}
	res, err := c.AcceptRecurrenceOffer(ctx(t), &walletv1.AcceptRecurrenceOfferRequest{AccountId: seed.AnaID, OfferId: o.OfferId,
		MaxAmountCents: 2000})
	if err != nil || res.Status != walletv1.RecurrenceOfferStatus_RECURRENCE_OFFER_STATUS_COMPLETED ||
		res.Authorization.GetMaxAmountCents() != 2000 {
		t.Fatalf("AcceptRecurrenceOffer: %v, %v", res, err)
	}
	e.bothConfirmed(t, c, r.ID, 2)

	// the code is spent: nobody can authorize it again
	if _, err := e.payments.ResolveQRCode(ctx(t), &walletv1.ResolveQRCodeRequest{AccountId: seed.AnaID, Payload: r.Payload}); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("reading it again: %v", err)
	}
}

func TestAutomaticQRCodeJourney3(t *testing.T) {
	e := needSPI(t)
	c := automaticClient(t)
	cob := e.betaCharge(t, "7.77")
	r := e.betaQR(t, map[string]any{"chargeTxid": cob.TxID})
	before := e.balance(t)

	read := e.readQR(t, r.Payload)
	if read.ResolutionId == "" || read.AmountCents != 777 || read.TxId != cob.TxID || read.Recurrence.GetJourney() != 3 {
		t.Fatalf("ResolveQRCode: %v", read)
	}
	req := &walletv1.AcceptRecurrenceOfferRequest{AccountId: seed.AnaID, OfferId: read.Recurrence.OfferId}
	res, err := c.AcceptRecurrenceOffer(ctx(t), req)
	if err != nil || res.PaymentId == "" {
		t.Fatalf("AcceptRecurrenceOffer: %v, %v", res, err)
	}
	p := e.waitFinished(t, res.PaymentId, 30*time.Second)
	if p.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || p.AmountCents != 777 {
		t.Fatalf("immediate payment: %v", p)
	}
	// the worker confirms the authorization once the payment settled
	e.bothConfirmed(t, c, r.ID, 3)
	again, err := c.AcceptRecurrenceOffer(ctx(t), req)
	if err != nil || again.Status != walletv1.RecurrenceOfferStatus_RECURRENCE_OFFER_STATUS_COMPLETED || again.PaymentId != res.PaymentId {
		t.Fatalf("repeated: %v, %v", again, err)
	}
	if after := e.balance(t); after.AvailableCents != before.AvailableCents-777 {
		t.Errorf("balance %v -> %v, want 777 less", before, after)
	}
}

func TestAutomaticQRCodeJourney4(t *testing.T) {
	e := needSPI(t)
	c := automaticClient(t)
	r := e.betaQR(t, map[string]any{"key": mercadinhoCNPJ, "keyAmount": "3.21"})

	read := e.readQR(t, r.Payload)
	if read.AmountCents != 321 || read.Recurrence.GetJourney() != 4 {
		t.Fatalf("ResolveQRCode: %v", read)
	}
	req := &walletv1.AcceptRecurrenceOfferRequest{AccountId: seed.AnaID, OfferId: read.Recurrence.OfferId}
	if _, err := c.AcceptRecurrenceOffer(ctx(t), req); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("accepting before paying: %v", err)
	}
	paid, err := e.payments.CreatePayment(ctx(t), &walletv1.CreatePaymentRequest{ResolutionId: read.ResolutionId, AmountCents: 321})
	if err != nil {
		t.Fatal(err)
	}
	e.waitFinished(t, paid.Payment.Id, 30*time.Second)
	if res, err := c.AcceptRecurrenceOffer(ctx(t), req); err != nil || res.Authorization == nil {
		t.Fatalf("AcceptRecurrenceOffer: %v, %v", res, err)
	}
	e.bothConfirmed(t, c, r.ID, 4)
}
