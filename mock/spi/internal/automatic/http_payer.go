package automatic

import (
	"errors"
	"net/http"
	"time"
)

type authorizationView struct {
	ID          string          `json:"id"`
	Bank        string          `json:"bank"`
	Account     string          `json:"account"`
	PayerTaxID  string          `json:"payer_tax_id"`
	Receiver    string          `json:"receiver"`
	ReceiverPSP string          `json:"receiver_psp"`
	Frequency   string          `json:"frequency"`
	FirstDate   string          `json:"first_date"`
	FinalDate   string          `json:"final_date,omitempty"`
	Amount      string          `json:"amount,omitempty"`
	Floor       string          `json:"floor,omitempty"`
	Max         string          `json:"max,omitempty"`
	Status      string          `json:"status"`
	Reason      string          `json:"reason,omitempty"`
	CancelledBy string          `json:"cancelled_by,omitempty"`
	ExpiresAt   *time.Time      `json:"expires_at,omitempty"`
	Charges     []payerChargeVw `json:"charges"`
}

type payerChargeVw struct {
	EndToEndID string `json:"end_to_end_id"`
	TxID       string `json:"txid"`
	Date       string `json:"date"`
	Amount     string `json:"amount"`
	Purpose    string `json:"purpose"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
}

func optionalMoney(cents int64) string {
	if cents == 0 {
		return ""
	}
	return money(cents)
}

// payerRoutes are the control API of the simulated banks as payers' PSPs: their customers accept, refuse or cancel
// an authorization.
func (s *Service) payerRoutes(mux *http.ServeMux) {
	show := func(w http.ResponseWriter, r *http.Request, a Authorization, err error, status int) {
		if err == nil || (a.ID != "" && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrConflict)) {
			if err != nil {
				s.log.ErrorContext(r.Context(), "answer an authorization", "id", a.ID, "error", err)
			}
			a, err = s.store.Authorization(r.Context(), a.ID)
		}
		var list []Charge
		if err == nil {
			list, err = s.store.PayerCharges(r.Context(), a.ID)
		}
		if code, ok := errorStatus(err); ok {
			fail(w, code, err.Error())
			return
		}
		v := authorizationView{
			ID: a.ID, Bank: a.Participant, Account: a.PayerAccount, PayerTaxID: a.PayerTaxID, Receiver: a.CreditorName,
			ReceiverPSP: a.ReceiverISPB, Frequency: a.Frequency, FirstDate: a.FirstDate, FinalDate: a.FinalDate,
			Amount: optionalMoney(a.AmountCents), Floor: optionalMoney(a.FloorCents), Max: optionalMoney(a.MaxCents),
			Status: a.Status, Reason: a.Reason, CancelledBy: a.CancelledBy, Charges: []payerChargeVw{},
		}
		if !a.ExpiresAt.IsZero() {
			v.ExpiresAt = &a.ExpiresAt
		}
		for _, c := range list {
			v.Charges = append(v.Charges, payerChargeVw{EndToEndID: c.EndToEndID, TxID: c.TxID, Date: c.Date,
				Amount: money(c.AmountCents), Purpose: c.Purpose, Status: c.Status, Reason: c.Reason})
		}
		writeJSON(w, status, v)
	}
	mux.HandleFunc("GET /mock/automatic/authorizations/{id}", func(w http.ResponseWriter, r *http.Request) {
		show(w, r, Authorization{ID: r.PathValue("id")}, nil, http.StatusOK)
	})
	mux.HandleFunc("POST /mock/automatic/authorizations/{id}/accept", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			MaxAmount string `json:"max_amount"`
		}
		if r.ContentLength != 0 && !decode(w, r, &req) {
			return
		}
		max, ok := optionalAmount(req.MaxAmount)
		if !ok {
			fail(w, http.StatusUnprocessableEntity, `max_amount must be a value such as "10.50"`)
			return
		}
		a, err := s.AcceptAuthorization(r.Context(), r.PathValue("id"), max)
		show(w, r, withID(a, r), err, http.StatusOK)
	})
	mux.HandleFunc("POST /mock/automatic/authorizations/{id}/reject", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Reason string `json:"reason"`
		}
		if r.ContentLength != 0 && !decode(w, r, &req) {
			return
		}
		a, err := s.RejectAuthorization(r.Context(), r.PathValue("id"), req.Reason)
		show(w, r, withID(a, r), err, http.StatusOK)
	})
	mux.HandleFunc("DELETE /mock/automatic/authorizations/{id}", func(w http.ResponseWriter, r *http.Request) {
		a, err := s.CancelAuthorization(r.Context(), r.PathValue("id"))
		show(w, r, withID(a, r), err, http.StatusOK)
	})
}

func withID(a Authorization, r *http.Request) Authorization {
	if a.ID == "" {
		a.ID = r.PathValue("id")
	}
	return a
}
