package charge_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"pixfake/mock/spi/internal/charge"
	"pixfake/mock/spi/internal/pix"
)

func saqueInput() charge.Input {
	return charge.Input{Participant: alfa, Account: carlos, Key: key, Withdrawal: charge.Withdrawal{
		Kind: charge.KindSaque, CashCents: 10000, AgentMode: charge.AgentFacilitator,
	}}
}

func trocoInput() charge.Input {
	return charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 3000, Withdrawal: charge.Withdrawal{
		Kind: charge.KindTroco, CashCents: 5000, AgentMode: charge.AgentCommerce, Facilitator: "99000003",
	}}
}

func TestCreateWithdrawal(t *testing.T) {
	e := newEnv(t)
	c, _ := e.create(t, saqueInput())
	if c.Withdrawal.Facilitator != alfa {
		t.Fatalf("facilitator = %q, want the bank", c.Withdrawal.Facilitator)
	}
	_, ct, body := e.location(t, c)
	if ct != "application/jose" {
		t.Fatalf("content type %q", ct)
	}
	p := verify(t, body)
	if r := p.Valor.Retirada; p.Valor.Original != "0.00" || r == nil || r.Saque == nil || r.Troco != nil ||
		r.Saque.Valor != "100.00" || r.Saque.ModalidadeAgente != "AGPSS" || r.Saque.PrestadorDoServicoDeSaque != alfa {
		t.Fatalf("payload valor = %+v", p.Valor)
	}

	c, _ = e.create(t, trocoInput())
	p = verify(t, func() string { _, _, b := e.location(t, c); return b }())
	if r := p.Valor.Retirada; p.Valor.Original != "30.00" || r == nil || r.Troco == nil || r.Troco.Valor != "50.00" ||
		r.Troco.PrestadorDoServicoDeSaque != "99000003" {
		t.Fatalf("payload valor = %+v", p.Valor)
	}

	bad := map[string]func(*charge.Input){
		"saque with a purchase":    func(in *charge.Input) { in.AmountCents = 100 },
		"troco without a purchase": func(in *charge.Input) { in.Withdrawal.Kind = charge.KindTroco },
		"editable purchase":        func(in *charge.Input) { in.Editable = true },
		"zero cash, fixed":         func(in *charge.Input) { in.Withdrawal.CashCents = 0 },
		"unknown kind":             func(in *charge.Input) { in.Withdrawal.Kind = "cashback" },
		"unknown agent":            func(in *charge.Input) { in.Withdrawal.AgentMode = "AGXXX" },
		"bad facilitator":          func(in *charge.Input) { in.Withdrawal.Facilitator = "123" },
		"with a due date":          func(in *charge.Input) { in.DueDate = "2026-12-10" },
	}
	for name, change := range bad {
		in := saqueInput()
		change(&in)
		if _, _, err := e.svc.Create(context.Background(), in); !errors.Is(err, charge.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	in := trocoInput()
	in.Withdrawal.AgentMode = charge.AgentFacilitator
	if _, _, err := e.svc.Create(context.Background(), in); !errors.Is(err, charge.ErrInvalid) {
		t.Errorf("troco by the facilitator: %v", err)
	}
	in = saqueInput()
	in.Withdrawal.CashCents, in.Withdrawal.Editable = 0, true
	if _, _, err := e.svc.Create(context.Background(), in); err != nil {
		t.Errorf("saque the payer chooses: %v", err)
	}
}

func TestWithdrawalResponder(t *testing.T) {
	ctx := context.Background()
	saque := &pix.Withdrawal{Purpose: "OTHR", AgentMode: "AGFSS", Facilitator: alfa, CashCents: 10000}
	troco := &pix.Withdrawal{Purpose: "GSCB", AgentMode: "AGTEC", Facilitator: "99000003", CashCents: 5000, PurchaseCents: 3000}
	with := func(w *pix.Withdrawal, change func(*pix.Withdrawal)) *pix.Withdrawal {
		c := *w
		change(&c)
		return &c
	}
	for name, tt := range map[string]struct {
		in    charge.Input
		w     *pix.Withdrawal
		cents int64
		code  string
	}{
		"saque":                     {saqueInput(), saque, 10000, ""},
		"troco":                     {trocoInput(), troco, 8000, ""},
		"saque paid as a payment":   {saqueInput(), nil, 10000, "INDT"},
		"payment paid as a troco":   {charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 3000}, troco, 8000, "INDT"},
		"saque with another cash":   {saqueInput(), with(saque, func(w *pix.Withdrawal) { w.CashCents = 5000 }), 5000, "INDT"},
		"saque with another agent":  {saqueInput(), with(saque, func(w *pix.Withdrawal) { w.AgentMode = "AGTEC" }), 10000, "INDT"},
		"troco with another seller": {trocoInput(), with(troco, func(w *pix.Withdrawal) { w.Facilitator = alfa }), 8000, "INDT"},
		"troco with a purchase off": {trocoInput(), with(troco, func(w *pix.Withdrawal) { w.PurchaseCents = 2000 }), 7000, "INDT"},
		"troco paid as a saque":     {trocoInput(), with(troco, func(w *pix.Withdrawal) { w.Purpose = "OTHR" }), 8000, "INDT"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			c, _ := e.create(t, tt.in)
			p := pix.Payment{Kind: pix.KindPayment, Initiation: "QRDN", TxID: c.TxID, EndToEndID: "E1", PayeeISPB: alfa,
				PayeeAccount: carlos, PayeeKey: key, AmountCents: tt.cents, Withdrawal: tt.w}
			d := (charge.Responder{Charges: e.svc, Next: pix.AcceptAll{}}).Decide(ctx, p)
			if d.ReasonCode != tt.code || d.Accept != (tt.code == "") {
				t.Fatalf("decision = %+v; want %q", d, tt.code)
			}
		})
	}
}

func TestControlCreateWithdrawal(t *testing.T) {
	e := newEnv(t)
	body := `{"participant":"` + alfa + `","account":"` + carlos + `","key":"` + key + `","amount":"30.00",
		"withdrawal":{"kind":"troco","amount":"50.00","agent_mode":"AGTEC"}}`
	resp, err := http.Post(e.srv.URL+"/mock/charges", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var v struct {
		Withdrawal struct {
			Kind, Amount, Facilitator string
			AgentMode                 string `json:"agent_mode"`
		} `json:"withdrawal"`
	}
	if resp.StatusCode != http.StatusCreated || json.NewDecoder(resp.Body).Decode(&v) != nil {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if v.Withdrawal.Kind != "troco" || v.Withdrawal.Amount != "50.00" || v.Withdrawal.Facilitator != alfa || v.Withdrawal.AgentMode != "AGTEC" {
		t.Fatalf("view = %+v", v)
	}
}
