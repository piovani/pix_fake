// Package httpapi serves the Payments API of the account holder (docs/payments-4.0.0.yml) and the control API that
// plays the holder's channels: the user's yes, and the processing of a payment. The security profile is a stand-in:
// see the README.
package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"

	"pixfake/mock/openfinance/internal/clock"
	"pixfake/mock/openfinance/internal/openfinance"
)

// Base is the path the specification's servers have.
const Base = "/open-banking/payments/v4"

type Config struct {
	Token     string // the initiator's bearer token
	PublicURL string // what links.self starts with
	Control   bool
	// Debtor is the account the user picks when the control call names none.
	Debtor openfinance.Account
}

type Server struct {
	store openfinance.Store
	cfg   Config
	now   func() time.Time
}

func New(store openfinance.Store, cfg Config) http.Handler {
	s := &Server{store: store, cfg: cfg, now: clock.Now}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	mux.HandleFunc("POST "+Base+"/consents", s.api(s.createConsent))
	mux.HandleFunc("GET "+Base+"/consents/{consentId}", s.api(s.getConsent))
	mux.HandleFunc("POST "+Base+"/pix/payments", s.api(s.createPayment))
	mux.HandleFunc("GET "+Base+"/pix/payments/{paymentId}", s.api(s.getPayment))
	if cfg.Control {
		mux.HandleFunc("GET /mock/consents", s.listConsents)
		mux.HandleFunc("POST /mock/consents/authorise", s.authorise)
		mux.HandleFunc("POST /mock/consents/reject", s.reject)
		mux.HandleFunc("GET /mock/payments", s.listPayments)
		mux.HandleFunc("POST /mock/payments/status", s.setStatus)
		mux.HandleFunc("POST /mock/reset", s.reset)
		mux.HandleFunc("GET /mock/clock", clock.Handler)
		mux.HandleFunc("POST /mock/clock", clock.Handler)
		mux.HandleFunc("DELETE /mock/clock", clock.Handler)
	}
	return mux
}

func reply(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func encode(v any) []byte {
	raw, _ := json.Marshal(v) // plain structs and maps
	return raw
}

type meta struct {
	RequestDateTime string `json:"requestDateTime"`
}

type apiError struct {
	Code   string `json:"code"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

func (s *Server) refuse(w http.ResponseWriter, status int, code, title, detail string) {
	reply(w, status, encode(map[string]any{"errors": []apiError{{code, title, detail}}, "meta": meta{openfinance.DateTime(s.now())}}))
}

// fail answers what the store or a check said.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var p *openfinance.Problem
	switch {
	case errors.As(err, &p):
		s.refuse(w, http.StatusUnprocessableEntity, p.Code, p.Title, p.Detail)
	case errors.Is(err, openfinance.ErrNotFound):
		s.refuse(w, http.StatusNotFound, "NOT_FOUND", "Recurso não encontrado.", "O recurso solicitado não existe.")
	case errors.Is(err, openfinance.ErrTransition):
		s.refuse(w, http.StatusConflict, "CONFLICT", "Estado inválido.", err.Error())
	default:
		slog.ErrorContext(r.Context(), "request", "error", err)
		s.refuse(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Erro interno.", "Erro interno.")
	}
}

var (
	uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	idemRe = regexp.MustCompile(`^(\S(.{0,38}\S)?)$`)
)

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails since Go 1.24
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// api checks what every call of the specification carries: the interaction id, mirrored, and a bearer token. The
// handler gets the consent the token is bound to, empty for a client credentials token.
func (s *Server) api(next func(w http.ResponseWriter, r *http.Request, consentID string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("x-fapi-interaction-id")
		if !uuidRe.MatchString(id) {
			w.Header().Set("x-fapi-interaction-id", newUUID())
			s.refuse(w, http.StatusBadRequest, "PARAMETRO_INVALIDO", "Parâmetro inválido.", "x-fapi-interaction-id deve ser um UUID.")
			return
		}
		w.Header().Set("x-fapi-interaction-id", id)
		bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		token, consentID, _ := strings.Cut(bearer, ":")
		if !ok || token != s.cfg.Token {
			s.unauthorised(w)
			return
		}
		next(w, r, consentID)
	}
}

func (s *Server) unauthorised(w http.ResponseWriter) {
	s.refuse(w, http.StatusUnauthorized, "UNAUTHORIZED", "Não autorizado.", "Cabeçalho de autenticação ausente/inválido ou token inválido.")
}

// request reads the body and the idempotency key of a creation.
func (s *Server) request(w http.ResponseWriter, r *http.Request, into any) (openfinance.Request, bool) {
	var req openfinance.Request
	if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind != "application/json" {
		s.refuse(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Formato não suportado.", "O mock recebe application/json.")
		return req, false
	}
	key := r.Header.Get("x-idempotency-key")
	if !idemRe.MatchString(key) {
		s.refuse(w, http.StatusBadRequest, "PARAMETRO_INVALIDO", "Parâmetro inválido.", "x-idempotency-key tem de 1 a 40 caracteres.")
		return req, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err == nil {
		err = json.Unmarshal(body, into)
	}
	if err != nil {
		s.refuse(w, http.StatusBadRequest, "BAD_REQUEST", "Requisição malformada.", "O corpo não é o JSON esperado.")
		return req, false
	}
	sum := sha256.Sum256(body)
	return openfinance.Request{Key: key, Hash: hex.EncodeToString(sum[:])}, true
}

func (s *Server) envelope(data any, path string) []byte {
	return encode(map[string]any{"data": data, "links": map[string]string{"self": s.cfg.PublicURL + path},
		"meta": meta{openfinance.DateTime(s.now())}})
}

var errDivergentKey = &openfinance.Problem{Code: "ERRO_IDEMPOTENCIA", Title: "Erro idempotência.",
	Detail: "Conteúdo da mensagem (claim data) diverge do conteúdo associado a esta chave de idempotência (x-idempotency-key)."}

// replay answers a repeated creation with what the first one was answered.
func (s *Server) replay(w http.ResponseWriter, r *http.Request, first, now openfinance.Request) {
	if first.Hash != now.Hash {
		s.fail(w, r, errDivergentKey)
		return
	}
	reply(w, http.StatusCreated, first.Response)
}

type consentView struct {
	ConsentID      string                      `json:"consentId"`
	Created        string                      `json:"creationDateTime"`
	Expires        string                      `json:"expirationDateTime"`
	StatusUpdated  string                      `json:"statusUpdateDateTime"`
	Status         string                      `json:"status"`
	LoggedUser     *openfinance.LoggedUser     `json:"loggedUser"`
	BusinessEntity *openfinance.LoggedUser     `json:"businessEntity,omitempty"`
	Creditor       *openfinance.Creditor       `json:"creditor"`
	Payment        *openfinance.ConsentPayment `json:"payment"`
	DebtorAccount  *openfinance.Account        `json:"debtorAccount,omitempty"`
	Rejection      *openfinance.Reason         `json:"rejectionReason,omitempty"`
}

func viewConsent(c openfinance.Consent) consentView {
	return consentView{ConsentID: c.ID, Created: openfinance.DateTime(c.Created), Expires: openfinance.DateTime(c.Expires),
		StatusUpdated: openfinance.DateTime(c.StatusUpdated), Status: c.Status, LoggedUser: c.Data.LoggedUser,
		BusinessEntity: c.Data.BusinessEntity, Creditor: c.Data.Creditor, Payment: c.Data.Payment,
		DebtorAccount: c.DebtorAccount, Rejection: c.Rejection}
}

func (s *Server) createConsent(w http.ResponseWriter, r *http.Request, _ string) {
	var in struct {
		Data *openfinance.ConsentData `json:"data"`
	}
	req, ok := s.request(w, r, &in)
	if !ok {
		return
	}
	if in.Data == nil {
		in.Data = &openfinance.ConsentData{}
	}
	now := s.now()
	c := openfinance.NewConsent("urn:pixfake:"+newUUID(), *in.Data, now)
	// a repeated request is answered as before, even after the day its payment date was for
	if p := in.Data.Validate(now); p != nil {
		first, err := s.consentByKey(r.Context(), req.Key)
		if err != nil {
			s.fail(w, r, err)
		} else if first != nil {
			s.replay(w, r, first.Request, req)
		} else {
			s.fail(w, r, p)
		}
		return
	}
	req.Response = s.envelope(viewConsent(c), "/consents/"+c.ID)
	c.Request = req
	switch first, err := s.store.CreateConsent(r.Context(), c); {
	case errors.Is(err, openfinance.ErrExists):
		s.replay(w, r, first.Request, req)
	case err != nil:
		s.fail(w, r, err)
	default:
		reply(w, http.StatusCreated, req.Response)
	}
}

func (s *Server) consentByKey(ctx context.Context, key string) (*openfinance.Consent, error) {
	all, err := s.store.Consents(ctx)
	for _, c := range all {
		if c.Request.Key == key {
			return &c, nil
		}
	}
	return nil, err
}

// consent reads one, rejecting it first if its time ran out.
func (s *Server) consent(ctx context.Context, id string) (openfinance.Consent, error) {
	c, err := s.store.Consent(ctx, id)
	if err != nil {
		return c, err
	}
	if seen := c; !seen.Expire(s.now()) {
		return c, nil
	}
	return s.store.UpdateConsent(ctx, id, func(c *openfinance.Consent) error {
		c.Expire(s.now())
		return nil
	})
}

func (s *Server) getConsent(w http.ResponseWriter, r *http.Request, _ string) {
	c, err := s.consent(r.Context(), r.PathValue("consentId"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, http.StatusOK, s.envelope(viewConsent(c), "/consents/"+c.ID))
}

type paymentView struct {
	PaymentID             string               `json:"paymentId"`
	EndToEndID            string               `json:"endToEndId"`
	ConsentID             string               `json:"consentId"`
	Created               string               `json:"creationDateTime"`
	StatusUpdated         string               `json:"statusUpdateDateTime"`
	Proxy                 string               `json:"proxy,omitempty"`
	IBGETownCode          string               `json:"ibgeTownCode,omitempty"`
	Status                string               `json:"status"`
	Rejection             *openfinance.Reason  `json:"rejectionReason,omitempty"`
	LocalInstrument       string               `json:"localInstrument"`
	CNPJInitiator         string               `json:"cnpjInitiator"`
	Payment               *openfinance.Amount  `json:"payment"`
	RemittanceInformation string               `json:"remittanceInformation,omitempty"`
	CreditorAccount       *openfinance.Account `json:"creditorAccount"`
	DebtorAccount         openfinance.Account  `json:"debtorAccount"`
}

func viewPayment(p openfinance.Payment) paymentView {
	d := p.Data
	return paymentView{PaymentID: p.ID, EndToEndID: d.EndToEndID, ConsentID: p.ConsentID, Created: openfinance.DateTime(p.Created),
		StatusUpdated: openfinance.DateTime(p.StatusUpdated), Proxy: d.Proxy, IBGETownCode: d.IBGETownCode, Status: p.Status,
		Rejection: p.Rejection, LocalInstrument: d.LocalInstrument, CNPJInitiator: d.CNPJInitiator, Payment: d.Payment,
		RemittanceInformation: d.RemittanceInformation, CreditorAccount: d.CreditorAccount, DebtorAccount: p.DebtorAccount}
}

func invalidConsent() *openfinance.Problem {
	return &openfinance.Problem{Code: "CONSENTIMENTO_INVALIDO", Title: "Consentimento inválido.", Detail: "Consentimento inválido (em status final)."}
}

// replayPayment answers a repeated payment request, and says whether it was one.
func (s *Server) replayPayment(w http.ResponseWriter, r *http.Request, consentID string, req openfinance.Request) bool {
	first, err := s.store.PaymentByKey(r.Context(), req.Key)
	switch {
	case errors.Is(err, openfinance.ErrNotFound):
		return false
	case err != nil:
		s.fail(w, r, err)
	case first.ConsentID != consentID:
		s.fail(w, r, errDivergentKey)
	default:
		s.replay(w, r, first.Request, req)
	}
	return true
}

func (s *Server) createPayment(w http.ResponseWriter, r *http.Request, consentID string) {
	// only the token the user's authorisation produced can pay, and it names the consent
	if consentID == "" {
		s.unauthorised(w)
		return
	}
	var in struct {
		Data []openfinance.PaymentData `json:"data"`
	}
	req, ok := s.request(w, r, &in)
	if !ok || s.replayPayment(w, r, consentID, req) {
		return
	}
	c, err := s.consent(r.Context(), consentID)
	switch {
	case errors.Is(err, openfinance.ErrNotFound), err == nil && c.Status == openfinance.AwaitingAuthorisation:
		s.unauthorised(w) // no such token exists
		return
	case err != nil:
		s.fail(w, r, err)
		return
	case c.Status != openfinance.Authorised:
		s.fail(w, r, invalidConsent())
		return
	case len(in.Data) != 1:
		s.fail(w, r, &openfinance.Problem{Code: "PARAMETRO_INVALIDO", Title: "Parâmetro inválido.",
			Detail: "Um consentimento de pagamento único tem exatamente um pagamento em data."})
		return
	}
	data, now := in.Data[0], s.now()
	if p := data.Validate(now); p != nil {
		s.fail(w, r, p)
		return
	}
	if p := data.Diverges(c); p != nil {
		s.fail(w, r, p)
		return
	}
	at := now.UTC().Truncate(time.Second)
	paid, err := s.store.Consume(r.Context(), consentID, func(c *openfinance.Consent) (openfinance.Payment, error) {
		if err := c.Consume(now); err != nil {
			return openfinance.Payment{}, invalidConsent()
		}
		data.ConsentID = ""
		p := openfinance.Payment{ID: newUUID(), ConsentID: c.ID, Status: openfinance.Received, Created: at, StatusUpdated: at,
			Data: data, DebtorAccount: *c.DebtorAccount}
		req.Response = s.envelope([]paymentView{viewPayment(p)}, "/pix/payments/"+p.ID)
		p.Request = req
		return p, nil
	})
	if err != nil {
		// the same request may have run at the same time and won
		var problem *openfinance.Problem
		if (errors.Is(err, openfinance.ErrExists) || errors.As(err, &problem)) && s.replayPayment(w, r, consentID, req) {
			return
		}
		if errors.Is(err, openfinance.ErrExists) {
			err = errDivergentKey
		}
		s.fail(w, r, err)
		return
	}
	reply(w, http.StatusCreated, paid.Request.Response)
}

func (s *Server) getPayment(w http.ResponseWriter, r *http.Request, _ string) {
	p, err := s.store.Payment(r.Context(), r.PathValue("paymentId"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, http.StatusOK, s.envelope(viewPayment(p), "/pix/payments/"+p.ID))
}

// --- control API ---

func (s *Server) body(w http.ResponseWriter, r *http.Request, into any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		s.refuse(w, http.StatusBadRequest, "BAD_REQUEST", "Requisição malformada.", "O corpo não é o JSON esperado.")
		return false
	}
	return true
}

func (s *Server) listConsents(w http.ResponseWriter, r *http.Request) {
	all, err := s.store.Consents(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []consentView{}
	for _, c := range all {
		c.Expire(s.now())
		out = append(out, viewConsent(c))
	}
	reply(w, http.StatusOK, encode(map[string]any{"consents": out}))
}

func (s *Server) listPayments(w http.ResponseWriter, r *http.Request) {
	all, err := s.store.Payments(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []paymentView{}
	for _, p := range all {
		out = append(out, viewPayment(p))
	}
	reply(w, http.StatusOK, encode(map[string]any{"payments": out}))
}

func (s *Server) change(w http.ResponseWriter, r *http.Request, consentID string, change func(*openfinance.Consent) error) {
	c, err := s.store.UpdateConsent(r.Context(), consentID, change)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, http.StatusOK, encode(viewConsent(c)))
}

func (s *Server) authorise(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ConsentID     string               `json:"consentId"`
		DebtorAccount *openfinance.Account `json:"debtorAccount"`
	}
	if !s.body(w, r, &in) {
		return
	}
	s.change(w, r, in.ConsentID, func(c *openfinance.Consent) error {
		debtor := s.cfg.Debtor
		if c.DebtorAccount != nil {
			debtor = *c.DebtorAccount
		}
		if in.DebtorAccount != nil {
			debtor = *in.DebtorAccount
		}
		return c.Authorise(debtor, s.now())
	})
}

var consentReasons = map[string]bool{"VALOR_INVALIDO": true, "NAO_INFORMADO": true, "FALHA_INFRAESTRUTURA": true,
	"TEMPO_EXPIRADO_AUTORIZACAO": true, "TEMPO_EXPIRADO_CONSUMO": true, "REJEITADO_USUARIO": true,
	"CONTAS_ORIGEM_DESTINO_IGUAIS": true, "CONTA_NAO_PERMITE_PAGAMENTO": true, "SALDO_INSUFICIENTE": true,
	"VALOR_ACIMA_LIMITE": true, "QRCODE_INVALIDO": true}

var paymentReasons = map[string]bool{"SALDO_INSUFICIENTE": true, "VALOR_ACIMA_LIMITE": true, "VALOR_INVALIDO": true,
	"COBRANCA_INVALIDA": true, "NAO_INFORMADO": true, "PAGAMENTO_DIVERGENTE_CONSENTIMENTO": true,
	"DETALHE_PAGAMENTO_INVALIDO": true, "PAGAMENTO_RECUSADO_DETENTORA": true, "PAGAMENTO_RECUSADO_SPI": true,
	"FALHA_INFRAESTRUTURA": true, "FALHA_INFRAESTRUTURA_SPI": true, "FALHA_INFRAESTRUTURA_DICT": true,
	"FALHA_INFRAESTRUTURA_ICP": true, "FALHA_INFRAESTRUTURA_PSP_RECEBEDOR": true, "FALHA_INFRAESTRUTURA_DETENTORA": true,
	"CONTAS_ORIGEM_DESTINO_IGUAIS": true}

// reason builds a rejection reason from a code of the specification, or nil when it is not one.
func reason(known map[string]bool, code, detail, fallback string) *openfinance.Reason {
	if code == "" {
		code = fallback
	}
	if !known[code] {
		return nil
	}
	if detail == "" {
		detail = "Recusado pela API de controle do mock."
	}
	return &openfinance.Reason{Code: code, Detail: detail}
}

func (s *Server) reject(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ConsentID string `json:"consentId"`
		Code      string `json:"code"`
		Detail    string `json:"detail"`
	}
	if !s.body(w, r, &in) {
		return
	}
	why := reason(consentReasons, in.Code, in.Detail, "REJEITADO_USUARIO")
	if why == nil {
		s.refuse(w, http.StatusBadRequest, "PARAMETRO_INVALIDO", "Parâmetro inválido.", "code não é um rejectionReason de consentimento.")
		return
	}
	s.change(w, r, in.ConsentID, func(c *openfinance.Consent) error { return c.Reject(*why, s.now()) })
}

func (s *Server) setStatus(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PaymentID string `json:"paymentId"`
		Status    string `json:"status"`
		Code      string `json:"code"`
		Detail    string `json:"detail"`
	}
	if !s.body(w, r, &in) {
		return
	}
	var why *openfinance.Reason
	valid := false
	switch in.Status {
	case openfinance.AcceptedProfile, openfinance.AcceptedProcessed, openfinance.Pending, openfinance.Settled:
		valid = true
	case openfinance.Refused:
		why = reason(paymentReasons, in.Code, in.Detail, "NAO_INFORMADO")
		valid = why != nil
	}
	if !valid {
		s.refuse(w, http.StatusBadRequest, "PARAMETRO_INVALIDO", "Parâmetro inválido.", "status é ACCP, ACPD, PDNG, ACSC ou RJCT (com um code da especificação).")
		return
	}
	p, err := s.store.UpdatePayment(r.Context(), in.PaymentID, func(p *openfinance.Payment) error { return p.Advance(in.Status, why, s.now()) })
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, http.StatusOK, encode(viewPayment(p)))
}

func (s *Server) reset(w http.ResponseWriter, r *http.Request) {
	clock.Set(0)
	if err := s.store.Reset(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	reply(w, http.StatusOK, []byte(`{}`))
}
