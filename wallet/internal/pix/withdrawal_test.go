package pix

import (
	"errors"
	"regexp"
	"strings"
	"testing"
)

func TestPacs008Withdrawal(t *testing.T) {
	tests := map[string]struct {
		w     Withdrawal
		total int64
		want  []string
	}{
		"saque by the facilitator": {Withdrawal{Purpose: PurposeWithdrawal, AgentMode: AgentFacilitator, Facilitator: "99000002", CashCents: 10000}, 10000,
			[]string{`<Cd>OTHR</Cd>`, `<Prtry>AGFSS</Prtry>`, `<Issr>99000002</Issr>`, `<Amt Ccy="BRL">100.00</Amt>`, `<Rsn>VLDN</Rsn>`}},
		"troco": {Withdrawal{Purpose: PurposeChange, AgentMode: AgentCommerce, Facilitator: "99000003", CashCents: 5000, PurchaseCents: 3000}, 8000,
			[]string{`<Cd>GSCB</Cd>`, `<Prtry>AGTEC</Prtry>`, `<Rsn>VLCP</Rsn>`, `<Amt Ccy="BRL">30.00</Amt>`, `<Amt Ccy="BRL">50.00</Amt>`}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			o := testOrder()
			o.AmountCents, o.Initiation, o.TxID, o.Message = tt.total, "QRDN", "abcdefghijklmnopqrstuvwxyz0123", ""
			w := tt.w
			o.Withdrawal = &w
			_, body, err := NewPacs008("99000001", o, testNow)
			if err != nil {
				t.Fatal(err)
			}
			text := string(body)
			for _, want := range tt.want {
				if !strings.Contains(text, want) {
					t.Errorf("missing %s in:\n%s", want, text)
				}
			}
			if strings.Contains(text, "<Ustrd>") {
				t.Errorf("empty Ustrd written:\n%s", text)
			}
			// the order of RmtInf: Ustrd before Strd, and VLCP before VLDN as in the catalog's example
			if regexp.MustCompile(`(?s)VLDN.*VLCP`).MatchString(text) {
				t.Errorf("VLDN before VLCP:\n%s", text)
			}
			got, err := ParsePacs008(body)
			if err != nil || len(got) != 1 || got[0].Withdrawal == nil || *got[0].Withdrawal != tt.w {
				t.Fatalf("parsed %+v, %v", got, err)
			}
		})
	}
}

func TestPacs008WithdrawalRefused(t *testing.T) {
	ok := Withdrawal{Purpose: PurposeChange, AgentMode: AgentCommerce, Facilitator: "99000003", CashCents: 5000, PurchaseCents: 3000}
	for name, change := range map[string]func(*Withdrawal, *int64){
		"sum off":                  func(_ *Withdrawal, total *int64) { *total = 7000 },
		"troco by the facilitator": func(w *Withdrawal, _ *int64) { w.AgentMode = AgentFacilitator },
		"saque with a purchase":    func(w *Withdrawal, _ *int64) { w.Purpose = PurposeWithdrawal },
		"bad facilitator":          func(w *Withdrawal, _ *int64) { w.Facilitator = "1" },
		"IPAY":                     func(w *Withdrawal, _ *int64) { w.Purpose = PurposePayment },
		"no cash":                  func(w *Withdrawal, total *int64) { w.CashCents, *total = 0, 3000 },
	} {
		w, total := ok, int64(8000)
		change(&w, &total)
		o := testOrder()
		o.AmountCents, o.Withdrawal = total, &w
		if _, _, err := NewPacs008("99000001", o, testNow); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRetiradaItem(t *testing.T) {
	item := &RetiradaItem{Valor: "10.00"}
	for name, tt := range map[string]struct {
		r       *Retirada
		purpose string
	}{
		"none":  {nil, ""},
		"empty": {&Retirada{}, ""},
		"both":  {&Retirada{Saque: item, Troco: item}, ""},
		"saque": {&Retirada{Saque: item}, PurposeWithdrawal},
		"troco": {&Retirada{Troco: item}, PurposeChange},
	} {
		if got, purpose := tt.r.Item(); purpose != tt.purpose || (purpose != "") != (got != nil) {
			t.Errorf("%s: %v %q", name, got, purpose)
		}
	}
}
