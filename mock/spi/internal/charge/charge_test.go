package charge_test

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pixfake/mock/spi/internal/charge"
	"pixfake/mock/spi/internal/memstore"
	"pixfake/mock/spi/internal/pix"
)

const (
	alfa   = "99000002"
	carlos = "00456789"
	key    = "+5521999990003"
)

type env struct {
	svc   *charge.Service
	store *memstore.Store
	srv   *httptest.Server
}

func newEnv(t *testing.T) env {
	t.Helper()
	store := memstore.New()
	if _, err := store.CreateAccount(context.Background(), pix.Account{
		ISPB: alfa, Branch: "0001", Number: carlos, Type: "CACC", HolderTaxID: "39053344705", HolderName: "Carlos Mendes", Status: "ACTIVE",
	}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	e := env{store: store}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	e.srv = srv
	e.svc = charge.New(store, store, pix.DefaultParticipants(), srv.URL+"/")
	mux.Handle("/qr/", e.svc.Public())
	mux.Handle("/mock/", e.svc.Control())
	return e
}

func (e env) create(t *testing.T, in charge.Input) (charge.Charge, string) {
	t.Helper()
	c, code, err := e.svc.Create(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return c, code
}

func TestCreate(t *testing.T) {
	e := newEnv(t)
	c, code := e.create(t, charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 1050, PayerRequest: "Número do pedido"})
	if len(c.TxID) != 32 || c.Status != charge.Active || c.Expiration != charge.DefaultExpiration || c.Name != "Carlos Mendes" {
		t.Fatalf("charge = %+v", c)
	}
	host := strings.TrimPrefix(e.srv.URL, "http://")
	loc := host + "/qr/v2/" + alfa + "/cob/" + c.Token
	if e.svc.Location(c) != loc || !strings.Contains(code, "0014br.gov.bcb.pix25") || !strings.Contains(code, loc) ||
		!strings.HasPrefix(code, "00020101021226") || !strings.Contains(code, "5913Carlos Mendes") || !strings.Contains(code, "62070503***6304") {
		t.Fatalf("BR Code = %s", code)
	}

	if _, _, err := e.svc.Create(context.Background(), charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 1, TxID: c.TxID}); !errors.Is(err, charge.ErrExists) {
		t.Fatalf("same txid: %v", err)
	}
	got, again, err := e.svc.Get(context.Background(), alfa, c.TxID)
	if err != nil || got.Token != c.Token || again != code {
		t.Fatalf("Get = %+v, %q, %v", got, again, err)
	}
}

func TestCreateInvalid(t *testing.T) {
	e := newEnv(t)
	ok := charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 100}
	tests := map[string]func(*charge.Input){
		"real participant":   func(in *charge.Input) { in.Participant = "99000001" },
		"no key":             func(in *charge.Input) { in.Key = "" },
		"no amount":          func(in *charge.Input) { in.AmountCents = 0 },
		"short txid":         func(in *charge.Input) { in.TxID = "abc" },
		"negative expiry":    func(in *charge.Input) { in.Expiration = -1 },
		"long payer request": func(in *charge.Input) { in.PayerRequest = strings.Repeat("a", 141) },
		"unknown account":    func(in *charge.Input) { in.Account = "00000000" },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			in := ok
			mutate(&in)
			if _, _, err := e.svc.Create(context.Background(), in); !errors.Is(err, charge.ErrInvalid) {
				t.Fatalf("err = %v; want ErrInvalid", err)
			}
		})
	}
	if _, _, err := e.svc.Create(context.Background(), charge.Input{Participant: alfa, Account: carlos, Key: key, Editable: true}); err != nil {
		t.Fatalf("an amount the payer types: %v", err)
	}
}

func TestCreateLongBase(t *testing.T) {
	e := newEnv(t)
	in := charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 100, TxID: "pedido42abcdefghijklmnopqrst"}
	long := charge.New(e.store, e.store, pix.DefaultParticipants(), "https://"+strings.Repeat("h", 26))
	if _, _, err := long.Create(context.Background(), in); !errors.Is(err, charge.ErrInvalid) {
		t.Fatalf("err = %v; want ErrInvalid", err)
	}
	if _, _, err := long.Get(context.Background(), alfa, in.TxID); !errors.Is(err, charge.ErrNotFound) {
		t.Fatalf("Get after a refused charge: %v", err)
	}

	longest := charge.New(e.store, e.store, pix.DefaultParticipants(), "https://"+strings.Repeat("h", 25)+"/")
	if _, _, err := longest.Create(context.Background(), in); err != nil {
		t.Fatalf("the longest host: %v", err)
	}
}

func TestCheckBase(t *testing.T) {
	for base, ok := range map[string]bool{
		"http://localhost:8081":                    true,
		"https://" + strings.Repeat("h", 24) + "/": true, // a cobv's location, the longer, still fits
		"https://" + strings.Repeat("h", 25):       false,
		"localhost:8081":                           false,
		"http://":                                  false,
	} {
		if err := charge.CheckBase(base); (err == nil) != ok {
			t.Errorf("CheckBase(%q) = %v", base, err)
		}
	}
}

// verify checks a JWS against the JWKS its header points to, as a payer does, and returns its payload.
func verify(t *testing.T, jws string) charge.Payload {
	t.Helper()
	parts := strings.Split(jws, ".")
	if len(parts) != 3 {
		t.Fatalf("not a compact JWS: %s", jws)
	}
	var header struct{ Alg, Typ, Kid, Jku string }
	decode(t, parts[0], &header)
	if header.Alg != "RS256" || header.Kid == "" || !strings.HasSuffix(header.Jku, "/qr/v2/"+alfa+"/jwks") {
		t.Fatalf("header = %+v", header)
	}
	resp, err := http.Get(header.Jku)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var set struct {
		Keys []struct{ Kid, Kty, N, E string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&set); err != nil || len(set.Keys) != 1 || set.Keys[0].Kid != header.Kid {
		t.Fatalf("JWKS = %+v, %v", set, err)
	}
	n, _ := base64.RawURLEncoding.DecodeString(set.Keys[0].N)
	eb, _ := base64.RawURLEncoding.DecodeString(set.Keys[0].E)
	pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(eb).Int64())}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
		t.Fatalf("signature: %v", err)
	}
	var p charge.Payload
	decode(t, parts[1], &p)
	return p
}

func decode(t *testing.T, part string, v any) {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil || json.Unmarshal(b, v) != nil {
		t.Fatalf("decode %q: %v", part, err)
	}
}

func (e env) location(t *testing.T, c charge.Charge) (int, string, string) {
	t.Helper()
	resp, err := http.Get("http://" + e.svc.Location(c))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(body)
}

func TestLocation(t *testing.T) {
	e := newEnv(t)
	c, _ := e.create(t, charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 1050, Expiration: 600, PayerRequest: "Pedido?"})
	status, ctype, body := e.location(t, c)
	if status != 200 || ctype != "application/jose" {
		t.Fatalf("location: %d %s %s", status, ctype, body)
	}
	p := verify(t, body)
	if p.TxID != c.TxID || p.Chave != key || p.Valor.Original != "10.50" || p.Valor.ModalidadeAlteracao != 0 || p.Status != "ATIVA" ||
		p.Calendario.Expiracao != 600 || p.SolicitacaoPagador != "Pedido?" || p.Revisao != 0 {
		t.Fatalf("payload = %+v", p)
	}
	if _, err := time.Parse(time.RFC3339, p.Calendario.Criacao); err != nil {
		t.Fatalf("criacao: %v", err)
	}

	ed, _ := e.create(t, charge.Input{Participant: alfa, Account: carlos, Key: key, Editable: true})
	if _, _, body := e.location(t, ed); verify(t, body).Valor.ModalidadeAlteracao != 1 || verify(t, body).Valor.Original != "0.00" {
		t.Fatalf("editable: %s", body)
	}

	wrong := c
	wrong.Participant = "99000003"
	if status, ctype, body := e.location(t, wrong); status != 404 || ctype != "application/problem+json" || !strings.Contains(body, "CobPayloadNaoEncontrado") {
		t.Fatalf("another bank's path: %d %s %s", status, ctype, body)
	}
	for _, path := range []string{"/qr/v2/" + alfa + "/cob/nope", "/qr/v2/99000001/jwks", "/qr/v2/x"} {
		resp, err := http.Get(e.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 404 {
			t.Errorf("%s = %d", path, resp.StatusCode)
		}
	}
}

func TestConcludedWhenPaid(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	c, _ := e.create(t, charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 1050})
	paid := pix.Payment{Kind: pix.KindPayment, Initiation: "QRDN", TxID: c.TxID, PayeeISPB: alfa, EndToEndID: "E1", SettledAt: time.Now()}

	for _, other := range []pix.Payment{
		{Kind: pix.KindPayment, Initiation: "QRES", TxID: c.TxID, PayeeISPB: alfa},
		{Kind: pix.KindPayment, Initiation: "QRDN", TxID: c.TxID, PayeeISPB: "99000001"},
		{Kind: pix.KindReturn, Initiation: "QRDN", TxID: c.TxID, PayeeISPB: alfa},
	} {
		if err := e.svc.OnSettled(ctx, other); err != nil {
			t.Fatal(err)
		}
	}
	if got, _, _ := e.svc.Get(ctx, alfa, c.TxID); got.Status != charge.Active {
		t.Fatalf("concluded by another payment: %+v", got)
	}
	if err := e.svc.OnSettled(ctx, paid); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := e.svc.Get(ctx, alfa, c.TxID); got.Status != charge.Active {
		t.Fatalf("concluded by a payment that did not hold it: %+v", got)
	}
	if ok, err := e.store.ReserveCharge(ctx, alfa, c.TxID, "E1"); err != nil || !ok {
		t.Fatalf("reserve: %v %v", ok, err)
	}
	if err := e.svc.OnSettled(ctx, paid); err != nil {
		t.Fatal(err)
	}
	got, _, _ := e.svc.Get(ctx, alfa, c.TxID)
	if got.Status != charge.Concluded || got.EndToEndID != "E1" || got.ConcludedAt.IsZero() {
		t.Fatalf("after payment: %+v", got)
	}
	if _, _, body := e.location(t, c); verify(t, body).Status != "CONCLUIDA" {
		t.Fatalf("location after payment: %s", body)
	}
	if removed, err := e.svc.Remove(ctx, alfa, c.TxID); err != nil || removed {
		t.Fatalf("a concluded charge is not removed: %v %v", removed, err)
	}
}

func call(t *testing.T, method, url, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestControl(t *testing.T) {
	e := newEnv(t)
	status, out := call(t, "POST", e.srv.URL+"/mock/charges",
		`{"participant":"99000002","account":"00456789","key":"+5521999990003","amount":"10.50","payer_request":"Pedido?"}`)
	if status != 201 || out["status"] != "ATIVA" || out["amount"] != "10.50" || !strings.HasPrefix(out["payload"].(string), "000201") {
		t.Fatalf("create: %d %v", status, out)
	}
	txid := out["tx_id"].(string)
	if status, got := call(t, "GET", e.srv.URL+"/mock/charges/99000002/"+txid, ""); status != 200 || got["location"] != out["location"] {
		t.Fatalf("get: %d %v", status, got)
	}
	if status, _ := call(t, "POST", e.srv.URL+"/mock/charges",
		`{"participant":"99000002","account":"00456789","key":"k","amount":"1.00","tx_id":"`+txid+`"}`); status != 409 {
		t.Fatalf("repeated txid: %d", status)
	}
	for _, body := range []string{`{"participant":"99000002"`, `{"bogus":1}`} {
		if status, _ := call(t, "POST", e.srv.URL+"/mock/charges", body); status != 400 {
			t.Errorf("%s: %d", body, status)
		}
	}
	for _, body := range []string{
		`{"participant":"99000002","account":"00456789","key":"k","amount":"ten"}`,
		`{"participant":"99000001","account":"00456789","key":"k","amount":"1.00"}`,
	} {
		if status, _ := call(t, "POST", e.srv.URL+"/mock/charges", body); status != 422 {
			t.Errorf("%s: %d", body, status)
		}
	}
	if status, _ := call(t, "POST", e.srv.URL+"/mock/charges", `{"participant":"99000002","account":"00456789","key":"k","editable":true}`); status != 201 {
		t.Errorf("editable without amount: %d", status)
	}
	if _, err := e.store.ReserveCharge(context.Background(), alfa, txid, "E1"); err != nil {
		t.Fatal(err)
	}
	if status, got := call(t, "DELETE", e.srv.URL+"/mock/charges/99000002/"+txid, ""); status != 409 || got["error"] != "charge has a payment in progress" {
		t.Fatalf("delete while a payment holds it: %d %v", status, got)
	}
	if err := e.store.ReleaseCharge(context.Background(), alfa, txid, "E1"); err != nil {
		t.Fatal(err)
	}
	if status, _ := call(t, "DELETE", e.srv.URL+"/mock/charges/99000002/"+txid, ""); status != 204 {
		t.Fatalf("delete: %d", status)
	}
	if status, _ := call(t, "DELETE", e.srv.URL+"/mock/charges/99000002/"+txid, ""); status != 404 {
		t.Fatalf("delete again: %d", status)
	}
	if status, got := call(t, "GET", e.srv.URL+"/mock/charges/99000002/"+txid, ""); status != 200 || got["status"] != charge.Removed {
		t.Fatalf("after delete: %d %v", status, got)
	}
	if status, _ := call(t, "GET", e.srv.URL+"/mock/charges/99000002/nope", ""); status != 404 {
		t.Fatalf("unknown: %d", status)
	}
}

// fakeDICT answers GET /mock/entries like the DICT mock, with Carlos's phone at his account and Ana's elsewhere.
func fakeDICT(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mock/entries" || r.URL.Query().Get("participant") != alfa {
			http.Error(w, "unexpected "+r.URL.String(), http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"entries":[
			{"key":"+5521999990003","account":{"participant":"99000002","number":"00456789"}},
			{"key":"39053344705","account":{"participant":"99000002","number":"00999999"}}]}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCreateChecksKeyInDICT(t *testing.T) {
	e := newEnv(t)
	dict := fakeDICT(t)
	e.svc.WithKeys(charge.NewDICT(dict.URL + "/"))

	e.create(t, charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 100})
	for name, k := range map[string]string{"another account": "39053344705", "not registered": "+5511999990001"} {
		status, out := call(t, "POST", e.srv.URL+"/mock/charges",
			`{"participant":"99000002","account":"00456789","key":"`+k+`","amount":"1.00"}`)
		if status != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %v", name, status, out)
		}
	}

	dict.Close()
	if status, out := call(t, "POST", e.srv.URL+"/mock/charges",
		`{"participant":"99000002","account":"00456789","key":"+5521999990003","amount":"1.00"}`); status != http.StatusServiceUnavailable {
		t.Errorf("DICT down: %d %v", status, out)
	}
}

type recorder struct{ calls int }

func (r *recorder) Decide(context.Context, pix.Payment) pix.Decision {
	r.calls++
	return pix.Decision{Accept: true}
}

func TestResponder(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	now := time.Now()
	e.svc.SetNow(func() time.Time { return now })
	fixed, _ := e.create(t, charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 1050, Expiration: 600})
	editable, _ := e.create(t, charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 1050, Editable: true})
	removed, _ := e.create(t, charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 1050})
	if _, err := e.svc.Remove(ctx, alfa, removed.TxID); err != nil {
		t.Fatal(err)
	}
	concluded, _ := e.create(t, charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 1050})
	if _, err := e.store.ReserveCharge(ctx, alfa, concluded.TxID, "E1"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.ConcludeCharge(ctx, alfa, concluded.TxID, "E1", now); err != nil {
		t.Fatal(err)
	}
	e.svc.SetNow(func() time.Time { return now.Add(time.Minute) })

	pay := func(c charge.Charge) pix.Payment {
		return pix.Payment{Kind: pix.KindPayment, Initiation: "QRDN", TxID: c.TxID, PayeeISPB: alfa, PayeeAccount: carlos,
			PayeeKey: key, AmountCents: 1050}
	}
	tests := map[string]struct {
		p    pix.Payment
		code string // empty: passed on to Next
	}{
		"fixed amount":             {p: pay(fixed)},
		"editable, another amount": {p: func() pix.Payment { p := pay(editable); p.AmountCents = 1; return p }()},
		"unknown txid":             {p: func() pix.Payment { p := pay(fixed); p.TxID = "nope"; return p }(), code: "BE17"},
		"removed":                  {p: pay(removed), code: "BE17"},
		"another key":              {p: func() pix.Payment { p := pay(fixed); p.PayeeKey = "other@example.com"; return p }(), code: "BE17"},
		"another account":          {p: func() pix.Payment { p := pay(fixed); p.PayeeAccount = "00999999"; return p }(), code: "BE17"},
		"concluded":                {p: pay(concluded), code: "DUPL"},
		"fixed, another amount":    {p: func() pix.Payment { p := pay(fixed); p.AmountCents = 1049; return p }(), code: "INDT"},
		"not a dynamic QR code":    {p: func() pix.Payment { p := pay(removed); p.Initiation = "QRES"; return p }()},
		"a return":                 {p: func() pix.Payment { p := pay(removed); p.Kind = pix.KindReturn; return p }()},
		"not a simulated bank":     {p: func() pix.Payment { p := pay(removed); p.PayeeISPB = "99000001"; return p }()},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			next := &recorder{}
			d := charge.Responder{Charges: e.svc, Next: next}.Decide(ctx, tc.p)
			if tc.code == "" {
				if next.calls != 1 || !d.Accept {
					t.Fatalf("decision %+v, next called %d times; want it passed on", d, next.calls)
				}
				return
			}
			if next.calls != 0 || d.Accept || d.ReasonCode != tc.code || d.Detail == "" {
				t.Fatalf("decision %+v, next called %d times; want %s", d, next.calls, tc.code)
			}
		})
	}

	t.Run("expired", func(t *testing.T) {
		e.svc.SetNow(func() time.Time { return now.Add(600 * time.Second) }) // fixed expires 600 s after it was made
		next := &recorder{}
		if d := (charge.Responder{Charges: e.svc, Next: next}).Decide(ctx, pay(fixed)); d.ReasonCode != "BE17" || next.calls != 0 {
			t.Fatalf("decision %+v, next called %d times; want BE17", d, next.calls)
		}
	})
}
