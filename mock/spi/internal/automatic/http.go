package automatic

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"pixfake/mock/spi/internal/pix"
)

type recurrenceRequest struct {
	Participant   string `json:"participant"`
	Account       string `json:"account"`
	PayerISPB     string `json:"payerIspb"`
	PayerBranch   string `json:"payerBranch"`
	PayerAccount  string `json:"payerAccount"`
	PayerTaxID    string `json:"payerTaxId"`
	Frequency     string `json:"frequency"`
	FirstDate     string `json:"firstDate"`
	FinalDate     string `json:"finalDate"`
	Amount        string `json:"amount"`
	MinimumAmount string `json:"minimumAmount"`
	Contract      string `json:"contract"`
	Description   string `json:"description"`
	Retries       bool   `json:"retries"`
	ExpiresIn     int    `json:"expiresIn"` // seconds
}

type recurrenceView struct {
	ID            string            `json:"id"`
	Participant   string            `json:"participant"`
	RequestID     string            `json:"requestId"`
	Account       string            `json:"account"`
	CreditorName  string            `json:"creditorName"`
	CreditorTaxID string            `json:"creditorTaxId"`
	PayerISPB     string            `json:"payerIspb"`
	PayerBranch   string            `json:"payerBranch,omitempty"`
	PayerAccount  string            `json:"payerAccount"`
	PayerTaxID    string            `json:"payerTaxId"`
	Frequency     string            `json:"frequency"`
	FirstDate     string            `json:"firstDate"`
	FinalDate     string            `json:"finalDate,omitempty"`
	Amount        string            `json:"amount,omitempty"`
	MinimumAmount string            `json:"minimumAmount,omitempty"`
	Contract      string            `json:"contract"`
	Description   string            `json:"description,omitempty"`
	Retries       bool              `json:"retries"`
	Status        string            `json:"status"`
	Reason        string            `json:"reason,omitempty"`
	CancelledBy   string            `json:"cancelledBy,omitempty"`
	PayerCity     string            `json:"payerCity,omitempty"`
	CreatedAt     time.Time         `json:"createdAt"`
	ExpiresAt     time.Time         `json:"expiresAt"`
	UpdatedAt     time.Time         `json:"updatedAt"`
	Instructions  []instructionView `json:"instructions"`

	// Of a recurrence offered by QR code.
	Journey    int    `json:"journey,omitempty"`
	ChargeTxID string `json:"chargeTxid,omitempty"`
	Location   string `json:"location,omitempty"`
	Payload    string `json:"payload,omitempty"` // the composite BR Code
}

type qrRequest struct {
	Participant   string `json:"participant"`
	Account       string `json:"account"`
	Frequency     string `json:"frequency"`
	FirstDate     string `json:"firstDate"`
	FinalDate     string `json:"finalDate"`
	Amount        string `json:"amount"`
	MinimumAmount string `json:"minimumAmount"`
	Contract      string `json:"contract"`
	Description   string `json:"description"`
	Retries       bool   `json:"retries"`
	ExpiresIn     int    `json:"expiresIn"` // seconds
	DebtorName    string `json:"debtorName"`
	DebtorTaxID   string `json:"debtorTaxId"`
	ChargeTxID    string `json:"chargeTxid"` // a charge of the bank (POST /mock/charges): journey 3, or 4 with a due date
	Key           string `json:"key"`        // a static payment: journey 4
	KeyAmount     string `json:"keyAmount"`
}

type instructionRequest struct {
	Date    string `json:"date"`
	Amount  string `json:"amount"`
	TxID    string `json:"txid"`
	Purpose string `json:"purpose"`
	Message string `json:"message"`
}

type instructionView struct {
	EndToEndID string    `json:"endToEndId"`
	TxID       string    `json:"txid"`
	MandateID  string    `json:"recurrenceId"`
	Date       string    `json:"date"`
	Amount     string    `json:"amount"`
	Purpose    string    `json:"purpose"`
	Message    string    `json:"message,omitempty"`
	Status     string    `json:"status"`
	Reason     string    `json:"reason,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`

	Cancellation *cancellationView `json:"cancellation,omitempty"`
}

type cancellationView struct {
	ID          string `json:"id"`
	RequestedBy string `json:"requestedBy"`
	Reason      string `json:"reason"`
	Status      string `json:"status"`
	Rejection   string `json:"rejection,omitempty"`
}

func viewOf(r Recurrence, list []Instruction) recurrenceView {
	v := recurrenceView{
		ID: r.ID, Participant: r.Participant, RequestID: r.RequestID, Account: r.Account, CreditorName: r.CreditorName,
		CreditorTaxID: r.CreditorTaxID, PayerISPB: r.PayerISPB, PayerBranch: r.PayerBranch, PayerAccount: r.PayerAccount,
		PayerTaxID: r.PayerTaxID, Frequency: r.Frequency, FirstDate: r.FirstDate, FinalDate: r.FinalDate, Contract: r.Contract,
		Description: r.Description, Retries: r.Retries(), Status: r.Status, Reason: r.Reason, CancelledBy: r.CancelledBy,
		PayerCity: r.PayerCity, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, UpdatedAt: r.UpdatedAt,
		Instructions: []instructionView{},
	}
	if r.AmountCents > 0 {
		v.Amount = money(r.AmountCents)
	}
	if r.FloorCents > 0 {
		v.MinimumAmount = money(r.FloorCents)
	}
	for _, in := range list {
		v.Instructions = append(v.Instructions, instructionViewOf(in))
	}
	return v
}

func instructionViewOf(in Instruction) instructionView {
	v := instructionView{
		EndToEndID: in.EndToEndID, TxID: in.TxID, MandateID: in.MandateID, Date: in.Date, Amount: money(in.AmountCents),
		Purpose: in.Purpose, Message: in.Message, Status: in.Status, Reason: in.Reason, CreatedAt: in.CreatedAt,
		UpdatedAt: in.UpdatedAt,
	}
	if in.CancellationID != "" {
		v.Cancellation = &cancellationView{ID: in.CancellationID, RequestedBy: in.CancellationBy, Reason: in.CancellationReason,
			Status: in.CancellationStatus, Rejection: in.CancellationRejection}
	}
	return v
}

// Control serves the control routes of the simulated banks as receivers of the Pix Automático:
//
//	POST   /mock/automatic/recurrences                     create a recurrence and send the pain.009
//	POST   /mock/automatic/qr-recurrences                  create one offered by composite QR code (journeys 2 to 4)
//	GET    /mock/automatic/recurrences/{id}                the recurrence and its instructions
//	DELETE /mock/automatic/recurrences/{id}                cancel it (pain.011)
//	POST   /mock/automatic/recurrences/{id}/instructions   send a charge (pain.013)
//	GET    /mock/automatic/instructions/{endToEndId}       one charge
//	DELETE /mock/automatic/instructions/{endToEndId}       ask the payer's PSP to cancel it (camt.055); ?reason=
func (s *Service) Control() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mock/automatic/recurrences", func(w http.ResponseWriter, r *http.Request) {
		var req recurrenceRequest
		if !decode(w, r, &req) {
			return
		}
		amount, ok1 := optionalAmount(req.Amount)
		floor, ok2 := optionalAmount(req.MinimumAmount)
		if !ok1 || !ok2 {
			fail(w, http.StatusUnprocessableEntity, `amounts are values such as "10.50"`)
			return
		}
		rec, err := s.CreateRecurrence(r.Context(), RecurrenceInput{
			Participant: req.Participant, Account: req.Account, PayerISPB: req.PayerISPB, PayerBranch: req.PayerBranch,
			PayerAccount: req.PayerAccount, PayerTaxID: req.PayerTaxID, Frequency: req.Frequency, FirstDate: req.FirstDate,
			FinalDate: req.FinalDate, AmountCents: amount, FloorCents: floor, Contract: req.Contract,
			Description: req.Description, Retries: req.Retries, Expiration: time.Duration(req.ExpiresIn) * time.Second,
		})
		if rec.ID != "" && err != nil {
			// stored, but the pain.009 did not leave: the caller sees the recurrence and can cancel it
			s.log.ErrorContext(r.Context(), "send pain.009", "recurrence", rec.ID, "error", err)
			err = nil
		}
		s.answer(w, r, rec, err, http.StatusCreated)
	})
	mux.HandleFunc("POST /mock/automatic/qr-recurrences", func(w http.ResponseWriter, r *http.Request) {
		var req qrRequest
		if !decode(w, r, &req) {
			return
		}
		amount, ok1 := optionalAmount(req.Amount)
		floor, ok2 := optionalAmount(req.MinimumAmount)
		keyAmount, ok3 := optionalAmount(req.KeyAmount)
		if !ok1 || !ok2 || !ok3 {
			fail(w, http.StatusUnprocessableEntity, `amounts are values such as "10.50"`)
			return
		}
		rec, _, err := s.CreateQRRecurrence(r.Context(), QRInput{
			Participant: req.Participant, Account: req.Account, Frequency: req.Frequency, FirstDate: req.FirstDate,
			FinalDate: req.FinalDate, AmountCents: amount, FloorCents: floor, Contract: req.Contract,
			Description: req.Description, Retries: req.Retries, Expiration: time.Duration(req.ExpiresIn) * time.Second,
			DebtorName: req.DebtorName, DebtorTaxID: req.DebtorTaxID, ChargeTxID: req.ChargeTxID, Key: req.Key,
			KeyAmountCents: keyAmount,
		})
		s.answer(w, r, rec, err, http.StatusCreated)
	})
	mux.HandleFunc("GET /mock/automatic/recurrences/{id}", func(w http.ResponseWriter, r *http.Request) {
		rec, err := s.store.Recurrence(r.Context(), r.PathValue("id"))
		s.answer(w, r, rec, err, http.StatusOK)
	})
	mux.HandleFunc("DELETE /mock/automatic/recurrences/{id}", func(w http.ResponseWriter, r *http.Request) {
		rec, err := s.CancelRecurrence(r.Context(), r.PathValue("id"))
		if rec.ID != "" && err != nil && !errors.Is(err, ErrConflict) {
			s.log.ErrorContext(r.Context(), "send pain.011", "recurrence", rec.ID, "error", err)
			err = nil
		}
		s.answer(w, r, rec, err, http.StatusOK)
	})
	mux.HandleFunc("POST /mock/automatic/recurrences/{id}/instructions", func(w http.ResponseWriter, r *http.Request) {
		var req instructionRequest
		if !decode(w, r, &req) {
			return
		}
		cents, ok := pix.ParseAmount(req.Amount)
		if !ok {
			fail(w, http.StatusUnprocessableEntity, `amount must be a value such as "10.50"`)
			return
		}
		in, err := s.SendInstruction(r.Context(), InstructionInput{
			MandateID: r.PathValue("id"), Date: req.Date, AmountCents: cents, TxID: req.TxID, Purpose: req.Purpose,
			Message: req.Message,
		})
		if in.EndToEndID != "" && err != nil {
			s.log.ErrorContext(r.Context(), "send pain.013", "end_to_end_id", in.EndToEndID, "error", err)
			err = nil
		}
		if err == nil {
			in, err = s.store.Instruction(r.Context(), in.EndToEndID) // the pain.014 may have arrived meanwhile
		}
		if status, ok := errorStatus(err); ok {
			fail(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, instructionViewOf(in))
	})
	mux.HandleFunc("GET /mock/automatic/instructions/{e2e}", func(w http.ResponseWriter, r *http.Request) {
		in, err := s.store.Instruction(r.Context(), r.PathValue("e2e"))
		if status, ok := errorStatus(err); ok {
			fail(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, instructionViewOf(in))
	})
	mux.HandleFunc("DELETE /mock/automatic/instructions/{e2e}", func(w http.ResponseWriter, r *http.Request) {
		in, err := s.CancelInstruction(r.Context(), r.PathValue("e2e"), r.URL.Query().Get("reason"))
		if in.EndToEndID != "" && err != nil && !errors.Is(err, ErrConflict) {
			s.log.ErrorContext(r.Context(), "send camt.055", "end_to_end_id", in.EndToEndID, "error", err)
			err = nil
		}
		if err == nil {
			in, err = s.store.Instruction(r.Context(), r.PathValue("e2e")) // the camt.029 may have arrived meanwhile
		}
		if status, ok := errorStatus(err); ok {
			fail(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, instructionViewOf(in))
	})
	s.payerRoutes(mux)
	return mux
}

// answer writes the recurrence id as it is now, with its instructions.
func (s *Service) answer(w http.ResponseWriter, r *http.Request, rec Recurrence, err error, status int) {
	if err == nil {
		rec, err = s.store.Recurrence(r.Context(), rec.ID)
	}
	var list []Instruction
	if err == nil {
		list, err = s.store.Instructions(r.Context(), rec.ID)
	}
	if code, ok := errorStatus(err); ok {
		fail(w, code, err.Error())
		return
	}
	v := viewOf(rec, list)
	if rec.Journey != 0 && s.charges != nil {
		v.Journey, v.ChargeTxID = rec.Journey, rec.ChargeTxID
		v.Location = s.charges.RecurrenceLocation(rec.Participant, rec.Token)
		code, err := s.BRCode(r.Context(), rec)
		if err != nil {
			s.log.ErrorContext(r.Context(), "BR code of a recurrence", "recurrence", rec.ID, "error", err)
		}
		v.Payload = code
	}
	writeJSON(w, status, v)
}

func errorStatus(err error) (int, bool) {
	switch {
	case err == nil:
		return 0, false
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound, true
	case errors.Is(err, ErrInvalid):
		return http.StatusUnprocessableEntity, true
	case errors.Is(err, ErrExists), errors.Is(err, ErrConflict):
		return http.StatusConflict, true
	}
	return http.StatusInternalServerError, true
}

func optionalAmount(s string) (int64, bool) {
	if s == "" {
		return 0, true
	}
	return pix.ParseAmount(s)
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
