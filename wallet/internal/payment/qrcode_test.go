package payment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"pixfake/wallet/internal/brcode"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pix"
)

// carlaCode is a static QR code of Carla, a customer of Banco Alfa (the fake DICT answers with her account).
func carlaCode(t *testing.T, cents int64, txID string) string {
	t.Helper()
	s, err := brcode.Encode(brcode.Code{Key: "bruno@example.com", AmountCents: cents, TxID: txID, Info: "Pedido 42", Name: "Carla Dias", City: "Recife"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestStaticQRCode(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.svc.WithCity("Recife").WithCity("")

	s, err := f.svc.StaticQRCode(ctx, StaticQRInput{AccountID: brunoID, Key: brunoKey, AmountCents: 2590, TxID: "pedido42", Info: "Pedido 42"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := brcode.Parse(s)
	want := brcode.Code{Key: brunoKey, Info: "Pedido 42", AmountCents: 2590, TxID: "pedido42", Name: "Bruno Lima", City: "Recife", MCC: "0000"}
	if err != nil || c != want {
		t.Fatalf("code = %+v, %v; want %+v", c, err, want)
	}

	if _, err := f.ledger.Open(ctx, ledger.Account{ID: "0a1b2c3d-0003-4000-8000-000000000003", Branch: "0001", Number: "00345678",
		HolderName: "Maria da Conceição Albuquerque", TaxID: "86288366757"}); err != nil {
		t.Fatal(err)
	}
	f.keys["maria@example.com"] = "0a1b2c3d-0003-4000-8000-000000000003"
	s, err = f.svc.StaticQRCode(ctx, StaticQRInput{AccountID: "0a1b2c3d-0003-4000-8000-000000000003", Key: "maria@example.com"})
	if c, _ = brcode.Parse(s); err != nil || c.Name != "Maria da Conceicao Albuqu" || c.City != "Recife" || c.AmountCents != 0 || c.TxID != "" {
		t.Fatalf("long name with accents: %+v, %v", c, err)
	}
}

func TestStaticQRCodeInvalid(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	tests := map[string]StaticQRInput{
		"no account":           {Key: brunoKey},
		"no key":               {AccountID: brunoID},
		"key of another":       {AccountID: brunoID, Key: anaKey},
		"key not of the bank":  {AccountID: brunoID, Key: "bruno@example.com"},
		"txid with a symbol":   {AccountID: brunoID, Key: brunoKey, TxID: "pedido-42"},
		"negative amount":      {AccountID: brunoID, Key: brunoKey, AmountCents: -1},
		"info that won't fit":  {AccountID: brunoID, Key: brunoKey, Info: strings.Repeat("i", 80)},
		"control char in info": {AccountID: brunoID, Key: brunoKey, Info: "a\nb"},
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := f.svc.StaticQRCode(ctx, in); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v; want ErrInvalid", err)
			}
		})
	}
	if err := f.ledger.SetStatus(ctx, brunoID, ledger.Blocked); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.StaticQRCode(ctx, StaticQRInput{AccountID: brunoID, Key: brunoKey}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("blocked account: %v", err)
	}
	if _, err := f.svc.StaticQRCode(ctx, StaticQRInput{AccountID: "0a1b2c3d-0009-4000-8000-000000000009", Key: brunoKey}); !errors.Is(err, ledger.ErrAccountNotFound) {
		t.Fatalf("unknown account: %v", err)
	}
}

func TestPayStaticQRCode(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r, err := f.svc.ResolveQRCode(ctx, anaID, carlaCode(t, 2590, "pedido42"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Info != "Pedido 42" || r.AmountCents != 2590 || r.TxID != "pedido42" || r.Initiation != InitiationStatic ||
		r.Payee.Name != "Carla Dias" || r.BookTransfer {
		t.Fatalf("resolution = %+v", r)
	}
	if len(f.dict.asked) != 1 || f.dict.asked[0].Key != "bruno@example.com" {
		t.Fatalf("DICT asked %+v", f.dict.asked)
	}

	if _, err := f.svc.Pay(ctx, PayInput{ResolutionID: r.ID, AmountCents: 2000}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("another amount: %v; want ErrInvalid", err)
	}
	p := f.pay(t, r.Resolution, 2590)
	if p.Initiation != InitiationStatic || p.TxID != "pedido42" {
		t.Fatalf("payment = %+v", p)
	}
	orders, err := pix.ParsePacs008(f.bank.bodies[0])
	if err != nil || orders[0].Initiation != InitiationStatic || orders[0].TxID != "pedido42" || orders[0].Key != "bruno@example.com" {
		t.Fatalf("order = %+v, %v", orders, err)
	}
	if got, _ := f.svc.Get(ctx, p.ID); got.Initiation != InitiationStatic || got.TxID != "pedido42" {
		t.Fatalf("stored = %+v", got)
	}
}

func TestPayStaticQRCodeAnyAmount(t *testing.T) {
	f := newFixture(t)
	r, err := f.svc.ResolveQRCode(context.Background(), anaID, carlaCode(t, 0, ""))
	if err != nil {
		t.Fatal(err)
	}
	p := f.pay(t, r.Resolution, 777)
	orders, _ := pix.ParsePacs008(f.bank.bodies[0])
	if p.AmountCents != 777 || p.TxID != "" || orders[0].Initiation != InitiationStatic || orders[0].TxID != "" {
		t.Fatalf("payment = %+v, order = %+v", p, orders)
	}
}

func TestPayStaticQRCodeOfTheWallet(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	code, err := f.svc.StaticQRCode(ctx, StaticQRInput{AccountID: brunoID, Key: brunoKey, AmountCents: 1500, TxID: "mesa7"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.svc.ResolveQRCode(ctx, anaID, code)
	if err != nil || !r.BookTransfer || r.PayeeAccountID != brunoID {
		t.Fatalf("resolution = %+v, %v", r, err)
	}
	p := f.pay(t, r.Resolution, 1500)
	if p.Type != TypeBookTransfer || p.Status != Settled || p.TxID != "mesa7" {
		t.Fatalf("payment = %+v", p)
	}
	page, err := f.svc.List(ctx, ListInput{AccountID: brunoID})
	if err != nil || len(page.Payments) != 1 || page.Payments[0].TxID != "mesa7" || page.Payments[0].Initiation != InitiationStatic {
		t.Fatalf("Bruno's side = %+v, %v", page.Payments, err)
	}

	if n, err := f.svc.ReportBookTransfers(ctx); err != nil || n != 1 {
		t.Fatalf("reported %d, %v", n, err)
	}
	if s := compact(f.bank.bodies[0]); !strings.Contains(s, "<Prtry>QRES</Prtry>") {
		t.Fatalf("report:\n%s", s)
	}

	if _, err := f.svc.ResolveQRCode(ctx, brunoID, code); !errors.Is(err, ErrInvalid) {
		t.Fatalf("paying one's own QR code: %v", err)
	}
}

func TestResolveQRCodeRefused(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	dynamic, _ := brcode.Encode(brcode.Code{URL: "pix.example.com/cob/abc", Name: "Carla Dias", City: "Recife"})
	saque := "00020126450014br.gov.bcb.pix0111123456789000308999999995204000053039865802BR5903Ana6006Recife6304"
	saque += crc(saque)
	tests := map[string]struct {
		payload string
		want    error
	}{
		"not a BR Code":   {"hello", ErrQRCodeInvalid},
		"broken CRC":      {carlaCode(t, 0, "")[:20] + "x", ErrQRCodeInvalid},
		"dynamic for now": {dynamic, ErrQRCodeUnsupported},
		"Pix Saque":       {saque, ErrQRCodeUnsupported},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := f.svc.ResolveQRCode(ctx, anaID, tt.payload); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v; want %v", err, tt.want)
			}
		})
	}
	if len(f.dict.asked) != 0 {
		t.Fatalf("the DICT was asked about a code that was refused")
	}
}

func TestReceiveQRCodePayment(t *testing.T) {
	f := newFixture(t)
	o := anaOrder()
	o.Initiation, o.TxID = InitiationStatic, "pedido42"
	if err := f.svc.OnPaymentOrder(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	in := f.received(t)
	if len(in) != 1 || in[0].Initiation != InitiationStatic || in[0].TxID != "pedido42" {
		t.Fatalf("received = %+v", in)
	}
}

// crc is the BR Code's CRC-16/CCITT-FALSE, to finish a payload written by hand.
func crc(s string) string {
	c := uint16(0xFFFF)
	for i := 0; i < len(s); i++ {
		c ^= uint16(s[i]) << 8
		for range 8 {
			if c&0x8000 != 0 {
				c = c<<1 ^ 0x1021
			} else {
				c <<= 1
			}
		}
	}
	return fmt.Sprintf("%04X", c)
}
