package scenarios

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	walletv1 "pixfake/wallet/gen/wallet/v1"
)

func automaticWithoutBalance(r *run) error {
	now, err := r.now()
	if err != nil {
		return err
	}
	day := time.Date(now.Year(), now.Month(), now.Day()+3, 8, 0, 0, 0, brasilia)
	offer, err := json.Marshal(map[string]any{
		"participant": beta, "account": mercadinhoAccount, "payerIspb": walletISPB, "payerBranch": "0001",
		"payerAccount": anaAccount, "payerTaxId": anaTaxID, "firstDate": day.Format(time.DateOnly), "contract": "SCN-" + uuid()[:8],
		"description": "Plano mensal", "retries": true, "minimumAmount": "5.00",
	})
	if err != nil {
		return err
	}
	var rec struct{ ID, Status string }
	if err := r.spi(http.MethodPost, "/mock/automatic/recurrences", string(offer), http.StatusCreated, &rec); err != nil {
		return err
	}
	r.say("Mercadinho do Zé asks Ana to authorize a Pix Automático")

	get := &walletv1.GetAuthorizationRequest{AccountId: anaID, AuthorizationId: rec.ID}
	if err := r.until("the request at the wallet", func() (bool, error) {
		res, err := r.automatic.GetAuthorization(r.ctx, get)
		return res.GetAuthorization().GetStatus() == walletv1.AuthorizationStatus_AUTHORIZATION_STATUS_PENDING, err
	}); err != nil {
		return err
	}
	bankStatus := func(want string) func() (bool, error) {
		return func() (bool, error) {
			err := r.spi(http.MethodGet, "/mock/automatic/recurrences/"+rec.ID, "", http.StatusOK, &rec)
			return rec.Status == want, fmt.Errorf("at the bank: %s, %v", rec.Status, err)
		}
	}
	if err := r.until("the bank knowing it arrived", bankStatus("RECEIVED")); err != nil {
		return err
	}
	if _, err := r.automatic.AcceptAuthorization(r.ctx, &walletv1.AcceptAuthorizationRequest{AccountId: anaID, AuthorizationId: rec.ID}); err != nil {
		return err
	}
	if err := r.until("the confirmation", func() (bool, error) {
		res, err := r.automatic.GetAuthorization(r.ctx, get)
		return res.GetAuthorization().GetConfirmedAt() != nil, err
	}); err != nil {
		return err
	}
	r.say("Ana authorizes it and the bank confirms")

	available, err := r.balance()
	if err != nil {
		return err
	}
	cents := available + 1000
	var in struct {
		EndToEndID string `json:"endToEndId"`
		Status     string `json:"status"`
		Reason     string `json:"reason"`
	}
	charge := fmt.Sprintf(`{"date":%q,"amount":%q,"message":"Mensalidade"}`, day.Format(time.DateOnly), reais(cents))
	if err := r.spi(http.MethodPost, "/mock/automatic/recurrences/"+rec.ID+"/instructions", charge, http.StatusCreated, &in); err != nil {
		return err
	}
	if err := r.until("the wallet taking the charge", func() (bool, error) {
		err := r.spi(http.MethodGet, "/mock/automatic/instructions/"+in.EndToEndID, "", http.StatusOK, &in)
		return in.Status != "SENT", err
	}); err != nil {
		return err
	}
	if in.Status == "REFUSED" {
		return fmt.Errorf("the wallet refused the charge: %s", in.Reason)
	}
	r.say("the company charges R$ %s for %s, R$ 10.00 more than Ana has", reais(cents), day.Format(time.DateOnly))

	if err := r.moveTo(day); err != nil {
		return err
	}
	if err := r.sleep(4 * time.Second); err != nil { // the first try, which finds no balance
		return err
	}
	if paid, err := r.settled(in.EndToEndID); err != nil || paid {
		return fmt.Errorf("it should not be paid without balance: %v %v", paid, err)
	}
	r.say("on the due date there is no balance: the wallet will try again")

	if err := r.receive(2000); err != nil {
		return err
	}
	r.say("Ana receives R$ 20.00")
	// the retries of the due date are two hours apart
	if err := r.moveTo(day.Add(2*time.Hour + 30*time.Minute)); err != nil {
		return err
	}
	if err := r.until("the retry paying", func() (bool, error) { return r.settled(in.EndToEndID) }); err != nil {
		return err
	}
	r.say("the retry pays the charge")
	return nil
}

func (r *run) settled(endToEndID string) (bool, error) {
	res, err := r.payments.ListPayments(r.ctx, &walletv1.ListPaymentsRequest{AccountId: anaID, PageSize: 20})
	for _, p := range res.GetPayments() {
		if p.GetEndToEndId() == endToEndID {
			return p.GetStatus() == walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED, nil
		}
	}
	return false, err
}
