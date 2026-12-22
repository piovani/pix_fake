package pixapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"pixfake/wallet/internal/cob"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pix"
)

func (f *fakeCharges) CreateDue(_ context.Context, accountID, txID string, in cob.DueInput) (cob.Charge, error) {
	f.accountID, f.txID, f.dueIn = accountID, txID, in
	return f.charge, f.err
}

func (f *fakeCharges) ReviseDue(_ context.Context, accountID, txID string, r cob.DueRevision) (cob.Charge, error) {
	f.accountID, f.txID, f.dueRev = accountID, txID, r
	return f.charge, f.err
}

func (f *fakeCharges) GetDue(_ context.Context, accountID, txID string) (cob.Charge, error) {
	f.accountID, f.txID = accountID, txID
	return f.charge, f.err
}

func (f *fakeCharges) GetDueRevision(_ context.Context, accountID, txID string, revision int) (cob.Charge, error) {
	f.accountID, f.txID, f.revision = accountID, txID, revision
	return f.charge, f.err
}

func (f *fakeCharges) NewDueLocation(_ context.Context, accountID string) (cob.Location, error) {
	f.accountID, f.dueLocation = accountID, true
	l := f.loc
	l.Kind = cob.KindCobV
	return l, f.locErr
}

func (f *fakeCharges) DuePayload(_ context.Context, token, dpp, codMun string) (string, error) {
	f.token, f.dpp, f.codMun = token, dpp, codMun
	return f.payload, f.payloadErr
}

func (f *fakeCharges) Receiver(_ context.Context, c cob.Charge) (pix.Recebedor, error) {
	return pix.Recebedor{Nome: "Ana", CPF: "12345678900", Cidade: "SAO PAULO"}, nil
}

const cobvBodyJSON = `{
	"calendario": {"dataDeVencimento": "2026-03-10", "validadeAposVencimento": 5},
	"devedor": {"cpf": "12345678909", "nome": "Bruno", "email": "bruno@example.com", "cidade": "Recife", "uf": "PE"},
	"loc": {"id": 7},
	"valor": {"original": "100.00", "multa": {"modalidade": 2, "valorPerc": "2.00"},
		"juros": {"modalidade": 2, "valorPerc": "0.10"}, "abatimento": {"modalidade": 1, "valorPerc": "5.00"},
		"desconto": {"modalidade": 1, "descontoDataFixa": [{"data": "2026-03-05", "valorPerc": "3.00"}]}},
	"chave": "ana@example.com",
	"solicitacaoPagador": "nota 7"
}`

func dueCharge() cob.Charge {
	c := activeCharge()
	c.Kind, c.Editable, c.Expiration, c.AmountCents = cob.KindCobV, false, 0, 10000
	c.Location.Kind = cob.KindCobV
	c.DueDate, c.ValidityAfterDue = time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC), 5
	c.Terms = pix.DueTerms{Multa: &pix.DueTerm{Modalidade: 2, ValorPerc: "2.00"}}
	return c
}

func TestPutCobV(t *testing.T) {
	f := newFixture()
	f.charges.charge = dueCharge()
	rec := f.do(t, http.MethodPut, "/api/v2/cobv/"+txID, cobvBodyJSON, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	in := f.charges.dueIn
	if !in.DueDate.Equal(time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)) || in.ValidityAfterDue == nil || *in.ValidityAfterDue != 5 ||
		in.AmountCents != 10000 || in.Key != anaKey || in.LocationID != 7 || in.PayerRequest != "nota 7" {
		t.Errorf("input = %+v", in)
	}
	if in.Debtor == nil || in.Debtor.Email != "bruno@example.com" || in.Debtor.UF != "PE" {
		t.Errorf("devedor = %+v", in.Debtor)
	}
	tm := in.Terms
	if tm.Multa == nil || tm.Multa.ValorPerc != "2.00" || tm.Juros == nil || tm.Juros.Modalidade != 2 || tm.Abatimento == nil ||
		tm.Desconto == nil || len(tm.Desconto.DescontoDataFixa) != 1 || tm.Desconto.DescontoDataFixa[0].Data != "2026-03-05" {
		t.Errorf("terms = %+v", tm)
	}

	var v struct {
		Calendario struct {
			DataDeVencimento       string `json:"dataDeVencimento"`
			ValidadeAposVencimento int    `json:"validadeAposVencimento"`
		} `json:"calendario"`
		Loc struct {
			TipoCob string `json:"tipoCob"`
		} `json:"loc"`
		Recebedor *pix.Recebedor `json:"recebedor"`
		Valor     struct {
			Original string       `json:"original"`
			Multa    *pix.DueTerm `json:"multa"`
		} `json:"valor"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.Calendario.DataDeVencimento != "2026-03-10" || v.Calendario.ValidadeAposVencimento != 5 || v.Loc.TipoCob != "cobv" ||
		v.Valor.Original != "100.00" || v.Valor.Multa == nil || v.Valor.Multa.Modalidade != 2 || v.Status != pix.CobActive ||
		v.Recebedor == nil {
		t.Errorf("view = %+v", v)
	}
}

func TestPutCobVInvalid(t *testing.T) {
	tests := map[string]string{
		"no due date":     `{"devedor":{"cpf":"12345678909","nome":"B"},"valor":{"original":"1.00"},"chave":"a@b.c"}`,
		"no debtor":       `{"calendario":{"dataDeVencimento":"2026-03-10"},"valor":{"original":"1.00"},"chave":"a@b.c"}`,
		"bad date":        `{"calendario":{"dataDeVencimento":"10/03/2026"},"devedor":{"cpf":"12345678909","nome":"B"},"valor":{"original":"1.00"},"chave":"a@b.c"}`,
		"bad amount":      `{"calendario":{"dataDeVencimento":"2026-03-10"},"devedor":{"cpf":"12345678909","nome":"B"},"valor":{"original":"1"},"chave":"a@b.c"}`,
		"status":          `{"calendario":{"dataDeVencimento":"2026-03-10"},"devedor":{"cpf":"12345678909","nome":"B"},"valor":{"original":"1.00"},"chave":"a@b.c","status":"ATIVA"}`,
		"expiracao field": `{"calendario":{"dataDeVencimento":"2026-03-10","expiracao":10},"devedor":{"cpf":"12345678909","nome":"B"},"valor":{"original":"1.00"},"chave":"a@b.c"}`,
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			wantProblem(t, f.do(t, http.MethodPut, "/api/v2/cobv/"+txID, body, true), http.StatusBadRequest, "CobVOperacaoInvalida")
		})
	}
}

func TestCobVErrors(t *testing.T) {
	tests := []struct {
		err    error
		status int
		kind   string
	}{
		{cob.ErrNotFound, http.StatusNotFound, "CobVNaoEncontrada"},
		{fmt.Errorf("%w: x", cob.ErrInvalid), http.StatusBadRequest, "CobVOperacaoInvalida"},
		{cob.ErrLocationNotFound, http.StatusBadRequest, "CobVOperacaoInvalida"},
		{ledger.ErrAccountNotActive, http.StatusBadRequest, "CobVOperacaoInvalida"},
		{ledger.ErrAccountNotFound, http.StatusForbidden, "AcessoNegado"},
		{errors.New("db down"), http.StatusInternalServerError, "ErroInternoDoServidor"},
	}
	for _, tt := range tests {
		t.Run(tt.kind+" "+tt.err.Error(), func(t *testing.T) {
			f := newFixture()
			f.charges.err = tt.err
			wantProblem(t, f.do(t, http.MethodGet, "/api/v2/cobv/"+txID, "", true), tt.status, tt.kind)
		})
	}
}

func TestPatchCobV(t *testing.T) {
	f := newFixture()
	f.charges.charge = dueCharge()
	body := `{"calendario":{"dataDeVencimento":"2026-03-12"},"valor":{"original":"90.00","juros":{"modalidade":1,"valorPerc":"0.50"}}}`
	if rec := f.do(t, http.MethodPatch, "/api/v2/cobv/"+txID, body, true); rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	r := f.charges.dueRev
	if r.DueDate == nil || r.DueDate.Day() != 12 || r.AmountCents == nil || *r.AmountCents != 9000 || r.Juros == nil ||
		r.Multa != nil || r.Remove {
		t.Errorf("revision = %+v", r)
	}

	f = newFixture()
	f.charges.charge = dueCharge()
	if rec := f.do(t, http.MethodPatch, "/api/v2/cobv/"+txID, `{"status":"REMOVIDA_PELO_USUARIO_RECEBEDOR"}`, true); rec.Code != http.StatusOK ||
		!f.charges.dueRev.Remove {
		t.Fatalf("remove: status %d, %+v", rec.Code, f.charges.dueRev)
	}
	wantProblem(t, f.do(t, http.MethodPatch, "/api/v2/cobv/"+txID, `{"status":"ATIVA"}`, true), http.StatusBadRequest, "CobVOperacaoInvalida")
}

func TestGetCobVRevision(t *testing.T) {
	f := newFixture()
	f.charges.charge = dueCharge()
	if rec := f.do(t, http.MethodGet, "/api/v2/cobv/"+txID+"?revisao=2", "", true); rec.Code != http.StatusOK || f.charges.revision != 2 {
		t.Fatalf("status %d, revision %d", rec.Code, f.charges.revision)
	}
	wantProblem(t, f.do(t, http.MethodGet, "/api/v2/cobv/"+txID+"?revisao=x", "", true), http.StatusBadRequest, "CobVConsultaInvalida")
}

func TestListCobV(t *testing.T) {
	f := newFixture()
	f.charges.list, f.charges.total = []cob.Charge{dueCharge()}, 1
	rec := f.do(t, http.MethodGet, "/api/v2/cobv?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z&status=ATIVA", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if f.charges.listQ.Kind != cob.KindCobV || f.charges.listQ.Status != "ATIVA" {
		t.Errorf("query = %+v", f.charges.listQ)
	}
	var out struct {
		Cobs []struct {
			Calendario struct {
				DataDeVencimento string `json:"dataDeVencimento"`
			} `json:"calendario"`
		} `json:"cobs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Cobs) != 1 || out.Cobs[0].Calendario.DataDeVencimento != "2026-03-10" {
		t.Fatalf("list = %s, %v", rec.Body.String(), err)
	}
	wantProblem(t, f.do(t, http.MethodGet, "/api/v2/cobv?inicio=x", "", true), http.StatusBadRequest, "CobVConsultaInvalida")

	f = newFixture()
	f.do(t, http.MethodGet, "/api/v2/cob?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z", "", true)
	if f.charges.listQ.Kind != cob.KindCob {
		t.Errorf("GET /cob listed kind %q", f.charges.listQ.Kind)
	}
}

func TestPostLocCobV(t *testing.T) {
	f := newFixture()
	rec := f.do(t, http.MethodPost, "/api/v2/loc", `{"tipoCob":"cobv"}`, true)
	if rec.Code != http.StatusCreated || !f.charges.dueLocation {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if m := decodeJSON(t, rec); m["tipoCob"] != "cobv" {
		t.Errorf("loc = %v", m)
	}
	f.do(t, http.MethodGet, "/api/v2/loc?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z&tipoCob=cobv", "", true)
	if f.charges.locQ.Kind != cob.KindCobV {
		t.Errorf("location query = %+v", f.charges.locQ)
	}
}

func TestDueLocationPayload(t *testing.T) {
	f := newFixture()
	f.charges.payload = "a.b.c"
	rec := f.do(t, http.MethodGet, "/qr/v2/cobv/tok7?DPP=2026-03-11&codMun=3550308", "", false)
	if rec.Code != http.StatusOK || rec.Body.String() != "a.b.c" || rec.Header().Get("Content-Type") != "application/jose" {
		t.Fatalf("status %d, %q", rec.Code, rec.Body.String())
	}
	if f.charges.token != "tok7" || f.charges.dpp != "2026-03-11" || f.charges.codMun != "3550308" {
		t.Errorf("asked %q %q %q", f.charges.token, f.charges.dpp, f.charges.codMun)
	}
	if len(f.accounts.asked) != 0 {
		t.Errorf("accounts asked %v on a public route", f.accounts.asked)
	}

	for err, want := range map[error]string{
		cob.ErrLocationNotFound:                                "CobPayloadNaoEncontrado",
		fmt.Errorf("%w: DPP before today", cob.ErrPaymentDate): "CobPayloadOperacaoInvalida",
		errors.New("db down"):                                  "ErroInternoDoServidor",
	} {
		f.charges.payloadErr = err
		rec := f.do(t, http.MethodGet, "/qr/v2/cobv/tok7", "", false)
		status := map[string]int{"CobPayloadNaoEncontrado": 404, "CobPayloadOperacaoInvalida": 400, "ErroInternoDoServidor": 500}[want]
		wantProblem(t, rec, status, want)
	}
}
