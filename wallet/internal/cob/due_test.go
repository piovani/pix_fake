package cob

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/jws"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
)

// The fixture's clock is Friday, 4 December 2026, 09:00 in Brasília.

func day(s string) time.Time {
	d, err := pix.ParseDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

func dueInput() DueInput {
	validity := 10
	return DueInput{
		DueDate: day("2026-12-10"), ValidityAfterDue: &validity, Key: anaKey, AmountCents: 10000,
		Debtor: &pix.Devedor{CPF: "12345678909", Nome: "Carlos", Cidade: "Recife", UF: "PE"},
		Terms: pix.DueTerms{
			Multa: &pix.DueTerm{Modalidade: 2, ValorPerc: "2.00"}, Juros: &pix.DueTerm{Modalidade: 1, ValorPerc: "0.10"},
			Desconto: &pix.Discount{Modalidade: 1, DescontoDataFixa: []pix.DiscountDate{{Data: "2026-12-07", ValorPerc: "5.00"}}},
		},
		PayerRequest: "Nota?", Info: []pix.InfoAdicional{{Nome: "Nota", Valor: "7"}},
	}
}

func (f *fixture) verifyDue(t *testing.T, token string) pix.CobVPayload {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(f.signer.JWKS()) }))
	defer srv.Close()
	client := srv.Client()
	client.Transport = rewrite{to: srv.URL}
	raw, err := jws.Verifier{Client: client, Scheme: "http"}.Verify(context.Background(), token, "pix.wallet.example")
	if err != nil {
		t.Fatal(err)
	}
	var p pix.CobVPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCreateDueAndRead(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c, err := f.svc.CreateDue(ctx, anaID, txID, dueInput())
	if err != nil {
		t.Fatal(err)
	}
	if c.Kind != KindCobV || c.Location.Kind != KindCobV || c.Expiration != 0 || c.ValidityAfterDue != 10 {
		t.Fatalf("charge = %+v", c)
	}
	if url := f.svc.URL(c.Location); url != "pix.wallet.example/qr/v2/cobv/"+c.Location.Token {
		t.Fatalf("location = %s", url)
	}

	got, err := f.svc.GetDue(ctx, anaID, txID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.DueDate.Equal(day("2026-12-10")) || got.ValidityAfterDue != 10 || got.Terms.Multa == nil || got.Terms.Multa.ValorPerc != "2.00" ||
		got.Terms.Desconto == nil || got.Terms.Desconto.DescontoDataFixa[0].Data != "2026-12-07" || got.Debtor.UF != "PE" ||
		got.Location.Token != c.Location.Token || got.Status != pix.CobActive {
		t.Fatalf("read = %+v", got)
	}
	if _, err := f.svc.Get(ctx, anaID, txID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a cobv read as a cob: %v", err)
	}
	if _, err := f.svc.Payload(ctx, c.Location.Token); !errors.Is(err, ErrLocationNotFound) {
		t.Fatalf("a cobv served at a cob location: %v", err)
	}

	// The txid is shared with the immediate charges of the holder.
	if _, err := f.svc.Create(ctx, anaID, txID, input()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a cob with the txid of a cobv: %v", err)
	}
	if _, err := f.svc.GetDue(ctx, anaID, "outro42abcdefghijklmnopqrst"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}

	validity := 0
	in := dueInput()
	in.ValidityAfterDue = nil
	c, err = f.svc.CreateDue(ctx, anaID, "outro42abcdefghijklmnopqrst", in)
	if err != nil || c.ValidityAfterDue != pix.DefaultValidityAfterDue {
		t.Fatalf("default validity: %+v, %v", c, err)
	}
	in.ValidityAfterDue = &validity
	if c, err = f.svc.CreateDue(ctx, anaID, "zero42abcdefghijklmnopqrstu", in); err != nil || c.ValidityAfterDue != 0 {
		t.Fatalf("validity 0: %+v, %v", c, err)
	}
}

func TestCreateDueInvalid(t *testing.T) {
	negative := -1
	tests := map[string]func(*DueInput){
		"due yesterday":     func(i *DueInput) { i.DueDate = day("2026-12-03") },
		"no due date":       func(i *DueInput) { i.DueDate = time.Time{} },
		"negative validity": func(i *DueInput) { i.ValidityAfterDue = &negative },
		"no debtor":         func(i *DueInput) { i.Debtor = nil },
		"debtor without id": func(i *DueInput) { i.Debtor = &pix.Devedor{Nome: "Carlos"} },
		"debtor no name":    func(i *DueInput) { i.Debtor = &pix.Devedor{CPF: "12345678909"} },
		"long uf":           func(i *DueInput) { i.Debtor.UF = "PER" },
		"zero amount":       func(i *DueInput) { i.AmountCents = 0 },
		"bad terms":         func(i *DueInput) { i.Terms.Multa = &pix.DueTerm{Modalidade: 3, ValorPerc: "1.00"} },
		"discount after due": func(i *DueInput) {
			i.Terms.Desconto.DescontoDataFixa[0].Data = "2026-12-11"
		},
		"key of another": func(i *DueInput) { i.Key = "bruno@example.com" },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			in := dueInput()
			change(&in)
			if _, err := f.svc.CreateDue(context.Background(), anaID, txID, in); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v; want ErrInvalid", err)
			}
		})
	}
	f := newFixture(t)
	if _, err := f.svc.CreateDue(context.Background(), anaID, "short", dueInput()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("short txid: %v", err)
	}
}

func TestCreateDuePastDue(t *testing.T) {
	f := newFixture(t)
	f.svc.WithPastDue(true)
	in := dueInput()
	in.DueDate = day("2026-12-01")
	in.Terms.Desconto = nil
	if _, err := f.svc.CreateDue(context.Background(), anaID, txID, in); err != nil {
		t.Fatalf("past due allowed for tests: %v", err)
	}
	if code, err := f.svc.PaymentReason(context.Background(), anaID, txID, 10230, nil); err != nil || code != "" {
		t.Fatalf("late payment: %q, %v", code, err) // 2% fine and 3 days of interest
	}
}

func TestDueLocations(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	cobLoc, _ := f.svc.NewLocation(ctx, anaID)
	dueLoc, err := f.svc.NewDueLocation(ctx, anaID)
	if err != nil || dueLoc.Kind != KindCobV {
		t.Fatalf("location = %+v, %v", dueLoc, err)
	}
	in := dueInput()
	in.LocationID = cobLoc.ID
	if _, err := f.svc.CreateDue(ctx, anaID, txID, in); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a cobv at a cob location: %v", err)
	}
	cin := input()
	cin.LocationID = dueLoc.ID
	if _, err := f.svc.Create(ctx, anaID, txID, cin); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a cob at a cobv location: %v", err)
	}
	in.LocationID = dueLoc.ID
	c, err := f.svc.CreateDue(ctx, anaID, txID, in)
	if err != nil || c.Location.ID != dueLoc.ID {
		t.Fatalf("at its location: %+v, %v", c, err)
	}

	q := LocationQuery{AccountID: anaID, From: f.clock.Add(-time.Hour), To: f.clock.Add(time.Hour), Limit: 10}
	for kind, want := range map[string]int{"": 2, KindCob: 1, KindCobV: 1} {
		q.Kind = kind
		list, total, err := f.svc.Locations(ctx, q)
		if err != nil || total != want || len(list) != want {
			t.Fatalf("locations of %q: %d %v", kind, total, err)
		}
		if kind == KindCobV && (list[0].Kind != KindCobV || list[0].TxID != txID) {
			t.Fatalf("cobv location = %+v", list[0])
		}
	}
}

func TestListDue(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.CreateDue(ctx, anaID, txID, dueInput()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Create(ctx, anaID, "outro42abcdefghijklmnopqrst", input()); err != nil {
		t.Fatal(err)
	}
	q := ListQuery{AccountID: anaID, From: f.clock.Add(-time.Hour), To: f.clock.Add(time.Hour), Limit: 10}
	cobs, total, err := f.svc.List(ctx, q)
	if err != nil || total != 1 || cobs[0].Kind != KindCob {
		t.Fatalf("cob list: %+v, %d, %v", cobs, total, err)
	}
	q.Kind, q.CPF = KindCobV, "12345678909"
	dues, total, err := f.svc.List(ctx, q)
	if err != nil || total != 1 || dues[0].TxID != txID || !dues[0].DueDate.Equal(day("2026-12-10")) {
		t.Fatalf("cobv list: %+v, %d, %v", dues, total, err)
	}
	f.payments.paid = []payment.Payment{{TxID: txID, AmountCents: 9500}}
	q.Status = pix.CobConcluded
	// The fake gives every txid as paid: the store's CONCLUIDA reads the payments table, where there is none.
	if _, total, err := f.svc.List(ctx, q); err != nil || total != 0 {
		t.Fatalf("concluded: %d, %v", total, err)
	}
}

func TestReviseDue(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.CreateDue(ctx, anaID, txID, dueInput()); err != nil {
		t.Fatal(err)
	}
	newDue, amount := day("2026-12-15"), int64(20000)
	c, err := f.svc.ReviseDue(ctx, anaID, txID, DueRevision{
		DueDate: &newDue, AmountCents: &amount, Juros: &pix.DueTerm{Modalidade: 3, ValorPerc: "1.00"},
	})
	if err != nil || c.Revision != 1 || !c.DueDate.Equal(newDue) || c.Terms.Juros.Modalidade != 3 || c.Terms.Multa == nil {
		t.Fatalf("revised = %+v, %v", c, err)
	}
	old, err := f.svc.GetDueRevision(ctx, anaID, txID, 0)
	if err != nil || !old.DueDate.Equal(day("2026-12-10")) || old.AmountCents != 10000 || old.Terms.Juros.Modalidade != 1 {
		t.Fatalf("revision 0 = %+v, %v", old, err)
	}
	if _, err := f.svc.GetRevision(ctx, anaID, txID, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a cobv revision read as a cob: %v", err)
	}
	past := day("2026-12-01")
	if _, err := f.svc.ReviseDue(ctx, anaID, txID, DueRevision{DueDate: &past}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("due before the charge was made: %v", err)
	}
	if _, err := f.svc.Revise(ctx, anaID, txID, Revision{Remove: true}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a cobv revised as a cob: %v", err)
	}
	if c, err = f.svc.ReviseDue(ctx, anaID, txID, DueRevision{Remove: true}); err != nil || c.Status != pix.CobRemovedByUser {
		t.Fatalf("removed = %+v, %v", c, err)
	}
	if _, err := f.svc.ReviseDue(ctx, anaID, txID, DueRevision{AmountCents: &amount}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("revise a removed charge: %v", err)
	}
}

func TestDuePayload(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c, err := f.svc.CreateDue(ctx, anaID, txID, dueInput())
	if err != nil {
		t.Fatal(err)
	}
	tok := c.Location.Token

	// Without DPP, before the due date: computed for the due date.
	token, err := f.svc.DuePayload(ctx, tok, "", "")
	if err != nil {
		t.Fatal(err)
	}
	p := f.verifyDue(t, token)
	if p.TxID != txID || p.Valor.Original != "100.00" || p.Valor.Final != "100.00" || p.Valor.Multa != "" || p.Valor.Desconto != "" ||
		p.Calendario.DataDeVencimento != "2026-12-10" || p.Calendario.ValidadeAposVencimento != 10 || p.Recebedor == nil ||
		p.Recebedor.Nome != "Ana Souza de Albuquerque Cavalcanti" || p.Recebedor.CPF != "12345678900" || p.Recebedor.Cidade != "RECIFE" ||
		p.Devedor.CPF != "12345678909" || p.Status != pix.CobActive || p.SolicitacaoPagador != "Nota?" {
		t.Fatalf("payload = %+v", p)
	}
	// Today, with the discount up to the 7th.
	if p := f.verifyDue(t, mustDuePayload(t, f, tok, "2026-12-04", pix.DefaultMunicipality)); p.Valor.Desconto != "5.00" || p.Valor.Final != "95.00" {
		t.Fatalf("today: %+v", p.Valor)
	}
	// Late: 2% fine and 3 days of interest.
	if p := f.verifyDue(t, mustDuePayload(t, f, tok, "2026-12-13", "")); p.Valor.Multa != "2.00" || p.Valor.Juros != "0.30" ||
		p.Valor.Final != "102.30" {
		t.Fatalf("late: %+v", p.Valor)
	}

	for name, q := range map[string][2]string{
		"bad DPP":         {"13/12/2026", ""},
		"DPP yesterday":   {"2026-12-03", ""},
		"after validity":  {"2026-12-21", ""}, // the 20th is a Sunday: moved to the 21st, which is still payable
		"bad codMun":      {"2026-12-10", "123"},
		"codMun no state": {"2026-12-10", "0550308"},
	} {
		if name == "after validity" {
			if _, err := f.svc.DuePayload(ctx, tok, q[0], q[1]); err != nil {
				t.Fatalf("the moved last day: %v", err)
			}
			q[0] = "2026-12-22"
		}
		if _, err := f.svc.DuePayload(ctx, tok, q[0], q[1]); !errors.Is(err, ErrPaymentDate) {
			t.Fatalf("%s: %v; want ErrPaymentDate", name, err)
		}
	}

	// Past its validity, with no DPP: today is past it as well.
	f.clock = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	if _, err := f.svc.DuePayload(ctx, tok, "", ""); !errors.Is(err, ErrPaymentDate) {
		t.Fatalf("no DPP, past validity: %v", err)
	}

	free, _ := f.svc.NewDueLocation(ctx, anaID)
	cobLoc, _ := f.svc.Create(ctx, anaID, "outro42abcdefghijklmnopqrst", input())
	for _, tok := range []string{free.Token, cobLoc.Location.Token, "nope"} {
		if _, err := f.svc.DuePayload(ctx, tok, "", ""); !errors.Is(err, ErrLocationNotFound) {
			t.Fatalf("%s: %v", tok, err)
		}
	}
}

func mustDuePayload(t *testing.T, f *fixture, token, dpp, codMun string) string {
	t.Helper()
	s, err := f.svc.DuePayload(context.Background(), token, dpp, codMun)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDuePaymentReason(t *testing.T) {
	ctx := context.Background()
	for name, tt := range map[string]struct {
		clock time.Time
		paid  []payment.Payment
		cents int64
		want  string
	}{
		"discount today":       {cents: 9500, want: ""},
		"the original today":   {cents: 10000, want: "INDT"},
		"on the due date":      {clock: time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC), cents: 10000, want: ""},
		"late":                 {clock: time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC), cents: 10230, want: ""},
		"late, original":       {clock: time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC), cents: 10000, want: "INDT"},
		"last day":             {clock: time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC), cents: 10310, want: ""},
		"past validity":        {clock: time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC), cents: 10320, want: "BE17"},
		"midnight in Brasília": {clock: time.Date(2026, 12, 22, 2, 59, 0, 0, time.UTC), cents: 10310, want: ""},
		"paid":                 {paid: []payment.Payment{{TxID: txID, Status: payment.Settled}}, cents: 9500, want: "DUPL"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if _, err := f.svc.CreateDue(ctx, anaID, txID, dueInput()); err != nil {
				t.Fatal(err)
			}
			if !tt.clock.IsZero() {
				f.clock = tt.clock
			}
			f.payments.paid = tt.paid
			got, err := f.svc.PaymentReason(ctx, anaID, txID, tt.cents, nil)
			if err != nil || got != tt.want {
				t.Fatalf("PaymentReason = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestCheckHostFitsCobV(t *testing.T) {
	host := strings.Repeat("h", 77-len(dueLocationPath)-tokenLen)
	if err := CheckHost(host); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)
	f.svc.host = host
	c, err := f.svc.CreateDue(context.Background(), anaID, txID, dueInput())
	if err != nil {
		t.Fatal(err)
	}
	if code, err := f.svc.BRCode(context.Background(), c); err != nil || code == "" {
		t.Fatalf("BR Code at the longest host: %q, %v", code, err)
	}
}
