package payment

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pix"
)

func automaticOrder() AutomaticOrder {
	return AutomaticOrder{
		AccountID: anaID, EndToEndID: "E99000003202611211500abcdefghijk", TxID: "txidabcdefghijklmnopqrstuvwx", AmountCents: 4990,
		ExpiresAt: time.Date(2026, 11, 22, 3, 0, 0, 0, time.UTC),
		Payee: Payee{TaxID: "45678912000155", Participant: "99000003", Branch: "0001", AccountNumber: "00678901",
			AccountType: pix.AccountChecking},
	}
}

func TestResolveAutomatic(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	res, err := f.svc.ResolveAutomatic(ctx, automaticOrder())
	if err != nil {
		t.Fatal(err)
	}
	if res.Initiation != pix.InitiationAutomatic || res.EndToEndID != automaticOrder().EndToEndID || res.BookTransfer || res.Key != "" {
		t.Fatalf("resolution = %+v", res)
	}
	again, err := f.svc.ResolveAutomatic(ctx, automaticOrder())
	if err != nil || again.ID != res.ID {
		t.Fatalf("again = %+v, %v", again, err)
	}
	other := automaticOrder()
	other.AmountCents = 1
	if _, err := f.svc.ResolveAutomatic(ctx, other); !errors.Is(err, ErrResolutionConflict) {
		t.Fatalf("other amount: %v", err)
	}

	p, err := f.svc.Pay(ctx, PayInput{ResolutionID: res.ID, AmountCents: 4990, Message: "Dezembro"})
	if err != nil || p.Initiation != pix.InitiationAutomatic || p.TxID != res.TxID {
		t.Fatalf("pay = %+v, %v", p, err)
	}
	body := string(f.bank.bodies[0])
	for _, want := range []string{"<InstrPrty>NORM</InstrPrty>", "<Prtry>PAGAGD</Prtry>", "<Prtry>AUTO</Prtry>",
		"<TxId>txidabcdefghijklmnopqrstuvwx</TxId>", "<EndToEndId>E99000003202611211500abcdefghijk</EndToEndId>"} {
		if !strings.Contains(body, want) {
			t.Errorf("pacs.008 without %s", want)
		}
	}
	if strings.Contains(body, "<Prxy>") {
		t.Error("pacs.008 AUTO with a key")
	}
	if again, err := f.svc.Pay(ctx, PayInput{ResolutionID: res.ID, AmountCents: 4990, Message: "Dezembro"}); err != nil || again.ID != p.ID {
		t.Fatalf("pay again = %+v, %v", again, err)
	}

	// a receiver at the wallet itself: a book transfer
	inside := automaticOrder()
	inside.EndToEndID, inside.Payee = "E99000001202611211500abcdefghijk", Payee{Participant: walletISPB, Branch: "0001", AccountNumber: "00234567"}
	res, err = f.svc.ResolveAutomatic(ctx, inside)
	if err != nil || !res.BookTransfer || res.PayeeAccountID != brunoID || res.Payee.Name != "Bruno Lima" {
		t.Fatalf("book transfer = %+v, %v", res, err)
	}
	inside.EndToEndID, inside.Payee.AccountNumber = "E99000001202611211500abcdefghijl", "00123456"
	if _, err := f.svc.ResolveAutomatic(ctx, inside); !errors.Is(err, ErrInvalid) {
		t.Fatalf("paying itself: %v", err)
	}
	inside.Payee.AccountNumber = "999"
	if _, err := f.svc.ResolveAutomatic(ctx, inside); !errors.Is(err, ledger.ErrAccountNotFound) {
		t.Fatalf("unknown account: %v", err)
	}
}

type otherMessages struct{ kinds []string }

func (o *otherMessages) HandleMessage(_ context.Context, kind string, _ pix.Message) (bool, error) {
	o.kinds = append(o.kinds, kind)
	return kind == "pain.009", nil
}

func TestHandleOtherMessages(t *testing.T) {
	f := newFixture(t)
	others := &otherMessages{}
	f.svc.WithMessages(others)
	body := []byte(`<Envelope><AppHdr><MsgDefIdr>pain.009.spi.1.1</MsgDefIdr></AppHdr></Envelope>`)
	if err := f.svc.Handle(context.Background(), pix.Message{Body: body}); err != nil {
		t.Fatal(err)
	}
	if len(others.kinds) != 1 || others.kinds[0] != "pain.009" {
		t.Fatalf("handed %v", others.kinds)
	}
}
