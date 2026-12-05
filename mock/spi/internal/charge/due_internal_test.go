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
