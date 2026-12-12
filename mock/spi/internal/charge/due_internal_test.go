package charge

import (
	"testing"
	"time"
)

func date(s string) time.Time {
	d, err := ParseDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

// The same rules as the wallet's (wallet/internal/pix/cobv_test.go has the full table): a few cases to keep the copy
// honest.
func TestDueAmount(t *testing.T) {
	due := date("2020-12-10") // a Thursday
	tests := []struct {
		terms DueTerms
		day   string
		want  DueAmount
	}{
		{DueTerms{Desconto: &Discount{Modalidade: 3, ValorPerc: "100.00"}}, "2020-12-07",
			DueAmount{Original: 100000, Discount: 30000, Final: 70000}},
		{DueTerms{Multa: &DueTerm{2, "2.00"}, Juros: &DueTerm{1, "0.50"}}, "2020-12-14",
			DueAmount{Original: 100000, Fine: 2000, Interest: 200, Final: 102200}},
		{DueTerms{Juros: &DueTerm{3, "1.00"}}, "2021-01-09", DueAmount{Original: 100000, Interest: 1000, Final: 101000}},
		{DueTerms{Abatimento: &DueTerm{1, "500.00"}, Multa: &DueTerm{2, "10.00"}}, "2020-12-11",
			DueAmount{Original: 100000, Rebate: 50000, Fine: 5000, Final: 55000}},
	}
	for _, tt := range tests {
		if got := tt.terms.Amount(100000, due, date(tt.day)); got != tt.want {
			t.Errorf("Amount(%+v, %s) = %+v; want %+v", tt.terms, tt.day, got, tt.want)
		}
	}
	if got := LastPayableDay(date("2021-08-28"), 5); FormatDate(got) != "2021-09-06" {
		t.Errorf("LastPayableDay = %s", FormatDate(got))
	}
	if err := (DueTerms{Abatimento: &DueTerm{2, "100.00"}}).Check(100, due); err == nil {
		t.Error("an abatimento of 100% was accepted")
	}
}

func TestNationalHolidays(t *testing.T) {
	if got := easterSunday(2026); FormatDate(got) != "2026-04-05" {
		t.Errorf("easterSunday(2026) = %s", FormatDate(got))
	}
	if got := easterSunday(2027); FormatDate(got) != "2027-03-28" {
		t.Errorf("easterSunday(2027) = %s", FormatDate(got))
	}
	tests := map[string]bool{
		"2026-04-03": false, // Good Friday
		"2026-04-06": true,
		"2026-02-16": false, // Carnival Monday
		"2026-02-18": true,
		"2026-06-04": false, // Corpus Christi
		"2026-12-25": false,
		"2023-11-20": true, // Consciência Negra, a holiday only from 2024
		"2024-11-20": false,
		"2027-02-08": false,
		"2027-02-10": true,
	}
	for d, want := range tests {
		if got := businessDay(date(d)); got != want {
			t.Errorf("businessDay(%s) = %v; want %v", d, got, want)
		}
	}
	// Due on Good Friday is paid late from the Monday after it; Carnival days are not counted as late.
	terms := DueTerms{Multa: &DueTerm{2, "2.00"}, Juros: &DueTerm{5, "1.00"}}
	if got := terms.Amount(10000, date("2026-04-03"), date("2026-04-06")); got != (DueAmount{Original: 10000, Final: 10000}) {
		t.Errorf("paid on the business day after Good Friday = %+v", got)
	}
	if got := terms.Amount(10000, date("2027-02-05"), date("2027-02-10")); got != (DueAmount{Original: 10000, Fine: 200, Interest: 100, Final: 10300}) {
		t.Errorf("paid across Carnival = %+v", got)
	}
}
