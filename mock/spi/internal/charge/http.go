package charge

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"pixfake/mock/spi/internal/pix"
)

// Public serves what a payer reads: GET /qr/v2/{ispb}/cob/{token} (the location, a JWS) and GET /qr/v2/{ispb}/jwks.
func (s *Service) Public() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /qr/v2/{ispb}/cob/{token}", func(w http.ResponseWriter, r *http.Request) {
		jws, err := s.Signed(r.Context(), r.PathValue("ispb"), r.PathValue("token"))
		switch {
		case errors.Is(err, ErrNotFound):
			problem(w, http.StatusNotFound, "CobPayloadNaoEncontrado", "Cobrança não encontrada para o pixUrlAccessToken informado.")
		case err != nil:
			problem(w, http.StatusServiceUnavailable, "ServicoIndisponivel", err.Error())
		default:
			w.Header().Set("Content-Type", "application/jose")
			_, _ = w.Write([]byte(jws))
		}
	})
	mux.HandleFunc("GET /qr/v2/{ispb}/jwks", func(w http.ResponseWriter, r *http.Request) {
		body, err := s.JWKS(r.PathValue("ispb"))
		if err != nil {
			problem(w, http.StatusNotFound, "NaoEncontrado", "Participante não simulado.")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
	mux.HandleFunc("/qr/", func(w http.ResponseWriter, r *http.Request) {
		problem(w, http.StatusNotFound, "NaoEncontrado", "Recurso não encontrado.")
	})
	return mux
}

func problem(w http.ResponseWriter, status int, typ, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type": "https://pix.bcb.gov.br/api/v2/error/" + typ, "title": http.StatusText(status), "status": status, "detail": detail,
	})
}

type createRequest struct {
	Participant  string `json:"participant"`
	Account      string `json:"account"`
	Key          string `json:"key"`
	Amount       string `json:"amount"`
	Editable     bool   `json:"editable,omitempty"` // the payer may change the amount
	TxID         string `json:"tx_id,omitempty"`
	Expiration   int    `json:"expiration,omitempty"` // seconds; default 86400
	PayerRequest string `json:"payer_request,omitempty"`
}

type view struct {
	Participant  string     `json:"participant"`
	TxID         string     `json:"tx_id"`
	Status       string     `json:"status"`
	Account      string     `json:"account"`
	Key          string     `json:"key"`
	Amount       string     `json:"amount"`
	Editable     bool       `json:"editable"`
	Expiration   int        `json:"expiration"`
	PayerRequest string     `json:"payer_request,omitempty"`
	Location     string     `json:"location"`
	Payload      string     `json:"payload"` // the BR Code
	EndToEndID   string     `json:"end_to_end_id,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	ConcludedAt  *time.Time `json:"concluded_at,omitempty"`
}

func (s *Service) viewOf(c Charge, code string) view {
	v := view{
		Participant: c.Participant, TxID: c.TxID, Status: c.Status, Account: c.Account, Key: c.Key,
		Amount: fmt.Sprintf("%d.%02d", c.AmountCents/100, c.AmountCents%100), Editable: c.Editable, Expiration: c.Expiration,
		PayerRequest: c.PayerRequest, Location: s.Location(c), Payload: code, EndToEndID: c.EndToEndID, CreatedAt: c.CreatedAt,
	}
	if !c.ConcludedAt.IsZero() {
		v.ConcludedAt = &c.ConcludedAt
	}
	return v
}

// Control serves the control routes: POST /mock/charges, GET and DELETE /mock/charges/{ispb}/{txid}.
func (s *Service) Control() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mock/charges", func(w http.ResponseWriter, r *http.Request) {
		var req createRequest
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			fail(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		cents, ok := pix.ParseAmount(req.Amount)
		if !ok && !(req.Editable && req.Amount == "") {
			fail(w, http.StatusUnprocessableEntity, `amount must be a value such as "10.50"`)
			return
		}
		c, code, err := s.Create(r.Context(), Input{
			Participant: req.Participant, Account: req.Account, Key: req.Key, AmountCents: cents, Editable: req.Editable,
			TxID: req.TxID, Expiration: req.Expiration, PayerRequest: req.PayerRequest,
		})
		switch {
		case errors.Is(err, ErrInvalid):
			fail(w, http.StatusUnprocessableEntity, err.Error())
		case errors.Is(err, ErrExists):
			fail(w, http.StatusConflict, err.Error())
		case errors.Is(err, ErrUnavailable):
			fail(w, http.StatusServiceUnavailable, err.Error())
		case err != nil:
			fail(w, http.StatusInternalServerError, err.Error())
		default:
			writeJSON(w, http.StatusCreated, s.viewOf(c, code))
		}
	})
	mux.HandleFunc("GET /mock/charges/{ispb}/{txid}", func(w http.ResponseWriter, r *http.Request) {
		c, code, err := s.Get(r.Context(), r.PathValue("ispb"), r.PathValue("txid"))
		switch {
		case errors.Is(err, ErrNotFound):
			fail(w, http.StatusNotFound, "no charge with that txid")
		case err != nil:
			fail(w, http.StatusInternalServerError, err.Error())
		default:
			writeJSON(w, http.StatusOK, s.viewOf(c, code))
		}
	})
	mux.HandleFunc("DELETE /mock/charges/{ispb}/{txid}", func(w http.ResponseWriter, r *http.Request) {
		removed, err := s.Remove(r.Context(), r.PathValue("ispb"), r.PathValue("txid"))
		switch {
		case errors.Is(err, ErrInProgress):
			fail(w, http.StatusConflict, "charge has a payment in progress")
		case err != nil:
			fail(w, http.StatusInternalServerError, err.Error())
		case !removed:
			fail(w, http.StatusNotFound, "no active charge with that txid")
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
