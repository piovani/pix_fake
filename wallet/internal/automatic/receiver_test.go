package automatic

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/db/dbtest"
)

const (
	padariaID   = "a0000000-0000-4000-8000-000000000003"
	padariaCNPJ = "11222333000181"
	payerISPB   = "99000002"
	carlosCPF   = "39053344705"
)

type received struct {
	mu   sync.Mutex
	paid map[string]payment.Payment
}

func (r *received) ReceivedByEndToEnd(_ context.Context, accountID, e2e string) (payment.Payment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.paid[e2e]
	if !ok || p.AccountID != accountID {
		return payment.Payment{}, payment.ErrPaymentNotFound
	}
	return p, nil
}

type receiverFixture struct {
	recv  *Receiver
	svc   *Service
	bank  *bank
	paid  *received
	clock time.Time
}

func newReceiverFixture(t *testing.T) *receiverFixture {
	t.Helper()
	pool := dbtest.NewPool(t)
	accounts := customer.Ledger(pool)
	ctx := context.Background()
	for _, a := range []ledger.Account{
		{ID: padariaID, Branch: "0001", Number: "00345678", HolderName: "Padaria Pão Quente Ltda", TaxID: padariaCNPJ},
		{ID: anaID, Branch: "0001", Number: anaNumber, HolderName: "Ana Souza", TaxID: anaTaxID},
	} {
		if _, err := accounts.Open(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	f := &receiverFixture{bank: &bank{}, paid: &received{paid: map[string]payment.Payment{}}, clock: start}
	store := NewPostgres(pool)
	f.recv = NewReceiver(accounts, f.paid, f.bank, store, walletISPB)
	f.recv.SetClock(func() time.Time { return f.clock })
	f.svc = New(accounts, nil, nil, f.bank, store, walletISPB).WithReceiver(f.recv)
	return f
}

func (f *receiverFixture) handle(t *testing.T, kind string, body []byte) {
	t.Helper()
	if handled, err := f.svc.HandleMessage(context.Background(), kind, pix.Message{Body: body}); !handled || err != nil {
		t.Fatalf("handle %s: %v, %v", kind, handled, err)
	}
}

var recInput = RecurrenceInput{
	DebtorTaxID: carlosCPF, DebtorName: "Carlos Mendes", Contract: "C-42", Object: "Pães do mês", Frequency: "MENSAL",
	FirstDate: "2026-12-10", AmountCents: 4990, RetryPolicy: ThreeRetries7,
}

// approved runs Jornada 1 against a payer's PSP that acknowledges and confirms.
func (f *receiverFixture) approved(t *testing.T) Recurrence {
	t.Helper()
	ctx := context.Background()
	rec, err := f.recv.CreateRecurrence(ctx, padariaID, recInput)
	if err != nil || rec.Status != RecCreated || rec.ID[:2] != "RR" {
		t.Fatalf("create: %+v, %v", rec, err)
	}
	req, _, err := f.recv.CreateRequest(ctx, padariaID, RequestInput{RecurrenceID: rec.ID, ExpiresAt: start.Add(time.Hour),
		PayerISPB: payerISPB, PayerBranch: "0001", PayerAccount: "00456789", PayerTaxID: carlosCPF})
	if err != nil || req.Status != ReqSent {
		t.Fatalf("request: %+v, %v", req, err)
	}
	sent, err := pix.ParsePain009(f.bank.last(t, pix.KindPain009))
	if err != nil || sent[0].RequestID != req.ID || sent[0].Frequency != "MNTH" || sent[0].PayerISPB != payerISPB ||
		sent[0].At("EXPR").IsZero() {
		t.Fatalf("pain.009: %+v, %v", sent, err)
	}
	m := sent[0]
	m.RequestID, m.Ref, m.Events = "IS"+payerISPB+"20261210aaaaaaaaaaa", req.ID, nil
	_, ack, _ := pix.NewPain012(payerISPB, pix.MandateReport{Accepted: true, Status: pix.MandatePending, Mandate: m}, start)
	f.handle(t, pix.KindPain012, ack)
	if got, _, _ := f.recv.Request(ctx, padariaID, req.ID); got.Status != ReqReceived {
		t.Fatalf("after PDNG: %+v", got)
	}
	m.RequestID, m.Ref, m.PayerCity = "IS"+payerISPB+"20261210bbbbbbbbbbb", "", "3304557"
	m.Events = []pix.MandateEvent{{Type: "AUT1", At: start}}
	_, cfdb, _ := pix.NewPain012(payerISPB, pix.MandateReport{Accepted: true, Status: pix.MandateConfirmed, Mandate: m}, start)
	f.handle(t, pix.KindPain012, cfdb)
	back, _ := pix.ParsePain012(f.bank.last(t, pix.KindPain012))
	if !back[0].Accepted || back[0].Status != pix.MandateConfirmed || back[0].Mandate.Ref != m.RequestID {
		t.Fatalf("confirmation back: %+v", back)
	}
	rec, list, err := f.recv.Recurrence(ctx, padariaID, rec.ID)
	if err != nil || rec.Status != RecApproved || rec.Journey != Journey1 || rec.PayerCity != "3304557" || list[0].Status != ReqAccepted {
		t.Fatalf("approved: %+v %+v, %v", rec, list, err)
	}
	return rec
}

func TestReceiverRecurrenceRules(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	if _, err := f.recv.CreateRecurrence(ctx, anaID, recInput); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a person as receiver: %v", err)
	}
	bad := recInput
	bad.FloorCents = 100
	if _, err := f.recv.CreateRecurrence(ctx, padariaID, bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("valorRec and valorMinimoRecebedor: %v", err)
	}
	rec, _ := f.recv.CreateRecurrence(ctx, padariaID, recInput)
	_, _, err := f.recv.CreateRequest(ctx, padariaID, RequestInput{RecurrenceID: rec.ID, ExpiresAt: start.Add(time.Hour),
		PayerISPB: walletISPB, PayerAccount: anaNumber, PayerTaxID: anaTaxID})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("a payer of the wallet itself: %v", err)
	}
	if _, _, err := f.recv.Recurrence(ctx, anaID, rec.ID); !errors.Is(err, ErrRecurrenceNotFound) {
		t.Fatalf("another account's: %v", err)
	}
}

func TestReceiverRefusedByThePayer(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	rec, _ := f.recv.CreateRecurrence(ctx, padariaID, recInput)
	req, _, err := f.recv.CreateRequest(ctx, padariaID, RequestInput{RecurrenceID: rec.ID, ExpiresAt: start.Add(time.Hour),
		PayerISPB: payerISPB, PayerAccount: "00456789", PayerTaxID: carlosCPF})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := pix.ParsePain009(f.bank.last(t, pix.KindPain009))
	answer := m[0]
	answer.RequestID, answer.Ref, answer.Events = "IS"+payerISPB+"20261210ccccccccccc", req.ID, nil
	_, body, _ := pix.NewPain012(payerISPB, pix.MandateReport{Reason: "AP14", Mandate: answer}, start)
	f.handle(t, pix.KindPain012, body)
	rec, list, _ := f.recv.Recurrence(ctx, padariaID, rec.ID)
	if rec.Status != RecRejected || rec.Closing == nil || rec.Closing.Code != "AP14" || list[0].Status != ReqRejected {
		t.Fatalf("refused: %+v %+v", rec, list)
	}
}

func TestReceiverCharge(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	rec := f.approved(t)
	in := ChargeInput{RecurrenceID: rec.ID, DueDate: "2026-12-14", AmountCents: 4990, BusinessDayAdjust: true,
		ReceiverAccount: "00345678", ReceiverAccountType: "CACC"}
	if _, err := f.recv.CreateCharge(ctx, padariaID, "", ChargeInput{RecurrenceID: rec.ID, DueDate: "2026-12-14",
		AmountCents: 5000, ReceiverAccount: "00345678", ReceiverAccountType: "CACC"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("not the fixed amount: %v", err)
	}
	if _, err := f.recv.CreateCharge(ctx, padariaID, "", ChargeInput{RecurrenceID: rec.ID, DueDate: "2026-12-11",
		AmountCents: 4990, ReceiverAccount: "00345678", ReceiverAccountType: "CACC"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("one day ahead: %v", err)
	}
	c, err := f.recv.CreateCharge(ctx, padariaID, "", in)
	if err != nil || c.Status != ChargeCreated || c.Attempts[0].Status != TryRequested {
		t.Fatalf("charge: %+v, %v", c, err)
	}
	if _, err := f.recv.CreateCharge(ctx, padariaID, "", in); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a second charge in the cycle: %v", err)
	}
	sent, _ := pix.ParsePain013(f.bank.last(t, pix.KindPain013))
	p := sent[0]
	if p.TxID != c.TxID || p.MandateID != rec.ID || p.PayerISPB != payerISPB || p.Receiver.Account != "00345678" ||
		p.EndToEndID[9:21] != "202612141500" {
		t.Fatalf("pain.013: %+v", p)
	}
	_, body, _ := pix.NewPain014(payerISPB, pix.InstructionStatus{TxID: p.TxID, EndToEndID: p.EndToEndID,
		ReceiverISPB: walletISPB, ReceiverTaxID: padariaCNPJ}, start)
	f.handle(t, pix.KindPain014, body)
	if c, _ = f.recv.Charge(ctx, padariaID, c.TxID); c.Status != ChargeActive || c.Attempts[0].Status != TryScheduled {
		t.Fatalf("scheduled: %+v", c)
	}

	order := pix.PaymentOrder{EndToEndID: p.EndToEndID, TxID: c.TxID, AmountCents: 4990,
		Payer: pix.Party{ISPB: payerISPB, TaxID: carlosCPF}}
	for _, tc := range []struct {
		change func(*pix.PaymentOrder)
		want   string
	}{
		{func(*pix.PaymentOrder) {}, ""},
		{func(o *pix.PaymentOrder) { o.AmountCents = 1 }, "INDT"},
		{func(o *pix.PaymentOrder) { o.Payer.TaxID = anaTaxID }, "INDT"},
		{func(o *pix.PaymentOrder) { o.EndToEndID = "E99000002202612141500zzzzzzzzzzz" }, "UPAY"},
	} {
		o := order
		tc.change(&o)
		if got, err := f.recv.AutomaticPaymentReason(ctx, padariaID, o); err != nil || got != tc.want {
			t.Errorf("reason = %q, %v, want %q", got, err, tc.want)
		}
	}

	f.paid.paid[p.EndToEndID] = payment.Payment{AccountID: padariaID, EndToEndID: p.EndToEndID, TxID: c.TxID,
		AmountCents: 4990, Status: payment.Settled, FinishedAt: start}
	if c, _ = f.recv.Charge(ctx, padariaID, c.TxID); c.Status != ChargeConcluded || c.Attempts[0].Status != TryPaid || len(c.Paid) != 1 {
		t.Fatalf("paid: %+v", c)
	}
}

func TestReceiverCancellations(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	rec := f.approved(t)
	c, err := f.recv.CreateCharge(ctx, padariaID, "", ChargeInput{RecurrenceID: rec.ID, DueDate: "2026-12-14",
		AmountCents: 4990, ReceiverAccount: "00345678", ReceiverAccountType: "CACC"})
	if err != nil {
		t.Fatal(err)
	}
	m := f.recv.mandateOf(rec, "IC"+payerISPB+"20261210ddddddddddd", "")
	_, body, _ := pix.NewPain011(payerISPB, pix.MandateCancellation{Originator: carlosCPF, Reason: "SLDB", Mandate: m}, start)
	f.handle(t, pix.KindPain011, body)
	answer, _ := pix.ParsePain012(f.bank.last(t, pix.KindPain012))
	if !answer[0].Accepted || answer[0].Status != pix.MandateCancelled {
		t.Fatalf("answer: %+v", answer)
	}
	rec, _, _ = f.recv.Recurrence(ctx, padariaID, rec.ID)
	if rec.Status != RecCancelled || rec.Closing.By != ByPayer || rec.Closing.Code != "SLDB" {
		t.Fatalf("cancelled by the payer: %+v", rec)
	}
	if c, _ = f.recv.Charge(ctx, padariaID, c.TxID); c.Status != ChargeCancelled || c.Attempts[0].Status != TryCancelled {
		t.Fatalf("its charge: %+v", c)
	}
	if _, err := f.recv.CancelRecurrence(ctx, padariaID, rec.ID); !errors.Is(err, ErrStatus) {
		t.Fatalf("cancel again: %v", err)
	}

	// the receiver cancels a recurrence it approved: pain.011 SLCR
	rec = f.approved(t)
	if rec, err = f.recv.CancelRecurrence(ctx, padariaID, rec.ID); err != nil || rec.Closing.By != ByReceiver {
		t.Fatalf("cancel: %+v, %v", rec, err)
	}
	sent, _ := pix.ParsePain011(f.bank.last(t, pix.KindPain011))
	if sent[0].Reason != "SLCR" || sent[0].Mandate.PayerISPB != payerISPB || sent[0].Originator != padariaCNPJ {
		t.Fatalf("pain.011: %+v", sent)
	}
}

func TestReceiverCancelsItsCharge(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	f.svc.SetClock(func() time.Time { return f.clock })
	rec := f.approved(t)
	const txID = "cancelcancelcancelcancelcancel"
	c, err := f.recv.CreateCharge(ctx, padariaID, txID, ChargeInput{RecurrenceID: rec.ID, DueDate: "2026-12-12",
		AmountCents: 4990, ReceiverAccount: "00345678", ReceiverAccountType: "CACC"})
	if err != nil {
		t.Fatal(err)
	}
	answer := func(rejection string) RecurringCharge {
		t.Helper()
		got, err := f.recv.CancelCharge(ctx, padariaID, txID)
		if err != nil || got.Status != ChargeCreated {
			t.Fatalf("asked: %+v, %v", got, err)
		}
		sent, err := pix.ParseCamt055(f.bank.last(t, pix.KindCamt055))
		if err != nil || sent.FromPayer || sent.To != payerISPB || sent.EndToEndID != c.Attempts[0].EndToEndID {
			t.Fatalf("camt.055 = %+v, %v", sent, err)
		}
		if err := f.svc.OnCancellationAnswer(ctx, pix.CancellationAnswer{ID: sent.ID, Rejection: rejection, From: payerISPB,
			To: walletISPB}); err != nil {
			t.Fatal(err)
		}
		got, err = f.recv.Charge(ctx, padariaID, txID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := answer("FBRD"); got.Status != ChargeCreated {
		t.Fatalf("rejected: %+v", got)
	}
	due := f.clock
	f.clock = CancellationDeadline(time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)).Add(time.Minute)
	if _, err := f.recv.CancelCharge(ctx, padariaID, txID); !errors.Is(err, ErrDeadline) {
		t.Fatalf("late: %v", err)
	}
	f.clock = due
	got := answer("")
	if got.Status != ChargeCancelled || got.Closing.By != ByReceiver || got.Attempts[0].Status != TryCancelled {
		t.Fatalf("accepted: %+v", got)
	}
	if _, err := f.recv.CancelCharge(ctx, padariaID, txID); !errors.Is(err, ErrStatus) {
		t.Fatalf("again: %v", err)
	}
}

func TestReceiverTakesThePayersCancellation(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	rec := f.approved(t)
	const txID = "payerpayerpayerpayerpayerpayer"
	c, err := f.recv.CreateCharge(ctx, padariaID, txID, ChargeInput{RecurrenceID: rec.ID, DueDate: "2026-12-12",
		AmountCents: 4990, ReceiverAccount: "00345678", ReceiverAccountType: "CACC"})
	if err != nil {
		t.Fatal(err)
	}
	r := pix.CancellationRequest{ID: "CA" + payerISPB + "20261210payercancel", TxID: txID, EndToEndID: c.Attempts[0].EndToEndID,
		Reason: CancelByPayerRequest, FromPayer: true, From: bankISPB, To: walletISPB}
	if code, err := f.recv.PayerCancelled(ctx, r); err != nil || code != "DENC" {
		t.Fatalf("another PSP: %q, %v", code, err)
	}
	r.From = payerISPB
	for range 2 {
		if code, err := f.recv.PayerCancelled(ctx, r); err != nil || code != "" {
			t.Fatalf("cancel: %q, %v", code, err)
		}
	}
	if got, _ := f.recv.Charge(ctx, padariaID, txID); got.Status != ChargeCancelled || got.Closing.By != ByPayer {
		t.Fatalf("charge = %+v", got)
	}
}
