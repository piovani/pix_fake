package pixapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/cob"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
)

const (
	anaID   = "0b8f6f5e-9a8e-4c55-8d4a-0d6f2b7f1a11"
	anaKey  = "ana@example.com"
	txID    = "pedido42abcdefghijklmnopqrst"
	locBase = "pix.example.com/qr/v2/cob/"
)

var created = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

type fakeCharges struct {
	accountID string
	txID      string
	in        cob.Input
	rev       cob.Revision
	charge    cob.Charge
	err       error

	locID  int64
	loc    cob.Location
	locErr error

	token      string
	payload    string
	payloadErr error

	brErr error

	revision  int
	listQ     cob.ListQuery
	list      []cob.Charge
	locQ      cob.LocationQuery
	locs      []cob.Location
	total     int
	unboundID int64

	dueIn       cob.DueInput
	dueRev      cob.DueRevision
	dueLocation bool // NewDueLocation was called
	dpp, codMun string
}

func (f *fakeCharges) Create(_ context.Context, accountID, txID string, in cob.Input) (cob.Charge, error) {
	f.accountID, f.txID, f.in = accountID, txID, in
	return f.charge, f.err
}

func (f *fakeCharges) Revise(_ context.Context, accountID, txID string, r cob.Revision) (cob.Charge, error) {
	f.accountID, f.txID, f.rev = accountID, txID, r
	return f.charge, f.err
}

func (f *fakeCharges) Get(_ context.Context, accountID, txID string) (cob.Charge, error) {
	f.accountID, f.txID = accountID, txID
	return f.charge, f.err
}

func (f *fakeCharges) GetRevision(_ context.Context, accountID, txID string, revision int) (cob.Charge, error) {
	f.accountID, f.txID, f.revision = accountID, txID, revision
	return f.charge, f.err
}

func (f *fakeCharges) List(_ context.Context, q cob.ListQuery) ([]cob.Charge, int, error) {
	f.accountID, f.listQ = q.AccountID, q
	return f.list, f.total, f.err
}

func (f *fakeCharges) Locations(_ context.Context, q cob.LocationQuery) ([]cob.Location, int, error) {
	f.accountID, f.locQ = q.AccountID, q
	return f.locs, f.total, f.locErr
}

func (f *fakeCharges) Unbind(_ context.Context, accountID string, id int64) (cob.Location, error) {
	f.accountID, f.unboundID = accountID, id
	return f.loc, f.locErr
}

func (f *fakeCharges) NewLocation(_ context.Context, accountID string) (cob.Location, error) {
	f.accountID = accountID
	return f.loc, f.locErr
}

func (f *fakeCharges) GetLocation(_ context.Context, accountID string, id int64) (cob.Location, error) {
	f.accountID, f.locID = accountID, id
	return f.loc, f.locErr
}

func (f *fakeCharges) Payload(_ context.Context, token string) (string, error) {
	f.token = token
	return f.payload, f.payloadErr
}

func (f *fakeCharges) BRCode(_ context.Context, c cob.Charge) (string, error) {
	if c.Location.ID == 0 {
		return "", f.brErr
	}
	return "brcode:" + c.TxID, f.brErr
}

func (f *fakeCharges) URL(l cob.Location) string { return locBase + l.Token }

type fakePayments struct {
	q     payment.ReceivedQuery
	list  []payment.Payment
	total int
	err   error

	e2eID string
	one   payment.Payment
	oneEr error
}

func (p *fakePayments) ReceivedPix(_ context.Context, q payment.ReceivedQuery) ([]payment.Payment, int, error) {
	p.q = q
	return p.list, p.total, p.err
}

func (p *fakePayments) ReceivedByEndToEnd(_ context.Context, _, endToEndID string) (payment.Payment, error) {
	p.e2eID = endToEndID
	if p.oneEr == nil && p.one.EndToEndID == "" {
		return payment.Payment{EndToEndID: endToEndID, AmountCents: 100, FinishedAt: created}, nil
	}
	return p.one, p.oneEr
}

// fakeAccounts behaves as ledger.Account: an unknown id, or one that is not a UUID, is ErrAccountNotFound.
type fakeAccounts struct {
	known map[string]bool
	err   error
	asked []string
}

func (a *fakeAccounts) Account(_ context.Context, accountID string) (ledger.Account, error) {
	a.asked = append(a.asked, accountID)
	if a.err != nil {
		return ledger.Account{}, a.err
	}
	if !a.known[accountID] {
		return ledger.Account{}, ledger.ErrAccountNotFound
	}
	return ledger.Account{ID: accountID, Status: ledger.Active}, nil
}

type fixture struct {
	charges  *fakeCharges
	payments *fakePayments
	accounts *fakeAccounts
	h        http.Handler
}

func newFixture() *fixture {
	f := newFixtureWithoutAccounts()
	f.accounts = &fakeAccounts{known: map[string]bool{anaID: true}}
	f.h = checked(New(f.charges, f.payments, []byte(`{"keys":[]}`)).WithAccounts(f.accounts).Handler())
	return f
}

func newFixtureWithoutAccounts() *fixture {
	f := &fixture{
		charges: &fakeCharges{
			charge: activeCharge(),
			loc:    cob.Location{ID: 7, Token: "tok7", AccountID: anaID, CreatedAt: created},
		},
		payments: &fakePayments{},
	}
	f.h = checked(New(f.charges, f.payments, []byte(`{"keys":[]}`)).Handler())
	return f
}

func (f *fixture) doAs(t *testing.T, method, path, body, accountID string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set(AccountHeader, accountID)
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

func activeCharge() cob.Charge {
	return cob.Charge{
		AccountID: anaID, TxID: txID, Revision: 0, Status: pix.CobActive,
		Location: cob.Location{ID: 7, Token: "tok7", AccountID: anaID, TxID: txID, CreatedAt: created},
		Key:      anaKey, AmountCents: 1250, Editable: true, Expiration: 3600, PayerRequest: "pedido 42",
		Info:      []pix.InfoAdicional{{Nome: "pedido", Valor: "42"}},
		Debtor:    &pix.Devedor{CPF: "12345678909", Nome: "Bruno"},
		CreatedAt: created,
	}
}

func (f *fixture) do(t *testing.T, method, path, body string, auth bool) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	if auth {
		req.Header.Set(AccountHeader, anaID)
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return m
}

func wantProblem(t *testing.T, rec *httptest.ResponseRecorder, status int, name string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, status, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}
	m := decodeJSON(t, rec)
	if typ, _ := m["type"].(string); !strings.HasSuffix(typ, "/"+name) {
		t.Errorf("type = %q, want suffix %q", typ, name)
	}
	if s, _ := m["status"].(float64); int(s) != status {
		t.Errorf("problem status = %v, want %d", m["status"], status)
	}
}

const cobBodyJSON = `{
	"calendario": {"expiracao": 3600},
	"devedor": {"cpf": "12345678909", "nome": "Bruno"},
	"loc": {"id": 7},
	"valor": {"original": "12.50", "modalidadeAlteracao": 1},
	"chave": "ana@example.com",
	"solicitacaoPagador": "pedido 42",
	"infoAdicionais": [{"nome": "pedido", "valor": "42"}]
}`

var authRoutes = []struct{ method, path, body string }{
	{http.MethodPut, "/api/v2/cob/" + txID, cobBodyJSON},
	{http.MethodPost, "/api/v2/cob", cobBodyJSON},
	{http.MethodPatch, "/api/v2/cob/" + txID, `{"solicitacaoPagador": "x"}`},
	{http.MethodGet, "/api/v2/cob/" + txID, ""},
	{http.MethodPost, "/api/v2/loc", `{"tipoCob": "cob"}`},
	{http.MethodGet, "/api/v2/loc/7", ""},
	{http.MethodGet, "/api/v2/cob?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z", ""},
	{http.MethodGet, "/api/v2/loc?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z", ""},
	{http.MethodDelete, "/api/v2/loc/7/txid", ""},
	{http.MethodGet, "/api/v2/pix?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z", ""},
	{http.MethodGet, "/api/v2/pix/E1234567820260301000000000000123", ""},
	{http.MethodPut, "/api/v2/cobv/" + txID, cobvBodyJSON},
	{http.MethodPatch, "/api/v2/cobv/" + txID, `{"solicitacaoPagador": "x"}`},
	{http.MethodGet, "/api/v2/cobv/" + txID, ""},
	{http.MethodGet, "/api/v2/cobv?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z", ""},
}

func TestMissingAccountHeader(t *testing.T) {
	for _, r := range authRoutes {
		t.Run(r.method+" "+r.path, func(t *testing.T) {
			f := newFixture()
			wantProblem(t, f.do(t, r.method, r.path, "{}", false), http.StatusForbidden, "AcessoNegado")
			if len(f.accounts.asked) != 0 {
				t.Errorf("accounts asked %v without a header", f.accounts.asked)
			}
		})
	}
	t.Run("blank header", func(t *testing.T) {
		f := newFixture()
		req := httptest.NewRequest(http.MethodGet, "/api/v2/cob/"+txID, nil)
		req.Header.Set(AccountHeader, "   ")
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, req)
		wantProblem(t, rec, http.StatusForbidden, "AcessoNegado")
	})
}

func TestUnknownAccount(t *testing.T) {
	ids := map[string]string{
		"unknown UUID": "7c1e5b0a-3f2d-4e8a-9b6c-1d2e3f4a5b6c",
		"not a UUID":   "not-a-uuid",
	}
	for name, id := range ids {
		for _, r := range authRoutes {
			t.Run(name+" "+r.method+" "+r.path, func(t *testing.T) {
				f := newFixture()
				wantProblem(t, f.doAs(t, r.method, r.path, r.body, id), http.StatusForbidden, "AcessoNegado")
				if len(f.accounts.asked) != 1 || f.accounts.asked[0] != id {
					t.Errorf("accounts asked %v, want [%s]", f.accounts.asked, id)
				}
				if f.charges.accountID != "" || f.payments.q.AccountID != "" || f.payments.e2eID != "" {
					t.Error("handler ran for an unknown account")
				}
			})
		}
	}
}

func TestKnownAccountReachesEveryRoute(t *testing.T) {
	for _, r := range authRoutes {
		t.Run(r.method+" "+r.path, func(t *testing.T) {
			f := newFixture()
			rec := f.doAs(t, r.method, r.path, r.body, anaID)
			if rec.Code >= 300 {
				t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
			}
			if len(f.accounts.asked) != 1 || f.accounts.asked[0] != anaID {
				t.Errorf("accounts asked %v", f.accounts.asked)
			}
		})
	}
}

func TestAccountLookupError(t *testing.T) {
	f := newFixture()
	f.accounts.err = errors.New("db down")
	wantProblem(t, f.do(t, http.MethodGet, "/api/v2/cob/"+txID, "", true), http.StatusInternalServerError, "ErroInternoDoServidor")
	if f.charges.accountID != "" {
		t.Error("handler ran after the account lookup failed")
	}
}

// Without WithAccounts the header alone names the account, as before.
func TestWithoutAccountsAnyIDPasses(t *testing.T) {
	for _, id := range []string{"7c1e5b0a-3f2d-4e8a-9b6c-1d2e3f4a5b6c", "not-a-uuid"} {
		for _, r := range authRoutes {
			t.Run(id+" "+r.method+" "+r.path, func(t *testing.T) {
				f := newFixtureWithoutAccounts()
				rec := f.doAs(t, r.method, r.path, r.body, id)
				if rec.Code >= 300 {
					t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
				}
				if got := f.charges.accountID + f.payments.q.AccountID; f.payments.e2eID == "" && got != id {
					t.Errorf("handler got account %q, want %q", got, id)
				}
			})
		}
	}
	t.Run("missing header", func(t *testing.T) {
		f := newFixtureWithoutAccounts()
		wantProblem(t, f.do(t, http.MethodGet, "/api/v2/cob/"+txID, "", false), http.StatusForbidden, "AcessoNegado")
	})
}

func TestPublicRoutesTakeNoAccount(t *testing.T) {
	f := newFixture()
	f.charges.payload = "jws"
	for _, path := range []string{"/qr/v2/cob/tok7", "/qr/v2/jwks"} {
		if rec := f.do(t, http.MethodGet, path, "", false); rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d; body %s", path, rec.Code, rec.Body.String())
		}
	}
	if len(f.accounts.asked) != 0 {
		t.Errorf("accounts asked %v on public routes", f.accounts.asked)
	}
}

func TestPutCob(t *testing.T) {
	f := newFixture()
	rec := f.do(t, http.MethodPut, "/api/v2/cob/"+txID, cobBodyJSON, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}

	want := cob.Input{
		Key: anaKey, AmountCents: 1250, Editable: true, Expiration: 3600, PayerRequest: "pedido 42",
		Info:   []pix.InfoAdicional{{Nome: "pedido", Valor: "42"}},
		Debtor: &pix.Devedor{CPF: "12345678909", Nome: "Bruno"}, LocationID: 7,
	}
	got := f.charges.in
	if got.Key != want.Key || got.AmountCents != want.AmountCents || got.Editable != want.Editable ||
		got.Expiration != want.Expiration || got.PayerRequest != want.PayerRequest || got.LocationID != want.LocationID {
		t.Errorf("input = %+v, want %+v", got, want)
	}
	if len(got.Info) != 1 || got.Info[0] != want.Info[0] {
		t.Errorf("input.Info = %+v", got.Info)
	}
	if got.Debtor == nil || *got.Debtor != *want.Debtor {
		t.Errorf("input.Debtor = %+v", got.Debtor)
	}
	if f.charges.accountID != anaID || f.charges.txID != txID {
		t.Errorf("account, txid = %q, %q", f.charges.accountID, f.charges.txID)
	}

	var v struct {
		Calendario struct {
			Criacao   time.Time `json:"criacao"`
			Expiracao int       `json:"expiracao"`
		} `json:"calendario"`
		TxID    string `json:"txid"`
		Revisao *int   `json:"revisao"`
		Loc     struct {
			ID       int64  `json:"id"`
			Location string `json:"location"`
			TipoCob  string `json:"tipoCob"`
			TxID     string `json:"txid"`
		} `json:"loc"`
		Location string       `json:"location"`
		Status   string       `json:"status"`
		Devedor  *pix.Devedor `json:"devedor"`
		Valor    struct {
			Original            string `json:"original"`
			ModalidadeAlteracao int    `json:"modalidadeAlteracao"`
		} `json:"valor"`
		Chave              string              `json:"chave"`
		SolicitacaoPagador string              `json:"solicitacaoPagador"`
		InfoAdicionais     []pix.InfoAdicional `json:"infoAdicionais"`
		PixCopiaECola      string              `json:"pixCopiaECola"`
		Pix                []any               `json:"pix"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.TxID != txID || v.Revisao == nil || *v.Revisao != 0 || v.Status != pix.CobActive {
		t.Errorf("txid, revisao, status = %q, %v, %q", v.TxID, v.Revisao, v.Status)
	}
	if v.Valor.Original != "12.50" || v.Valor.ModalidadeAlteracao != 1 {
		t.Errorf("valor = %+v", v.Valor)
	}
	if v.Chave != anaKey {
		t.Errorf("chave = %q", v.Chave)
	}
	if v.Loc.ID != 7 || v.Loc.Location != locBase+"tok7" || v.Loc.TipoCob != "cob" || v.Loc.TxID != txID {
		t.Errorf("loc = %+v", v.Loc)
	}
	if v.Location != locBase+"tok7" {
		t.Errorf("location = %q", v.Location)
	}
	if v.Calendario.Expiracao != 3600 || !v.Calendario.Criacao.Equal(created) {
		t.Errorf("calendario = %+v", v.Calendario)
	}
	if v.PixCopiaECola != "brcode:"+txID {
		t.Errorf("pixCopiaECola = %q", v.PixCopiaECola)
	}
	if v.Devedor == nil || v.Devedor.CPF != "12345678909" || v.SolicitacaoPagador != "pedido 42" || len(v.InfoAdicionais) != 1 {
		t.Errorf("devedor, solicitacaoPagador, infoAdicionais = %+v, %q, %+v", v.Devedor, v.SolicitacaoPagador, v.InfoAdicionais)
	}
	if v.Pix != nil {
		t.Errorf("pix = %v, want absent", v.Pix)
	}
}

func TestPostCob(t *testing.T) {
	f := newFixture()
	rec := f.do(t, http.MethodPost, "/api/v2/cob", `{"valor":{"original":"0.99"},"chave":"ana@example.com"}`, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if f.charges.txID != "" {
		t.Errorf("txid = %q, want empty", f.charges.txID)
	}
	in := f.charges.in
	if in.AmountCents != 99 || in.Editable || in.Expiration != 0 || in.LocationID != 0 || in.Debtor != nil || in.Info != nil {
		t.Errorf("input = %+v", in)
	}
}

func TestCreateCobInvalidBody(t *testing.T) {
	tests := []struct {
		name, body string
	}{
		{"unknown field", `{"valor":{"original":"1.00"},"chave":"k","extra":1}`},
		{"not json", `{`},
		{"missing valor", `{"chave":"k"}`},
		{"missing valor.original", `{"valor":{},"chave":"k"}`},
		{"missing chave", `{"valor":{"original":"1.00"}}`},
		{"valor without cents", `{"valor":{"original":"12"},"chave":"k"}`},
		{"valor with one decimal", `{"valor":{"original":"1.5"},"chave":"k"}`},
		{"negative valor", `{"valor":{"original":"-1.00"},"chave":"k"}`},
		{"valor not a number", `{"valor":{"original":"abc"},"chave":"k"}`},
		{"valor with plus sign", `{"valor":{"original":"+1.00"},"chave":"k"}`},
		{"valor without whole part", `{"valor":{"original":".50"},"chave":"k"}`},
		{"valor too long", `{"valor":{"original":"12345678901.00"},"chave":"k"}`},
		{"zero expiracao", `{"calendario":{"expiracao":0},"valor":{"original":"1.00"},"chave":"k"}`},
		{"negative expiracao", `{"calendario":{"expiracao":-1},"valor":{"original":"1.00"},"chave":"k"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture()
			wantProblem(t, f.do(t, http.MethodPut, "/api/v2/cob/"+txID, tt.body, true), http.StatusBadRequest, "CobOperacaoInvalida")
		})
	}
}

func TestCobErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		kind   string
	}{
		{"not found", fmt.Errorf("get: %w", cob.ErrNotFound), http.StatusNotFound, "CobNaoEncontrado"},
		{"invalid", fmt.Errorf("%w: txid", cob.ErrInvalid), http.StatusBadRequest, "CobOperacaoInvalida"},
		{"location not found", cob.ErrLocationNotFound, http.StatusBadRequest, "CobOperacaoInvalida"},
		{"account not active", ledger.ErrAccountNotActive, http.StatusBadRequest, "CobOperacaoInvalida"},
		{"account not found", ledger.ErrAccountNotFound, http.StatusForbidden, "AcessoNegado"},
		{"other", errors.New("db down"), http.StatusInternalServerError, "ErroInternoDoServidor"},
	}
	calls := []struct{ method, path, body string }{
		{http.MethodPut, "/api/v2/cob/" + txID, `{"valor":{"original":"1.00"},"chave":"k"}`},
		{http.MethodPatch, "/api/v2/cob/" + txID, `{"chave":"k"}`},
		{http.MethodGet, "/api/v2/cob/" + txID, ""},
	}
	for _, c := range calls {
		for _, tt := range tests {
			t.Run(c.method+" "+tt.name, func(t *testing.T) {
				f := newFixture()
				f.charges.err = tt.err
				wantProblem(t, f.do(t, c.method, c.path, c.body, true), tt.status, tt.kind)
			})
		}
	}
}

func TestBRCodeError(t *testing.T) {
	f := newFixture()
	f.charges.brErr = errors.New("sign failed")
	wantProblem(t, f.do(t, http.MethodGet, "/api/v2/cob/"+txID, "", true), http.StatusInternalServerError, "ErroInternoDoServidor")
}

func TestPatchCob(t *testing.T) {
	f := newFixture()
	f.charges.charge.Revision = 1
	body := `{
		"status": "REMOVIDA_PELO_USUARIO_RECEBEDOR",
		"calendario": {"expiracao": 600},
		"valor": {"original": "20.00", "modalidadeAlteracao": 0},
		"chave": "outra@example.com",
		"solicitacaoPagador": "novo",
		"infoAdicionais": [],
		"devedor": {"cnpj": "12345678000195", "nome": "Loja"}
	}`
	rec := f.do(t, http.MethodPatch, "/api/v2/cob/"+txID, body, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if m := decodeJSON(t, rec); m["revisao"].(float64) != 1 {
		t.Errorf("revisao = %v", m["revisao"])
	}
	r := f.charges.rev
	if !r.Remove {
		t.Error("Remove = false")
	}
	if r.AmountCents == nil || *r.AmountCents != 2000 {
		t.Errorf("AmountCents = %v", r.AmountCents)
	}
	if r.Editable == nil || *r.Editable {
		t.Errorf("Editable = %v", r.Editable)
	}
	if r.Expiration == nil || *r.Expiration != 600 {
		t.Errorf("Expiration = %v", r.Expiration)
	}
	if r.Key == nil || *r.Key != "outra@example.com" {
		t.Errorf("Key = %v", r.Key)
	}
	if r.PayerRequest == nil || *r.PayerRequest != "novo" {
		t.Errorf("PayerRequest = %v", r.PayerRequest)
	}
	if r.Info == nil || len(*r.Info) != 0 {
		t.Errorf("Info = %v", r.Info)
	}
	if r.Debtor == nil || *r.Debtor == nil || (*r.Debtor).CNPJ != "12345678000195" {
		t.Errorf("Debtor = %v", r.Debtor)
	}
	if f.charges.txID != txID {
		t.Errorf("txid = %q", f.charges.txID)
	}
}

func TestPatchCobKeepsWhatIsAbsent(t *testing.T) {
	f := newFixture()
	rec := f.do(t, http.MethodPatch, "/api/v2/cob/"+txID, `{"valor":{"modalidadeAlteracao":1}}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	r := f.charges.rev
	if r.Remove || r.AmountCents != nil || r.Expiration != nil || r.Key != nil || r.PayerRequest != nil || r.Info != nil || r.Debtor != nil {
		t.Errorf("revision = %+v, want only Editable", r)
	}
	if r.Editable == nil || !*r.Editable {
		t.Errorf("Editable = %v", r.Editable)
	}
	if r.LocationID != nil {
		t.Errorf("LocationID = %v", *r.LocationID)
	}
}

func TestPatchCobLoc(t *testing.T) {
	f := newFixture()
	rec := f.do(t, http.MethodPatch, "/api/v2/cob/"+txID, `{"loc":{"id":8}}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if r := f.charges.rev; r.LocationID == nil || *r.LocationID != 8 {
		t.Errorf("revision = %+v", r)
	}
}

func TestGetCobRevision(t *testing.T) {
	f := newFixture()
	rec := f.do(t, http.MethodGet, "/api/v2/cob/"+txID+"?revisao=2", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if f.charges.revision != 2 || f.charges.txID != txID {
		t.Errorf("asked revision %d of %q", f.charges.revision, f.charges.txID)
	}
	for _, bad := range []string{"x", "-1"} {
		wantProblem(t, f.do(t, http.MethodGet, "/api/v2/cob/"+txID+"?revisao="+bad, "", true), http.StatusBadRequest, "CobConsultaInvalida")
	}
	f.charges.err = cob.ErrNotFound
	wantProblem(t, f.do(t, http.MethodGet, "/api/v2/cob/"+txID+"?revisao=9", "", true), http.StatusNotFound, "CobNaoEncontrado")
}

func TestCobWithoutLocation(t *testing.T) {
	f := newFixture()
	f.charges.charge.Location = cob.Location{}
	rec := f.do(t, http.MethodGet, "/api/v2/cob/"+txID, "", true)
	m := decodeJSON(t, rec)
	for _, k := range []string{"loc", "location", "pixCopiaECola"} {
		if _, ok := m[k]; ok {
			t.Errorf("%s present on a charge without location: %v", k, m)
		}
	}
}

func TestListCob(t *testing.T) {
	from := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	f := newFixture()
	f.charges.list = []cob.Charge{activeCharge(), activeCharge()}
	f.charges.total = 12
	rec := f.do(t, http.MethodGet, "/api/v2/cob?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z&cpf=12345678909"+
		"&status=ATIVA&locationPresente=true&paginacao.paginaAtual=1&paginacao.itensPorPagina=5", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	q := f.charges.listQ
	if q.AccountID != anaID || !q.From.Equal(from) || !q.To.Equal(from.Add(24*time.Hour)) || q.CPF != "12345678909" ||
		q.CNPJ != "" || q.Status != pix.CobActive || q.LocationPresent == nil || !*q.LocationPresent || q.Limit != 5 || q.Offset != 5 {
		t.Errorf("query = %+v", q)
	}
	var v struct {
		Parametros struct {
			CPF              string `json:"cpf"`
			Status           string `json:"status"`
			LocationPresente *bool  `json:"locationPresente"`
			Paginacao        struct {
				QuantidadeDePaginas int `json:"quantidadeDePaginas"`
			} `json:"paginacao"`
		} `json:"parametros"`
		Cobs []struct {
			TxID          string `json:"txid"`
			PixCopiaECola string `json:"pixCopiaECola"`
			Loc           struct {
				ID int64 `json:"id"`
			} `json:"loc"`
		} `json:"cobs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	p := v.Parametros
	if p.CPF != "12345678909" || p.Status != pix.CobActive || p.LocationPresente == nil || p.Paginacao.QuantidadeDePaginas != 3 {
		t.Errorf("parametros = %+v", p)
	}
	if len(v.Cobs) != 2 || v.Cobs[0].TxID != txID || v.Cobs[0].PixCopiaECola != "brcode:"+txID || v.Cobs[0].Loc.ID != 7 {
		t.Errorf("cobs = %+v", v.Cobs)
	}

	f = newFixture()
	rec = f.do(t, http.MethodGet, "/api/v2/cob?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z", "", true)
	if !strings.Contains(rec.Body.String(), `"cobs":[]`) || f.charges.listQ.Limit != 100 || f.charges.listQ.LocationPresent != nil {
		t.Errorf("empty list: %s, query %+v", rec.Body.String(), f.charges.listQ)
	}
}

func TestListCobInvalid(t *testing.T) {
	const window = "inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z"
	for name, query := range map[string]string{
		"no window":        "",
		"cpf and cnpj":     window + "&cpf=12345678909&cnpj=12345678000195",
		"locationPresente": window + "&locationPresente=talvez",
		"page":             window + "&paginacao.itensPorPagina=0",
	} {
		f := newFixture()
		wantProblem(t, f.do(t, http.MethodGet, "/api/v2/cob?"+query, "", true), http.StatusBadRequest, "CobConsultaInvalida")
		if f.charges.accountID != "" {
			t.Errorf("%s: listed anyway", name)
		}
	}
	f := newFixture()
	f.charges.err = fmt.Errorf("%w: status", cob.ErrInvalid)
	wantProblem(t, f.do(t, http.MethodGet, "/api/v2/cob?"+window+"&status=PAGA", "", true), http.StatusBadRequest, "CobConsultaInvalida")
	f.charges.err = errors.New("db down")
	wantProblem(t, f.do(t, http.MethodGet, "/api/v2/cob?"+window, "", true), http.StatusInternalServerError, "ErroInternoDoServidor")
	f = newFixture()
	f.charges.list = []cob.Charge{activeCharge()}
	f.charges.brErr = errors.New("no account")
	wantProblem(t, f.do(t, http.MethodGet, "/api/v2/cob?"+window, "", true), http.StatusInternalServerError, "ErroInternoDoServidor")
}

func TestListLoc(t *testing.T) {
	f := newFixture()
	f.charges.locs = []cob.Location{{ID: 7, Token: "tok7", TxID: txID, CreatedAt: created}, {ID: 8, Token: "tok8", CreatedAt: created}}
	f.charges.total = 2
	rec := f.do(t, http.MethodGet, "/api/v2/loc?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z&txIdPresente=false&tipoCob=cob"+
		"&paginacao.paginaAtual=0&paginacao.itensPorPagina=2", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if q := f.charges.locQ; q.AccountID != anaID || q.TxIDPresent == nil || *q.TxIDPresent || q.Limit != 2 || q.Offset != 0 {
		t.Errorf("query = %+v", q)
	}
	m := decodeJSON(t, rec)
	params := m["parametros"].(map[string]any)
	if params["txIdPresente"] != false || params["tipoCob"] != "cob" ||
		params["paginacao"].(map[string]any)["quantidadeDePaginas"].(float64) != 1 {
		t.Errorf("parametros = %v", params)
	}
	locs := m["loc"].([]any)
	if len(locs) != 2 || locs[0].(map[string]any)["txid"] != txID || locs[1].(map[string]any)["location"] != locBase+"tok8" {
		t.Errorf("loc = %v", locs)
	}
}

func TestListLocInvalid(t *testing.T) {
	const window = "inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z"
	for _, query := range []string{"", window + "&txIdPresente=x", window + "&tipoCob=cobr"} {
		f := newFixture()
		wantProblem(t, f.do(t, http.MethodGet, "/api/v2/loc?"+query, "", true), http.StatusBadRequest, "PayloadLocationConsultaInvalida")
	}
	f := newFixture()
	f.charges.locErr = fmt.Errorf("%w: page", cob.ErrInvalid)
	wantProblem(t, f.do(t, http.MethodGet, "/api/v2/loc?"+window, "", true), http.StatusBadRequest, "PayloadLocationConsultaInvalida")
	f.charges.locErr = errors.New("db down")
	wantProblem(t, f.do(t, http.MethodGet, "/api/v2/loc?"+window, "", true), http.StatusInternalServerError, "ErroInternoDoServidor")
}

func TestUnbindLoc(t *testing.T) {
	f := newFixture()
	rec := f.do(t, http.MethodDelete, "/api/v2/loc/7/txid", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if m := decodeJSON(t, rec); m["id"].(float64) != 7 || m["txid"] != nil || f.charges.unboundID != 7 {
		t.Errorf("loc = %v, unbound %d", m, f.charges.unboundID)
	}
	wantProblem(t, f.do(t, http.MethodDelete, "/api/v2/loc/x/txid", "", true), http.StatusNotFound, "PayloadLocationNaoEncontrado")
	f.charges.locErr = cob.ErrLocationNotFound
	wantProblem(t, f.do(t, http.MethodDelete, "/api/v2/loc/9/txid", "", true), http.StatusNotFound, "PayloadLocationNaoEncontrado")
}

func TestPatchCobInvalid(t *testing.T) {
	tests := []struct{ name, body string }{
		{"other status", `{"status":"CONCLUIDA"}`},
		{"bad valor", `{"valor":{"original":"1.5"}}`},
		{"unknown field", `{"nope":true}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture()
			wantProblem(t, f.do(t, http.MethodPatch, "/api/v2/cob/"+txID, tt.body, true), http.StatusBadRequest, "CobOperacaoInvalida")
		})
	}
}

func TestGetCobWithPix(t *testing.T) {
	f := newFixture()
	f.charges.charge.Status = pix.CobConcluded
	finished := time.Date(2026, 3, 1, 12, 5, 0, 0, time.FixedZone("BRT", -3*3600))
	f.charges.charge.Paid = []payment.Payment{
		{EndToEndID: "E1234567820260301000000000000001", TxID: txID, AmountCents: 1250, Message: "obrigado", FinishedAt: finished,
			Counterparty: payment.Payee{Name: "Bruno", TaxID: "12345678909"}},
		{EndToEndID: "E1234567820260301000000000000002", TxID: txID, AmountCents: 5, FinishedAt: finished,
			Counterparty: payment.Payee{Name: "Loja", TaxID: "12345678000195"}},
		{EndToEndID: "E1234567820260301000000000000003", TxID: txID, AmountCents: 100, FinishedAt: finished},
	}
	rec := f.do(t, http.MethodGet, "/api/v2/cob/"+txID, "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	var v struct {
		Status string `json:"status"`
		Pix    []struct {
			EndToEndID  string            `json:"endToEndId"`
			TxID        string            `json:"txid"`
			Valor       string            `json:"valor"`
			Horario     string            `json:"horario"`
			InfoPagador string            `json:"infoPagador"`
			Pagador     map[string]string `json:"pagador"`
		} `json:"pix"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.Status != pix.CobConcluded || len(v.Pix) != 3 {
		t.Fatalf("status, pix = %q, %+v", v.Status, v.Pix)
	}
	p := v.Pix[0]
	if p.EndToEndID != "E1234567820260301000000000000001" || p.TxID != txID || p.Valor != "12.50" || p.InfoPagador != "obrigado" {
		t.Errorf("pix[0] = %+v", p)
	}
	if p.Horario != "2026-03-01T15:05:00Z" {
		t.Errorf("horario = %q, want UTC", p.Horario)
	}
	if p.Pagador["cpf"] != "12345678909" || p.Pagador["cnpj"] != "" || p.Pagador["nome"] != "Bruno" {
		t.Errorf("pagador with CPF = %v", p.Pagador)
	}
	if q := v.Pix[1]; q.Pagador["cnpj"] != "12345678000195" || q.Pagador["cpf"] != "" || q.Valor != "0.05" {
		t.Errorf("pix[1] = %+v", q)
	}
	if v.Pix[2].Pagador != nil {
		t.Errorf("pagador without counterparty = %v, want absent", v.Pix[2].Pagador)
	}
}

func TestPostLoc(t *testing.T) {
	f := newFixture()
	rec := f.do(t, http.MethodPost, "/api/v2/loc", `{"tipoCob":"cob"}`, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	m := decodeJSON(t, rec)
	if m["id"].(float64) != 7 || m["location"] != locBase+"tok7" || m["tipoCob"] != "cob" {
		t.Errorf("loc = %v", m)
	}
	if _, ok := m["txid"]; ok {
		t.Errorf("txid present on a free location: %v", m)
	}
	if f.charges.accountID != anaID {
		t.Errorf("account = %q", f.charges.accountID)
	}
}

func TestPostLocInvalid(t *testing.T) {
	tests := []struct{ name, body string }{
		{"cobr", `{"tipoCob":"cobr"}`},
		{"empty", `{}`},
		{"unknown field", `{"tipoCob":"cob","x":1}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture()
			wantProblem(t, f.do(t, http.MethodPost, "/api/v2/loc", tt.body, true), http.StatusBadRequest, "PayloadLocationOperacaoInvalida")
		})
	}
}

func TestLocErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		kind   string
	}{
		{"location not found", cob.ErrLocationNotFound, http.StatusNotFound, "PayloadLocationNaoEncontrado"},
		{"invalid", cob.ErrInvalid, http.StatusBadRequest, "PayloadLocationOperacaoInvalida"},
		{"account not active", ledger.ErrAccountNotActive, http.StatusBadRequest, "PayloadLocationOperacaoInvalida"},
		{"account not found", ledger.ErrAccountNotFound, http.StatusForbidden, "AcessoNegado"},
		{"other", errors.New("db down"), http.StatusInternalServerError, "ErroInternoDoServidor"},
	}
	for _, tt := range tests {
		t.Run("POST "+tt.name, func(t *testing.T) {
			f := newFixture()
			f.charges.locErr = tt.err
			wantProblem(t, f.do(t, http.MethodPost, "/api/v2/loc", `{"tipoCob":"cob"}`, true), tt.status, tt.kind)
		})
		t.Run("GET "+tt.name, func(t *testing.T) {
			f := newFixture()
			f.charges.locErr = tt.err
			wantProblem(t, f.do(t, http.MethodGet, "/api/v2/loc/7", "", true), tt.status, tt.kind)
		})
	}
}

func TestGetLoc(t *testing.T) {
	f := newFixture()
	f.charges.loc.TxID = txID
	rec := f.do(t, http.MethodGet, "/api/v2/loc/7", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	m := decodeJSON(t, rec)
	if m["id"].(float64) != 7 || m["txid"] != txID || m["location"] != locBase+"tok7" || m["tipoCob"] != "cob" {
		t.Errorf("loc = %v", m)
	}
	if f.charges.locID != 7 {
		t.Errorf("id asked = %d", f.charges.locID)
	}
}

func TestGetLocNotANumber(t *testing.T) {
	f := newFixture()
	wantProblem(t, f.do(t, http.MethodGet, "/api/v2/loc/abc", "", true), http.StatusNotFound, "PayloadLocationNaoEncontrado")
}

func TestListPix(t *testing.T) {
	from := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	f := newFixture()
	f.payments.list = []payment.Payment{{EndToEndID: "E1234567820260301000000000000001", TxID: txID, AmountCents: 300, FinishedAt: from}}
	f.payments.total = 21
	path := "/api/v2/pix?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z&txid=" + txID +
		"&paginacao.paginaAtual=2&paginacao.itensPorPagina=10"
	rec := f.do(t, http.MethodGet, path, "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	want := payment.ReceivedQuery{AccountID: anaID, From: from, To: to, TxID: txID, Limit: 10, Offset: 20}
	if q := f.payments.q; q.PayerTaxID != "" || q.TxIDPresent != nil || q.ReturnPresent != nil {
		t.Errorf("filters without asking = %+v", q)
	}
	if q := f.payments.q; q.AccountID != want.AccountID || !q.From.Equal(from) || !q.To.Equal(to) ||
		q.TxID != want.TxID || q.Limit != want.Limit || q.Offset != want.Offset {
		t.Errorf("query = %+v, want %+v", q, want)
	}
	var v struct {
		Parametros struct {
			Inicio    time.Time `json:"inicio"`
			Fim       time.Time `json:"fim"`
			TxID      string    `json:"txid"`
			Paginacao struct {
				PaginaAtual            int `json:"paginaAtual"`
				ItensPorPagina         int `json:"itensPorPagina"`
				QuantidadeDePaginas    int `json:"quantidadeDePaginas"`
				QuantidadeTotalDeItens int `json:"quantidadeTotalDeItens"`
			} `json:"paginacao"`
		} `json:"parametros"`
		Pix []struct {
			EndToEndID string `json:"endToEndId"`
			Valor      string `json:"valor"`
		} `json:"pix"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	pg := v.Parametros.Paginacao
	if pg.PaginaAtual != 2 || pg.ItensPorPagina != 10 || pg.QuantidadeDePaginas != 3 || pg.QuantidadeTotalDeItens != 21 {
		t.Errorf("paginacao = %+v", pg)
	}
	if !v.Parametros.Inicio.Equal(from) || !v.Parametros.Fim.Equal(to) || v.Parametros.TxID != txID {
		t.Errorf("parametros = %+v", v.Parametros)
	}
	if len(v.Pix) != 1 || v.Pix[0].EndToEndID != "E1234567820260301000000000000001" || v.Pix[0].Valor != "3.00" {
		t.Errorf("pix = %+v", v.Pix)
	}
}

func TestListPixFilters(t *testing.T) {
	f := newFixture()
	f.payments.list = []payment.Payment{{EndToEndID: "E1234567820260301000000000000001", ReceivedKey: anaKey, AmountCents: 300}}
	rec := f.do(t, http.MethodGet, "/api/v2/pix?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z&cnpj=12345678000195"+
		"&txIdPresente=true&devolucaoPresente=false", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	q := f.payments.q
	if q.PayerTaxID != "12345678000195" || q.TxIDPresent == nil || !*q.TxIDPresent || q.ReturnPresent == nil || *q.ReturnPresent {
		t.Errorf("query = %+v", q)
	}
	m := decodeJSON(t, rec)
	params := m["parametros"].(map[string]any)
	if params["cnpj"] != "12345678000195" || params["txIdPresente"] != true || params["devolucaoPresente"] != false {
		t.Errorf("parametros = %v", params)
	}
	if got := m["pix"].([]any)[0].(map[string]any)["chave"]; got != anaKey {
		t.Errorf("chave = %v", got)
	}
}

func TestListPixEmpty(t *testing.T) {
	f := newFixture()
	rec := f.do(t, http.MethodGet, "/api/v2/pix?inicio=2026-03-01T00:00:00Z&fim=2026-03-01T00:00:01Z", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if q := f.payments.q; q.Limit != 100 || q.Offset != 0 || q.TxID != "" {
		t.Errorf("default query = %+v", q)
	}
	if !strings.Contains(rec.Body.String(), `"pix":[]`) {
		t.Errorf("body %s, want pix []", rec.Body.String())
	}
	m := decodeJSON(t, rec)
	pg := m["parametros"].(map[string]any)["paginacao"].(map[string]any)
	if pg["quantidadeDePaginas"].(float64) != 1 || pg["quantidadeTotalDeItens"].(float64) != 0 {
		t.Errorf("paginacao = %v", pg)
	}
}

func TestListPixInvalid(t *testing.T) {
	const window = "inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z"
	tests := []struct{ name, query string }{
		{"missing inicio", "fim=2026-03-02T00:00:00Z"},
		{"missing fim", "inicio=2026-03-01T00:00:00Z"},
		{"inicio not RFC 3339", "inicio=2026-03-01&fim=2026-03-02T00:00:00Z"},
		{"fim before inicio", "inicio=2026-03-02T00:00:00Z&fim=2026-03-01T00:00:00Z"},
		{"fim equal to inicio", "inicio=2026-03-01T00:00:00Z&fim=2026-03-01T00:00:00Z"},
		{"zero itensPorPagina", window + "&paginacao.itensPorPagina=0"},
		{"itensPorPagina above 1000", window + "&paginacao.itensPorPagina=1001"},
		{"negative paginaAtual", window + "&paginacao.paginaAtual=-1"},
		{"paginaAtual not a number", window + "&paginacao.paginaAtual=x"},
		{"itensPorPagina not a number", window + "&paginacao.itensPorPagina=dez"},
		{"paginaAtual above the limit", window + "&paginacao.paginaAtual=1000001"},
		{"huge paginaAtual", window + "&paginacao.paginaAtual=9223372036854775807"},
		{"cpf and cnpj", window + "&cpf=12345678909&cnpj=12345678000195"},
		{"txIdPresente", window + "&txIdPresente=sim"},
		{"devolucaoPresente", window + "&devolucaoPresente=2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture()
			wantProblem(t, f.do(t, http.MethodGet, "/api/v2/pix?"+tt.query, "", true), http.StatusBadRequest, "PixConsultaInvalida")
		})
	}
}

func TestListPixError(t *testing.T) {
	f := newFixture()
	f.payments.err = errors.New("db down")
	rec := f.do(t, http.MethodGet, "/api/v2/pix?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z", "", true)
	wantProblem(t, rec, http.StatusInternalServerError, "ErroInternoDoServidor")
}

func TestListPixAtPageLimit(t *testing.T) {
	f := newFixture()
	rec := f.do(t, http.MethodGet, "/api/v2/pix?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z"+
		"&paginacao.paginaAtual=1000000&paginacao.itensPorPagina=1000", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if f.payments.q.Offset != 1_000_000_000 {
		t.Errorf("offset = %d", f.payments.q.Offset)
	}
}

func TestListPixInvalidQueryFromService(t *testing.T) {
	f := newFixture()
	f.payments.err = fmt.Errorf("%w: offset", payment.ErrInvalid)
	rec := f.do(t, http.MethodGet, "/api/v2/pix?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z", "", true)
	wantProblem(t, rec, http.StatusBadRequest, "PixConsultaInvalida")
}

func TestGetPix(t *testing.T) {
	f := newFixture()
	f.payments.one = payment.Payment{EndToEndID: "E1234567820260301000000000000009", AmountCents: 4200, FinishedAt: created,
		Counterparty: payment.Payee{TaxID: "12345678909"}}
	rec := f.do(t, http.MethodGet, "/api/v2/pix/E1234567820260301000000000000009", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	m := decodeJSON(t, rec)
	if m["endToEndId"] != "E1234567820260301000000000000009" || m["valor"] != "42.00" || m["pagador"].(map[string]any)["cpf"] != "12345678909" {
		t.Errorf("pix = %v", m)
	}
	if _, ok := m["txid"]; ok {
		t.Errorf("txid present without one: %v", m)
	}
	if _, ok := m["chave"]; ok {
		t.Errorf("chave present without one: %v", m)
	}
	if f.payments.e2eID != "E1234567820260301000000000000009" {
		t.Errorf("e2eid asked = %q", f.payments.e2eID)
	}
}

func TestGetPixErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		kind   string
	}{
		{"not found", payment.ErrPaymentNotFound, http.StatusNotFound, "PixNaoEncontrado"},
		{"other", errors.New("db down"), http.StatusInternalServerError, "ErroInternoDoServidor"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture()
			f.payments.oneEr = tt.err
			wantProblem(t, f.do(t, http.MethodGet, "/api/v2/pix/E1234567820260301000000000000009", "", true), tt.status, tt.kind)
		})
	}
}

func TestLocationPayload(t *testing.T) {
	f := newFixture()
	f.charges.payload = "eyJhbGciOiJQUzI1NiJ9.e30.sig"
	rec := f.do(t, http.MethodGet, "/qr/v2/cob/tok7", "", false)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/jose" {
		t.Errorf("Content-Type = %q", ct)
	}
	if rec.Body.String() != f.charges.payload {
		t.Errorf("body = %q", rec.Body.String())
	}
	if f.charges.token != "tok7" {
		t.Errorf("token = %q", f.charges.token)
	}
}

func TestLocationPayloadErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		kind   string
	}{
		{"location not found", cob.ErrLocationNotFound, http.StatusNotFound, "CobPayloadNaoEncontrado"},
		{"charge not found", fmt.Errorf("payload: %w", cob.ErrNotFound), http.StatusNotFound, "CobPayloadNaoEncontrado"},
		{"other", errors.New("db down"), http.StatusInternalServerError, "ErroInternoDoServidor"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture()
			f.charges.payloadErr = tt.err
			wantProblem(t, f.do(t, http.MethodGet, "/qr/v2/cob/tok7", "", false), tt.status, tt.kind)
		})
	}
}

func TestJWKS(t *testing.T) {
	f := newFixture()
	rec := f.do(t, http.MethodGet, "/qr/v2/jwks", "", false)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"keys":[]}` {
		t.Errorf("status, body = %d, %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
}

func TestUnknownRoute(t *testing.T) {
	f := newFixture()
	for _, path := range []string{"/api/v2/cobr/" + txID, "/"} {
		t.Run(path, func(t *testing.T) {
			wantProblem(t, f.do(t, http.MethodGet, path, "", true), http.StatusNotFound, "NaoEncontrado")
		})
	}
}

func TestServerOverHTTP(t *testing.T) {
	f := newFixture()
	srv := httptest.NewServer(f.h)
	defer srv.Close()
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v2/cob", strings.NewReader(cobBodyJSON))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(AccountHeader, anaID)
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status = %d; body %s", res.StatusCode, b)
	}
	if f.charges.in.LocationID != 7 || f.charges.txID != "" {
		t.Errorf("input = %+v, txid %q", f.charges.in, f.charges.txID)
	}
}

func (p *fakePayments) ReturnsOf(context.Context, ...string) ([]payment.Payment, error) {
	return nil, nil
}

func (p *fakePayments) Return(context.Context, payment.ReturnInput) (payment.Payment, error) {
	return payment.Payment{}, payment.ErrNotReturnable
}
