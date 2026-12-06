package pixapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"pixfake/wallet/internal/cob"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pix"
)

// Charges with a due date (/cobv), as the API Pix names their bodies.

type cobvCalendario struct {
	DataDeVencimento       *string `json:"dataDeVencimento,omitempty"`
	ValidadeAposVencimento *int    `json:"validadeAposVencimento,omitempty"`
}

type cobvValor struct {
	Original   *string       `json:"original,omitempty"`
	Multa      *pix.DueTerm  `json:"multa,omitempty"`
	Juros      *pix.DueTerm  `json:"juros,omitempty"`
	Abatimento *pix.DueTerm  `json:"abatimento,omitempty"`
	Desconto   *pix.Discount `json:"desconto,omitempty"`
}

type cobvBody struct {
	Calendario         *cobvCalendario      `json:"calendario,omitempty"`
	Devedor            *pix.Devedor         `json:"devedor,omitempty"`
	Loc                *locRef              `json:"loc,omitempty"`
	Valor              *cobvValor           `json:"valor,omitempty"`
	Chave              *string              `json:"chave,omitempty"`
	SolicitacaoPagador *string              `json:"solicitacaoPagador,omitempty"`
	InfoAdicionais     *[]pix.InfoAdicional `json:"infoAdicionais,omitempty"`
	Status             *string              `json:"status,omitempty"`
}

type cobvView struct {
	Calendario struct {
		Criacao                time.Time `json:"criacao"`
		DataDeVencimento       string    `json:"dataDeVencimento"`
		ValidadeAposVencimento int       `json:"validadeAposVencimento"`
	} `json:"calendario"`
	TxID      string         `json:"txid"`
	Revisao   int            `json:"revisao"`
	Loc       *locView       `json:"loc,omitempty"`
	Location  string         `json:"location,omitempty"`
	Status    string         `json:"status"`
	Devedor   *pix.Devedor   `json:"devedor,omitempty"`
	Recebedor *pix.Recebedor `json:"recebedor,omitempty"`
	Valor     struct {
		Original   string        `json:"original"`
		Multa      *pix.DueTerm  `json:"multa,omitempty"`
		Juros      *pix.DueTerm  `json:"juros,omitempty"`
		Abatimento *pix.DueTerm  `json:"abatimento,omitempty"`
		Desconto   *pix.Discount `json:"desconto,omitempty"`
	} `json:"valor"`
	Chave              string              `json:"chave"`
	SolicitacaoPagador string              `json:"solicitacaoPagador,omitempty"`
	InfoAdicionais     []pix.InfoAdicional `json:"infoAdicionais,omitempty"`
	PixCopiaECola      string              `json:"pixCopiaECola,omitempty"`
	Pix                []pixView           `json:"pix,omitempty"`
}

const cobvInvalid = "CobVOperacaoInvalida"

func (s *Server) putCobV(w http.ResponseWriter, r *http.Request, accountID string) {
	var b cobvBody
	if !decode(w, r, &b, cobvInvalid) {
		return
	}
	if b.Calendario == nil || b.Calendario.DataDeVencimento == nil || b.Valor == nil || b.Valor.Original == nil ||
		b.Chave == nil || b.Devedor == nil {
		problem(w, http.StatusBadRequest, cobvInvalid, "Cobrança inválida.",
			"calendario.dataDeVencimento, devedor, valor.original and chave are required")
		return
	}
	if b.Status != nil {
		problem(w, http.StatusBadRequest, cobvInvalid, "Cobrança inválida.", "status is not taken on creation")
		return
	}
	in := cob.DueInput{ValidityAfterDue: b.Calendario.ValidadeAposVencimento, Debtor: b.Devedor, Key: *b.Chave}
	var err error
	if in.DueDate, err = pix.ParseDate(*b.Calendario.DataDeVencimento); err != nil {
		problem(w, http.StatusBadRequest, cobvInvalid, "Cobrança inválida.", "calendario.dataDeVencimento: "+err.Error())
		return
	}
	if in.AmountCents, err = cents(*b.Valor.Original); err != nil {
		problem(w, http.StatusBadRequest, cobvInvalid, "Cobrança inválida.", err.Error())
		return
	}
	in.Terms = pix.DueTerms{Multa: b.Valor.Multa, Juros: b.Valor.Juros, Abatimento: b.Valor.Abatimento, Desconto: b.Valor.Desconto}
	if b.SolicitacaoPagador != nil {
		in.PayerRequest = *b.SolicitacaoPagador
	}
	if b.InfoAdicionais != nil {
		in.Info = *b.InfoAdicionais
	}
	if b.Loc != nil {
		in.LocationID = b.Loc.ID
	}
	c, err := s.charges.CreateDue(r.Context(), accountID, r.PathValue("txid"), in)
	if err != nil {
		s.cobvError(w, r, err)
		return
	}
	s.writeCobV(w, r, http.StatusCreated, c)
}

func (s *Server) patchCobV(w http.ResponseWriter, r *http.Request, accountID string) {
	var b cobvBody
	if !decode(w, r, &b, cobvInvalid) {
		return
	}
	var rev cob.DueRevision
	if b.Status != nil {
		if *b.Status != pix.CobRemovedByUser {
			problem(w, http.StatusBadRequest, cobvInvalid, "Cobrança inválida.", "status can only become "+pix.CobRemovedByUser)
			return
		}
		rev.Remove = true
	}
	if b.Calendario != nil {
		if v := b.Calendario.DataDeVencimento; v != nil {
			d, err := pix.ParseDate(*v)
			if err != nil {
				problem(w, http.StatusBadRequest, cobvInvalid, "Cobrança inválida.", "calendario.dataDeVencimento: "+err.Error())
				return
			}
			rev.DueDate = &d
		}
		rev.ValidityAfterDue = b.Calendario.ValidadeAposVencimento
	}
	if v := b.Valor; v != nil {
		if v.Original != nil {
			n, err := cents(*v.Original)
			if err != nil {
				problem(w, http.StatusBadRequest, cobvInvalid, "Cobrança inválida.", err.Error())
				return
			}
			rev.AmountCents = &n
		}
		rev.Multa, rev.Juros, rev.Abatimento, rev.Desconto = v.Multa, v.Juros, v.Abatimento, v.Desconto
	}
	if b.Loc != nil {
		rev.LocationID = &b.Loc.ID
	}
	rev.Debtor, rev.Key, rev.PayerRequest, rev.Info = b.Devedor, b.Chave, b.SolicitacaoPagador, b.InfoAdicionais
	c, err := s.charges.ReviseDue(r.Context(), accountID, r.PathValue("txid"), rev)
	if err != nil {
		s.cobvError(w, r, err)
		return
	}
	s.writeCobV(w, r, http.StatusOK, c)
}

func (s *Server) getCobV(w http.ResponseWriter, r *http.Request, accountID string) {
	var c cob.Charge
	var err error
	if v := r.URL.Query().Get("revisao"); v != "" {
		n, perr := strconv.Atoi(v)
		if perr != nil || n < 0 {
			problem(w, http.StatusBadRequest, "CobVConsultaInvalida", "Consulta inválida.", "revisao is a number from 0")
			return
		}
		c, err = s.charges.GetDueRevision(r.Context(), accountID, r.PathValue("txid"), n)
	} else {
		c, err = s.charges.GetDue(r.Context(), accountID, r.PathValue("txid"))
	}
	if err != nil {
		s.cobvError(w, r, err)
		return
	}
	s.writeCobV(w, r, http.StatusOK, c)
}

func (s *Server) listCobV(w http.ResponseWriter, r *http.Request, accountID string) {
	s.listCharges(w, r, accountID, cob.KindCobV)
}

func (s *Server) writeCobV(w http.ResponseWriter, r *http.Request, status int, c cob.Charge) {
	v, err := s.cobvView(r, c)
	if err != nil {
		internal(w, r, err)
		return
	}
	write(w, status, v)
}

func (s *Server) cobvView(r *http.Request, c cob.Charge) (cobvView, error) {
	var v cobvView
	v.Calendario.Criacao, v.Calendario.DataDeVencimento = c.CreatedAt, pix.FormatDate(c.DueDate)
	v.Calendario.ValidadeAposVencimento = c.ValidityAfterDue
	v.TxID, v.Revisao, v.Status, v.Devedor = c.TxID, c.Revision, c.Status, c.Debtor
	if c.Location.ID != 0 {
		l := s.locView(c.Location)
		l.TxID = ""
		v.Loc, v.Location = &l, l.Location
	}
	rec, err := s.charges.Receiver(r.Context(), c)
	if err != nil {
		return cobvView{}, err
	}
	v.Recebedor = &rec
	v.Valor.Original = cob.Amount(c.AmountCents)
	t := c.Terms
	v.Valor.Multa, v.Valor.Juros, v.Valor.Abatimento, v.Valor.Desconto = t.Multa, t.Juros, t.Abatimento, t.Desconto
	v.Chave, v.SolicitacaoPagador, v.InfoAdicionais = c.Key, c.PayerRequest, c.Info
	for _, p := range c.Paid {
		v.Pix = append(v.Pix, toPix(p))
	}
	code, err := s.charges.BRCode(r.Context(), c)
	if err != nil {
		return cobvView{}, err
	}
	v.PixCopiaECola = code
	return v, nil
}

func (s *Server) cobvError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, cob.ErrNotFound):
		problem(w, http.StatusNotFound, "CobVNaoEncontrada", "Cobrança não encontrada.", err.Error())
	case errors.Is(err, cob.ErrLocationNotFound):
		problem(w, http.StatusBadRequest, cobvInvalid, "Cobrança inválida.", "loc.id not found")
	case errors.Is(err, cob.ErrInvalid), errors.Is(err, ledger.ErrAccountNotActive):
		problem(w, http.StatusBadRequest, cobvInvalid, "Cobrança inválida.", err.Error())
	case errors.Is(err, ledger.ErrAccountNotFound):
		problem(w, http.StatusForbidden, "AcessoNegado", "Acesso Negado", "unknown account")
	default:
		internal(w, r, err)
	}
}

// dueLocation serves the signed payload of a cobv, computed for the payment date the payer asks for (DPP).
func (s *Server) dueLocation(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	token, err := s.charges.DuePayload(r.Context(), r.PathValue("token"), q.Get("DPP"), q.Get("codMun"))
	switch {
	case errors.Is(err, cob.ErrLocationNotFound) || errors.Is(err, cob.ErrNotFound):
		problem(w, http.StatusNotFound, "CobPayloadNaoEncontrado", "Cobrança não encontrada.", "no charge at this location")
	case errors.Is(err, cob.ErrPaymentDate):
		problem(w, http.StatusBadRequest, "CobPayloadOperacaoInvalida", "Requisição inválida.", err.Error())
	case err != nil:
		internal(w, r, err)
	default:
		w.Header().Set("Content-Type", "application/jose")
		_, _ = w.Write([]byte(token))
	}
}
