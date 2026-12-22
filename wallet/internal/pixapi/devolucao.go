package pixapi

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"time"
	"unicode/utf8"

	"pixfake/wallet/internal/cob"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
)

const devolucaoKind = "PixDevolucaoInvalida"

var devolucaoID = regexp.MustCompile(`^[a-zA-Z0-9]{1,35}$`)

type devolucaoView struct {
	ID        string `json:"id"`
	RtrID     string `json:"rtrId"`
	Valor     string `json:"valor"`
	Natureza  string `json:"natureza"`
	Descricao string `json:"descricao,omitempty"`
	Horario   struct {
		Solicitacao string `json:"solicitacao"`
		Liquidacao  string `json:"liquidacao,omitempty"`
	} `json:"horario"`
	Status string `json:"status"`
	Motivo string `json:"motivo,omitempty"`
}

var natures = map[string]string{"MD06": payment.NatureOriginal, "SL02": payment.NatureWithdrawal,
	"BE08": "MED_OPERACIONAL", "FR01": "MED_FRAUDE"}

func toDevolucao(p payment.Payment) devolucaoView {
	v := devolucaoView{ID: p.ClientID, RtrID: p.EndToEndID, Valor: cob.Amount(p.AmountCents), Natureza: natures[p.ReturnReason],
		Descricao: p.Message, Status: "EM_PROCESSAMENTO"}
	if v.ID == "" {
		v.ID = p.EndToEndID // asked outside the API Pix
	}
	v.Horario.Solicitacao = p.CreatedAt.UTC().Format(time.RFC3339Nano)
	switch p.Status {
	case payment.Settled:
		v.Status, v.Horario.Liquidacao = "DEVOLVIDO", p.FinishedAt.UTC().Format(time.RFC3339Nano)
	case payment.Rejected:
		v.Status, v.Motivo = "NAO_REALIZADO", p.RejectCode
	}
	return v
}

// requestIDOf makes the idempotency key of a devolution from who asks, of which Pix and under which id, shaped as a UUID v4.
func requestIDOf(accountID, endToEndID, id string) string {
	b := sha256.Sum256([]byte(accountID + "/" + endToEndID + "/" + id))
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// pixViews renders received payments with their devolutions.
func (s *Server) pixViews(ctx context.Context, list []payment.Payment) ([]pixView, error) {
	ids := make([]string, len(list))
	for i, p := range list {
		ids[i] = p.ID
	}
	returns, err := s.payments.ReturnsOf(ctx, ids...)
	if err != nil {
		return nil, err
	}
	out := make([]pixView, len(list))
	for i, p := range list {
		out[i] = toPix(p)
		for _, r := range returns {
			if r.OriginalPaymentID == p.ID {
				out[i].Devolucoes = append(out[i].Devolucoes, toDevolucao(r))
			}
		}
	}
	return out, nil
}

// devolution finds the received Pix of the path and its devolution of the path, if it has one.
func (s *Server) devolution(w http.ResponseWriter, r *http.Request, accountID string) (orig, found payment.Payment, ok bool) {
	e2e, id := r.PathValue("e2eid"), r.PathValue("id")
	if !devolucaoID.MatchString(id) {
		problem(w, http.StatusBadRequest, devolucaoKind, "Devolução inválida.", "id is 1 to 35 letters and digits")
		return orig, found, false
	}
	orig, err := s.payments.ReceivedByEndToEnd(r.Context(), accountID, e2e)
	if errors.Is(err, payment.ErrPaymentNotFound) {
		problem(w, http.StatusNotFound, "PixNaoEncontrado", "Pix não encontrado.", "no Pix received with that endToEndId")
		return orig, found, false
	}
	if err != nil {
		internal(w, r, err)
		return orig, found, false
	}
	returns, err := s.payments.ReturnsOf(r.Context(), orig.ID)
	if err != nil {
		internal(w, r, err)
		return orig, found, false
	}
	for _, p := range returns {
		if p.ClientID == id || (p.ClientID == "" && p.EndToEndID == id) {
			found = p
		}
	}
	return orig, found, true
}

func (s *Server) getDevolucao(w http.ResponseWriter, r *http.Request, accountID string) {
	_, found, ok := s.devolution(w, r, accountID)
	if !ok {
		return
	}
	if found.ID == "" {
		problem(w, http.StatusNotFound, "NaoEncontrado", "Não encontrado.", "no devolution with that id")
		return
	}
	write(w, http.StatusOK, toDevolucao(found))
}

func (s *Server) putDevolucao(w http.ResponseWriter, r *http.Request, accountID string) {
	var body struct {
		Valor     string `json:"valor"`
		Natureza  string `json:"natureza"`
		Descricao string `json:"descricao"`
	}
	if !decode(w, r, &body, devolucaoKind) {
		return
	}
	if body.Natureza == "" {
		body.Natureza = payment.NatureOriginal
	}
	refuse := func(detail string) {
		problem(w, http.StatusBadRequest, devolucaoKind, "Devolução inválida.", detail)
	}
	amount, err := cents(body.Valor)
	switch {
	case err != nil || amount == 0:
		refuse("valor is an amount like 10.50")
		return
	case body.Natureza != payment.NatureOriginal && body.Natureza != payment.NatureWithdrawal:
		refuse("natureza is ORIGINAL or RETIRADA")
		return
	case utf8.RuneCountInString(body.Descricao) > 140:
		refuse("descricao has up to 140 characters")
		return
	}
	orig, found, ok := s.devolution(w, r, accountID)
	if !ok {
		return
	}
	if found.ID != "" && (found.AmountCents != amount || toDevolucao(found).Natureza != body.Natureza) {
		refuse("there is another devolution with this id")
		return
	}
	id := r.PathValue("id")
	p, err := s.payments.Return(r.Context(), payment.ReturnInput{
		PaymentID: orig.ID, AmountCents: amount, RequestID: requestIDOf(accountID, orig.EndToEndID, id),
		Nature: body.Natureza, ClientID: id, Message: body.Descricao,
	})
	switch {
	case err == nil:
		write(w, http.StatusCreated, toDevolucao(p))
	case errors.Is(err, payment.ErrReturnTooLarge):
		refuse("the devolutions would add up to more than what may be returned")
	case errors.Is(err, payment.ErrNotReturnable), errors.Is(err, payment.ErrRequestConflict), errors.Is(err, payment.ErrInvalid):
		refuse(err.Error())
	case errors.Is(err, ledger.ErrInsufficientFunds):
		refuse("the account has not the funds")
	case errors.Is(err, ledger.ErrAccountNotActive):
		refuse("the account cannot send money")
	default:
		internal(w, r, err)
	}
}
