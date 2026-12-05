package cob

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"pixfake/wallet/internal/pix"
)

const walletISPB = "99000001"

func trocoInput() Input {
	in := input()
	in.AmountCents = 3000
	in.Withdrawal = &pix.Retirada{Troco: &pix.RetiradaItem{
		Valor: "50.00", ModalidadeAgente: pix.AgentCommerce, PrestadorDoServicoDeSaque: walletISPB,
	}}
	return in
}

func saqueInput() Input {
	in := input()
	in.AmountCents = 0
	in.Withdrawal = &pix.Retirada{Saque: &pix.RetiradaItem{
		Valor: "100.00", ModalidadeAgente: pix.AgentFacilitator, PrestadorDoServicoDeSaque: walletISPB,
	}}
	return in
}

func TestCreateWithdrawal(t *testing.T) {
	f := newFixture(t)
	f.svc.WithISPB(walletISPB)
	ctx := context.Background()

	c, err := f.svc.Create(ctx, anaID, txID, trocoInput())
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.Get(ctx, anaID, txID)
	if err != nil || got.Withdrawal == nil || got.Withdrawal.Troco == nil || got.Withdrawal.Troco.Valor != "50.00" {
		t.Fatalf("read = %+v, %v", got.Withdrawal, err)
	}
	token, err := f.svc.Payload(ctx, c.Location.Token)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1])
	var p pix.CobPayload
	if err := json.Unmarshal(raw, &p); err != nil || p.Valor.Original != "30.00" || p.Valor.Retirada == nil ||
		p.Valor.Retirada.Troco == nil || p.Valor.Retirada.Troco.PrestadorDoServicoDeSaque != walletISPB {
		t.Fatalf("payload = %+v, %v", p.Valor, err)
	}

	// a revision keeps it, and may change the cash
	cash := &pix.Retirada{Troco: &pix.RetiradaItem{Valor: "20.00", ModalidadeAgente: pix.AgentOther, PrestadorDoServicoDeSaque: walletISPB}}
	if c, err = f.svc.Revise(ctx, anaID, txID, Revision{Withdrawal: &cash}); err != nil || c.Withdrawal.Troco.Valor != "20.00" {
		t.Fatalf("revised = %+v, %v", c.Withdrawal, err)
	}
	if old, err := f.svc.GetRevision(ctx, anaID, txID, 0); err != nil || old.Withdrawal.Troco.Valor != "50.00" {
		t.Fatalf("revision 0 = %+v, %v", old.Withdrawal, err)
	}

	if _, err := f.svc.Create(ctx, anaID, "saque42abcdefghijklmnopqrst", saqueInput()); err != nil {
		t.Fatalf("saque: %v", err)
	}

	bad := map[string]func(*Input){
		"both":                     func(in *Input) { in.Withdrawal.Saque = in.Withdrawal.Troco },
		"none":                     func(in *Input) { in.Withdrawal.Troco = nil },
		"troco without a purchase": func(in *Input) { in.AmountCents = 0 },
		"editable purchase":        func(in *Input) { in.Editable = true },
		"other facilitator":        func(in *Input) { in.Withdrawal.Troco.PrestadorDoServicoDeSaque = "99000002" },
		"troco by the facilitator": func(in *Input) { in.Withdrawal.Troco.ModalidadeAgente = pix.AgentFacilitator },
		"zero cash, fixed":         func(in *Input) { in.Withdrawal.Troco.Valor = "0.00" },
		"cash format":              func(in *Input) { in.Withdrawal.Troco.Valor = "5" },
		"modality 2":               func(in *Input) { in.Withdrawal.Troco.ModalidadeAlteracao = 2 },
		"saque with a purchase": func(in *Input) {
			in.Withdrawal = &pix.Retirada{Saque: in.Withdrawal.Troco}
		},
	}
	for name, change := range bad {
		in := trocoInput()
		change(&in)
		if _, err := f.svc.Create(ctx, anaID, "", in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	in := trocoInput()
	in.Withdrawal.Troco.Valor, in.Withdrawal.Troco.ModalidadeAlteracao = "0.00", 1
	if _, err := f.svc.Create(ctx, anaID, "", in); err != nil {
		t.Errorf("cash the payer chooses: %v", err)
	}

	f.svc.WithISPB("")
	if _, err := f.svc.Create(ctx, anaID, "", trocoInput()); !errors.Is(err, ErrInvalid) {
		t.Errorf("without the wallet's ISPB: %v", err)
	}
}

func TestWithdrawalPaymentReason(t *testing.T) {
	f := newFixture(t)
	f.svc.WithISPB(walletISPB)
	ctx := context.Background()
	if _, err := f.svc.Create(ctx, anaID, txID, trocoInput()); err != nil {
		t.Fatal(err)
	}
	plain := "plain42abcdefghijklmnopqrst"
	if _, err := f.svc.Create(ctx, anaID, plain, input()); err != nil {
		t.Fatal(err)
	}
	ok := pix.Withdrawal{Purpose: pix.PurposeChange, AgentMode: pix.AgentCommerce, Facilitator: walletISPB, CashCents: 5000, PurchaseCents: 3000}
	with := func(change func(*pix.Withdrawal)) *pix.Withdrawal {
		w := ok
		change(&w)
		return &w
	}
	for name, tt := range map[string]struct {
		txid  string
		cents int64
		w     *pix.Withdrawal
		want  string
	}{
		"troco":                   {txID, 8000, &ok, ""},
		"troco paid as a payment": {txID, 8000, nil, "INDT"},
		"paid as a saque":         {txID, 8000, with(func(w *pix.Withdrawal) { w.Purpose = pix.PurposeWithdrawal }), "INDT"},
		"other agent":             {txID, 8000, with(func(w *pix.Withdrawal) { w.AgentMode = pix.AgentOther }), "INDT"},
		"other facilitator":       {txID, 8000, with(func(w *pix.Withdrawal) { w.Facilitator = "99000002" }), "INDT"},
		"other cash":              {txID, 7000, with(func(w *pix.Withdrawal) { w.CashCents = 4000 }), "INDT"},
		"other purchase":          {txID, 7000, with(func(w *pix.Withdrawal) { w.PurchaseCents = 2000 }), "INDT"},
		"payment as a troco":      {plain, 1250, with(func(w *pix.Withdrawal) { w.PurchaseCents, w.CashCents = 1000, 250 }), "INDT"},
	} {
		got, err := f.svc.PaymentReason(ctx, anaID, tt.txid, tt.cents, tt.w)
		if err != nil || got != tt.want {
			t.Errorf("%s: PaymentReason = %q, %v; want %q", name, got, err, tt.want)
		}
	}
}
