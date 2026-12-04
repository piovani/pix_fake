// Package pixapi serves a subset of the API Pix 2.10.0 of the Banco Central (HTTP and JSON): immediate charges (/cob),
// their locations (/loc) and the Pix received (/pix), plus the public location payers read a dynamic QR code at.
//
// The real API takes OAuth 2.0 over mTLS; here the account is named by the X-Account-Id header, as a stand-in.
package pixapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"pixfake/wallet/internal/cob"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
)

const AccountHeader = "X-Account-Id"

type Charges interface {
	Create(ctx context.Context, accountID, txID string, in cob.Input) (cob.Charge, error)
	Revise(ctx context.Context, accountID, txID string, r cob.Revision) (cob.Charge, error)
	Get(ctx context.Context, accountID, txID string) (cob.Charge, error)
	NewLocation(ctx context.Context, accountID string) (cob.Location, error)
	GetLocation(ctx context.Context, accountID string, id int64) (cob.Location, error)
	Payload(ctx context.Context, token string) (string, error)
	BRCode(ctx context.Context, c cob.Charge) (string, error)
	URL(l cob.Location) string
}

type Payments interface {
	ReceivedPix(ctx context.Context, q payment.ReceivedQuery) ([]payment.Payment, int, error)
	ReceivedByEndToEnd(ctx context.Context, accountID, endToEndID string) (payment.Payment, error)
}

type Accounts interface {
	Account(ctx context.Context, accountID string) (ledger.Account, error)
}

type Server struct {
	charges  Charges
	payments Payments
	accounts Accounts
	jwks     []byte
}

func New(charges Charges, payments Payments, jwks []byte) *Server {
	return &Server{charges: charges, payments: payments, jwks: jwks}
}

// WithAccounts makes every authenticated route deny an account a does not know (or an id that is not a UUID).
func (s *Server) WithAccounts(a Accounts) *Server {
	s.accounts = a
	return s
}

// Handler serves the API at /api/v2 and the locations at /qr/v2.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v2/cob/{txid}", s.auth(s.putCob))
	mux.HandleFunc("POST /api/v2/cob", s.auth(s.postCob))
	mux.HandleFunc("PATCH /api/v2/cob/{txid}", s.auth(s.patchCob))
	mux.HandleFunc("GET /api/v2/cob/{txid}", s.auth(s.getCob))
	mux.HandleFunc("POST /api/v2/loc", s.auth(s.postLoc))
	mux.HandleFunc("GET /api/v2/loc/{id}", s.auth(s.getLoc))
	mux.HandleFunc("GET /api/v2/pix", s.auth(s.listPix))
	mux.HandleFunc("GET /api/v2/pix/{e2eid}", s.auth(s.getPix))
	mux.HandleFunc("GET /qr/v2/cob/{token}", s.location)
	mux.HandleFunc("GET /qr/v2/jwks", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(s.jwks)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		problem(w, http.StatusNotFound, "NaoEncontrado", "Não encontrado", r.Method+" "+r.URL.Path)
	})
	return mux
}

type handler func(w http.ResponseWriter, r *http.Request, accountID string)

func (s *Server) auth(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get(AccountHeader))
		if id == "" {
			problem(w, http.StatusForbidden, "AcessoNegado", "Acesso Negado", "header "+AccountHeader+" required")
			return
		}
		if s.accounts != nil {
			_, err := s.accounts.Account(r.Context(), id)
			if errors.Is(err, ledger.ErrAccountNotFound) {
				problem(w, http.StatusForbidden, "AcessoNegado", "Acesso Negado", "unknown account")
				return
			}
			if err != nil {
				internal(w, r, err)
				return
			}
		}
		h(w, r, id)
	}
}

// Request bodies and responses, as the API Pix names them.

type calendario struct {
	Criacao   *time.Time `json:"criacao,omitempty"`
	Expiracao *int       `json:"expiracao,omitempty"`
}

type valor struct {
	Original            *string `json:"original,omitempty"`
	ModalidadeAlteracao *int    `json:"modalidadeAlteracao,omitempty"`
}

type cobBody struct {
	Calendario         *calendario          `json:"calendario,omitempty"`
	Devedor            *pix.Devedor         `json:"devedor,omitempty"`
	Loc                *locRef              `json:"loc,omitempty"`
	Valor              *valor               `json:"valor,omitempty"`
	Chave              *string              `json:"chave,omitempty"`
	SolicitacaoPagador *string              `json:"solicitacaoPagador,omitempty"`
	InfoAdicionais     *[]pix.InfoAdicional `json:"infoAdicionais,omitempty"`
	Status             *string              `json:"status,omitempty"`
}

type locView struct {
	ID       int64     `json:"id"`
	Location string    `json:"location"`
	TipoCob  string    `json:"tipoCob"`
	Criacao  time.Time `json:"criacao"`
	TxID     string    `json:"txid,omitempty"`
}

type pixView struct {
	EndToEndID  string `json:"endToEndId"`
	TxID        string `json:"txid,omitempty"`
	Valor       string `json:"valor"`
	Horario     string `json:"horario"`
	InfoPagador string `json:"infoPagador,omitempty"`
	Pagador     *struct {
		Nome string `json:"nome,omitempty"`
		CPF  string `json:"cpf,omitempty"`
		CNPJ string `json:"cnpj,omitempty"`
	} `json:"pagador,omitempty"`
}

type cobView struct {
	Calendario struct {
		Criacao   time.Time `json:"criacao"`
		Expiracao int       `json:"expiracao"`
	} `json:"calendario"`
	TxID     string       `json:"txid"`
	Revisao  int          `json:"revisao"`
	Loc      locView      `json:"loc"`
	Location string       `json:"location"`
	Status   string       `json:"status"`
	Devedor  *pix.Devedor `json:"devedor,omitempty"`
	Valor    struct {
		Original            string `json:"original"`
		ModalidadeAlteracao int    `json:"modalidadeAlteracao"`
	} `json:"valor"`
	Chave              string              `json:"chave"`
	SolicitacaoPagador string              `json:"solicitacaoPagador,omitempty"`
	InfoAdicionais     []pix.InfoAdicional `json:"infoAdicionais,omitempty"`
	PixCopiaECola      string              `json:"pixCopiaECola"`
	Pix                []pixView           `json:"pix,omitempty"`
}

func (s *Server) putCob(w http.ResponseWriter, r *http.Request, accountID string) {
	s.createCob(w, r, accountID, r.PathValue("txid"))
}

func (s *Server) postCob(w http.ResponseWriter, r *http.Request, accountID string) {
	s.createCob(w, r, accountID, "")
}

func (s *Server) createCob(w http.ResponseWriter, r *http.Request, accountID, txID string) {
	var b cobBody
	if !decode(w, r, &b, "CobOperacaoInvalida") {
		return
	}
	in := cob.Input{}
	if b.Calendario != nil && b.Calendario.Expiracao != nil {
		in.Expiration = *b.Calendario.Expiracao
		if in.Expiration <= 0 {
			problem(w, http.StatusBadRequest, "CobOperacaoInvalida", "Cobrança inválida.", "calendario.expiracao must be above zero")
			return
		}
	}
	if b.Valor == nil || b.Valor.Original == nil || b.Chave == nil {
		problem(w, http.StatusBadRequest, "CobOperacaoInvalida", "Cobrança inválida.", "valor.original and chave are required")
		return
	}
	var err error
	if in.AmountCents, err = cents(*b.Valor.Original); err != nil {
		problem(w, http.StatusBadRequest, "CobOperacaoInvalida", "Cobrança inválida.", err.Error())
		return
	}
	in.Editable = b.Valor.ModalidadeAlteracao != nil && *b.Valor.ModalidadeAlteracao == 1
	in.Key, in.Debtor = *b.Chave, b.Devedor
	if b.SolicitacaoPagador != nil {
		in.PayerRequest = *b.SolicitacaoPagador
	}
	if b.InfoAdicionais != nil {
		in.Info = *b.InfoAdicionais
	}
	if b.Loc != nil {
		in.LocationID = b.Loc.ID
	}
	c, err := s.charges.Create(r.Context(), accountID, txID, in)
	if err != nil {
		s.cobError(w, r, err)
		return
	}
	s.writeCob(w, r, http.StatusCreated, c)
}

func (s *Server) patchCob(w http.ResponseWriter, r *http.Request, accountID string) {
	var b cobBody
	if !decode(w, r, &b, "CobOperacaoInvalida") {
		return
	}
	var rev cob.Revision
	if b.Status != nil {
		if *b.Status != pix.CobRemovedByUser {
			problem(w, http.StatusBadRequest, "CobOperacaoInvalida", "Cobrança inválida.", "status can only become "+pix.CobRemovedByUser)
			return
		}
		rev.Remove = true
	}
	if b.Calendario != nil {
		rev.Expiration = b.Calendario.Expiracao
	}
	if b.Valor != nil {
		if b.Valor.Original != nil {
			v, err := cents(*b.Valor.Original)
			if err != nil {
				problem(w, http.StatusBadRequest, "CobOperacaoInvalida", "Cobrança inválida.", err.Error())
				return
			}
			rev.AmountCents = &v
		}
		if b.Valor.ModalidadeAlteracao != nil {
			e := *b.Valor.ModalidadeAlteracao == 1
			rev.Editable = &e
		}
	}
	if b.Loc != nil {
		problem(w, http.StatusBadRequest, "CobOperacaoInvalida", "Cobrança inválida.", "the location of a charge does not change here")
		return
	}
	rev.Key, rev.PayerRequest, rev.Info = b.Chave, b.SolicitacaoPagador, b.InfoAdicionais
	if b.Devedor != nil {
		rev.Debtor = &b.Devedor
	}
	c, err := s.charges.Revise(r.Context(), accountID, r.PathValue("txid"), rev)
	if err != nil {
		s.cobError(w, r, err)
		return
	}
	s.writeCob(w, r, http.StatusOK, c)
}

func (s *Server) getCob(w http.ResponseWriter, r *http.Request, accountID string) {
	c, err := s.charges.Get(r.Context(), accountID, r.PathValue("txid"))
	if err != nil {
		s.cobError(w, r, err)
		return
	}
	s.writeCob(w, r, http.StatusOK, c)
}

func (s *Server) writeCob(w http.ResponseWriter, r *http.Request, status int, c cob.Charge) {
	var v cobView
	v.Calendario.Criacao, v.Calendario.Expiracao = c.CreatedAt, c.Expiration
	v.TxID, v.Revisao, v.Status, v.Devedor = c.TxID, c.Revision, c.Status, c.Debtor
	v.Loc = s.locView(c.Location)
	v.Loc.TxID = ""
	v.Location = v.Loc.Location
	v.Valor.Original = cob.Amount(c.AmountCents)
	if c.Editable {
		v.Valor.ModalidadeAlteracao = 1
	}
	v.Chave, v.SolicitacaoPagador, v.InfoAdicionais = c.Key, c.PayerRequest, c.Info
	for _, p := range c.Paid {
		v.Pix = append(v.Pix, toPix(p))
	}
	code, err := s.charges.BRCode(r.Context(), c)
	if err != nil {
		internal(w, r, err)
		return
	}
	v.PixCopiaECola = code
	write(w, status, v)
}

func (s *Server) cobError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, cob.ErrNotFound):
		problem(w, http.StatusNotFound, "CobNaoEncontrado", "Cobrança não encontrada.", err.Error())
	case errors.Is(err, cob.ErrLocationNotFound):
		problem(w, http.StatusBadRequest, "CobOperacaoInvalida", "Cobrança inválida.", "loc.id not found")
	case errors.Is(err, cob.ErrInvalid), errors.Is(err, ledger.ErrAccountNotActive):
		problem(w, http.StatusBadRequest, "CobOperacaoInvalida", "Cobrança inválida.", err.Error())
	case errors.Is(err, ledger.ErrAccountNotFound):
		problem(w, http.StatusForbidden, "AcessoNegado", "Acesso Negado", "unknown account")
	default:
		internal(w, r, err)
	}
}

func (s *Server) postLoc(w http.ResponseWriter, r *http.Request, accountID string) {
	var b struct {
		TipoCob string `json:"tipoCob"`
	}
	if !decode(w, r, &b, "PayloadLocationOperacaoInvalida") {
		return
	}
	if b.TipoCob != "cob" {
		problem(w, http.StatusBadRequest, "PayloadLocationOperacaoInvalida", "Location inválida.", "only tipoCob cob is served")
		return
	}
	l, err := s.charges.NewLocation(r.Context(), accountID)
	if err != nil {
		s.locError(w, r, err)
		return
	}
	write(w, http.StatusCreated, s.locView(l))
}

func (s *Server) getLoc(w http.ResponseWriter, r *http.Request, accountID string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		problem(w, http.StatusNotFound, "PayloadLocationNaoEncontrado", "Location não encontrada.", "id is a number")
		return
	}
	l, err := s.charges.GetLocation(r.Context(), accountID, id)
	if err != nil {
		s.locError(w, r, err)
		return
	}
	write(w, http.StatusOK, s.locView(l))
}

func (s *Server) locError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, cob.ErrLocationNotFound):
		problem(w, http.StatusNotFound, "PayloadLocationNaoEncontrado", "Location não encontrada.", err.Error())
	case errors.Is(err, cob.ErrInvalid), errors.Is(err, ledger.ErrAccountNotActive):
		problem(w, http.StatusBadRequest, "PayloadLocationOperacaoInvalida", "Location inválida.", err.Error())
	case errors.Is(err, ledger.ErrAccountNotFound):
		problem(w, http.StatusForbidden, "AcessoNegado", "Acesso Negado", "unknown account")
	default:
		internal(w, r, err)
	}
}

func (s *Server) locView(l cob.Location) locView {
	return locView{ID: l.ID, Location: s.charges.URL(l), TipoCob: "cob", Criacao: l.CreatedAt, TxID: l.TxID}
}

// maxPage keeps paginaAtual * itensPorPagina far from overflowing the offset.
const maxPage = 1_000_000

func (s *Server) listPix(w http.ResponseWriter, r *http.Request, accountID string) {
	q := r.URL.Query()
	from, err1 := time.Parse(time.RFC3339, q.Get("inicio"))
	to, err2 := time.Parse(time.RFC3339, q.Get("fim"))
	if err1 != nil || err2 != nil || !from.Before(to) {
		problem(w, http.StatusBadRequest, "PixConsultaInvalida", "Consulta inválida.", "inicio and fim are RFC 3339, inicio before fim")
		return
	}
	page, size := 0, 100
	for name, dst := range map[string]*int{"paginacao.paginaAtual": &page, "paginacao.itensPorPagina": &size} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				problem(w, http.StatusBadRequest, "PixConsultaInvalida", "Consulta inválida.", name+" is a number from 0")
				return
			}
			*dst = n
		}
	}
	if page > maxPage {
		problem(w, http.StatusBadRequest, "PixConsultaInvalida", "Consulta inválida.", fmt.Sprintf("paginacao.paginaAtual up to %d", maxPage))
		return
	}
	if size < 1 || size > 1000 {
		problem(w, http.StatusBadRequest, "PixConsultaInvalida", "Consulta inválida.", "paginacao.itensPorPagina from 1 to 1000")
		return
	}
	list, total, err := s.payments.ReceivedPix(r.Context(), payment.ReceivedQuery{
		AccountID: accountID, From: from, To: to, TxID: q.Get("txid"), Limit: size, Offset: page * size,
	})
	if errors.Is(err, payment.ErrInvalid) {
		problem(w, http.StatusBadRequest, "PixConsultaInvalida", "Consulta inválida.", err.Error())
		return
	}
	if err != nil {
		internal(w, r, err)
		return
	}
	out := struct {
		Parametros struct {
			Inicio    time.Time `json:"inicio"`
			Fim       time.Time `json:"fim"`
			TxID      string    `json:"txid,omitempty"`
			Paginacao struct {
				PaginaAtual            int `json:"paginaAtual"`
				ItensPorPagina         int `json:"itensPorPagina"`
				QuantidadeDePaginas    int `json:"quantidadeDePaginas"`
				QuantidadeTotalDeItens int `json:"quantidadeTotalDeItens"`
			} `json:"paginacao"`
		} `json:"parametros"`
		Pix []pixView `json:"pix"`
	}{Pix: []pixView{}}
	out.Parametros.Inicio, out.Parametros.Fim, out.Parametros.TxID = from, to, q.Get("txid")
	pg := &out.Parametros.Paginacao
	pg.PaginaAtual, pg.ItensPorPagina, pg.QuantidadeTotalDeItens = page, size, total
	pg.QuantidadeDePaginas = int(math.Ceil(float64(total) / float64(size)))
	for _, p := range list {
		out.Pix = append(out.Pix, toPix(p))
	}
	write(w, http.StatusOK, out)
}

func (s *Server) getPix(w http.ResponseWriter, r *http.Request, accountID string) {
	p, err := s.payments.ReceivedByEndToEnd(r.Context(), accountID, r.PathValue("e2eid"))
	switch {
	case errors.Is(err, payment.ErrPaymentNotFound):
		problem(w, http.StatusNotFound, "PixNaoEncontrado", "Pix não encontrado.", "no Pix received with that endToEndId")
	case err != nil:
		internal(w, r, err)
	default:
		write(w, http.StatusOK, toPix(p))
	}
}

func toPix(p payment.Payment) pixView {
	v := pixView{
		EndToEndID: p.EndToEndID, TxID: p.TxID, Valor: cob.Amount(p.AmountCents),
		Horario: p.FinishedAt.UTC().Format(time.RFC3339Nano), InfoPagador: p.Message,
	}
	if c := p.Counterparty; c.Name != "" || c.TaxID != "" {
		v.Pagador = &struct {
			Nome string `json:"nome,omitempty"`
			CPF  string `json:"cpf,omitempty"`
			CNPJ string `json:"cnpj,omitempty"`
		}{Nome: c.Name}
		if len(c.TaxID) == 11 {
			v.Pagador.CPF = c.TaxID
		} else {
			v.Pagador.CNPJ = c.TaxID
		}
	}
	return v
}

// location serves the signed payload of a charge to whoever reads its QR code: no account, no auth.
func (s *Server) location(w http.ResponseWriter, r *http.Request) {
	token, err := s.charges.Payload(r.Context(), r.PathValue("token"))
	switch {
	case errors.Is(err, cob.ErrLocationNotFound) || errors.Is(err, cob.ErrNotFound):
		problem(w, http.StatusNotFound, "CobPayloadNaoEncontrado", "Cobrança não encontrada.", "no charge at this location")
	case err != nil:
		internal(w, r, err)
	default:
		w.Header().Set("Content-Type", "application/jose")
		_, _ = w.Write([]byte(token))
	}
}

func cents(v string) (int64, error) {
	whole, frac, ok := strings.Cut(v, ".")
	if !ok || len(frac) != 2 || whole == "" || len(whole) > 10 {
		return 0, fmt.Errorf("valor.original %q is not like 10.50", v)
	}
	n, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil || n < 0 || strings.ContainsAny(whole+frac, "+-") {
		return 0, fmt.Errorf("valor.original %q is not like 10.50", v)
	}
	return n, nil
}

func decode(w http.ResponseWriter, r *http.Request, v any, kind string) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		problem(w, http.StatusBadRequest, kind, "Requisição inválida.", "body: "+err.Error())
		return false
	}
	return true
}

func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// problem writes an error as the API Pix does (RFC 7807).
func problem(w http.ResponseWriter, status int, name, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type": "https://pix.bcb.gov.br/api/v2/error/" + name, "title": title, "status": status, "detail": detail,
	})
}

func internal(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "pix api", "path", r.URL.Path, "err", err)
	problem(w, http.StatusInternalServerError, "ErroInternoDoServidor", "Erro Interno do Servidor", "try again later")
}

type locRef struct {
	ID int64 `json:"id"`
}
