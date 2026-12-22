package pixapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/automatic"
	"pixfake/wallet/internal/pix"
)

type fakeRecurrences struct {
	rec      automatic.Recurrence
	requests []automatic.RecurrenceRequest
	request  automatic.RecurrenceRequest
	charge   automatic.RecurringCharge
	list     []automatic.Recurrence
	charges  []automatic.RecurringCharge
	total    int
	err      error

	in       automatic.RecurrenceInput
	reqIn    automatic.RequestInput
	chargeIn automatic.ChargeInput
	txID     string
	recQ     automatic.RecurrenceQuery
	chargeQ  automatic.ChargeQuery
	called   bool
}

func (f *fakeRecurrences) CreateRecurrence(_ context.Context, _ string, in automatic.RecurrenceInput) (automatic.Recurrence, error) {
	f.in, f.called = in, true
	return f.rec, f.err
}

func (f *fakeRecurrences) Recurrence(context.Context, string, string) (automatic.Recurrence, []automatic.RecurrenceRequest, error) {
	f.called = true
	return f.rec, f.requests, f.err
}

func (f *fakeRecurrences) Recurrences(_ context.Context, q automatic.RecurrenceQuery) ([]automatic.Recurrence, int, error) {
	f.recQ, f.called = q, true
	return f.list, f.total, f.err
}

func (f *fakeRecurrences) CancelRecurrence(context.Context, string, string) (automatic.Recurrence, error) {
	f.called = true
	return f.rec, f.err
}

func (f *fakeRecurrences) CreateRequest(_ context.Context, _ string, in automatic.RequestInput) (automatic.RecurrenceRequest, automatic.Recurrence, error) {
	f.reqIn, f.called = in, true
	return f.request, f.rec, f.err
}

func (f *fakeRecurrences) Request(context.Context, string, string) (automatic.RecurrenceRequest, automatic.Recurrence, error) {
	f.called = true
	return f.request, f.rec, f.err
}

func (f *fakeRecurrences) CreateCharge(_ context.Context, _, txID string, in automatic.ChargeInput) (automatic.RecurringCharge, error) {
	f.txID, f.chargeIn, f.called = txID, in, true
	return f.charge, f.err
}

func (f *fakeRecurrences) Charge(context.Context, string, string) (automatic.RecurringCharge, error) {
	f.called = true
	return f.charge, f.err
}

func (f *fakeRecurrences) Charges(_ context.Context, q automatic.ChargeQuery) ([]automatic.RecurringCharge, int, error) {
	f.chargeQ, f.called = q, true
	return f.charges, f.total, f.err
}

func (f *fakeRecurrences) CancelCharge(context.Context, string, string) (automatic.RecurringCharge, error) {
	f.called = true
	return f.charge, f.err
}

func sampleRecurrence() automatic.Recurrence {
	return automatic.Recurrence{
		ID: "RR12345678202603010000000000A", AccountID: anaID, Status: "CRIADA", DebtorTaxID: "12345678909", DebtorName: "Bruno",
		Contract: "c1", Object: "plano", Frequency: "MENSAL", FirstDate: "2026-04-01", FinalDate: "2027-04-01", AmountCents: 1050,
		RetryPolicy: "PERMITE_3R_7D", Agreement: "conv", CreditorName: "Ana", CreditorTaxID: "12345678000199",
		PayerISPB: "99999999", PayerTaxID: "98765432000100", PayerCity: "3550308", Journey: "JORNADA_3", JourneyTxID: txID,
		Closing: &automatic.Closing{By: "PAGADOR", Code: "SLDB", Detail: "x"},
		History: []automatic.Update{{Status: "CRIADA", At: created}},
	}
}

func sampleCharge() automatic.RecurringCharge {
	return automatic.RecurringCharge{
		TxID: txID, RecurrenceID: "RR123456782026030100000000001", Status: "ATIVA", DueDate: "2026-04-01", AmountCents: 1050, Info: "mensalidade",
		BusinessDayAdjust: true, Debtor: automatic.ChargeDebtor{Email: "a@b.c", City: "SP"},
		Receiver: pix.Party{Name: "Ana", TaxID: "12345678000199", Account: "123", AccountType: "CACC"}, RetryPolicy: "PERMITE_3R_7D",
		Closing:   &automatic.Closing{Rejection: true, Code: "AB09", Detail: "falha"},
		Attempts:  []automatic.Attempt{{EndToEndID: "E1234567820260301000000000000001", Date: "2026-04-01", Kind: "AGND", Status: "REJEITADA", Reason: "AM04", History: []automatic.Update{{Status: "REJEITADA", At: created}}}},
		CreatedAt: created, History: []automatic.Update{{Status: "ATIVA", At: created}},
	}
}

func recFixture() (*fixture, *fakeRecurrences) {
	f := newFixture()
	fr := &fakeRecurrences{rec: sampleRecurrence(), charge: sampleCharge(), request: automatic.RecurrenceRequest{
		ID: "SC12345678202603010000000000A", RecurrenceID: "RR123456782026030100000000001", Status: automatic.ReqRejected, Reason: "AC03", ExpiresAt: created,
		PayerISPB: "99999999", PayerTaxID: "12345678909", History: []automatic.Update{{Status: "REJEITADA", At: created}},
	}}
	f.h = checked(New(f.charges, f.payments, []byte(`{"keys":[]}`)).WithAccounts(f.accounts).WithRecurrences(fr).Handler())
	return f, fr
}

const (
	recJSON = `{"vinculo":{"contrato":"c1","objeto":"plano","devedor":{"cpf":"12345678909","nome":"Bruno"}},
		"calendario":{"dataInicial":"2026-04-01","periodicidade":"MENSAL"},"valor":{"valorRec":"10.50"},
		"politicaRetentativa":"PERMITE_3R_7D","recebedor":{"convenio":"conv"}}`
	rangeQ = "?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z"
)

func TestPostRec(t *testing.T) {
	f, fr := recFixture()
	rec := f.do(t, http.MethodPost, "/api/v2/rec", recJSON, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if fr.in.AmountCents != 1050 || fr.in.DebtorTaxID != "12345678909" || fr.in.Agreement != "conv" || fr.in.Frequency != "MENSAL" {
		t.Errorf("input = %+v", fr.in)
	}
	m := decodeJSON(t, rec)
	if m["idRec"] != "RR12345678202603010000000000A" || m["pagador"] == nil || m["encerramento"] == nil {
		t.Errorf("body = %v", m)
	}

	body := strings.Replace(recJSON, `"valorRec":"10.50"`, `"valorMinimoRecebedor":"5.00"`, 1)
	if rec := f.do(t, http.MethodPost, "/api/v2/rec", body, true); rec.Code != http.StatusCreated || fr.in.FloorCents != 500 {
		t.Errorf("floor: status %d, input %+v", rec.Code, fr.in)
	}
}

func TestPostRecInvalid(t *testing.T) {
	const cal = `"calendario":{"dataInicial":"2026-04-01","periodicidade":"MENSAL"}`
	tests := []struct{ name, body string }{
		{"malformed", `{`},
		{"unknown field", `{"x":1}`},
		{"no vinculo", `{` + cal + `}`},
		{"no devedor", `{"vinculo":{"contrato":"c"},` + cal + `}`},
		{"no calendario", `{"vinculo":{"contrato":"c","devedor":{"cpf":"1"}}}`},
		{"cpf and cnpj", `{"vinculo":{"contrato":"c","devedor":{"cpf":"1","cnpj":"2"}},` + cal + `}`},
		{"loc", `{"vinculo":{"contrato":"c","devedor":{"cpf":"1"}},` + cal + `,"loc":{"id":1}}`},
		{"ativacao", `{"vinculo":{"contrato":"c","devedor":{"cpf":"1"}},` + cal + `,"ativacao":{}}`},
		{"bad amount", `{"vinculo":{"contrato":"c","devedor":{"cpf":"1"}},` + cal + `,"valor":{"valorRec":"10"}}`},
		{"zero amount", `{"vinculo":{"contrato":"c","devedor":{"cpf":"1"}},` + cal + `,"valor":{"valorRec":"0.00"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fr := recFixture()
			wantProblem(t, f.do(t, http.MethodPost, "/api/v2/rec", tt.body, true), http.StatusBadRequest, recInvalid)
			if fr.called {
				t.Error("the service was called")
			}
		})
	}
}

func TestRecServiceErrors(t *testing.T) {
	tests := []struct {
		err    error
		status int
		name   string
	}{
		{automatic.ErrRecurrenceNotFound, http.StatusNotFound, "RecNaoEncontrada"},
		{automatic.ErrInvalid, http.StatusBadRequest, recInvalid},
		{automatic.ErrStatus, http.StatusBadRequest, recInvalid},
		{automatic.ErrUnavailable, http.StatusServiceUnavailable, "ServicoIndisponivel"},
		{errors.New("boom"), http.StatusInternalServerError, "ErroInternoDoServidor"},
	}
	calls := []struct{ method, path, body string }{
		{http.MethodPost, "/api/v2/rec", recJSON},
		{http.MethodGet, "/api/v2/rec/RR123456782026030100000000001", ""},
		{http.MethodPatch, "/api/v2/rec/RR123456782026030100000000001", `{"status":"CANCELADA"}`},
		{http.MethodGet, "/api/v2/rec" + rangeQ, ""},
	}
	for _, tt := range tests {
		for _, c := range calls {
			t.Run(tt.name+" "+c.method, func(t *testing.T) {
				f, fr := recFixture()
				fr.err = tt.err
				wantProblem(t, f.do(t, c.method, c.path, c.body, true), tt.status, tt.name)
			})
		}
	}
}

func TestGetRec(t *testing.T) {
	f, fr := recFixture()
	fr.requests = []automatic.RecurrenceRequest{fr.request}
	rec := f.do(t, http.MethodGet, "/api/v2/rec/RR123456782026030100000000001", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if s, _ := decodeJSON(t, rec)["solicitacao"].([]any); len(s) != 1 {
		t.Errorf("solicitacao = %v", s)
	}
	wantProblem(t, f.do(t, http.MethodGet, "/api/v2/rec/RR123456782026030100000000001?txid=x", "", true), http.StatusBadRequest, "RecConsultaInvalida")
}

func TestPatchRec(t *testing.T) {
	tests := []struct{ name, body string }{
		{"malformed", `{`},
		{"no status", `{}`},
		{"other status", `{"status":"APROVADA"}`},
		{"with vinculo", `{"status":"CANCELADA","vinculo":{}}`},
		{"with calendario", `{"status":"CANCELADA","calendario":{}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fr := recFixture()
			wantProblem(t, f.do(t, http.MethodPatch, "/api/v2/rec/RR123456782026030100000000001", tt.body, true), http.StatusBadRequest, recInvalid)
			if fr.called {
				t.Error("the service was called")
			}
		})
	}
	f, _ := recFixture()
	if rec := f.do(t, http.MethodPatch, "/api/v2/rec/RR123456782026030100000000001", `{"status":"CANCELADA"}`, true); rec.Code != http.StatusOK {
		t.Errorf("status = %d: %s", rec.Code, rec.Body)
	}
}

func TestListRec(t *testing.T) {
	f, fr := recFixture()
	fr.list, fr.total = []automatic.Recurrence{sampleRecurrence()}, 1
	rec := f.do(t, http.MethodGet, "/api/v2/rec"+rangeQ+"&cpf=12345678909&status=CRIADA&convenio=conv&paginacao.itensPorPagina=10", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if fr.recQ.DebtorTaxID != "12345678909" || fr.recQ.Status != "CRIADA" || fr.recQ.Agreement != "conv" || fr.recQ.Limit != 10 {
		t.Errorf("query = %+v", fr.recQ)
	}
	m := decodeJSON(t, rec)
	if recs, _ := m["recs"].([]any); len(recs) != 1 {
		t.Errorf("recs = %v", m["recs"])
	}
	if p := m["parametros"].(map[string]any); p["recebedor"] == nil {
		t.Errorf("parametros = %v", p)
	}

	// no recurrence has a location here
	fr.called = false
	rec = f.do(t, http.MethodGet, "/api/v2/rec"+rangeQ+"&locationPresente=true", "", true)
	if rec.Code != http.StatusOK || fr.called {
		t.Errorf("locationPresente=true: status %d, called %v", rec.Code, fr.called)
	}
	if recs, _ := decodeJSON(t, rec)["recs"].([]any); len(recs) != 0 {
		t.Errorf("recs = %v", recs)
	}
	if rec := f.do(t, http.MethodGet, "/api/v2/rec"+rangeQ+"&locationPresente=false", "", true); rec.Code != http.StatusOK || !fr.called {
		t.Errorf("locationPresente=false: status %d, called %v", rec.Code, fr.called)
	}
}

func TestListRecInvalid(t *testing.T) {
	for name, q := range map[string]string{
		"no range":     "",
		"cpf and cnpj": rangeQ + "&cpf=1&cnpj=2",
		"bad bool":     rangeQ + "&locationPresente=talvez",
		"bad page":     rangeQ + "&paginacao.paginaAtual=x",
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := recFixture()
			wantProblem(t, f.do(t, http.MethodGet, "/api/v2/rec"+q, "", true), http.StatusBadRequest, "RecConsultaInvalida")
		})
	}
}

const solicJSON = `{"idRec":"RR123456782026030100000000001","calendario":{"dataExpiracaoSolicitacao":"2026-03-10T12:00:00Z"},
	"destinatario":{"agencia":"1","conta":"2","cpf":"12345678909","ispbParticipante":"99999999"}}`

func TestPostSolicRec(t *testing.T) {
	f, fr := recFixture()
	rec := f.do(t, http.MethodPost, "/api/v2/solicrec", solicJSON, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if fr.reqIn.RecurrenceID != "RR123456782026030100000000001" || fr.reqIn.PayerTaxID != "12345678909" || fr.reqIn.PayerISPB != "99999999" ||
		!fr.reqIn.ExpiresAt.Equal(time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("input = %+v", fr.reqIn)
	}
	m := decodeJSON(t, rec)
	if m["recPayload"] == nil || m["encerramento"] == nil {
		t.Errorf("body = %v", m)
	}
}

func TestPostSolicRecInvalid(t *testing.T) {
	tests := []struct{ name, body string }{
		{"malformed", `{`},
		{"no idRec", `{"calendario":{},"destinatario":{}}`},
		{"no calendario", `{"idRec":"RR123456782026030100000000001","destinatario":{}}`},
		{"no destinatario", `{"idRec":"RR123456782026030100000000001","calendario":{}}`},
		{"bad date", `{"idRec":"RR123456782026030100000000001","calendario":{"dataExpiracaoSolicitacao":"amanha"},"destinatario":{}}`},
		{"cpf and cnpj", `{"idRec":"RR123456782026030100000000001","calendario":{"dataExpiracaoSolicitacao":"2026-03-10T12:00:00Z"},"destinatario":{"cpf":"1","cnpj":"2"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fr := recFixture()
			wantProblem(t, f.do(t, http.MethodPost, "/api/v2/solicrec", tt.body, true), http.StatusBadRequest, solicRecInvalid)
			if fr.called {
				t.Error("the service was called")
			}
		})
	}
}

func TestPostSolicRecServiceErrors(t *testing.T) {
	tests := []struct {
		err    error
		status int
		name   string
	}{
		{automatic.ErrRecurrenceNotFound, http.StatusNotFound, "RecNaoEncontrada"},
		{automatic.ErrInvalid, http.StatusBadRequest, solicRecInvalid},
		{automatic.ErrStatus, http.StatusBadRequest, solicRecInvalid},
		{automatic.ErrUnavailable, http.StatusServiceUnavailable, "ServicoIndisponivel"},
		{errors.New("boom"), http.StatusInternalServerError, "ErroInternoDoServidor"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fr := recFixture()
			fr.err = tt.err
			wantProblem(t, f.do(t, http.MethodPost, "/api/v2/solicrec", solicJSON, true), tt.status, tt.name)
		})
	}
}

func TestGetSolicRec(t *testing.T) {
	f, fr := recFixture()
	rec := f.do(t, http.MethodGet, "/api/v2/solicrec/SC1", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	// a refusal with the payer's own code ends the recurrence only when it is not AP13 to AP15
	if decodeJSON(t, rec)["encerramento"] == nil {
		t.Error("AC03 should close")
	}
	fr.request.Reason = "AP13"
	if decodeJSON(t, f.do(t, http.MethodGet, "/api/v2/solicrec/SC1", "", true))["encerramento"] != nil {
		t.Error("AP13 should not close")
	}
	for _, err := range []error{automatic.ErrRequestNotFound, automatic.ErrRecurrenceNotFound} {
		fr.err = err
		wantProblem(t, f.do(t, http.MethodGet, "/api/v2/solicrec/SC1", "", true), http.StatusNotFound, "SolicRecNaoEncontrada")
	}
	fr.err = errors.New("boom")
	wantProblem(t, f.do(t, http.MethodGet, "/api/v2/solicrec/SC1", "", true), http.StatusInternalServerError, "ErroInternoDoServidor")
}

func TestIspbOf(t *testing.T) {
	if got := ispbOf(automatic.RecurrenceRequest{ID: "SC12345678202603010000000000A"}); got != "12345678" {
		t.Errorf("ispbOf = %q", got)
	}
	if got := ispbOf(automatic.RecurrenceRequest{ID: "SC1"}); got != "" {
		t.Errorf("short id: ispbOf = %q", got)
	}
}

func TestPessoaOf(t *testing.T) {
	if p := pessoaOf("12345678909", "A"); p.CPF == "" || p.CNPJ != "" {
		t.Errorf("cpf: %+v", p)
	}
	if p := pessoaOf("12345678000199", "A"); p.CNPJ == "" || p.CPF != "" {
		t.Errorf("cnpj: %+v", p)
	}
}

func TestValorOf(t *testing.T) {
	if v := valorOf(automatic.Recurrence{}); v != nil {
		t.Errorf("no amount: %+v", v)
	}
	if v := valorOf(automatic.Recurrence{FloorCents: 500}); v == nil || v.ValorMinimoRecebedor != "5.00" {
		t.Errorf("floor: %+v", v)
	}
	if c := closingOf(nil); c != nil {
		t.Errorf("nil closing: %+v", c)
	}
}

const cobrJSON = `{"idRec":"RR123456782026030100000000001","infoAdicional":"x","calendario":{"dataDeVencimento":"2026-04-01"},"valor":{"original":"10.50"},
	"ajusteDiaUtil":false,"devedor":{"email":"a@b.c","cidade":"SP"},
	"recebedor":{"agencia":"1","conta":"123","tipoConta":"CORRENTE"}}`

func TestCobRCreate(t *testing.T) {
	f, fr := recFixture()
	rec := f.do(t, http.MethodPut, "/api/v2/cobr/"+txID, cobrJSON, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	in := fr.chargeIn
	if fr.txID != txID || in.AmountCents != 1050 || in.BusinessDayAdjust || in.ReceiverAccountType != "CACC" || in.Debtor.City != "SP" {
		t.Errorf("txid %q, input = %+v", fr.txID, in)
	}
	m := decodeJSON(t, rec)
	if m["devedor"] == nil || m["encerramento"] == nil || len(m["tentativas"].([]any)) != 1 {
		t.Errorf("body = %v", m)
	}

	// POST has no txid and the adjustment defaults to true
	body := strings.Replace(strings.Replace(cobrJSON, `"ajusteDiaUtil":false,`, "", 1), `"devedor":{"email":"a@b.c","cidade":"SP"},`, "", 1)
	if rec := f.do(t, http.MethodPost, "/api/v2/cobr", body, true); rec.Code != http.StatusCreated || fr.txID != "" || !fr.chargeIn.BusinessDayAdjust {
		t.Errorf("post: status %d, txid %q, input %+v", rec.Code, fr.txID, fr.chargeIn)
	}
}

func TestCobRCreateInvalid(t *testing.T) {
	tests := []struct{ name, body string }{
		{"malformed", `{`},
		{"unknown field", `{"x":1}`},
		{"no idRec", strings.Replace(cobrJSON, `"idRec":"RR123456782026030100000000001",`, "", 1)},
		{"no calendario", strings.Replace(cobrJSON, `"calendario":{"dataDeVencimento":"2026-04-01"},`, "", 1)},
		{"no valor", strings.Replace(cobrJSON, `"valor":{"original":"10.50"},`, "", 1)},
		{"no recebedor", `{"idRec":"RR123456782026030100000000001","calendario":{},"valor":{"original":"1.00"}}`},
		{"bad amount", strings.Replace(cobrJSON, "10.50", "10,5", 1)},
		{"bad account type", strings.Replace(cobrJSON, "CORRENTE", "SALARIO", 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fr := recFixture()
			wantProblem(t, f.do(t, http.MethodPut, "/api/v2/cobr/"+txID, tt.body, true), http.StatusBadRequest, cobrInvalid)
			if fr.called {
				t.Error("the service was called")
			}
		})
	}
}

func TestCobRServiceErrors(t *testing.T) {
	tests := []struct {
		err    error
		status int
		name   string
	}{
		{automatic.ErrChargeNotFound, http.StatusNotFound, "CobRNaoEncontrado"},
		{automatic.ErrRecurrenceNotFound, http.StatusBadRequest, cobrInvalid},
		{automatic.ErrInvalid, http.StatusBadRequest, cobrInvalid},
		{automatic.ErrStatus, http.StatusBadRequest, cobrInvalid},
		{automatic.ErrDeadline, http.StatusBadRequest, cobrInvalid},
		{automatic.ErrUnavailable, http.StatusServiceUnavailable, "ServicoIndisponivel"},
		{errors.New("boom"), http.StatusInternalServerError, "ErroInternoDoServidor"},
	}
	calls := []struct{ method, path, body string }{
		{http.MethodPut, "/api/v2/cobr/" + txID, cobrJSON},
		{http.MethodGet, "/api/v2/cobr/" + txID, ""},
		{http.MethodPatch, "/api/v2/cobr/" + txID, `{"status":"CANCELADA"}`},
		{http.MethodGet, "/api/v2/cobr" + rangeQ, ""},
	}
	for _, tt := range tests {
		for _, c := range calls {
			t.Run(tt.name+" "+c.method, func(t *testing.T) {
				f, fr := recFixture()
				fr.err = tt.err
				wantProblem(t, f.do(t, c.method, c.path, c.body, true), tt.status, tt.name)
			})
		}
	}
}

func TestGetCobR(t *testing.T) {
	f, fr := recFixture()
	fr.charge.Paid = nil
	rec := f.do(t, http.MethodGet, "/api/v2/cobr/"+txID, "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	t0 := decodeJSON(t, rec)["tentativas"].([]any)[0].(map[string]any)
	if rej, _ := t0["rejeicao"].(map[string]any); rej["codigo"] != "AM04" || rej["descricao"] != "falha" {
		t.Errorf("rejeicao = %v", t0["rejeicao"])
	}
}

func TestPatchCobR(t *testing.T) {
	for name, body := range map[string]string{"malformed": `{`, "other status": `{"status":"ATIVA"}`, "no status": `{}`} {
		t.Run(name, func(t *testing.T) {
			f, fr := recFixture()
			wantProblem(t, f.do(t, http.MethodPatch, "/api/v2/cobr/"+txID, body, true), http.StatusBadRequest, cobrInvalid)
			if fr.called {
				t.Error("the service was called")
			}
		})
	}
	f, _ := recFixture()
	if rec := f.do(t, http.MethodPatch, "/api/v2/cobr/"+txID, `{"status":"CANCELADA"}`, true); rec.Code != http.StatusOK {
		t.Errorf("status = %d: %s", rec.Code, rec.Body)
	}
}

func TestListCobR(t *testing.T) {
	f, fr := recFixture()
	fr.charges, fr.total = []automatic.RecurringCharge{sampleCharge()}, 1
	rec := f.do(t, http.MethodGet, "/api/v2/cobr"+rangeQ+"&idRec=RR123456782026030100000000001&cnpj=12345678000199&status=ATIVA&convenio=conv", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	q := fr.chargeQ
	if q.RecurrenceID != "RR123456782026030100000000001" || q.DebtorTaxID != "12345678000199" || q.Status != "ATIVA" || q.Agreement != "conv" {
		t.Errorf("query = %+v", q)
	}
	m := decodeJSON(t, rec)
	if len(m["cobsr"].([]any)) != 1 || m["parametros"].(map[string]any)["recebedor"] == nil {
		t.Errorf("body = %v", m)
	}
	for name, q := range map[string]string{"no range": "", "cpf and cnpj": rangeQ + "&cpf=1&cnpj=2"} {
		t.Run(name, func(t *testing.T) {
			wantProblem(t, f.do(t, http.MethodGet, "/api/v2/cobr"+q, "", true), http.StatusBadRequest, "CobRConsultaInvalida")
		})
	}
}

func TestCobRPaidPix(t *testing.T) {
	v := cobrViewOf(automatic.RecurringCharge{CreatedAt: created})
	if v.Devedor != nil || len(v.Pix) != 0 || v.Tentativas == nil {
		t.Errorf("empty charge: %+v", v)
	}
}
