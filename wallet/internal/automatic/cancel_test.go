package automatic

import (
	"context"
	"errors"
	"testing"
	"time"

	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/schedule"
)

func (f *fixture) scheduled(t *testing.T, r pix.Mandate, e2e, date string) pix.Instruction {
	t.Helper()
	in := charge(r, e2e, date, 4990, "AGND")
	if err := f.svc.OnInstruction(context.Background(), in); err != nil || f.status(t).Reason != "" {
		t.Fatalf("charge not scheduled: %v", err)
	}
	return in
}

func receiverRequest(in pix.Instruction, id string) pix.CancellationRequest {
	return pix.CancellationRequest{
		ID: "CA" + bankISPB + "20261210" + id, TxID: in.TxID, EndToEndID: in.EndToEndID, Originator: cnpj,
		Reason: CancelByReceiverRequest, From: bankISPB, To: walletISPB,
	}
}

func (f *fixture) answered(t *testing.T) pix.CancellationAnswer {
	t.Helper()
	a, err := pix.ParseCamt029(f.bank.last(t, pix.KindCamt029))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (f *fixture) occurrence(t *testing.T, endToEndID string) schedule.Status {
	t.Helper()
	ctx := context.Background()
	in, _, err := f.store.Instruction(ctx, endToEndID)
	if err != nil {
		t.Fatal(err)
	}
	m, _, _ := f.store.Mandate(ctx, in.MandateID)
	sch, err := f.schedules.Get(ctx, m.ScheduleID)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range sch.Occurrences {
		if o.ID == in.OccurrenceID {
			return o.Status
		}
	}
	t.Fatalf("no occurrence for %s", endToEndID)
	return ""
}

func TestReceiverCancelsCharge(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(4990)
	f.active(t, r, 0)
	in := f.scheduled(t, r, "E99000003202612121500receiverca1", "2026-12-12")

	for name, c := range map[string]struct {
		change func(*pix.CancellationRequest)
		code   string
	}{
		"unknown charge": {func(c *pix.CancellationRequest) { c.EndToEndID = "E99000003202612121500nothingher1" }, "FF08"},
		"other txid":     {func(c *pix.CancellationRequest) { c.TxID = "another" }, "CH16"},
		"other receiver": {func(c *pix.CancellationRequest) { c.From = "99000002" }, "CRNC"},
	} {
		req := receiverRequest(in, (name + "xxxxxxxxxxx")[:11])
		c.change(&req)
		if err := f.svc.OnCancellationRequest(ctx, req); err != nil {
			t.Fatal(err)
		}
		if a := f.answered(t); a.Rejection != c.code {
			t.Errorf("%s: %+v", name, a)
		}
	}
	if got := f.occurrence(t, in.EndToEndID); got != schedule.Scheduled {
		t.Fatalf("occurrence = %s", got)
	}

	req := receiverRequest(in, "accepted001")
	for range 2 { // redelivered: the same answer
		if err := f.svc.OnCancellationRequest(ctx, req); err != nil {
			t.Fatal(err)
		}
		if a := f.answered(t); a.Rejection != "" || a.ID != req.ID || a.To != bankISPB || a.EndToEndID != in.EndToEndID {
			t.Fatalf("answer = %+v", a)
		}
	}
	got, _, _ := f.store.Instruction(ctx, in.EndToEndID)
	if got.Status != Dropped || got.Reason != "SLCR" || f.occurrence(t, in.EndToEndID) != schedule.Cancelled {
		t.Fatalf("charge = %+v", got)
	}
}

func TestReceiverCancelsTooLate(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(4990)
	f.active(t, r, 0)
	late := f.scheduled(t, r, "E99000003202612121500toolatetool", "2026-12-12")
	paid := f.scheduled(t, r, "E99000003202612121500paidpaidpai", "2026-12-12")
	onTime := f.scheduled(t, r, "E99000003202612121500ontimeontim", "2026-12-12")
	if _, err := f.store.UpdateInstruction(ctx, paid.EndToEndID, func(i *Instruction) bool { i.Status = Paid; return true }); err != nil {
		t.Fatal(err)
	}

	deadline := CancellationDeadline(time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC))
	if want := time.Date(2026, 12, 12, 1, 0, 0, 0, time.UTC); !deadline.Equal(want) { // 22:00 of the 11th in Brasília
		t.Fatalf("deadline = %s", deadline.UTC())
	}
	f.set(deadline)
	if err := f.svc.OnCancellationRequest(ctx, receiverRequest(onTime, "ontimexxxxx")); err != nil || f.answered(t).Rejection != "" {
		t.Fatalf("on the deadline: %v", err)
	}
	f.set(deadline.Add(time.Second))
	if err := f.svc.OnCancellationRequest(ctx, receiverRequest(late, "latexxxxxxx")); err != nil || f.answered(t).Rejection != "FBRD" {
		t.Fatalf("late: %v", err)
	}
	if err := f.svc.OnCancellationRequest(ctx, receiverRequest(paid, "paidxxxxxxx")); err != nil || f.answered(t).Rejection != "PRJL" {
		t.Fatalf("paid: %v", err)
	}
	if got := f.occurrence(t, late.EndToEndID); got != schedule.Scheduled {
		t.Fatalf("occurrence = %s", got)
	}
}

func TestPayerCancelsCharge(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.svc.WithAllowToday(true)
	r := request(4990)
	f.active(t, r, 0)
	in := f.scheduled(t, r, "E99000003202612121500payercancel", "2026-12-12")
	today := f.scheduled(t, r, "E99000003202612101500todaytodayt", "2026-12-10")

	if _, err := f.svc.CancelCharge(ctx, anaID, r.ID, today.EndToEndID); !errors.Is(err, ErrDeadline) {
		t.Fatalf("due today: %v", err)
	}
	if _, err := f.svc.CancelCharge(ctx, anaID, r.ID, "E99000003202612121500nothingher1"); !errors.Is(err, ErrChargeNotFound) {
		t.Fatalf("unknown: %v", err)
	}

	f.bank.fail = errors.New("down")
	got, err := f.svc.CancelCharge(ctx, anaID, r.ID, in.EndToEndID)
	if err == nil || got.Status != Dropped || got.Reason != "SLBD" || f.occurrence(t, in.EndToEndID) != schedule.Cancelled {
		t.Fatalf("with the SPI down: %+v, %v", got, err)
	}
	f.bank.fail = nil
	if _, err := f.svc.CancelCharge(ctx, anaID, r.ID, in.EndToEndID); err != nil {
		t.Fatal(err)
	}
	sent, err := pix.ParseCamt055(f.bank.last(t, pix.KindCamt055))
	if err != nil || !sent.FromPayer || sent.Reason != "SLBD" || sent.EndToEndID != in.EndToEndID || sent.TxID != in.TxID ||
		sent.To != bankISPB || sent.Originator != anaTaxID {
		t.Fatalf("camt.055 = %+v, %v", sent, err)
	}

	if err := f.svc.OnCancellationAnswer(ctx, pix.CancellationAnswer{ID: sent.ID, From: bankISPB, To: walletISPB}); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := f.store.Cancellation(ctx, sent.ID); c.Status != CancellationAccepted {
		t.Fatalf("cancellation = %+v", c)
	}
	n := f.bank.count()
	if _, err := f.svc.CancelCharge(ctx, anaID, r.ID, in.EndToEndID); err != nil || f.bank.count() != n {
		t.Fatalf("answered, nothing to send again: %v", err)
	}
	if m, _ := f.svc.Get(ctx, anaID, r.ID); m.Status != Active {
		t.Fatalf("the authorization stays: %+v", m)
	}
}

func TestMandateCancellationInformsCharges(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(4990)
	f.active(t, r, 0)
	in := f.scheduled(t, r, "E99000003202612121500mandateends", "2026-12-12")
	n := f.bank.count()
	if _, err := f.svc.Cancel(ctx, anaID, r.ID); err != nil {
		t.Fatal(err)
	}
	if f.bank.count() != n+2 {
		t.Fatalf("sent %d messages, want camt.055 and pain.011", f.bank.count()-n)
	}
	c, err := pix.ParseCamt055(f.bank.sent[n])
	if err != nil || c.Reason != "CCLD" || !c.FromPayer || c.EndToEndID != in.EndToEndID {
		t.Fatalf("camt.055 = %+v, %v", c, err)
	}
}

type chargeReceiver struct {
	cancelled []pix.CancellationRequest
	answers   []Cancellation
}

func (r *chargeReceiver) PayerCancelled(_ context.Context, c pix.CancellationRequest) (string, error) {
	r.cancelled = append(r.cancelled, c)
	return "", nil
}

func (r *chargeReceiver) CancellationAnswered(_ context.Context, c Cancellation) error {
	r.answers = append(r.answers, c)
	return nil
}

func TestWalletAsReceiver(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	notice := pix.CancellationRequest{
		ID: "CA" + bankISPB + "20261210payernotice", TxID: "tx", EndToEndID: "E99000001202612121500asreceiver1",
		Originator: anaTaxID, Reason: "SLBD", FromPayer: true, From: bankISPB, To: walletISPB,
	}
	if err := f.svc.OnCancellationRequest(ctx, notice); err != nil || f.answered(t).Rejection != "FF08" {
		t.Fatalf("no receiver side: %v", err)
	}
	receiver := &chargeReceiver{}
	f.svc.WithChargeReceiver(receiver)
	notice.ID = "CA" + bankISPB + "20261210payernotic2"
	if err := f.svc.OnCancellationRequest(ctx, notice); err != nil || f.answered(t).Rejection != "" || len(receiver.cancelled) != 1 {
		t.Fatalf("payer's notice: %v, %v", err, receiver.cancelled)
	}

	in := ChargeCancellation{
		PayerISPB: bankISPB, EndToEndID: "E99000001202612121500asreceiver2", TxID: "tx2", ReceiverTaxID: cnpj,
		Date: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
	}
	c, err := f.svc.RequestCancellation(ctx, in)
	if err != nil || c.Status != CancellationPending {
		t.Fatalf("request = %+v, %v", c, err)
	}
	again, err := f.svc.RequestCancellation(ctx, in)
	sent, perr := pix.ParseCamt055(f.bank.last(t, pix.KindCamt055))
	if err != nil || perr != nil || again.ID != c.ID || sent.ID != c.ID || sent.FromPayer || sent.Reason != "SLCR" {
		t.Fatalf("again = %+v, %+v, %v, %v", again, sent, err, perr)
	}
	if err := f.svc.OnCancellationAnswer(ctx, pix.CancellationAnswer{ID: c.ID, Rejection: "FBRD", From: bankISPB, To: walletISPB}); err != nil {
		t.Fatal(err)
	}
	if len(receiver.answers) != 1 || receiver.answers[0].Status != CancellationRejected || receiver.answers[0].Rejection != "FBRD" {
		t.Fatalf("answers = %+v", receiver.answers)
	}
	f.set(CancellationDeadline(in.Date).Add(time.Minute))
	if _, err := f.svc.RequestCancellation(ctx, in); !errors.Is(err, ErrDeadline) {
		t.Fatalf("late: %v", err)
	}
}

func TestNoNewTryOfAChargeThePayerCancelled(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(4990)
	f.active(t, r, 0)
	in := f.scheduled(t, r, "E99000003202612121500thencancel1", "2026-12-12")
	if _, err := f.svc.CancelCharge(ctx, anaID, r.ID, in.EndToEndID); err != nil {
		t.Fatal(err)
	}
	for _, purpose := range []string{"NTAG", "RIFL"} {
		try := charge(r, "E99000003202612131500newtry"+purpose+"x", "2026-12-13", 4990, purpose)
		try.TxID = in.TxID
		if err := f.svc.OnInstruction(ctx, try); err != nil {
			t.Fatal(err)
		}
		if got := f.status(t).Reason; got != "NITX" {
			t.Fatalf("%s: %q, want NITX", purpose, got)
		}
	}
}
