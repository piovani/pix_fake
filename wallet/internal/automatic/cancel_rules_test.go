package automatic

import (
	"context"
	"errors"
	"testing"
	"time"

	"pixfake/wallet/internal/pix"
)

func TestRequestCancellationInvalid(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	good := ChargeCancellation{PayerISPB: bankISPB, EndToEndID: "E99000001202612121500invalidinva", TxID: "tx", ReceiverTaxID: cnpj,
		Date: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)}
	tests := []struct {
		name   string
		mutate func(*ChargeCancellation)
	}{
		{"unknown reason", func(c *ChargeCancellation) { c.Reason = "XXXX" }},
		{"no payer", func(c *ChargeCancellation) { c.PayerISPB = "" }},
		{"no end to end id", func(c *ChargeCancellation) { c.EndToEndID = "" }},
		{"no txid", func(c *ChargeCancellation) { c.TxID = "" }},
		{"no receiver", func(c *ChargeCancellation) { c.ReceiverTaxID = "" }},
		{"no date", func(c *ChargeCancellation) { c.Date = time.Time{} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := good
			tt.mutate(&in)
			if _, err := f.svc.RequestCancellation(ctx, in); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
	for i, reason := range []string{"ACCT", "BLCK", "OTHR"} {
		in := good
		in.Reason, in.EndToEndID = reason, "E99000001202612121500reasonreason"+string(rune('a'+i))
		if _, err := f.svc.RequestCancellation(ctx, in); err != nil {
			t.Errorf("%s: %v", reason, err)
		}
		if sent, _ := pix.ParseCamt055(f.bank.last(t, pix.KindCamt055)); sent.Reason != reason {
			t.Errorf("sent %+v, want reason %s", sent, reason)
		}
	}

	// the SPI does not take it: the request stays pending and is sent again on the next call
	in := good
	in.EndToEndID = "E99000001202612121500spidownspidown"
	f.bank.fail = errors.New("spi down")
	if c, err := f.svc.RequestCancellation(ctx, in); !errors.Is(err, ErrUnavailable) || c.Status != CancellationPending {
		t.Fatalf("SPI down: %+v, %v", c, err)
	}
	f.bank.fail = nil
	if c, err := f.svc.RequestCancellation(ctx, in); err != nil || c.Status != CancellationPending {
		t.Fatalf("again: %+v, %v", c, err)
	}
}

// Between two customers of the wallet nothing goes through the SPI: the wallet decides at once.
func TestRequestCancellationWithinTheWallet(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	n := f.bank.count()
	c, err := f.svc.RequestCancellation(ctx, ChargeCancellation{PayerISPB: walletISPB, EndToEndID: "E99000001202612121500insideinside",
		TxID: "tx", ReceiverTaxID: cnpj, Date: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)})
	if err != nil || c.Status != CancellationRejected || c.Rejection != "FF08" || f.bank.count() != n {
		t.Fatalf("receiver's: %+v, %v, sent %d", c, err, f.bank.count()-n)
	}
	receiver := &chargeReceiver{}
	f.svc.WithChargeReceiver(receiver)
	if _, err := f.svc.RequestCancellation(ctx, ChargeCancellation{PayerISPB: walletISPB, EndToEndID: "E99000001202612121500insideinsid2",
		TxID: "tx", ReceiverTaxID: cnpj, Date: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)}); err != nil || len(receiver.answers) != 1 {
		t.Fatalf("answers = %+v, %v", receiver.answers, err)
	}
}

func TestOnCancellationRequestOthers(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(4990)
	f.active(t, r, 0)
	in := f.scheduled(t, r, "E99000003202612121500otherrules1", "2026-12-12")

	n := f.bank.count()
	notMine := receiverRequest(in, "notminexxxx")
	notMine.To = bankISPB
	if err := f.svc.OnCancellationRequest(ctx, notMine); err != nil || f.bank.count() != n {
		t.Fatalf("another PSP's: %v", err)
	}

	// a charge already gone has nothing left to debit; one whose payment was started cannot be cancelled
	started := f.scheduled(t, r, "E99000003202612121500otherrules2", "2026-12-12")
	if _, err := f.store.UpdateInstruction(ctx, started.EndToEndID, func(i *Instruction) bool { i.PaymentID = "b0000000-0000-4000-8000-000000000001"; return true }); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.OnCancellationRequest(ctx, receiverRequest(started, "startedxxxx")); err != nil || f.answered(t).Rejection != "PRJL" {
		t.Fatalf("payment started: %v", err)
	}
	gone := f.scheduled(t, r, "E99000003202612121500otherrules3", "2026-12-12")
	if _, err := f.store.UpdateInstruction(ctx, gone.EndToEndID, func(i *Instruction) bool { i.Status = Failed; return true }); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.OnCancellationRequest(ctx, receiverRequest(gone, "gonexxxxxxx")); err != nil || f.answered(t).Rejection != "" {
		t.Fatalf("gone: %v", err)
	}

	// an id the wallet itself used for a cancellation of its own is not taken again
	var sentID string
	if _, err := f.svc.CancelCharge(ctx, anaID, r.ID, in.EndToEndID); err != nil {
		t.Fatal(err)
	}
	if sent, err := pix.ParseCamt055(f.bank.last(t, pix.KindCamt055)); err != nil {
		t.Fatal(err)
	} else {
		sentID = sent.ID
	}
	clash := receiverRequest(in, "clashxxxxxx")
	clash.ID = sentID
	n = f.bank.count()
	if err := f.svc.OnCancellationRequest(ctx, clash); err != nil || f.bank.count() != n {
		t.Fatalf("clash: %v, sent %d", err, f.bank.count()-n)
	}
}

func TestOnCancellationAnswerOthers(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for name, a := range map[string]pix.CancellationAnswer{
		"another PSP's": {ID: "CA1", From: bankISPB, To: bankISPB},
		"unknown":       {ID: "CA" + bankISPB + "20261210unknownunkn", From: bankISPB, To: walletISPB},
	} {
		if err := f.svc.OnCancellationAnswer(ctx, a); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	r := request(4990)
	f.active(t, r, 0)
	in := f.scheduled(t, r, "E99000003202612121500answerrule1", "2026-12-12")
	if _, err := f.svc.CancelCharge(ctx, anaID, r.ID, in.EndToEndID); err != nil {
		t.Fatal(err)
	}
	sent, _ := pix.ParseCamt055(f.bank.last(t, pix.KindCamt055))
	// from a PSP that was not asked
	if err := f.svc.OnCancellationAnswer(ctx, pix.CancellationAnswer{ID: sent.ID, From: "99000002", To: walletISPB}); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := f.store.Cancellation(ctx, sent.ID); c.Status != CancellationPending {
		t.Fatalf("cancellation = %+v", c)
	}
	if err := f.svc.OnCancellationAnswer(ctx, pix.CancellationAnswer{ID: sent.ID, From: bankISPB, To: walletISPB, Rejection: "FBRD"}); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := f.store.Cancellation(ctx, sent.ID); c.Status != CancellationRejected || c.Rejection != "FBRD" {
		t.Fatalf("cancellation = %+v", c)
	}
}

func TestCancelChargeRules(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(4990)
	f.active(t, r, 0)
	other := request(4990)
	f.active(t, other, 0)
	in := f.scheduled(t, r, "E99000003202612121500cancelrule1", "2026-12-12")
	otherCharge := f.scheduled(t, other, "E99000003202612121500cancelrule2", "2026-12-12")

	if _, err := f.svc.CancelCharge(ctx, anaID, "RRunknown", in.EndToEndID); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown authorization: %v", err)
	}
	if _, err := f.svc.CancelCharge(ctx, anaID, r.ID, otherCharge.EndToEndID); !errors.Is(err, ErrChargeNotFound) {
		t.Errorf("a charge of another authorization: %v", err)
	}
	for name, change := range map[string]func(*Instruction){
		"paid":            func(i *Instruction) { i.Status = Paid },
		"payment started": func(i *Instruction) { i.PaymentID = "b0000000-0000-4000-8000-000000000001" },
	} {
		e2e := "E99000003202612121500cancelrul" + string(rune('a'+len(name)%26)) + "x"
		p := f.scheduled(t, r, e2e, "2026-12-12")
		if _, err := f.store.UpdateInstruction(ctx, p.EndToEndID, func(i *Instruction) bool { change(i); return true }); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.CancelCharge(ctx, anaID, r.ID, p.EndToEndID); !errors.Is(err, ErrStatus) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
