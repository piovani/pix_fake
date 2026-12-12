package e2e

import (
	"net/http"
	"testing"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/seed"
)

// The cancellation of one charge (camt.055, answered with a camt.029). The charges are due in two days, within the
// deadline whatever the time of day.

type cancelledInstruction struct {
	Status       string `json:"status"`
	Cancellation struct {
		RequestedBy string `json:"requestedBy"`
		Reason      string `json:"reason"`
		Status      string `json:"status"`
		Rejection   string `json:"rejection"`
	} `json:"cancellation"`
}

func (e env) chargeInTwoDays(t *testing.T, c walletv1.AutomaticServiceClient, recurrence string) bankInstruction {
	t.Helper()
	var in bankInstruction
	e.mockAutomatic(t, http.MethodPost, "/recurrences/"+recurrence+"/instructions",
		`{"date":"`+brasiliaDay(t, 2)+`","amount":"9.90"}`, http.StatusCreated, &in)
	e.waitInstruction(t, in.EndToEndID, func(in bankInstruction) bool { return in.Status == "SCHEDULED" })
	waitAuthorization(t, c, recurrence, func(res *walletv1.GetAuthorizationResponse) bool {
		return len(res.Charges) == 1 && res.Charges[0].Status == walletv1.AutomaticChargeStatus_AUTOMATIC_CHARGE_STATUS_SCHEDULED
	})
	return in
}

func TestAutomaticChargeCancelledByBank(t *testing.T) {
	e := needSPI(t)
	c := automaticClient(t)
	before := e.balance(t)
	r := e.authorized(t, c, "9.90", 0)
	in := e.chargeInTwoDays(t, c, r.ID)

	e.mockAutomatic(t, http.MethodDelete, "/instructions/"+in.EndToEndID, "", http.StatusAccepted, nil)
	e.waitInstruction(t, in.EndToEndID, func(in bankInstruction) bool { return in.Status == "CANCELLED" })
	var got cancelledInstruction
	e.mockAutomatic(t, http.MethodGet, "/instructions/"+in.EndToEndID, "", http.StatusOK, &got)
	if got.Cancellation.Status != "ACCEPTED" || got.Cancellation.RequestedBy != "RECEIVER" {
		t.Fatalf("at the bank: %+v", got)
	}
	res := waitAuthorization(t, c, r.ID, func(res *walletv1.GetAuthorizationResponse) bool {
		return res.Charges[0].Status == walletv1.AutomaticChargeStatus_AUTOMATIC_CHARGE_STATUS_CANCELLED
	})
	if ch := res.Charges[0]; ch.Reason != "SLCR" || ch.PaymentId != "" ||
		res.Authorization.Status != walletv1.AuthorizationStatus_AUTHORIZATION_STATUS_ACTIVE {
		t.Fatalf("at the wallet: %v", res)
	}
	if after := e.balance(t); after.AvailableCents != before.AvailableCents {
		t.Errorf("balance %v -> %v, want unchanged", before, after)
	}
}

func TestAutomaticChargeCancelledByAna(t *testing.T) {
	e := needSPI(t)
	c := automaticClient(t)
	r := e.authorized(t, c, "9.90", 0)
	in := e.chargeInTwoDays(t, c, r.ID)

	res, err := c.CancelCharge(ctx(t), &walletv1.CancelChargeRequest{AccountId: seed.AnaID, AuthorizationId: r.ID,
		EndToEndId: in.EndToEndID})
	if err != nil || res.Charge.Status != walletv1.AutomaticChargeStatus_AUTOMATIC_CHARGE_STATUS_CANCELLED || res.Charge.Reason != "SLBD" {
		t.Fatalf("CancelCharge: %v, %v", res, err)
	}
	e.waitInstruction(t, in.EndToEndID, func(in bankInstruction) bool { return in.Status == "CANCELLED" })
	var got cancelledInstruction
	e.mockAutomatic(t, http.MethodGet, "/instructions/"+in.EndToEndID, "", http.StatusOK, &got)
	if got.Cancellation.Status != "ACCEPTED" || got.Cancellation.RequestedBy != "PAYER" || got.Cancellation.Reason != "SLBD" {
		t.Fatalf("at the bank: %+v", got)
	}
}
