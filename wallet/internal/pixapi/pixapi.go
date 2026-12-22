// Package pixapi serves a subset of the API Pix 2.10.0 of the Banco Central (HTTP and JSON): immediate charges (/cob),
// charges with a due date (/cobv), their locations (/loc) and the Pix received (/pix), plus the public location payers read a dynamic QR code at.
//
// The real API takes OAuth 2.0 over mTLS. Here the account is named by the X-Account-Id header, and who may use it comes from
// the client certificate (WithIdentity); without one (header mode) the header alone is the stand-in.
package pixapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"pixfake/wallet/internal/cob"
	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/identity"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/oauth"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
)

const AccountHeader = "X-Account-Id"

type Charges interface {
	Create(ctx context.Context, accountID, txID string, in cob.Input) (cob.Charge, error)
	Revise(ctx context.Context, accountID, txID string, r cob.Revision) (cob.Charge, error)
	Get(ctx context.Context, accountID, txID string) (cob.Charge, error)
	GetRevision(ctx context.Context, accountID, txID string, revision int) (cob.Charge, error)
	List(ctx context.Context, q cob.ListQuery) ([]cob.Charge, int, error)
	NewLocation(ctx context.Context, accountID string) (cob.Location, error)
	GetLocation(ctx context.Context, accountID string, id int64) (cob.Location, error)
	Locations(ctx context.Context, q cob.LocationQuery) ([]cob.Location, int, error)
	Unbind(ctx context.Context, accountID string, id int64) (cob.Location, error)
	Payload(ctx context.Context, token string) (string, error)
	CreateDue(ctx context.Context, accountID, txID string, in cob.DueInput) (cob.Charge, error)
	ReviseDue(ctx context.Context, accountID, txID string, r cob.DueRevision) (cob.Charge, error)
	GetDue(ctx context.Context, accountID, txID string) (cob.Charge, error)
	GetDueRevision(ctx context.Context, accountID, txID string, revision int) (cob.Charge, error)
	NewDueLocation(ctx context.Context, accountID string) (cob.Location, error)
	DuePayload(ctx context.Context, token, dpp, codMun string) (string, error)
	Receiver(ctx context.Context, c cob.Charge) (pix.Recebedor, error)
	BRCode(ctx context.Context, c cob.Charge) (string, error)
	URL(l cob.Location) string
}

type Payments interface {
	ReceivedPix(ctx context.Context, q payment.ReceivedQuery) ([]payment.Payment, int, error)
	ReceivedByEndToEnd(ctx context.Context, accountID, endToEndID string) (payment.Payment, error)
	ReturnsOf(ctx context.Context, originalIDs ...string) ([]payment.Payment, error)
	Return(ctx context.Context, in payment.ReturnInput) (payment.Payment, error)
}

type Accounts interface {
	Account(ctx context.Context, accountID string) (ledger.Account, error)
}

// Authorizer says whether a customer may do an action on an account: the customer module.
type Authorizer interface {
	Authorize(ctx context.Context, actor, accountID string, action customer.Action, amountCents int64) error
}

type Server struct {
	verifier    *identity.Verifier
	authorizer  Authorizer
	issuer      *oauth.Issuer
	routes      []Route
	charges     Charges
	payments    Payments
	accounts    Accounts
	recurrences Recurrences
	webhooks    Webhooks
	locrec      Locations
	jwks        []byte
}

func New(charges Charges, payments Payments, jwks []byte) *Server {
	return &Server{charges: charges, payments: payments, jwks: jwks}
}

// WithAccounts makes every authenticated route deny an account a does not know (or an id that is not a UUID).
func (s *Server) WithAccounts(a Accounts) *Server {
	s.accounts = a
	return s
}

// WithIdentity makes the server take who is calling from the client certificate of the TLS connection v accepted, and not
// from a header: a customer certificate reaches only the accounts a allows that customer, an operator certificate any
// existing account. X-Account-Id still names the account. The server must be served with v.TLSConfig().
func (s *Server) WithIdentity(v *identity.Verifier, a Authorizer) *Server {
	s.verifier, s.authorizer = v, a
	return s
}

// WithOAuth makes every route of /api/v2 require a bearer token of i, issued at POST /oauth/token to the holder of a client
// certificate and bound to it, with the scope the OpenAPI names for the route. It only means something with WithIdentity: the
// token endpoint knows the client by its certificate.
func (s *Server) WithOAuth(i *oauth.Issuer) *Server {
	s.issuer = i
	return s
}

// Route is a route of /api/v2 and the OAuth scope it needs (the one of its security in the OpenAPI).
type Route struct{ Pattern, Scope string }

// handle registers h on pattern, behind the authentication and the scope.
func (s *Server) handle(mux *http.ServeMux, pattern, scope string, h handler) {
	s.routes = append(s.routes, Route{pattern, scope})
	mux.HandleFunc(pattern, s.auth(scope, h))
}

// Handler serves the API at /api/v2 and the locations at /qr/v2.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.routes = nil
	if s.issuer != nil && s.verifier != nil {
		mux.Handle("POST /oauth/token", s.issuer.TokenEndpoint(s.verifier))
	}
	s.handle(mux, "PUT /api/v2/cob/{txid}", "cob.write", s.putCob)
	s.handle(mux, "POST /api/v2/cob", "cob.write", s.postCob)
	s.handle(mux, "PATCH /api/v2/cob/{txid}", "cob.write", s.patchCob)
	s.handle(mux, "GET /api/v2/cob/{txid}", "cob.read", s.getCob)
	s.handle(mux, "GET /api/v2/cob", "cob.read", s.listCob)
	s.handle(mux, "PUT /api/v2/cobv/{txid}", "cobv.write", s.putCobV)
	s.handle(mux, "PATCH /api/v2/cobv/{txid}", "cobv.write", s.patchCobV)
	s.handle(mux, "GET /api/v2/cobv/{txid}", "cobv.read", s.getCobV)
	s.handle(mux, "GET /api/v2/cobv", "cobv.read", s.listCobV)
	s.handle(mux, "POST /api/v2/loc", "payloadlocation.write", s.postLoc)
	s.handle(mux, "GET /api/v2/loc/{id}", "payloadlocation.read", s.getLoc)
	s.handle(mux, "GET /api/v2/loc", "payloadlocation.read", s.listLoc)
	s.handle(mux, "DELETE /api/v2/loc/{id}/txid", "payloadlocation.write", s.unbindLoc)
	s.handle(mux, "GET /api/v2/pix", "pix.read", s.listPix)
	s.handle(mux, "GET /api/v2/pix/{e2eid}", "pix.read", s.getPix)
	s.handle(mux, "GET /api/v2/pix/{e2eid}/devolucao/{id}", "pix.read", s.getDevolucao)
	s.handle(mux, "PUT /api/v2/pix/{e2eid}/devolucao/{id}", "pix.write", s.putDevolucao)
	if s.locrec != nil {
		s.handle(mux, "POST /api/v2/locrec", "payloadlocationrec.write", s.postLocRec)
		s.handle(mux, "GET /api/v2/locrec", "payloadlocationrec.read", s.listLocRec)
		s.handle(mux, "GET /api/v2/locrec/{id}", "payloadlocationrec.read", s.getLocRec)
		s.handle(mux, "DELETE /api/v2/locrec/{id}/idRec", "payloadlocationrec.write", s.unlinkLocRec)
		mux.HandleFunc("GET /qr/v2/rec/{token}", s.recLocation)
	}
	if s.webhooks != nil {
		s.handle(mux, "PUT /api/v2/webhook/{chave}", "webhook.write", s.putWebhook)
		s.handle(mux, "GET /api/v2/webhook/{chave}", "webhook.read", s.getWebhook)
		s.handle(mux, "DELETE /api/v2/webhook/{chave}", "webhook.write", s.deleteWebhook)
		s.handle(mux, "GET /api/v2/webhook", "webhook.read", s.listWebhooks)
	}
	s.recurrenceRoutes(mux)
	mux.HandleFunc("GET /qr/v2/cob/{token}", s.location)
	mux.HandleFunc("GET /qr/v2/cobv/{token}", s.dueLocation)
	mux.HandleFunc("GET /qr/v2/jwks", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(s.jwks)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		problem(w, http.StatusNotFound, "NaoEncontrado", "Não encontrado", r.Method+" "+r.URL.Path)
	})
	return securityHeaders(refuseNul(mux))
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		if r.URL.Path != "/qr/v2/jwks" {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func refuseNul(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.ContainsRune(r.URL.Path, 0) || strings.ContainsRune(r.URL.RawQuery, 0) || strings.Contains(r.URL.RawQuery, "%00") ||
			strings.Contains(r.URL.RawPath, "%00") {
			problem(w, http.StatusBadRequest, "RequisicaoInvalida", "Requisição inválida.", "a NUL byte is not allowed in a path or a query")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type handler func(w http.ResponseWriter, r *http.Request, accountID string)

func (s *Server) auth(scope string, h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get(AccountHeader))
		if s.verifier != nil {
			if s.issuer != nil && !s.bearer(w, r, scope) {
				return
			}
			if s.certified(w, r, id) {
				h(w, r, id)
			}
			return
		}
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

// bearer reports whether the request carries a token of the issuer, issued to the certificate of this connection, with scope.
// A missing, unknown, expired or foreign token is 401 and tells which of them no more than that; a token without the scope is 403.
func (s *Server) bearer(w http.ResponseWriter, r *http.Request, scope string) bool {
	invalid := func() bool {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		problem(w, http.StatusUnauthorized, "NaoAutorizado", "Não autorizado", "a valid access token is required")
		return false
	}
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return invalid()
	}
	g, err := s.issuer.Verify(strings.TrimSpace(token), oauth.Thumbprint(r.TLS.PeerCertificates[0]))
	if err != nil {
		return invalid()
	}
	if !g.Has(scope) {
		w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="`+scope+`"`)
		problem(w, http.StatusForbidden, "AcessoNegado", "Acesso Negado", "the access token lacks the scope "+scope)
		return false
	}
	return true
}

// certified reports whether the certificate of the connection may act on account id, and answers 403 when it may not. Every
// refusal reads the same, so it tells nothing about whether the account exists.
func (s *Server) certified(w http.ResponseWriter, r *http.Request, id string) bool {
	refuse := func() bool {
		problem(w, http.StatusForbidden, "AcessoNegado", "Acesso Negado", "access denied")
		return false
	}
	if r.TLS == nil || id == "" {
		return refuse()
	}
	p, err := s.verifier.Principal(*r.TLS)
	if err != nil {
		return refuse()
	}
	switch p.Kind {
	case identity.Operator:
		slog.InfoContext(r.Context(), "operator call", "method", r.Method, "path", r.URL.Path, "operator", p.ID, "account", id)
		if s.accounts == nil {
			return true
		}
		if _, err := s.accounts.Account(r.Context(), id); errors.Is(err, ledger.ErrAccountNotFound) {
			return refuse()
		} else if err != nil {
			internal(w, r, err)
			return false
		}
		return true
	case identity.Customer:
		action := customer.Manage
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			action = customer.Read
		}
		switch err := s.authorizer.Authorize(r.Context(), p.ID, id, action, 0); {
		case errors.Is(err, customer.ErrDenied):
			return refuse()
		case err != nil:
			internal(w, r, err)
			return false
		}
		return true
	}
	return refuse()
}

// Request bodies and responses, as the API Pix names them.

type calendario struct {
	Criacao   *time.Time `json:"criacao,omitempty"`
	Expiracao *int       `json:"expiracao,omitempty"`
}

type valor struct {
	Original            *string       `json:"original,omitempty"`
	ModalidadeAlteracao *int          `json:"modalidadeAlteracao,omitempty"`
	Retirada            *pix.Retirada `json:"retirada,omitempty"`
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
	Chave       string `json:"chave,omitempty"`
	Horario     string `json:"horario"`
	InfoPagador string `json:"infoPagador,omitempty"`
	Pagador     *struct {
		Nome string `json:"nome,omitempty"`
		CPF  string `json:"cpf,omitempty"`
		CNPJ string `json:"cnpj,omitempty"`
	} `json:"pagador,omitempty"`
	ComponentesValor *componentesValor `json:"componentesValor,omitempty"`
	Devolucoes       []devolucaoView   `json:"devolucoes,omitempty"`
}

// componentesValor splits the amount of a Pix Saque or Troco received (Pix.componentesValor of the API Pix).
type componentesValor struct {
	Original *struct {
		Valor string `json:"valor"`
	} `json:"original,omitempty"`
	Saque *componenteRetirada `json:"saque,omitempty"`
	Troco *componenteRetirada `json:"troco,omitempty"`
}

type componenteRetirada struct {
	Valor                     string `json:"valor"`
	ModalidadeAgente          string `json:"modalidadeAgente"`
	PrestadorDeServicoDeSaque string `json:"prestadorDeServicoDeSaque"`
}

type cobView struct {
	Calendario struct {
		Criacao   time.Time `json:"criacao"`
		Expiracao int       `json:"expiracao"`
	} `json:"calendario"`
	TxID     string       `json:"txid"`
	Revisao  int          `json:"revisao"`
	Loc      *locView     `json:"loc,omitempty"`
	Location string       `json:"location,omitempty"`
	Status   string       `json:"status"`
	Devedor  *pix.Devedor `json:"devedor,omitempty"`
	Valor    struct {
		Original            string        `json:"original"`
		ModalidadeAlteracao int           `json:"modalidadeAlteracao"`
		Retirada            *pix.Retirada `json:"retirada,omitempty"`
	} `json:"valor"`
	Chave              string              `json:"chave"`
	SolicitacaoPagador string              `json:"solicitacaoPagador,omitempty"`
	InfoAdicionais     []pix.InfoAdicional `json:"infoAdicionais,omitempty"`
	PixCopiaECola      string              `json:"pixCopiaECola,omitempty"`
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
	in.Withdrawal = b.Valor.Retirada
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
		if b.Valor.Retirada != nil {
			rev.Withdrawal = &b.Valor.Retirada
		}
	}
	if b.Loc != nil {
		rev.LocationID = &b.Loc.ID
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
	var c cob.Charge
	var err error
	if v := r.URL.Query().Get("revisao"); v != "" {
		n, perr := strconv.Atoi(v)
		if perr != nil || n < 0 {
			problem(w, http.StatusBadRequest, "CobConsultaInvalida", "Consulta inválida.", "revisao is a number from 0")
			return
		}
		c, err = s.charges.GetRevision(r.Context(), accountID, r.PathValue("txid"), n)
	} else {
		c, err = s.charges.Get(r.Context(), accountID, r.PathValue("txid"))
	}
	if err != nil {
		s.cobError(w, r, err)
		return
	}
	s.writeCob(w, r, http.StatusOK, c)
}

func (s *Server) listCob(w http.ResponseWriter, r *http.Request, accountID string) {
	s.listCharges(w, r, accountID, cob.KindCob)
}

func (s *Server) listCharges(w http.ResponseWriter, r *http.Request, accountID, chargeKind string) {
	kind := "CobConsultaInvalida"
	if chargeKind == cob.KindCobV {
		kind = "CobVConsultaInvalida"
	}
	q := r.URL.Query()
	p, ok := parseRange(w, q, kind)
	if !ok {
		return
	}
	cpf, cnpj := q.Get("cpf"), q.Get("cnpj")
	if cpf != "" && cnpj != "" {
		problem(w, http.StatusBadRequest, kind, "Consulta inválida.", "cpf or cnpj, not both")
		return
	}
	locPresent, ok := parseBool(w, q, "locationPresente", kind)
	if !ok {
		return
	}
	list, total, err := s.charges.List(r.Context(), cob.ListQuery{
		Kind: chargeKind, AccountID: accountID, From: p.Inicio, To: p.Fim, CPF: cpf, CNPJ: cnpj, LocationPresent: locPresent,
		Status: q.Get("status"), Limit: p.Paginacao.ItensPorPagina, Offset: p.offset(),
	})
	if errors.Is(err, cob.ErrInvalid) {
		problem(w, http.StatusBadRequest, kind, "Consulta inválida.", err.Error())
		return
	}
	if err != nil {
		internal(w, r, err)
		return
	}
	p.paginate(total)
	out := struct {
		Parametros struct {
			listParams
			CPF              string `json:"cpf,omitempty"`
			CNPJ             string `json:"cnpj,omitempty"`
			LocationPresente *bool  `json:"locationPresente,omitempty"`
			Status           string `json:"status,omitempty"`
		} `json:"parametros"`
		Cobs []any `json:"cobs"`
	}{Cobs: []any{}}
	out.Parametros.listParams = p
	out.Parametros.CPF, out.Parametros.CNPJ, out.Parametros.LocationPresente = cpf, cnpj, locPresent
	out.Parametros.Status = q.Get("status")
	for _, c := range list {
		var v any
		var err error
		if chargeKind == cob.KindCobV {
			v, err = s.cobvView(r, c)
		} else {
			v, err = s.cobView(r, c)
		}
		if err != nil {
			internal(w, r, err)
			return
		}
		out.Cobs = append(out.Cobs, v)
	}
	write(w, http.StatusOK, out)
}

func (s *Server) writeCob(w http.ResponseWriter, r *http.Request, status int, c cob.Charge) {
	v, err := s.cobView(r, c)
	if err != nil {
		internal(w, r, err)
		return
	}
	write(w, status, v)
}

func (s *Server) cobView(r *http.Request, c cob.Charge) (cobView, error) {
	var v cobView
	v.Calendario.Criacao, v.Calendario.Expiracao = c.CreatedAt, c.Expiration
	v.TxID, v.Revisao, v.Status, v.Devedor = c.TxID, c.Revision, c.Status, c.Debtor
	if c.Location.ID != 0 {
		l := s.locView(c.Location)
		v.Loc, v.Location = &l, l.Location
	}
	v.Valor.Original = cob.Amount(c.AmountCents)
	if c.Editable {
		v.Valor.ModalidadeAlteracao = 1
	}
	v.Valor.Retirada = c.Withdrawal
	v.Chave, v.SolicitacaoPagador, v.InfoAdicionais = c.Key, c.PayerRequest, c.Info
	for _, p := range c.Paid {
		v.Pix = append(v.Pix, toPix(p))
	}
	code, err := s.charges.BRCode(r.Context(), c)
	if err != nil {
		return cobView{}, err
	}
	v.PixCopiaECola = code
	return v, nil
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
	var l cob.Location
	var err error
	switch b.TipoCob {
	case cob.KindCob:
		l, err = s.charges.NewLocation(r.Context(), accountID)
	case cob.KindCobV:
		l, err = s.charges.NewDueLocation(r.Context(), accountID)
	default:
		problem(w, http.StatusBadRequest, "PayloadLocationOperacaoInvalida", "Location inválida.", "tipoCob is cob or cobv")
		return
	}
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

func (s *Server) listLoc(w http.ResponseWriter, r *http.Request, accountID string) {
	const kind = "PayloadLocationConsultaInvalida"
	q := r.URL.Query()
	p, ok := parseRange(w, q, kind)
	if !ok {
		return
	}
	txIDPresent, ok := parseBool(w, q, "txIdPresente", kind)
	if !ok {
		return
	}
	t := q.Get("tipoCob")
	if t != "" && t != cob.KindCob && t != cob.KindCobV {
		problem(w, http.StatusBadRequest, kind, "Consulta inválida.", "tipoCob is cob or cobv")
		return
	}
	list, total, err := s.charges.Locations(r.Context(), cob.LocationQuery{
		Kind: t, AccountID: accountID, From: p.Inicio, To: p.Fim, TxIDPresent: txIDPresent,
		Limit: p.Paginacao.ItensPorPagina, Offset: p.offset(),
	})
	if errors.Is(err, cob.ErrInvalid) {
		problem(w, http.StatusBadRequest, kind, "Consulta inválida.", err.Error())
		return
	}
	if err != nil {
		internal(w, r, err)
		return
	}
	p.paginate(total)
	out := struct {
		Parametros struct {
			listParams
			TxIDPresente *bool  `json:"txIdPresente,omitempty"`
			TipoCob      string `json:"tipoCob,omitempty"`
		} `json:"parametros"`
		Loc []locView `json:"loc"`
	}{Loc: []locView{}}
	out.Parametros.listParams, out.Parametros.TxIDPresente, out.Parametros.TipoCob = p, txIDPresent, q.Get("tipoCob")
	for _, l := range list {
		out.Loc = append(out.Loc, s.locView(l))
	}
	write(w, http.StatusOK, out)
}

func (s *Server) unbindLoc(w http.ResponseWriter, r *http.Request, accountID string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		problem(w, http.StatusNotFound, "PayloadLocationNaoEncontrado", "Location não encontrada.", "id is a number")
		return
	}
	l, err := s.charges.Unbind(r.Context(), accountID, id)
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
	kind := l.Kind
	if kind == "" {
		kind = cob.KindCob
	}
	return locView{ID: l.ID, Location: s.charges.URL(l), TipoCob: kind, Criacao: l.CreatedAt, TxID: l.TxID}
}

// maxPage keeps paginaAtual * itensPorPagina far from overflowing the offset.
const maxPage = 1_000_000

type paginacao struct {
	PaginaAtual            int `json:"paginaAtual"`
	ItensPorPagina         int `json:"itensPorPagina"`
	QuantidadeDePaginas    int `json:"quantidadeDePaginas"`
	QuantidadeTotalDeItens int `json:"quantidadeTotalDeItens"`
}

// listParams are what every list of the API Pix takes: a window of time and a page.
type listParams struct {
	Inicio    time.Time `json:"inicio"`
	Fim       time.Time `json:"fim"`
	Paginacao paginacao `json:"paginacao"`
}

func (p listParams) offset() int { return p.Paginacao.PaginaAtual * p.Paginacao.ItensPorPagina }

func (p *listParams) paginate(total int) {
	p.Paginacao.QuantidadeTotalDeItens = total
	// an empty result is still one page: the specification gives the count a minimum of 1
	p.Paginacao.QuantidadeDePaginas = max(1, int(math.Ceil(float64(total)/float64(p.Paginacao.ItensPorPagina))))
}

var filterFormats = map[string]*regexp.Regexp{
	"cpf":   regexp.MustCompile(`^\d{11}$`),
	"cnpj":  regexp.MustCompile(`^[0-9A-Z]{14}$`),
	"txid":  regexp.MustCompile(`^[a-zA-Z0-9]{1,35}$`),
	"idRec": regexp.MustCompile(`^[a-zA-Z0-9]{29}$`),
}

// parseRange reads inicio, fim and paginacao, or writes a problem of kind.
func parseRange(w http.ResponseWriter, q url.Values, kind string) (listParams, bool) {
	var p listParams
	from, err1 := time.Parse(time.RFC3339, q.Get("inicio"))
	to, err2 := time.Parse(time.RFC3339, q.Get("fim"))
	if err1 != nil || err2 != nil || !from.Before(to) {
		problem(w, http.StatusBadRequest, kind, "Consulta inválida.", "inicio and fim are RFC 3339, inicio before fim")
		return p, false
	}
	p.Inicio, p.Fim = from, to
	// the filters are echoed back in parametros, so only values of their format are taken
	for name, format := range filterFormats {
		if v := q.Get(name); v != "" && !format.MatchString(v) {
			problem(w, http.StatusBadRequest, kind, "Consulta inválida.", name+" is not in its format")
			return p, false
		}
	}
	page, size := 0, 100
	for name, dst := range map[string]*int{"paginacao.paginaAtual": &page, "paginacao.itensPorPagina": &size} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				problem(w, http.StatusBadRequest, kind, "Consulta inválida.", name+" is a number from 0")
				return p, false
			}
			*dst = n
		}
	}
	if page > maxPage {
		problem(w, http.StatusBadRequest, kind, "Consulta inválida.", fmt.Sprintf("paginacao.paginaAtual up to %d", maxPage))
		return p, false
	}
	if size < 1 || size > 1000 {
		problem(w, http.StatusBadRequest, kind, "Consulta inválida.", "paginacao.itensPorPagina from 1 to 1000")
		return p, false
	}
	p.Paginacao.PaginaAtual, p.Paginacao.ItensPorPagina = page, size
	return p, true
}

// parseBool reads an optional boolean; nil when absent.
func parseBool(w http.ResponseWriter, q url.Values, name, kind string) (*bool, bool) {
	v := q.Get(name)
	if v == "" {
		return nil, true
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		problem(w, http.StatusBadRequest, kind, "Consulta inválida.", name+" is true or false")
		return nil, false
	}
	return &b, true
}

func (s *Server) listPix(w http.ResponseWriter, r *http.Request, accountID string) {
	const kind = "PixConsultaInvalida"
	q := r.URL.Query()
	p, ok := parseRange(w, q, kind)
	if !ok {
		return
	}
	cpf, cnpj := q.Get("cpf"), q.Get("cnpj")
	if cpf != "" && cnpj != "" {
		problem(w, http.StatusBadRequest, kind, "Consulta inválida.", "cpf or cnpj, not both")
		return
	}
	txIDPresent, ok := parseBool(w, q, "txIdPresente", kind)
	if !ok {
		return
	}
	returnPresent, ok := parseBool(w, q, "devolucaoPresente", kind)
	if !ok {
		return
	}
	list, total, err := s.payments.ReceivedPix(r.Context(), payment.ReceivedQuery{
		AccountID: accountID, From: p.Inicio, To: p.Fim, TxID: q.Get("txid"), PayerTaxID: cpf + cnpj,
		TxIDPresent: txIDPresent, ReturnPresent: returnPresent, Limit: p.Paginacao.ItensPorPagina, Offset: p.offset(),
	})
	if errors.Is(err, payment.ErrInvalid) {
		problem(w, http.StatusBadRequest, kind, "Consulta inválida.", err.Error())
		return
	}
	if err != nil {
		internal(w, r, err)
		return
	}
	p.paginate(total)
	out := struct {
		Parametros struct {
			listParams
			TxID              string `json:"txid,omitempty"`
			CPF               string `json:"cpf,omitempty"`
			CNPJ              string `json:"cnpj,omitempty"`
			TxIDPresente      *bool  `json:"txIdPresente,omitempty"`
			DevolucaoPresente *bool  `json:"devolucaoPresente,omitempty"`
		} `json:"parametros"`
		Pix []pixView `json:"pix"`
	}{Pix: []pixView{}}
	pp := &out.Parametros
	pp.listParams, pp.TxID, pp.CPF, pp.CNPJ = p, q.Get("txid"), cpf, cnpj
	pp.TxIDPresente, pp.DevolucaoPresente = txIDPresent, returnPresent
	views, err := s.pixViews(r.Context(), list)
	if err != nil {
		internal(w, r, err)
		return
	}
	out.Pix = append(out.Pix, views...)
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
		views, err := s.pixViews(r.Context(), []payment.Payment{p})
		if err != nil {
			internal(w, r, err)
			return
		}
		write(w, http.StatusOK, views[0])
	}
}

func toPix(p payment.Payment) pixView {
	v := pixView{
		EndToEndID: p.EndToEndID, TxID: p.TxID, Valor: cob.Amount(p.AmountCents), Chave: p.ReceivedKey,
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
	if w := p.Withdrawal; w != nil {
		r := &componenteRetirada{Valor: cob.Amount(w.CashCents), ModalidadeAgente: w.AgentMode, PrestadorDeServicoDeSaque: w.Facilitator}
		v.ComponentesValor = &componentesValor{Saque: r}
		if w.Change() {
			v.ComponentesValor = &componentesValor{Troco: r}
			v.ComponentesValor.Original = &struct {
				Valor string `json:"valor"`
			}{cob.Amount(w.PurchaseCents)}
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
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		problem(w, http.StatusBadRequest, kind, "Requisição inválida.", "body: one JSON value only")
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
