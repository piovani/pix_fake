package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"pixfake/mock/openfinance/internal/clock"
	"pixfake/mock/openfinance/internal/memstore"
	"pixfake/mock/openfinance/internal/openfinance"
)

const interaction = "d78fc4e5-37ca-4da3-adf2-9b082bf92280"

func newServer() http.Handler {
	return New(memstore.New(), Config{Token: "t", PublicURL: "https://api.banco.com.br" + Base, Control: true,
		Debtor: openfinance.Account{ISPB: "99000002", Issuer: "0001", Number: "90000001", AccountType: "CACC"}})
}

func call(t *testing.T, h http.Handler, method, path, bearer, key, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		r.Header.Set("x-idempotency-key", key)
	}
	r.Header.Set("x-fapi-interaction-id", interaction)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if strings.HasPrefix(path, Base) && w.Header().Get("x-fapi-interaction-id") != interaction {
		t.Errorf("%s %s: the interaction id was not mirrored", method, path)
	}
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func consentBody(amount string) string {
	today := clock.Now().In(openfinance.Brasilia).Format(time.DateOnly)
	return `{"data":{"loggedUser":{"document":{"identification":"52998224725","rel":"CPF"}},
	"creditor":{"personType":"PESSOA_NATURAL","cpfCnpj":"11144477735","name":"Bruno Lima"},
	"payment":{"type":"PIX","date":"` + today + `","currency":"BRL","amount":"` + amount + `","details":{"localInstrument":"DICT",
	"proxy":"+5511999990002","creditorAccount":{"ispb":"99000001","issuer":"0001","number":"00234567","accountType":"SVGS"}}}}}`
}

func endToEnd() string { return "E99000001" + clock.Now().UTC().Format("200601021504") + "abcdefghij1" }

func paymentBody(amount, e2e string) string {
	return `{"data":[{"endToEndId":"` + e2e + `","localInstrument":"DICT","payment":{"amount":"` + amount + `","currency":"BRL"},
	"creditorAccount":{"ispb":"99000001","issuer":"0001","number":"00234567","accountType":"SVGS"},
	"proxy":"+5511999990002","cnpjInitiator":"99000001000191"}]}`
}

func createConsent(t *testing.T, h http.Handler, key string) string {
	t.Helper()
	code, out := call(t, h, "POST", Base+"/consents", "t", key, consentBody("10.00"))
	if code != 201 {
		t.Fatalf("consent = %d %v", code, out)
	}
	return out["data"].(map[string]any)["consentId"].(string)
}

func errorCode(out map[string]any) string {
	list, _ := out["errors"].([]any)
	if len(list) == 0 {
		return ""
	}
	return list[0].(map[string]any)["code"].(string)
}

func want(t *testing.T, what string, code int, out map[string]any, status int, problem string) {
	t.Helper()
	if code != status || errorCode(out) != problem {
		t.Errorf("%s = %d %q %v, want %d %q", what, code, errorCode(out), out, status, problem)
	}
}

func TestConsentAndPayment(t *testing.T) {
	h := newServer()
	id := createConsent(t, h, "c-1")
	if again := createConsent(t, h, "c-1"); again != id {
		t.Errorf("replay made another consent: %s, %s", id, again)
	}
	code, out := call(t, h, "POST", Base+"/consents", "t", "c-1", consentBody("11.00"))
	want(t, "same key, other body", code, out, 422, "ERRO_IDEMPOTENCIA")

	bound := "t:" + id
	body := paymentBody("10.00", endToEnd())
	code, out = call(t, h, "POST", Base+"/pix/payments", "t", "p-1", body)
	want(t, "a token without the consent", code, out, 401, "UNAUTHORIZED")
	code, out = call(t, h, "POST", Base+"/pix/payments", bound, "p-1", body)
	want(t, "before the user says yes", code, out, 401, "UNAUTHORIZED")

	if code, out := call(t, h, "POST", "/mock/consents/authorise", "", "", `{"consentId":"`+id+`"}`); code != 200 || out["status"] != "AUTHORISED" || out["debtorAccount"] == nil {
		t.Fatalf("authorise = %d %v", code, out)
	}
	code, out = call(t, h, "POST", Base+"/pix/payments", bound, "p-0", paymentBody("10.01", endToEnd()))
	want(t, "another amount", code, out, 422, "PAGAMENTO_DIVERGENTE_CONSENTIMENTO")

	code, out = call(t, h, "POST", Base+"/pix/payments", bound, "p-0", strings.Replace(body, `"DICT"`, `"MANU"`, 1))
	want(t, "another instrument", code, out, 422, "DETALHE_PAGAMENTO_INVALIDO")

	code, out = call(t, h, "POST", Base+"/pix/payments", bound, "p-1", body)
	if code != 201 {
		t.Fatalf("payment = %d %v", code, out)
	}
	paid := out["data"].([]any)[0].(map[string]any)
	if paid["status"] != "RCVD" || paid["consentId"] != id || paid["debtorAccount"] == nil {
		t.Errorf("payment = %v", paid)
	}
	payment := paid["paymentId"].(string)
	code, again := call(t, h, "POST", Base+"/pix/payments", bound, "p-1", body)
	if code != 201 || again["data"].([]any)[0].(map[string]any)["paymentId"] != payment {
		t.Errorf("replay = %d %v", code, again)
	}
	code, out = call(t, h, "POST", Base+"/pix/payments", bound, "p-2", body)
	want(t, "a second payment", code, out, 422, "CONSENTIMENTO_INVALIDO")
	if _, c := call(t, h, "GET", Base+"/consents/"+id, "t", "", ""); c["data"].(map[string]any)["status"] != "CONSUMED" {
		t.Errorf("consent = %v", c)
	}

	move := func(status string) (int, map[string]any) {
		return call(t, h, "POST", "/mock/payments/status", "", "", `{"paymentId":"`+payment+`","status":"`+status+`"}`)
	}
	if code, out := move("ACSC"); code != 200 {
		t.Fatalf("settle = %d %v", code, out)
	}
	code, out = move("RJCT")
	want(t, "moving a settled payment", code, out, 409, "CONFLICT")
	if code, out := call(t, h, "GET", Base+"/pix/payments/"+payment, "t", "", ""); code != 200 || out["data"].(map[string]any)["status"] != "ACSC" {
		t.Errorf("get = %d %v", code, out)
	}
	code, out = call(t, h, "GET", Base+"/pix/payments/nothing", "t", "", "")
	want(t, "unknown payment", code, out, 404, "NOT_FOUND")
}

func TestRequestsAreChecked(t *testing.T) {
	h := newServer()
	for name, tc := range map[string]struct{ old, new, code string }{
		"no user":    {`"loggedUser"`, `"ignored"`, "PARAMETRO_NAO_INFORMADO"},
		"bad amount": {`"10.00"`, `"10"`, "PARAMETRO_INVALIDO"},
		"schedule":   {`"type":"PIX",`, `"type":"PIX","schedule":{},`, "FORMA_PAGAMENTO_INVALIDA"},
		"QR code":    {`"DICT"`, `"QRES"`, "FORMA_PAGAMENTO_INVALIDA"},
		"no type":    {`"type":"PIX",`, ``, "PARAMETRO_NAO_INFORMADO"},
	} {
		code, out := call(t, h, "POST", Base+"/consents", "t", name, strings.Replace(consentBody("10.00"), tc.old, tc.new, 1))
		want(t, name, code, out, 422, tc.code)
	}
	code, out := call(t, h, "POST", Base+"/consents", "wrong", "k", consentBody("10.00"))
	want(t, "wrong token", code, out, 401, "UNAUTHORIZED")
	code, out = call(t, h, "POST", Base+"/consents", "t", "", consentBody("10.00"))
	want(t, "no idempotency key", code, out, 400, "PARAMETRO_INVALIDO")

	r := httptest.NewRequest("GET", Base+"/consents/x", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 || w.Header().Get("x-fapi-interaction-id") == "" {
		t.Errorf("no interaction id = %d %v", w.Code, w.Header())
	}
}

func TestConsentsExpire(t *testing.T) {
	t.Cleanup(func() { clock.Set(0) })
	for name, tc := range map[string]struct {
		authorise bool
		after     time.Duration
		code      string
	}{
		"waiting":    {false, 6 * time.Minute, "TEMPO_EXPIRADO_AUTORIZACAO"},
		"authorised": {true, 61 * time.Minute, "TEMPO_EXPIRADO_CONSUMO"},
	} {
		clock.Set(0)
		h := newServer()
		id := createConsent(t, h, name)
		if tc.authorise {
			call(t, h, "POST", "/mock/consents/authorise", "", "", `{"consentId":"`+id+`"}`)
		}
		clock.Set(tc.after)
		_, out := call(t, h, "GET", Base+"/consents/"+id, "t", "", "")
		data := out["data"].(map[string]any)
		if data["status"] != "REJECTED" || data["rejectionReason"].(map[string]any)["code"] != tc.code {
			t.Errorf("%s = %v", name, data)
		}
	}
}

// Different keys racing for one consent make one payment.
func TestOneConsentPaysOnce(t *testing.T) {
	h := newServer()
	id := createConsent(t, h, "c")
	call(t, h, "POST", "/mock/consents/authorise", "", "", `{"consentId":"`+id+`"}`)
	body := paymentBody("10.00", endToEnd())
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Go(func() { codes[i], _ = call(t, h, "POST", Base+"/pix/payments", "t:"+id, "p"+strconv.Itoa(i), body) })
	}
	wg.Wait()
	created := 0
	for _, c := range codes {
		if c == 201 {
			created++
		}
	}
	if created != 1 {
		t.Errorf("created %d payments: %v", created, codes)
	}
}
