package charge_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"pixfake/mock/spi/internal/charge"
	"pixfake/mock/spi/internal/pix"
)

// Friday, 4 December 2026, 09:00 in Brasília.
var dueNow = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

func dueInput(dueDate string) charge.Input {
	validity := 3
	return charge.Input{
		Participant: alfa, Account: carlos, Key: key, AmountCents: 10000, TxID: "cobvabcdefghijklmnopqrstuvwxyz",
		DueDate: dueDate, ValidityAfterDue: &validity, DebtorName: "Ana Souza", DebtorTaxID: "12345678909",
		Terms: charge.DueTerms{Multa: &charge.DueTerm{Modalidade: 2, ValorPerc: "2.00"}, Juros: &charge.DueTerm{Modalidade: 1, ValorPerc: "0.10"}},
	}
}

func (e env) dueLocation(t *testing.T, c charge.Charge, query string) (int, charge.DuePayload) {
	t.Helper()
	resp, err := http.Get("http://" + e.svc.Location(c) + query)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var p charge.DuePayload
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, p
	}
	body, _ := io.ReadAll(resp.Body)
	verify(t, string(body))
	raw, _ := base64.RawURLEncoding.DecodeString(strings.Split(string(body), ".")[1])
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, p
}

func TestCreateDue(t *testing.T) {
	e := newEnv(t)
	e.svc.SetNow(func() time.Time { return dueNow })
	c, code := e.create(t, dueInput("2026-12-01"))
	if !c.Due() || c.Expiration != 0 || c.ValidityAfterDue != 3 || !strings.Contains(code, "/qr/v2/"+alfa+"/cobv/"+c.Token) {
		t.Fatalf("charge = %+v, %s", c, code)
	}
	if got, _, err := e.svc.Get(context.Background(), alfa, c.TxID); err != nil || got != c {
		t.Fatalf("read = %+v, %v", got, err)
	}

	bad := map[string]func(*charge.Input){
		"bad date":       func(in *charge.Input) { in.DueDate = "01/12/2026" },
		"editable":       func(in *charge.Input) { in.Editable = true },
		"no debtor":      func(in *charge.Input) { in.DebtorName = "" },
		"bad tax id":     func(in *charge.Input) { in.DebtorTaxID = "123" },
		"bad terms":      func(in *charge.Input) { in.Terms.Juros = &charge.DueTerm{Modalidade: 9, ValorPerc: "1.00"} },
		"negative valid": func(in *charge.Input) { v := -1; in.ValidityAfterDue = &v },
	}
	for name, change := range bad {
		in := dueInput("2026-12-10")
		in.TxID = ""
		change(&in)
		if _, _, err := e.svc.Create(context.Background(), in); !errors.Is(err, charge.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDueLocation(t *testing.T) {
	e := newEnv(t)
	e.svc.SetNow(func() time.Time { return dueNow })
	c, _ := e.create(t, dueInput("2026-12-01")) // a Tuesday: 3 days late

	status, p := e.dueLocation(t, c, "?DPP=2026-12-04&codMun=3550308")
	if status != http.StatusOK || p.Valor.Original != "100.00" || p.Valor.Multa != "2.00" || p.Valor.Juros != "0.30" ||
		p.Valor.Final != "102.30" || p.Calendario.DataDeVencimento != "2026-12-01" || p.Calendario.ValidadeAposVencimento != 3 ||
		p.Devedor.CPF != "12345678909" || p.Recebedor.Nome != "Carlos Mendes" || p.Recebedor.CPF != "39053344705" || p.TxID != c.TxID {
		t.Fatalf("payload = %d %+v", status, p)
	}
	if status, p := e.dueLocation(t, c, ""); status != http.StatusOK || p.Valor.Final != "102.30" {
		t.Fatalf("no DPP, past due: %d %+v", status, p.Valor)
	}
	// Due Tuesday the 1st plus 3 days: Friday the 4th is the last day.
	for _, q := range []string{"?DPP=2026-12-03", "?DPP=x", "?DPP=2026-12-04&codMun=12", "?DPP=2026-12-07"} {
		if status, _ := e.dueLocation(t, c, q); status != http.StatusBadRequest {
			t.Errorf("%s: status %d", q, status)
		}
	}

	cob, _ := e.create(t, charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 100})
	if _, err := e.svc.SignedDue(context.Background(), alfa, cob.Token, "", ""); !errors.Is(err, charge.ErrNotFound) {
		t.Fatalf("a cob read as a cobv: %v", err)
	}
	if _, err := e.svc.Signed(context.Background(), alfa, c.Token); !errors.Is(err, charge.ErrNotFound) {
		t.Fatalf("a cobv read as a cob: %v", err)
	}
}

func TestDueResponder(t *testing.T) {
	ctx := context.Background()
	pay := func(c charge.Charge, cents int64) pix.Payment {
		return pix.Payment{Kind: pix.KindPayment, Initiation: "QRDN", TxID: c.TxID, EndToEndID: "E1", PayeeISPB: alfa,
			PayeeAccount: carlos, PayeeKey: key, AmountCents: cents}
	}
	for name, tt := range map[string]struct {
		due   string
		cents int64
		code  string
	}{
		"late, final":       {"2026-12-01", 10230, ""},
		"late, original":    {"2026-12-01", 10000, "INDT"},
		"before due":        {"2026-12-10", 10000, ""},
		"past the last day": {"2026-11-20", 10000, "BE17"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.svc.SetNow(func() time.Time { return dueNow })
			c, _ := e.create(t, dueInput(tt.due))
			d := (charge.Responder{Charges: e.svc, Next: pix.AcceptAll{}}).Decide(ctx, pay(c, tt.cents))
			if d.ReasonCode != tt.code || d.Accept != (tt.code == "") {
				t.Fatalf("decision = %+v; want %q", d, tt.code)
			}
		})
	}
}

func TestControlCreateDue(t *testing.T) {
	e := newEnv(t)
	e.svc.SetNow(func() time.Time { return dueNow })
	body := `{"participant":"` + alfa + `","account":"` + carlos + `","key":"` + key + `","amount":"100.00","due_date":"2026-12-01",
		"validity_after_due":3,"debtor_name":"Ana Souza","debtor_tax_id":"12345678909","multa":{"modalidade":2,"valorPerc":"2.00"},
		"juros":{"modalidade":1,"valorPerc":"0.10"}}`
	resp, err := http.Post(e.srv.URL+"/mock/charges", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var v struct {
		DueDate    string          `json:"due_date"`
		Location   string          `json:"location"`
		Terms      json.RawMessage `json:"terms"`
		FinalToday string          `json:"final_today"`
	}
	if resp.StatusCode != http.StatusCreated || json.NewDecoder(resp.Body).Decode(&v) != nil {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if v.DueDate != "2026-12-01" || !strings.Contains(v.Location, "/cobv/") || v.FinalToday != "102.30" || !strings.Contains(string(v.Terms), "multa") {
		t.Fatalf("view = %+v", v)
	}
}
