package payment

import (
	"context"
	"errors"
	"testing"
	"time"

	"pixfake/wallet/internal/pix"
)

const facilitator = "99000002"

// withdrawalCharge serves a saque (original 0.00) or a troco (original the purchase) with the cash given.
func (f *fixture) withdrawalCharge(original, cash string, troco, editable bool) *fakeCharges {
	c := f.charge(original, false)
	item := &pix.RetiradaItem{Valor: cash, ModalidadeAgente: pix.AgentCommerce, PrestadorDoServicoDeSaque: facilitator}
	if editable {
		item.ModalidadeAlteracao = 1
	}
	c.payload.Valor.Retirada = &pix.Retirada{Saque: item}
	if troco {
		c.payload.Valor.Retirada = &pix.Retirada{Troco: item}
	}
	return c
}

func TestPayWithdrawal(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.withdrawalCharge("0.00", "100.00", false, false)
	r, err := f.svc.ResolveQRCode(ctx, anaID, dynamicCode)
	if err != nil {
		t.Fatal(err)
	}
	want := pix.Withdrawal{Purpose: pix.PurposeWithdrawal, AgentMode: pix.AgentCommerce, Facilitator: facilitator, CashCents: 10000}
	if r.AmountCents != 10000 || r.Withdrawal == nil || *r.Withdrawal != want || r.CashEditable {
		t.Fatalf("resolution = %+v", r)
	}
	if _, err := f.svc.Pay(ctx, PayInput{ResolutionID: r.ID, AmountCents: 5000}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("another amount: %v", err)
	}
	p := f.pay(t, r.Resolution, 10000)
	if p.Withdrawal == nil || *p.Withdrawal != want {
		t.Fatalf("payment = %+v", p)
	}
	stored, err := f.svc.Get(ctx, p.ID)
	if err != nil || stored.Withdrawal == nil || *stored.Withdrawal != want {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	orders, err := pix.ParsePacs008(f.bank.bodies[0])
	if err != nil || orders[0].Withdrawal == nil || *orders[0].Withdrawal != want || orders[0].AmountCents != 10000 {
		t.Fatalf("order = %+v, %v", orders, err)
	}
}

func TestPayChangeEditable(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.withdrawalCharge("30.00", "20.00", true, true)
	r, err := f.svc.ResolveQRCode(ctx, anaID, dynamicCode)
	if err != nil {
		t.Fatal(err)
	}
	if r.AmountCents != 0 || r.SuggestedCents != 5000 || !r.CashEditable || r.Withdrawal.PurchaseCents != 3000 ||
		r.Withdrawal.Purpose != pix.PurposeChange {
		t.Fatalf("resolution = %+v", r)
	}
	if _, err := f.svc.Pay(ctx, PayInput{ResolutionID: r.ID, AmountCents: 3000}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no cash: %v", err)
	}
	if _, err := f.svc.Pay(ctx, PayInput{ResolutionID: r.ID, AmountCents: 3000 + 50001}); !errors.Is(err, ErrWithdrawalLimit) {
		t.Fatalf("above the day limit: %v", err)
	}
	p := f.pay(t, r.Resolution, 8000)
	if w := p.Withdrawal; w == nil || w.CashCents != 5000 || w.PurchaseCents != 3000 || w.Purpose != pix.PurposeChange {
		t.Fatalf("payment = %+v", p)
	}
}

func TestWithdrawalLimits(t *testing.T) {
	night := time.Date(2026, 11, 21, 23, 30, 0, 0, time.UTC) // 20:30 in Brasília
	early := time.Date(2026, 11, 21, 8, 59, 0, 0, time.UTC)  // 05:59
	day := time.Date(2026, 11, 21, 9, 0, 0, 0, time.UTC)     // 06:00
	tests := map[string]struct {
		at   time.Time
		cash string
		ok   bool
	}{
		"day, at the limit":    {day, "500.00", true},
		"day, above":           {day, "500.01", false},
		"night, at the limit":  {night, "100.00", true},
		"night, above":         {night, "100.01", false},
		"before 06:00, above":  {early, "150.00", false},
		"custom limit, inside": {day, "500.00", true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.clock = tt.at
			f.withdrawalCharge("0.00", tt.cash, false, false)
			_, err := f.svc.ResolveQRCode(context.Background(), anaID, dynamicCode)
			if tt.ok != (err == nil) || (err != nil && !errors.Is(err, ErrWithdrawalLimit)) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	f := newFixture(t)
	f.clock = day
	f.svc.WithWithdrawalLimits(20000, 0)
	f.withdrawalCharge("0.00", "200.01", false, false)
	if _, err := f.svc.ResolveQRCode(context.Background(), anaID, dynamicCode); !errors.Is(err, ErrWithdrawalLimit) {
		t.Fatalf("configured day limit: %v", err)
	}
}

func TestResolveWithdrawalInvalid(t *testing.T) {
	tests := map[string]func(*fakeCharges){
		"both":                  func(c *fakeCharges) { c.payload.Valor.Retirada.Troco = c.payload.Valor.Retirada.Saque },
		"saque with a purchase": func(c *fakeCharges) { c.payload.Valor.Original = "10.00" },
		"original editable":     func(c *fakeCharges) { c.payload.Valor.ModalidadeAlteracao = 1 },
		"troco without purchase": func(c *fakeCharges) {
			c.payload.Valor.Retirada = &pix.Retirada{Troco: c.payload.Valor.Retirada.Saque}
		},
		"troco by the facilitator": func(c *fakeCharges) {
			c.payload.Valor.Original = "10.00"
			c.payload.Valor.Retirada = &pix.Retirada{Troco: c.payload.Valor.Retirada.Saque}
			c.payload.Valor.Retirada.Troco.ModalidadeAgente = pix.AgentFacilitator
		},
		"zero cash, fixed":   func(c *fakeCharges) { c.payload.Valor.Retirada.Saque.Valor = "0.00" },
		"cash format":        func(c *fakeCharges) { c.payload.Valor.Retirada.Saque.Valor = "10" },
		"unknown agent":      func(c *fakeCharges) { c.payload.Valor.Retirada.Saque.ModalidadeAgente = "AGXXX" },
		"bad facilitator":    func(c *fakeCharges) { c.payload.Valor.Retirada.Saque.PrestadorDoServicoDeSaque = "1234" },
		"modality of cash 2": func(c *fakeCharges) { c.payload.Valor.Retirada.Saque.ModalidadeAlteracao = 2 },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			c := f.withdrawalCharge("0.00", "50.00", false, false)
			change(c)
			if _, err := f.svc.ResolveQRCode(context.Background(), anaID, dynamicCode); !errors.Is(err, ErrQRCodeInvalid) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	f := newFixture(t)
	c := f.withdrawalCharge("0.00", "50.00", false, false)
	c.payload.Valor.Retirada.Saque.ModalidadeAgente = pix.AgentFacilitator
	if _, err := f.svc.ResolveQRCode(context.Background(), anaID, dynamicCode); err != nil {
		t.Fatalf("saque by the facilitator: %v", err)
	}
}

func TestReceiveWithdrawal(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	charges := f.withOwnCharges("")
	o := chargeOrder()
	w := pix.Withdrawal{Purpose: pix.PurposeChange, AgentMode: pix.AgentCommerce, Facilitator: walletISPB, CashCents: 50, PurchaseCents: 1000}
	o.Withdrawal = &w
	if err := f.svc.OnPaymentOrder(ctx, o); err != nil {
		t.Fatal(err)
	}
	if len(charges.calls) != 1 || charges.calls[0].withdrawal == nil || *charges.calls[0].withdrawal != w {
		t.Fatalf("calls = %+v", charges.calls)
	}
	in := f.received(t)
	if len(in) != 1 || in[0].Withdrawal == nil || *in[0].Withdrawal != w {
		t.Fatalf("received = %+v", in)
	}
}

func TestBookTransferWithdrawal(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	charges := f.withOwnCharges("")
	r, err := f.svc.resolve(ctx, Resolution{
		AccountID: anaID, Key: brunoKey, Initiation: InitiationDynamic, TxID: ownTxID, CashEditable: true,
		Withdrawal: &pix.Withdrawal{Purpose: pix.PurposeChange, AgentMode: pix.AgentCommerce, Facilitator: walletISPB, PurchaseCents: 2000},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := f.pay(t, r, 2500)
	want := pix.Withdrawal{Purpose: pix.PurposeChange, AgentMode: pix.AgentCommerce, Facilitator: walletISPB, CashCents: 500, PurchaseCents: 2000}
	if p.Type != TypeBookTransfer || p.Withdrawal == nil || *p.Withdrawal != want {
		t.Fatalf("payment = %+v", p)
	}
	if len(charges.calls) != 1 || charges.calls[0].withdrawal == nil || *charges.calls[0].withdrawal != want {
		t.Fatalf("calls = %+v", charges.calls)
	}
	page, err := f.svc.List(ctx, ListInput{AccountID: brunoID})
	if err != nil || len(page.Payments) != 1 || page.Payments[0].Withdrawal == nil || *page.Payments[0].Withdrawal != want {
		t.Fatalf("Bruno's side = %+v, %v", page.Payments, err)
	}
}
