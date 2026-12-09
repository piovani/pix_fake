package pix

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/jws"
)

func date(s string) time.Time {
	d, err := ParseDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

func TestToday(t *testing.T) {
	// 01:30 UTC is still the day before in Brasília (UTC-3).
	if got := Today(time.Date(2026, 12, 5, 1, 30, 0, 0, time.UTC)); !got.Equal(date("2026-12-04")) {
		t.Errorf("Today = %v", got)
	}
	if got := Today(time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC)); !got.Equal(date("2026-12-05")) {
		t.Errorf("Today = %v", got)
	}
}

// The examples of calendario.validadeAposVencimento in the API Pix that have no holiday (F and G), and A, whose holiday
// falls on a Sunday.
func TestLastPayableDay(t *testing.T) {
	tests := []struct {
		due      string
		validity int
		last     string
	}{
		{"2020-10-20", 4, "2020-10-26"}, // A
		{"2021-08-27", 5, "2021-09-01"}, // F
		{"2021-08-28", 5, "2021-09-06"}, // G: due on a Saturday, moved to Monday
		{"2021-08-27", 0, "2021-08-27"},
		{"2021-08-28", 0, "2021-08-30"},
	}
	for _, tt := range tests {
		if got := LastPayableDay(date(tt.due), tt.validity); FormatDate(got) != tt.last {
			t.Errorf("LastPayableDay(%s, %d) = %s; want %s", tt.due, tt.validity, FormatDate(got), tt.last)
		}
	}
}

func TestValidMunicipality(t *testing.T) {
	for codMun, ok := range map[string]bool{"3550308": true, "5300108": true, "355030": false, "0550308": false, "35503O8": false} {
		if ValidMunicipality(codMun) != ok {
			t.Errorf("ValidMunicipality(%q) = %v", codMun, !ok)
		}
	}
}

func TestEasterSunday(t *testing.T) {
	for y, want := range map[int]string{2024: "2024-03-31", 2025: "2025-04-20", 2026: "2026-04-05", 2027: "2027-03-28"} {
		if got := FormatDate(easterSunday(y)); got != want {
			t.Errorf("easterSunday(%d) = %s; want %s", y, got, want)
		}
	}
}

func TestBusinessDay(t *testing.T) {
	tests := map[string]bool{
		"2026-04-02": true,  // Thursday
		"2026-04-03": false, // Good Friday
		"2026-04-06": true,  // Monday after Easter
		"2026-02-13": true,  // Friday before Carnival
		"2026-02-16": false, // Carnival Monday
		"2026-02-17": false, // Carnival Tuesday
		"2026-02-18": true,
		"2026-04-21": false, // Tiradentes, a Tuesday
		"2026-06-04": false, // Corpus Christi, Easter + 60
		"2026-12-25": false,
		"2023-11-20": true,  // Consciência Negra was not a holiday before 2024
		"2024-11-20": false, // nor in a Wednesday from 2024
		"2027-02-08": false,
		"2027-02-09": false,
		"2027-02-10": true,
		"2027-03-26": false,
	}
	for d, want := range tests {
		if got := BusinessDay(date(d)); got != want {
			t.Errorf("BusinessDay(%s) = %v; want %v", d, got, want)
		}
	}
}

func TestDueOnHolidayMovesToBusinessDay(t *testing.T) {
	if got := FormatDate(NextBusinessDay(date("2026-04-03"))); got != "2026-04-06" {
		t.Errorf("NextBusinessDay(Good Friday) = %s", got)
	}
	if got := FormatDate(LastPayableDay(date("2026-12-25"), 0)); got != "2026-12-28" {
		t.Errorf("LastPayableDay(Christmas, 0) = %s", got)
	}
	// Due on Friday 5 February 2027, the Carnival Monday and Tuesday are not business days: validity of 3 ends on Wednesday.
	if got := FormatDate(LastPayableDay(date("2027-02-05"), 3)); got != "2027-02-10" {
		t.Errorf("LastPayableDay(before Carnival, 3) = %s", got)
	}
	terms := DueTerms{Multa: &DueTerm{2, "2.00"}, Juros: &DueTerm{1, "1.00"}}
	if got := terms.Amount(10000, date("2026-04-03"), date("2026-04-06")); got != (DueAmount{Original: 10000, Final: 10000}) {
		t.Errorf("paid the business day after Good Friday = %+v", got)
	}
	if got := terms.Amount(10000, date("2026-04-03"), date("2026-04-07")); got != (DueAmount{Original: 10000, Fine: 200, Interest: 100, Final: 10300}) {
		t.Errorf("paid a day late from Good Friday = %+v", got)
	}
}

func TestDueAmountSkipsCarnival(t *testing.T) {
	terms := DueTerms{Multa: &DueTerm{2, "2.00"}, Juros: &DueTerm{5, "1.00"}}
	// Friday to Wednesday: one business day late, the two Carnival days are not counted.
	want := DueAmount{Original: 10000, Fine: 200, Interest: 100, Final: 10300}
	if got := terms.Amount(10000, date("2027-02-05"), date("2027-02-10")); got != want {
		t.Errorf("Amount = %+v; want %+v", got, want)
	}
}

func TestDueAmount(t *testing.T) {
	due := date("2020-12-10") // a Thursday
	tests := []struct {
		name  string
		terms DueTerms
		day   string
		want  DueAmount
	}{
		{"on the due date", DueTerms{Multa: &DueTerm{2, "2.00"}, Juros: &DueTerm{1, "1.00"}}, "2020-12-10",
			DueAmount{Original: 100000, Final: 100000}},
		// The manual's example of a fixed discount: R$ 300 up to 10 December.
		{"fixed discount", DueTerms{Desconto: &Discount{Modalidade: 1, DescontoDataFixa: []DiscountDate{{"2020-12-10", "300.00"}}}},
			"2020-12-10", DueAmount{Original: 100000, Discount: 30000, Final: 70000}},
		{"fixed discount, a date moved to a business day", DueTerms{Desconto: &Discount{Modalidade: 2, DescontoDataFixa: []DiscountDate{
			{"2020-12-10", "1.00"}, {"2020-12-05", "5.00"}}}}, "2020-12-07", // the 5th is a Saturday: moved to the 7th
			DueAmount{Original: 100000, Discount: 5000, Final: 95000}},
		{"fixed discount, the next date", DueTerms{Desconto: &Discount{Modalidade: 2, DescontoDataFixa: []DiscountDate{
			{"2020-12-10", "1.00"}, {"2020-12-05", "5.00"}}}}, "2020-12-08",
			DueAmount{Original: 100000, Discount: 1000, Final: 99000}},
		{"fixed discount, the first date", DueTerms{Desconto: &Discount{Modalidade: 2, DescontoDataFixa: []DiscountDate{
			{"2020-12-10", "1.00"}, {"2020-12-04", "5.00"}}}}, "2020-12-03",
			DueAmount{Original: 100000, Discount: 5000, Final: 95000}},
		{"fixed discount, after its dates", DueTerms{Desconto: &Discount{Modalidade: 1, DescontoDataFixa: []DiscountDate{{"2020-12-08", "10.00"}}}},
			"2020-12-09", DueAmount{Original: 100000, Final: 100000}},
		// The manual's example of a discount per calendar day: R$ 100 a day, paid 3 days early.
		{"discount per calendar day", DueTerms{Desconto: &Discount{Modalidade: 3, ValorPerc: "100.00"}}, "2020-12-07",
			DueAmount{Original: 100000, Discount: 30000, Final: 70000}},
		{"discount per business day", DueTerms{Desconto: &Discount{Modalidade: 4, ValorPerc: "100.00"}}, "2020-12-04",
			DueAmount{Original: 100000, Discount: 40000, Final: 60000}}, // Mon, Tue, Wed, Thu
		{"percent discount per day, over the rebate", DueTerms{Abatimento: &DueTerm{1, "100.00"},
			Desconto: &Discount{Modalidade: 5, ValorPerc: "1.00"}}, "2020-12-08",
			DueAmount{Original: 100000, Rebate: 10000, Discount: 1800, Final: 88200}},
		{"discount never below a cent", DueTerms{Desconto: &Discount{Modalidade: 3, ValorPerc: "900.00"}}, "2020-12-01",
			DueAmount{Original: 100000, Discount: 99999, Final: 1}},
		{"percent rebate, truncated", DueTerms{Abatimento: &DueTerm{2, "3.33"}}, "2020-12-10",
			DueAmount{Original: 1001, Rebate: 33, Final: 968}},
		{"late: fine and interest per calendar day", DueTerms{Multa: &DueTerm{2, "2.00"}, Juros: &DueTerm{1, "0.50"}}, "2020-12-14",
			DueAmount{Original: 100000, Fine: 2000, Interest: 200, Final: 102200}},
		{"late: fixed fine, interest per business day", DueTerms{Multa: &DueTerm{1, "15.00"}, Juros: &DueTerm{5, "0.50"}}, "2020-12-14",
			DueAmount{Original: 100000, Fine: 1500, Interest: 100, Final: 101600}}, // Fri, Mon
		{"late: 1% a month over 30 days", DueTerms{Juros: &DueTerm{3, "1.00"}}, "2021-01-09",
			DueAmount{Original: 100000, Interest: 1000, Final: 101000}},
		{"late: 12% a year over 30 days", DueTerms{Juros: &DueTerm{4, "12.00"}}, "2021-01-09",
			DueAmount{Original: 100000, Interest: 1000, Final: 101000}},
		{"late: 0.33% a day, factor truncated", DueTerms{Juros: &DueTerm{2, "0.33"}}, "2020-12-11",
			DueAmount{Original: 12345, Interest: 40, Final: 12385}},
		{"late: 21 business days a month", DueTerms{Juros: &DueTerm{7, "2.10"}}, "2020-12-14", // 2 business days
			DueAmount{Original: 100000, Interest: 200, Final: 100200}},
		{"late: interest over the rebate", DueTerms{Abatimento: &DueTerm{1, "500.00"}, Multa: &DueTerm{2, "10.00"}}, "2020-12-11",
			DueAmount{Original: 100000, Rebate: 50000, Fine: 5000, Final: 55000}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := tt.want.Original
			if got := tt.terms.Amount(original, due, date(tt.day)); got != tt.want {
				t.Errorf("Amount = %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

// A due date on a Saturday moves to Monday: no fine nor interest on Monday, both on Tuesday.
func TestDueAmountMovedDueDate(t *testing.T) {
	terms := DueTerms{Multa: &DueTerm{1, "10.00"}, Juros: &DueTerm{1, "1.00"}}
	due := date("2021-08-28")
	if got := terms.Amount(10000, due, date("2021-08-30")); got.Final != 10000 {
		t.Errorf("Monday: %+v", got)
	}
	if got := terms.Amount(10000, due, date("2021-08-31")); got.Fine != 1000 || got.Interest != 100 || got.Final != 11100 {
		t.Errorf("Tuesday: %+v", got)
	}
}

func TestDueTermsCheck(t *testing.T) {
	due := date("2026-12-20")
	ok := []DueTerms{
		{},
		{Multa: &DueTerm{1, "5.00"}, Juros: &DueTerm{8, "12.00"}, Abatimento: &DueTerm{2, "10.00"},
			Desconto: &Discount{Modalidade: 1, DescontoDataFixa: []DiscountDate{{"2026-12-10", "5.00"}, {"2026-12-20", "1.00"}}}},
		{Desconto: &Discount{Modalidade: 6, ValorPerc: "0.50"}},
	}
	for _, terms := range ok {
		if err := terms.Check(10000, due); err != nil {
			t.Errorf("Check(%+v) = %v", terms, err)
		}
	}
	bad := map[string]DueTerms{
		"multa modality":       {Multa: &DueTerm{3, "1.00"}},
		"juros modality":       {Juros: &DueTerm{9, "1.00"}},
		"juros value":          {Juros: &DueTerm{1, "1"}},
		"rebate over original": {Abatimento: &DueTerm{1, "100.00"}},
		"rebate 100%":          {Abatimento: &DueTerm{2, "100.00"}},
		"discount modality":    {Desconto: &Discount{Modalidade: 7, ValorPerc: "1.00"}},
		"fixed without dates":  {Desconto: &Discount{Modalidade: 1}},
		"fixed with valorPerc": {Desconto: &Discount{Modalidade: 2, ValorPerc: "1.00", DescontoDataFixa: []DiscountDate{{"2026-12-10", "1.00"}}}},
		"daily with dates":     {Desconto: &Discount{Modalidade: 3, ValorPerc: "1.00", DescontoDataFixa: []DiscountDate{{"2026-12-10", "1.00"}}}},
		"daily without value":  {Desconto: &Discount{Modalidade: 5}},
		"date after due":       {Desconto: &Discount{Modalidade: 1, DescontoDataFixa: []DiscountDate{{"2026-12-21", "1.00"}}}},
		"repeated date":        {Desconto: &Discount{Modalidade: 1, DescontoDataFixa: []DiscountDate{{"2026-12-10", "1.00"}, {"2026-12-10", "2.00"}}}},
		"four dates": {Desconto: &Discount{Modalidade: 1, DescontoDataFixa: []DiscountDate{{"2026-12-10", "1.00"}, {"2026-12-11", "1.00"},
			{"2026-12-12", "1.00"}, {"2026-12-13", "1.00"}}}},
		"discount over original": {Desconto: &Discount{Modalidade: 1, DescontoDataFixa: []DiscountDate{{"2026-12-10", "100.00"}}}},
		"discount 100%":          {Desconto: &Discount{Modalidade: 5, ValorPerc: "100.00"}},
		"bad date":               {Desconto: &Discount{Modalidade: 1, DescontoDataFixa: []DiscountDate{{"10/12/2026", "1.00"}}}},
	}
	for name, terms := range bad {
		if err := terms.Check(10000, due); err == nil {
			t.Errorf("%s: Check accepted %+v", name, terms)
		}
	}
}

const cobvJSON = `{"revisao":0,"calendario":{"criacao":"2026-12-04T12:00:00Z","apresentacao":"2026-12-05T12:00:00Z",
	"dataDeVencimento":"2026-12-04","validadeAposVencimento":30},"devedor":{"cpf":"12345678909","nome":"Ana"},
	"recebedor":{"cpf":"98765432100","nome":"Bruno Lima","cidade":"SAO PAULO"},
	"valor":{"original":"100.00","multa":"2.00","juros":"0.10","final":"102.10"},"chave":"+5511999990002",
	"txid":"abcdefghijklmnopqrstuvwxyz012","status":"ATIVA"}`

func TestReadDueCharge(t *testing.T) {
	var query string
	status := http.StatusOK
	var signer *jws.Signer
	mux := http.NewServeMux()
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(signer.JWKS()) })
	mux.HandleFunc("/qr/v2/cobv/tok", func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/jose")
		w.WriteHeader(status)
		token, _ := signer.Sign([]byte(cobvJSON))
		_, _ = w.Write([]byte(token))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	var err error
	if signer, err = jws.NewSigner(srv.URL + "/jwks"); err != nil {
		t.Fatal(err)
	}
	loc := strings.TrimPrefix(srv.URL, "http://") + "/qr/v2/cobv/tok"

	p, token, err := NewLocationClient("http").ReadDueCharge(context.Background(), loc, date("2026-12-05"), DefaultMunicipality)
	if err != nil {
		t.Fatal(err)
	}
	if query != "DPP=2026-12-05&codMun=3550308" {
		t.Errorf("query = %q", query)
	}
	if token == "" || p.Valor.Final != "102.10" || p.Valor.Multa != "2.00" || p.Calendario.DataDeVencimento != "2026-12-04" ||
		p.Calendario.ValidadeAposVencimento != 30 || p.Recebedor == nil || p.Recebedor.Nome != "Bruno Lima" {
		t.Fatalf("payload = %+v", p)
	}

	status = http.StatusBadRequest
	if _, _, err := NewLocationClient("http").ReadDueCharge(context.Background(), loc, date("2027-12-05"), ""); !errors.Is(err, ErrChargeDateRefused) {
		t.Fatalf("400: %v", err)
	}
	if query != "DPP=2027-12-05" {
		t.Errorf("query without codMun = %q", query)
	}
	// An immediate charge read with no query: a 400 is the location failing, not a refused date.
	if _, _, err := NewLocationClient("http").ReadCharge(context.Background(), loc); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("400 of a cob: %v", err)
	}
}
