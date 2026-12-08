package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/seed"
)

// Pix Automático, the wallet as Ana's PSP: Banco Beta (simulated by the SPI mock) asks for Mercadinho do Zé, a company,
// that Ana authorize a recurrence, then sends its charges.

const (
	bankBeta          = "99000003"
	mercadinhoAccount = "00678901"
)

func automaticClient(t *testing.T) walletv1.AutomaticServiceClient {
	t.Helper()
	conn, err := grpc.NewClient(os.Getenv("WALLET_E2E_GRPC_ADDR"), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return walletv1.NewAutomaticServiceClient(conn)
}

// mockAutomatic calls the SPI mock's control API of the Pix Automático and decodes the answer into out.
func (e env) mockAutomatic(t *testing.T, method, path, body string, want int, out any) {
	t.Helper()
	req, _ := http.NewRequest(method, e.spi+"/mock/automatic"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&raw)
	if resp.StatusCode != want {
		t.Fatalf("%s /mock/automatic%s = %d, want %d: %v", method, path, resp.StatusCode, want, raw)
	}
	if out != nil {
		b, _ := json.Marshal(raw)
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
}

type bankRecurrence struct {
	ID           string `json:"id"`
	Status       string `json:"status"`
	Reason       string `json:"reason"`
	CancelledBy  string `json:"cancelledBy"`
	PayerCity    string `json:"payerCity"`
	Instructions []bankInstruction
}

type bankInstruction struct {
	EndToEndID string `json:"endToEndId"`
	TxID       string `json:"txid"`
	Status     string `json:"status"`
	Reason     string `json:"reason"`
}

// bankRequests has Banco Beta ask Ana to authorize a recurrence for Mercadinho do Zé, amount being a fixed amount
// ("12.34") or empty for one that varies.
func (e env) bankRequests(t *testing.T, amount string) bankRecurrence {
	t.Helper()
	body := map[string]any{
		"participant": bankBeta, "account": mercadinhoAccount, "payerIspb": walletISPB, "payerBranch": "0001",
		"payerAccount": "00123456", "payerTaxId": anaCPF, "firstDate": brasiliaDay(t, 0), "contract": "E2E-" + requestID(t)[:8],
		"description": "Plano mensal", "retries": true,
	}
	if amount != "" {
		body["amount"] = amount
	} else {
		body["minimumAmount"] = "5.00"
	}
	raw, _ := json.Marshal(body)
	var r bankRecurrence
	e.mockAutomatic(t, http.MethodPost, "/recurrences", string(raw), http.StatusCreated, &r)
	return r
}

func (e env) waitBank(t *testing.T, id string, done func(bankRecurrence) bool) bankRecurrence {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var r bankRecurrence
		e.mockAutomatic(t, http.MethodGet, "/recurrences/"+id, "", http.StatusOK, &r)
		if done(r) {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatalf("the recurrence at the bank never got there: %+v", r)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func waitAuthorization(t *testing.T, c walletv1.AutomaticServiceClient, id string, done func(*walletv1.GetAuthorizationResponse) bool) *walletv1.GetAuthorizationResponse {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		res, err := c.GetAuthorization(ctx(t), &walletv1.GetAuthorizationRequest{AccountId: seed.AnaID, AuthorizationId: id})
		if err == nil && done(res) {
			return res
		}
		if time.Now().After(deadline) {
			t.Fatalf("authorization %s never got there: %v, %v", id, res, err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// authorized runs Jornada 1: the bank's request reaches the wallet, Ana accepts it and the bank confirms.
func (e env) authorized(t *testing.T, c walletv1.AutomaticServiceClient, amount string, maxCents int64) bankRecurrence {
	t.Helper()
	r := e.bankRequests(t, amount)
	pending := waitAuthorization(t, c, r.ID, func(res *walletv1.GetAuthorizationResponse) bool {
		return res.Authorization.Status == walletv1.AuthorizationStatus_AUTHORIZATION_STATUS_PENDING
	})
	if a := pending.Authorization; a.ReceiverName != "Mercadinho do Zé ME" || a.ReceiverParticipant != bankBeta || !a.RetriesAllowed {
		t.Fatalf("request at the wallet: %v", a)
	}
	e.waitBank(t, r.ID, func(r bankRecurrence) bool { return r.Status == "RECEIVED" })

	res, err := c.AcceptAuthorization(ctx(t), &walletv1.AcceptAuthorizationRequest{AccountId: seed.AnaID, AuthorizationId: r.ID,
		MaxAmountCents: maxCents})
	if err != nil || res.Authorization.Status != walletv1.AuthorizationStatus_AUTHORIZATION_STATUS_ACTIVE {
		t.Fatalf("AcceptAuthorization: %v, %v", res, err)
	}
	bank := e.waitBank(t, r.ID, func(r bankRecurrence) bool { return r.Status == "APPROVED" })
	if bank.PayerCity == "" {
		t.Errorf("the confirmation did not carry the payer's municipality: %+v", bank)
	}
	waitAuthorization(t, c, r.ID, func(res *walletv1.GetAuthorizationResponse) bool { return res.Authorization.ConfirmedAt != nil })
	return bank
}

func (e env) bankCharges(t *testing.T, id, amount string) bankInstruction {
	t.Helper()
	var in bankInstruction
	e.mockAutomatic(t, http.MethodPost, "/recurrences/"+id+"/instructions",
		`{"date":"`+brasiliaDay(t, 0)+`","amount":"`+amount+`","message":"Mensalidade"}`, http.StatusCreated, &in)
	return in
}

func (e env) waitInstruction(t *testing.T, e2e string, done func(bankInstruction) bool) bankInstruction {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var in bankInstruction
		e.mockAutomatic(t, http.MethodGet, "/instructions/"+e2e, "", http.StatusOK, &in)
		if done(in) {
			return in
		}
		if time.Now().After(deadline) {
			t.Fatalf("the instruction at the bank never got there: %+v", in)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func TestAutomaticAuthorizeAndPay(t *testing.T) {
	e := needSPI(t)
	c := automaticClient(t)
	before := e.balance(t)
	r := e.authorized(t, c, "", 5000)

	in := e.bankCharges(t, r.ID, "12.34")
	got := e.waitInstruction(t, in.EndToEndID, func(in bankInstruction) bool { return in.Status != "SENT" })
	if got.Status == "REFUSED" && got.Reason == "FCD2" {
		t.Skip("the wallet takes no charge for today (WALLET_SCHEDULE_ALLOW_TODAY)")
	}
	if got.Status != "SCHEDULED" && got.Status != "PAID" {
		t.Fatalf("the wallet did not schedule the charge: %+v", got)
	}
	e.waitInstruction(t, in.EndToEndID, func(in bankInstruction) bool { return in.Status == "PAID" })

	res := waitAuthorization(t, c, r.ID, func(res *walletv1.GetAuthorizationResponse) bool {
		return len(res.Charges) == 1 && res.Charges[0].Status == walletv1.AutomaticChargeStatus_AUTOMATIC_CHARGE_STATUS_PAID
	})
	ch := res.Charges[0]
	if ch.EndToEndId != in.EndToEndID || ch.TxId != in.TxID || ch.AmountCents != 1234 || ch.PaymentId == "" {
		t.Fatalf("charge at the wallet: %v", ch)
	}
	p := e.waitFinished(t, ch.PaymentId, 30*time.Second)
	if p.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || p.EndToEndId != in.EndToEndID || p.Message != "Mensalidade" {
		t.Fatalf("payment: %v", p)
	}
	if after := e.balance(t); after.AvailableCents != before.AvailableCents-1234 {
		t.Errorf("balance %v -> %v, want 1234 less", before, after)
	}

	// over Ana's maximum: refused, nothing paid
	over := e.bankCharges(t, r.ID, "50.01")
	if got := e.waitInstruction(t, over.EndToEndID, func(in bankInstruction) bool { return in.Status != "SENT" }); got.Status != "REFUSED" || got.Reason != "AM02" {
		t.Fatalf("charge over the maximum: %+v", got)
	}
}

func TestAutomaticCancelledByAna(t *testing.T) {
	e := needSPI(t)
	c := automaticClient(t)
	r := e.authorized(t, c, "9.90", 0)

	res, err := c.CancelAuthorization(ctx(t), &walletv1.CancelAuthorizationRequest{AccountId: seed.AnaID, AuthorizationId: r.ID})
	if err != nil || res.Authorization.Status != walletv1.AuthorizationStatus_AUTHORIZATION_STATUS_CANCELLED ||
		res.Authorization.CancelledBy != "PAYER" {
		t.Fatalf("CancelAuthorization: %v, %v", res, err)
	}
	bank := e.waitBank(t, r.ID, func(r bankRecurrence) bool { return r.Status == "CANCELLED" })
	if bank.CancelledBy != "PAYER" || bank.Reason != "SLDB" {
		t.Fatalf("at the bank: %+v", bank)
	}
	// the bank can no longer charge it
	e.mockAutomatic(t, http.MethodPost, "/recurrences/"+r.ID+"/instructions", `{"date":"`+brasiliaDay(t, 0)+`","amount":"9.90"}`,
		http.StatusConflict, nil)
}

func TestAutomaticRejectedAndCancelledByBank(t *testing.T) {
	e := needSPI(t)
	c := automaticClient(t)

	refused := e.bankRequests(t, "9.90")
	waitAuthorization(t, c, refused.ID, func(res *walletv1.GetAuthorizationResponse) bool {
		return res.Authorization.Status == walletv1.AuthorizationStatus_AUTHORIZATION_STATUS_PENDING
	})
	if _, err := c.RejectAuthorization(ctx(t), &walletv1.RejectAuthorizationRequest{AccountId: seed.AnaID, AuthorizationId: refused.ID}); err != nil {
		t.Fatal(err)
	}
	if bank := e.waitBank(t, refused.ID, func(r bankRecurrence) bool { return r.Status == "REJECTED" }); bank.Reason != "AP14" {
		t.Fatalf("refused at the bank: %+v", bank)
	}

	r := e.authorized(t, c, "9.90", 0)
	wrong := e.bankCharges(t, r.ID, "9.91")
	if got := e.waitInstruction(t, wrong.EndToEndID, func(in bankInstruction) bool { return in.Status != "SENT" }); got.Status != "REFUSED" || got.Reason != "AM09" {
		t.Fatalf("charge of another amount: %+v", got)
	}
	e.mockAutomatic(t, http.MethodDelete, "/recurrences/"+r.ID, "", http.StatusOK, nil)
	res := waitAuthorization(t, c, r.ID, func(res *walletv1.GetAuthorizationResponse) bool {
		return res.Authorization.Status == walletv1.AuthorizationStatus_AUTHORIZATION_STATUS_CANCELLED
	})
	if a := res.Authorization; a.CancelledBy != "RECEIVER" || a.Reason != "SLCR" {
		t.Fatalf("cancelled by the bank: %v", a)
	}
	list, err := c.ListAuthorizations(ctx(t), &walletv1.ListAuthorizationsRequest{AccountId: seed.AnaID})
	if err != nil || len(list.Authorizations) < 2 {
		t.Fatalf("ListAuthorizations: %v, %v", list, err)
	}
}
