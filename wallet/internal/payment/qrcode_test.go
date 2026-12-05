package payment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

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

type fakeCharges struct {
	payload pix.CobPayload
	due     pix.CobVPayload
	token   string
	err     error
	asked   []string
	dpp     time.Time
	codMun  string
}

func (c *fakeCharges) ReadDueCharge(_ context.Context, location string, dpp time.Time, codMun string) (pix.CobVPayload, string, error) {
	c.asked, c.dpp, c.codMun = append(c.asked, location), dpp, codMun
	return c.due, c.token, c.err
}

func (c *fakeCharges) ReadCharge(_ context.Context, location string) (pix.CobPayload, string, error) {
	c.asked = append(c.asked, location)
	return c.payload, c.token, c.err
}

const chargeTxID = "abcdefghijklmnopqrstuvwxyz012"

func (f *fixture) charge(original string, editable bool) *fakeCharges {
	var p pix.CobPayload
	p.Calendario.Criacao, p.Calendario.Expiracao = f.clock.Add(-time.Minute), 3600
	p.Valor.Original = original
	if editable {
		p.Valor.ModalidadeAlteracao = 1
	}
	p.Chave, p.TxID, p.Status = "bruno@example.com", chargeTxID, pix.CobActive
	p.SolicitacaoPagador = "Número do pedido?"
	p.InfoAdicionais = []pix.InfoAdicional{{Nome: "Mesa", Valor: "7"}, {Nome: "Garçom", Valor: "Rui"}}
	p.Revisao = 2
	c := &fakeCharges{payload: p, token: "eyJhbGciOiJQUzI1NiJ9.eyJ0eGlkIjoiYWJjIn0.c2ln"}
	f.svc.WithCharges(c)
	return c
}

var dynamicCode = func() string {
	s, err := brcode.Encode(brcode.Code{URL: "pix.alfa.example/qr/v2/cob/tok", AmountCents: 1, TxID: "ignored", Name: "Carla Dias", City: "Recife", OneUse: true})
	if err != nil {
		panic(err)
	}
	return s
}()

func TestPayDynamicQRCode(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	charges := f.charge("12.00", false)

	r, err := f.svc.ResolveQRCode(ctx, anaID, dynamicCode)
	if err != nil {
		t.Fatal(err)
	}
	if len(charges.asked) != 1 || charges.asked[0] != "pix.alfa.example/qr/v2/cob/tok" {
		t.Fatalf("read %v", charges.asked)
	}
	if r.Initiation != InitiationDynamic || r.TxID != chargeTxID || r.AmountCents != 1200 || r.SuggestedCents != 0 ||
		r.PayerRequest != "Número do pedido?" || r.Info != "Mesa: 7; Garçom: Rui" || r.Payee.Name != "Carla Dias" ||
		!r.ExpiresAt.Equal(f.clock.Add(59*time.Minute)) {
		t.Fatalf("resolution = %+v", r)
	}
	stored, found, err := f.store.Resolution(ctx, r.ID)
	if err != nil || !found || stored.ChargeJWS != charges.token || stored.ChargeRevision != 2 {
		t.Fatalf("stored resolution = %+v, %v, %v; want the token read and revision 2", stored, found, err)
	}
	if _, err := f.svc.Pay(ctx, PayInput{ResolutionID: r.ID, AmountCents: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("the BR Code's amount must be ignored: %v", err)
	}
	p := f.pay(t, r.Resolution, 1200)
	orders, err := pix.ParsePacs008(f.bank.bodies[0])
	if err != nil || orders[0].Initiation != InitiationDynamic || orders[0].TxID != chargeTxID || orders[0].Message != "lunch" ||
		p.Initiation != InitiationDynamic {
		t.Fatalf("order = %+v, %v; payment = %+v", orders, err, p)
	}
}

func TestPayDynamicQRCodeAmountEditable(t *testing.T) {
	f := newFixture(t)
	f.charge("5.00", true)
	r, err := f.svc.ResolveQRCode(context.Background(), anaID, dynamicCode)
	if err != nil || r.AmountCents != 0 || r.SuggestedCents != 500 {
		t.Fatalf("resolution = %+v, %v", r, err)
	}
	if p := f.pay(t, r.Resolution, 730); p.AmountCents != 730 {
		t.Fatalf("payment = %+v", p)
	}
}

const dueLocation = "pix.alfa.example/qr/v2/cobv/tok"

var dueCode = func() string {
	s, err := brcode.Encode(brcode.Code{URL: dueLocation, Name: "Carla Dias", City: "Recife", OneUse: true})
	if err != nil {
		panic(err)
	}
	return s
}()

// dueCharge serves a cobv due the day before the fixture's clock, with a fine and interest.
func (f *fixture) dueCharge() *fakeCharges {
	var p pix.CobVPayload
	p.Calendario.Criacao = f.clock.Add(-48 * time.Hour)
	p.Calendario.DataDeVencimento = pix.FormatDate(pix.Today(f.clock).AddDate(0, 0, -1))
	p.Calendario.ValidadeAposVencimento = 30
	p.Valor.Original, p.Valor.Multa, p.Valor.Juros, p.Valor.Final = "100.00", "2.00", "0.10", "102.10"
	p.Chave, p.TxID, p.Status, p.Revisao = "bruno@example.com", chargeTxID, pix.CobActive, 1
	p.SolicitacaoPagador = "Nota?"
	c := &fakeCharges{due: p, token: "eyJhbGciOiJQUzI1NiJ9.eyJ0eGlkIjoiYWJjIn0.c2ln"}
	f.svc.WithCharges(c)
	return c
}

func TestPayDynamicQRCodeDueDate(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c := f.dueCharge()
	f.svc.WithMunicipality("2611606").WithMunicipality("")

	r, err := f.svc.ResolveQRCode(ctx, anaID, dueCode)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.asked) != 1 || c.asked[0] != dueLocation || !c.dpp.Equal(pix.Today(f.clock)) || c.codMun != "2611606" {
		t.Fatalf("read %v for %v in %q", c.asked, c.dpp, c.codMun)
	}
	want := pix.DueAmount{Original: 10000, Fine: 200, Interest: 10, Final: 10210}
	if r.AmountCents != 10210 || r.Due == nil || *r.Due != want || r.TxID != chargeTxID || r.Initiation != InitiationDynamic ||
		!r.DueDate.Equal(pix.Today(f.clock).AddDate(0, 0, -1)) || r.PayerRequest != "Nota?" || r.ExpiresAt.IsZero() {
		t.Fatalf("resolution = %+v (due %+v)", r, r.Due)
	}
	stored, found, err := f.store.Resolution(ctx, r.ID)
	if err != nil || !found || stored.ChargeJWS != c.token || stored.ChargeRevision != 1 {
		t.Fatalf("stored resolution = %+v, %v, %v", stored, found, err)
	}
	if _, err := f.svc.Pay(ctx, PayInput{ResolutionID: r.ID, AmountCents: 10000}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("paying the original amount: %v", err)
	}
	f.pay(t, r.Resolution, 10210)
	orders, err := pix.ParsePacs008(f.bank.bodies[0])
	if err != nil || orders[0].Initiation != InitiationDynamic || orders[0].TxID != chargeTxID || orders[0].AmountCents != 10210 {
		t.Fatalf("order = %+v, %v", orders, err)
	}
}

func TestPayDynamicQRCodeDueDateRefused(t *testing.T) {
	tests := map[string]struct {
		change func(*fixture, *fakeCharges)
		want   error
	}{
		"date refused":  {func(_ *fixture, c *fakeCharges) { c.err = pix.ErrChargeDateRefused }, ErrChargeExpired},
		"not found":     {func(_ *fixture, c *fakeCharges) { c.err = pix.ErrChargeNotFound }, ErrChargeNotFound},
		"bad signature": {func(_ *fixture, c *fakeCharges) { c.err = pix.ErrChargeInvalid }, ErrQRCodeInvalid},
		"location down": {func(_ *fixture, c *fakeCharges) { c.err = pix.ErrUnavailable }, pix.ErrUnavailable},
		"paid already":  {func(_ *fixture, c *fakeCharges) { c.due.Status = pix.CobConcluded }, ErrChargeConcluded},
		"removed":       {func(_ *fixture, c *fakeCharges) { c.due.Status = pix.CobRemovedByPSP }, ErrChargeRemoved},
		"past its validity": {func(_ *fixture, c *fakeCharges) {
			c.due.Calendario.ValidadeAposVencimento = 0
			c.due.Calendario.DataDeVencimento = "2020-01-01"
		}, ErrChargeExpired},
		"bad due date":     {func(_ *fixture, c *fakeCharges) { c.due.Calendario.DataDeVencimento = "01/01/2020" }, ErrQRCodeInvalid},
		"bad final":        {func(_ *fixture, c *fakeCharges) { c.due.Valor.Final = "102.1" }, ErrQRCodeInvalid},
		"bad fine":         {func(_ *fixture, c *fakeCharges) { c.due.Valor.Multa = "x" }, ErrQRCodeInvalid},
		"zero final":       {func(_ *fixture, c *fakeCharges) { c.due.Valor.Final = "0.00" }, ErrQRCodeInvalid},
		"short txid":       {func(_ *fixture, c *fakeCharges) { c.due.TxID = "abc" }, ErrQRCodeInvalid},
		"no location kept": {func(f *fixture, _ *fakeCharges) { f.svc.charges = nil }, ErrQRCodeUnsupported},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			c := f.dueCharge()
			tt.change(f, c)
			if _, err := f.svc.ResolveQRCode(context.Background(), anaID, dueCode); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v; want %v", err, tt.want)
			}
		})
	}
}

func TestPayDynamicQRCodeRefused(t *testing.T) {
	tests := map[string]struct {
		change func(*fixture, *fakeCharges)
		want   error
	}{
		"not at the location": {func(_ *fixture, c *fakeCharges) { c.err = pix.ErrChargeNotFound }, ErrChargeNotFound},
		"bad signature":       {func(_ *fixture, c *fakeCharges) { c.err = fmt.Errorf("%w: x", pix.ErrChargeInvalid) }, ErrQRCodeInvalid},
		"location down":       {func(_ *fixture, c *fakeCharges) { c.err = pix.ErrUnavailable }, pix.ErrUnavailable},
		"paid already":        {func(_ *fixture, c *fakeCharges) { c.payload.Status = pix.CobConcluded }, ErrChargeConcluded},
		"removed":             {func(_ *fixture, c *fakeCharges) { c.payload.Status = pix.CobRemovedByUser }, ErrChargeRemoved},
		"removed by the PSP":  {func(_ *fixture, c *fakeCharges) { c.payload.Status = pix.CobRemovedByPSP }, ErrChargeRemoved},
		"expired": {func(f *fixture, c *fakeCharges) {
			c.payload.Calendario.Criacao = f.clock.Add(-2 * time.Hour)
		}, ErrChargeExpired},
		"short txid":       {func(_ *fixture, c *fakeCharges) { c.payload.TxID = "abc" }, ErrQRCodeInvalid},
		"withdrawal":       {func(_ *fixture, c *fakeCharges) { c.payload.Valor.Retirada = []byte(`{"saque":{}}`) }, ErrQRCodeUnsupported},
		"amount format":    {func(_ *fixture, c *fakeCharges) { c.payload.Valor.Original = "12" }, ErrQRCodeInvalid},
		"zero, fixed":      {func(_ *fixture, c *fakeCharges) { c.payload.Valor.Original = "0.00" }, ErrQRCodeInvalid},
		"key not in DICT":  {func(f *fixture, _ *fakeCharges) { f.dict.err = pix.ErrNotFound }, ErrKeyNotFound},
		"no location kept": {func(f *fixture, _ *fakeCharges) { f.svc.charges = nil }, ErrQRCodeUnsupported},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			c := f.charge("12.00", false)
			tt.change(f, c)
			if _, err := f.svc.ResolveQRCode(context.Background(), anaID, dynamicCode); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v; want %v", err, tt.want)
			}
		})
	}
	for _, err := range []error{ErrChargeConcluded, ErrChargeRemoved, ErrChargeExpired, ErrChargeNotFound} {
		if !errors.Is(err, ErrChargeUnavailable) {
			t.Errorf("%v is not ErrChargeUnavailable", err)
		}
	}
}
