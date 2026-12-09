package payment

import (
	"context"
	"errors"
	"testing"

	"pixfake/wallet/internal/pix"
)

const ownTxID = "pedido42abcdefghijklmnopqrst"

type ownCall struct {
	account, txid string
	cents         int64
	withdrawal    *pix.Withdrawal
}

type fakeOwnCharges struct {
	reason string
	calls  []ownCall
}

func (c *fakeOwnCharges) PaymentReason(_ context.Context, accountID, txID string, cents int64, w *pix.Withdrawal) (string, error) {
	c.calls = append(c.calls, ownCall{accountID, txID, cents, w})
	return c.reason, nil
}

func (f *fixture) withOwnCharges(reason string) *fakeOwnCharges {
	c := &fakeOwnCharges{reason: reason}
	f.svc.WithOwnCharges(c)
	return c
}

func chargeOrder() pix.PaymentOrder {
	o := anaOrder()
	o.Initiation, o.TxID = InitiationDynamic, ownTxID
	return o
}

func TestReceiveChargeRefused(t *testing.T) {
	for _, code := range []string{"BE17", "DUPL", "INDT"} {
		t.Run(code, func(t *testing.T) {
			f := newFixture(t)
			charges := f.withOwnCharges(code)

			if err := f.svc.OnPaymentOrder(context.Background(), chargeOrder()); err != nil {
				t.Fatal(err)
			}
			if sts := f.answers(t); len(sts) != 1 || sts[0].Status != pix.StatusRejected || sts[0].ReasonCode != code {
				t.Fatalf("answers = %+v", sts)
			}
			if in := f.received(t); len(in) != 0 {
				t.Fatalf("recorded: %+v", in)
			}
			if want := (ownCall{anaID, ownTxID, 1050, nil}); len(charges.calls) != 1 || charges.calls[0] != want {
				t.Fatalf("calls = %+v", charges.calls)
			}
		})
	}
}

func TestReceiveChargeAccepted(t *testing.T) {
	f := newFixture(t)
	charges := f.withOwnCharges("")
	ctx := context.Background()

	if err := f.svc.OnPaymentOrder(ctx, chargeOrder()); err != nil {
		t.Fatal(err)
	}
	in := f.received(t)
	if len(in) != 1 || in[0].Status != Pending || in[0].TxID != ownTxID || in[0].Initiation != InitiationDynamic {
		t.Fatalf("received = %+v", in)
	}

	// a redelivery must not find its own pending payment and be refused as DUPL
	charges.reason = "DUPL"
	if err := f.svc.OnPaymentOrder(ctx, chargeOrder()); err != nil {
		t.Fatal(err)
	}
	sts := f.answers(t)
	if len(sts) != 2 || sts[0].Status != pix.StatusAccepted || sts[1].Status != pix.StatusAccepted {
		t.Fatalf("answers = %+v", sts)
	}
	if len(charges.calls) != 1 {
		t.Fatalf("calls = %+v", charges.calls)
	}

	if err := f.svc.OnStatus(ctx, credited(inboundID)); err != nil {
		t.Fatal(err)
	}
	if f.balanceOf(t, anaID) != 101050 {
		t.Errorf("Ana has %d", f.balanceOf(t, anaID))
	}
}

func TestReceiveNotChargeUnchecked(t *testing.T) {
	for _, initiation := range []string{InitiationStatic, "DICT", "MANU"} {
		t.Run(initiation, func(t *testing.T) {
			f := newFixture(t)
			charges := f.withOwnCharges("BE17")
			o := anaOrder()
			o.Initiation, o.TxID = initiation, "pedido1"
			if initiation != InitiationStatic {
				o.TxID = ""
			}

			if err := f.svc.OnPaymentOrder(context.Background(), o); err != nil {
				t.Fatal(err)
			}
			if sts := f.answers(t); len(sts) != 1 || sts[0].Status != pix.StatusAccepted {
				t.Fatalf("answers = %+v", sts)
			}
			if len(charges.calls) != 0 {
				t.Fatalf("the charge was checked: %+v", charges.calls)
			}
		})
	}
}

func (f *fixture) resolveOwnCharge(t *testing.T, fixed int64) Resolution {
	t.Helper()
	r, err := f.svc.resolve(context.Background(), Resolution{
		AccountID: anaID, Key: brunoKey, Initiation: InitiationDynamic, TxID: ownTxID, AmountCents: fixed,
	})
	if err != nil || !r.BookTransfer {
		t.Fatalf("resolution = %+v, %v", r, err)
	}
	return r
}

func TestBookTransferChargeRefused(t *testing.T) {
	for code, want := range map[string]error{"BE17": ErrChargeRemoved, "DUPL": ErrChargeConcluded, "INDT": ErrInvalid} {
		t.Run(code, func(t *testing.T) {
			f := newFixture(t)
			charges := f.withOwnCharges(code)
			r := f.resolveOwnCharge(t, 2590)

			_, err := f.svc.Pay(context.Background(), PayInput{ResolutionID: r.ID, AmountCents: 2590})
			if !errors.Is(err, want) {
				t.Fatalf("err = %v, want %v", err, want)
			}
			if want := (ownCall{brunoID, ownTxID, 2590, nil}); len(charges.calls) != 1 || charges.calls[0] != want {
				t.Fatalf("calls = %+v", charges.calls)
			}
			if f.balanceOf(t, anaID) != 100000 || f.balanceOf(t, brunoID) != 50000 {
				t.Error("money moved")
			}
			if _, found, err := f.store.ByResolution(context.Background(), r.ID); err != nil || found {
				t.Errorf("recorded: %v, %v", found, err)
			}
		})
	}
}

func TestBookTransferChargeAccepted(t *testing.T) {
	f := newFixture(t)
	charges := f.withOwnCharges("")
	r := f.resolveOwnCharge(t, 0)

	p := f.pay(t, r, 2590)
	if p.Status != Settled || p.TxID != ownTxID || len(charges.calls) != 1 {
		t.Fatalf("payment = %+v, calls = %+v", p, charges.calls)
	}
	if f.balanceOf(t, brunoID) != 50000+2590 {
		t.Errorf("Bruno has %d", f.balanceOf(t, brunoID))
	}

	// repeating the call returns the payment; the charge, now paid, is not asked again
	charges.reason = "DUPL"
	if again := f.pay(t, r, 2590); again.ID != p.ID || len(charges.calls) != 1 {
		t.Fatalf("again = %+v, calls = %+v", again, charges.calls)
	}
}

func TestBookTransferByKeyUnchecked(t *testing.T) {
	f := newFixture(t)
	charges := f.withOwnCharges("BE17")
	f.pay(t, f.resolveBook(t), 2590)
	if len(charges.calls) != 0 {
		t.Fatalf("the charge was checked: %+v", charges.calls)
	}
}

func TestReceivedPixStatuses(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.svc.OnPaymentOrder(ctx, chargeOrder()); err != nil {
		t.Fatal(err)
	}
	q := ReceivedQuery{AccountID: anaID, TxID: ownTxID}
	if _, total, err := f.svc.ReceivedPix(ctx, q); err != nil || total != 0 {
		t.Fatalf("settled only = %d, %v", total, err)
	}
	q.Statuses = []Status{Pending, Settled}
	if got, total, err := f.svc.ReceivedPix(ctx, q); err != nil || total != 1 || got[0].Status != Pending {
		t.Fatalf("with pending = %d %+v, %v", total, got, err)
	}
}
