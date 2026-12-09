package automatic

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
)

func chargeIn(rec Recurrence, mutate func(*ChargeInput)) ChargeInput {
	in := ChargeInput{RecurrenceID: rec.ID, DueDate: "2026-12-14", AmountCents: 4990, BusinessDayAdjust: true,
		ReceiverAccount: "00345678", ReceiverAccountType: "CACC"}
	if mutate != nil {
		mutate(&in)
	}
	return in
}

func (f *receiverFixture) request(t *testing.T, rec Recurrence) RecurrenceRequest {
	t.Helper()
	req, _, err := f.recv.CreateRequest(context.Background(), padariaID, RequestInput{RecurrenceID: rec.ID,
		ExpiresAt: start.Add(time.Hour), PayerISPB: payerISPB, PayerBranch: "0001", PayerAccount: "00456789", PayerTaxID: carlosCPF})
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestReceiverCreateRecurrenceInvalid(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*RecurrenceInput)
	}{
		{"bad tax id", func(in *RecurrenceInput) { in.DebtorTaxID = "123" }},
		{"no name", func(in *RecurrenceInput) { in.DebtorName = "" }},
		{"long name", func(in *RecurrenceInput) { in.DebtorName = strings.Repeat("a", 141) }},
		{"no contract", func(in *RecurrenceInput) { in.Contract = "" }},
		{"long contract", func(in *RecurrenceInput) { in.Contract = strings.Repeat("a", 36) }},
		{"long object", func(in *RecurrenceInput) { in.Object = strings.Repeat("a", 36) }},
		{"unknown frequency", func(in *RecurrenceInput) { in.Frequency = "DIARIA" }},
		{"bad first date", func(in *RecurrenceInput) { in.FirstDate = "10/12/2026" }},
		{"bad final date", func(in *RecurrenceInput) { in.FinalDate = "amanha" }},
		{"first date in the past", func(in *RecurrenceInput) { in.FirstDate = "2026-12-09" }},
		{"final before first", func(in *RecurrenceInput) { in.FinalDate = "2026-12-09" }},
		{"negative amount", func(in *RecurrenceInput) { in.AmountCents = -1 }},
		{"negative floor", func(in *RecurrenceInput) { in.AmountCents, in.FloorCents = 0, -1 }},
		{"unknown retry policy", func(in *RecurrenceInput) { in.RetryPolicy = "SEMPRE" }},
		{"long agreement", func(in *RecurrenceInput) { in.Agreement = strings.Repeat("a", 61) }},
	}
	f := newReceiverFixture(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := recInput
			tt.mutate(&in)
			if _, err := f.recv.CreateRecurrence(context.Background(), padariaID, in); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
	if _, err := f.recv.CreateRecurrence(context.Background(), "a0000000-0000-4000-8000-0000000000ff", recInput); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown account: %v", err)
	}
	in := recInput
	in.RetryPolicy, in.AmountCents, in.FloorCents, in.FinalDate = NoRetries, 0, 100, "2027-12-10"
	if r, err := f.recv.CreateRecurrence(context.Background(), padariaID, in); err != nil || r.ID[:2] != "RN" {
		t.Errorf("no retries: %+v, %v", r, err)
	}
}

func TestReceiverCreateRequestInvalid(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	rec, _ := f.recv.CreateRecurrence(ctx, padariaID, recInput)
	good := RequestInput{RecurrenceID: rec.ID, ExpiresAt: start.Add(time.Hour), PayerISPB: payerISPB, PayerBranch: "0001",
		PayerAccount: "00456789", PayerTaxID: carlosCPF}
	tests := []struct {
		name   string
		mutate func(*RequestInput)
	}{
		{"bad ispb", func(in *RequestInput) { in.PayerISPB = "1" }},
		{"bad account", func(in *RequestInput) { in.PayerAccount = "" }},
		{"bad branch", func(in *RequestInput) { in.PayerBranch = "12345" }},
		{"bad tax id", func(in *RequestInput) { in.PayerTaxID = "1" }},
		{"not in the future", func(in *RequestInput) { in.ExpiresAt = start }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := good
			tt.mutate(&in)
			if _, _, err := f.recv.CreateRequest(ctx, padariaID, in); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
	in := good
	in.RecurrenceID = "RR00000000202612100000000000"
	if _, _, err := f.recv.CreateRequest(ctx, padariaID, in); !errors.Is(err, ErrRecurrenceNotFound) {
		t.Errorf("unknown recurrence: %v", err)
	}

	// the SPI does not take the pain.009: the request is cancelled and another may follow
	f.bank.fail = errors.New("spi down")
	if _, _, err := f.recv.CreateRequest(ctx, padariaID, good); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("send failure: %v", err)
	}
	f.bank.fail = nil
	_, list, _ := f.recv.Recurrence(ctx, padariaID, rec.ID)
	if len(list) != 1 || list[0].Status != ReqCancelled {
		t.Fatalf("requests = %+v", list)
	}
	req := f.request(t, rec)
	if _, _, err := f.recv.CreateRequest(ctx, padariaID, good); !errors.Is(err, ErrStatus) {
		t.Errorf("a second open request: %v", err)
	}

	// it expires when its time passes, and the view says so
	f.clock = start.Add(2 * time.Hour)
	if got, _, err := f.recv.Request(ctx, padariaID, req.ID); err != nil || got.Status != ReqExpired {
		t.Errorf("expired: %+v, %v", got, err)
	}
	if _, _, err := f.recv.Request(ctx, anaID, req.ID); !errors.Is(err, ErrRequestNotFound) {
		t.Errorf("another account's request: %v", err)
	}
	if _, _, err := f.recv.Request(ctx, padariaID, "SC00000000"); !errors.Is(err, ErrRequestNotFound) {
		t.Errorf("unknown request: %v", err)
	}

	// a recurrence that is no longer CRIADA takes no request
	if _, err := f.recv.CancelRecurrence(ctx, padariaID, rec.ID); err != nil {
		t.Fatal(err)
	}
	good.ExpiresAt = f.clock.Add(time.Hour)
	if _, _, err := f.recv.CreateRequest(ctx, padariaID, good); !errors.Is(err, ErrStatus) {
		t.Errorf("cancelled recurrence: %v", err)
	}
}

func TestReceiverCreateChargeInvalid(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	rec := f.approved(t)
	tests := []struct {
		name   string
		mutate func(*ChargeInput)
	}{
		{"bad due date", func(in *ChargeInput) { in.DueDate = "14/12/2026" }},
		{"zero amount", func(in *ChargeInput) { in.AmountCents = 0 }},
		{"long info", func(in *ChargeInput) { in.Info = strings.Repeat("a", 141) }},
		{"no account", func(in *ChargeInput) { in.ReceiverAccount = "" }},
		{"another account", func(in *ChargeInput) { in.ReceiverAccount = "99999999" }},
		{"another branch", func(in *ChargeInput) { in.ReceiverBranch = "9999" }},
		{"another account type", func(in *ChargeInput) { in.ReceiverAccountType = "SVGS" }},
		{"due before today", func(in *ChargeInput) { in.DueDate = "2026-12-01" }},
		{"too far ahead", func(in *ChargeInput) { in.DueDate = "2026-12-30" }},
		{"before the recurrence", func(in *ChargeInput) { in.DueDate = "2026-12-09" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := f.recv.CreateCharge(ctx, padariaID, "", chargeIn(rec, tt.mutate)); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
	if _, err := f.recv.CreateCharge(ctx, padariaID, "short", chargeIn(rec, nil)); !errors.Is(err, ErrInvalid) {
		t.Errorf("short txid: %v", err)
	}
	if _, err := f.recv.CreateCharge(ctx, padariaID, "", chargeIn(Recurrence{ID: "RR00000000202612100000000000"}, nil)); !errors.Is(err, ErrRecurrenceNotFound) {
		t.Errorf("unknown recurrence: %v", err)
	}
	created, _ := f.recv.CreateRecurrence(ctx, padariaID, recInput)
	if _, err := f.recv.CreateCharge(ctx, padariaID, "", chargeIn(created, nil)); !errors.Is(err, ErrStatus) {
		t.Errorf("recurrence not approved: %v", err)
	}

	// the SPI does not take the pain.013: the charge is cancelled and holds no cycle
	f.bank.fail = errors.New("spi down")
	if _, err := f.recv.CreateCharge(ctx, padariaID, "", chargeIn(rec, nil)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("send failure: %v", err)
	}
	f.bank.fail = nil
	list, total, err := f.recv.Charges(ctx, ChargeQuery{AccountID: padariaID, RecurrenceID: rec.ID, From: start.Add(-time.Hour),
		To: start.Add(time.Hour), Limit: 10})
	if err != nil || total != 1 || list[0].Status != ChargeCancelled || list[0].Closing.Code != "FAIL" {
		t.Fatalf("charges = %+v, %d, %v", list, total, err)
	}
	c, err := f.recv.CreateCharge(ctx, padariaID, "", chargeIn(rec, nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.recv.CreateCharge(ctx, padariaID, c.TxID, chargeIn(rec, func(in *ChargeInput) { in.DueDate = "2027-01-14" })); !errors.Is(err, ErrInvalid) {
		t.Errorf("txid in use: %v", err)
	}
	if _, err := f.recv.Charge(ctx, anaID, c.TxID); !errors.Is(err, ErrChargeNotFound) {
		t.Errorf("another account's charge: %v", err)
	}
	if _, err := f.recv.Charge(ctx, padariaID, "unknownunknownunknownunknown00"); !errors.Is(err, ErrChargeNotFound) {
		t.Errorf("unknown charge: %v", err)
	}
}

func TestReceiverAllowToday(t *testing.T) {
	f := newReceiverFixture(t)
	rec := f.approved(t)
	in := chargeIn(rec, func(in *ChargeInput) { in.DueDate = "2026-12-10" })
	if _, err := f.recv.CreateCharge(context.Background(), padariaID, "", in); !errors.Is(err, ErrInvalid) {
		t.Fatalf("today: %v", err)
	}
	f.recv.WithAllowToday(true)
	if _, err := f.recv.CreateCharge(context.Background(), padariaID, "", in); err != nil {
		t.Fatalf("today allowed: %v", err)
	}
}

func TestReceiverLists(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	rec := f.approved(t)
	window := ChargeQuery{AccountID: padariaID, From: start.Add(-time.Hour), To: start.Add(time.Hour), Limit: 10}
	for name, q := range map[string]ChargeQuery{
		"no account": {From: window.From, To: window.To, Limit: 10},
		"no limit":   {AccountID: padariaID, From: window.From, To: window.To},
		"empty":      {AccountID: padariaID, From: window.To, To: window.From, Limit: 10},
	} {
		if _, _, err := f.recv.Charges(ctx, q); !errors.Is(err, ErrInvalid) {
			t.Errorf("charges %s: %v", name, err)
		}
		rq := RecurrenceQuery{AccountID: q.AccountID, From: q.From, To: q.To, Limit: q.Limit}
		if _, _, err := f.recv.Recurrences(ctx, rq); !errors.Is(err, ErrInvalid) {
			t.Errorf("recurrences %s: %v", name, err)
		}
	}
	list, total, err := f.recv.Recurrences(ctx, RecurrenceQuery{AccountID: padariaID, From: window.From, To: window.To, Limit: 10,
		DebtorTaxID: carlosCPF, Status: RecApproved})
	if err != nil || total != 1 || list[0].ID != rec.ID {
		t.Fatalf("recurrences = %+v, %d, %v", list, total, err)
	}
	if _, total, _ := f.recv.Recurrences(ctx, RecurrenceQuery{AccountID: padariaID, From: window.From, To: window.To, Limit: 10,
		Status: RecCancelled}); total != 0 {
		t.Errorf("cancelled: total = %d", total)
	}

	c, err := f.recv.CreateCharge(ctx, padariaID, "", chargeIn(rec, nil))
	if err != nil {
		t.Fatal(err)
	}
	window.RecurrenceID, window.Status = rec.ID, ChargeCreated
	if got, total, err := f.recv.Charges(ctx, window); err != nil || total != 1 || got[0].TxID != c.TxID {
		t.Fatalf("charges = %+v, %d, %v", got, total, err)
	}

	// a try still open past its date expires, and so does the charge
	f.clock = time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)
	got, err := f.recv.Charge(ctx, padariaID, c.TxID)
	if err != nil || got.Status != ChargeExpired || got.Attempts[0].Status != TryExpired {
		t.Fatalf("expired: %+v, %v", got, err)
	}
}

type fakeJourneys struct {
	journey, txID string
	ok            bool
	err           error
}

func (j fakeJourneys) Journey(context.Context, Recurrence, pix.Mandate) (string, string, bool, error) {
	return j.journey, j.txID, j.ok, j.err
}

func (f *receiverFixture) confirmation(t *testing.T, rec Recurrence, id string) pix.Mandate {
	t.Helper()
	m := f.recv.mandateOf(rec.withPayer(RecurrenceRequest{PayerISPB: payerISPB, PayerTaxID: carlosCPF, PayerBranch: "0001",
		PayerAccount: "00456789"}), "IS"+payerISPB+id, "", pix.MandateEvent{Type: "AUT1", At: start})
	return m
}

func (f *receiverFixture) report(t *testing.T, r pix.MandateReport) error {
	t.Helper()
	return f.recv.OnReport(context.Background(), r)
}

func TestReceiverReports(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	rec, _ := f.recv.CreateRecurrence(ctx, padariaID, recInput)

	// an unknown recurrence, a cancellation confirmed and a refusal of a message that is no request of ours: nothing happens
	unknown := f.confirmation(t, Recurrence{ID: "RR00000000202612100000000000"}, "aaaaaaaaaaa")
	for name, r := range map[string]pix.MandateReport{
		"unknown":          {Accepted: true, Status: pix.MandateConfirmed, Mandate: unknown},
		"cancel confirmed": {Accepted: true, Status: pix.MandateCancelled, Mandate: f.confirmation(t, rec, "bbbbbbbbbbb")},
		"no such request":  {Reason: "AP14", Mandate: f.confirmation(t, rec, "ccccccccccc")},
		"other status":     {Accepted: true, Status: "OTHR", Mandate: f.confirmation(t, rec, "ddddddddddd")},
	} {
		before := f.bank.count()
		if err := f.report(t, r); err != nil || f.bank.count() != before {
			t.Errorf("%s: %v, sent %d", name, err, f.bank.count()-before)
		}
	}
	if got, _, _ := f.recv.Recurrence(ctx, padariaID, rec.ID); got.Status != RecCreated {
		t.Fatalf("recurrence = %+v", got)
	}

	// a confirmation of a recurrence with no request waiting is refused with AP07
	if err := f.report(t, pix.MandateReport{Accepted: true, Status: pix.MandateConfirmed, Mandate: f.confirmation(t, rec, "eeeeeeeeeee")}); err != nil {
		t.Fatal(err)
	}
	if back, _ := pix.ParsePain012(f.bank.last(t, pix.KindPain012)); back[0].Accepted || back[0].Reason != "AP07" {
		t.Fatalf("answer = %+v", back)
	}

	// a refusal that is not the payer's own ends only the request
	req := f.request(t, rec)
	m := f.confirmation(t, rec, "fffffffffff")
	m.Ref = req.ID
	if err := f.report(t, pix.MandateReport{Reason: "AC03", Mandate: m}); err != nil {
		t.Fatal(err)
	}
	got, list, _ := f.recv.Recurrence(ctx, padariaID, rec.ID)
	if got.Status != RecCreated || list[0].Status != ReqRejected || list[0].Reason != "AC03" {
		t.Fatalf("after AC03: %+v %+v", got, list)
	}

	// a payer's PSP answering PDNG of a request that is no longer open changes nothing
	req = f.request(t, rec)
	m.Ref = req.ID
	for range 2 {
		if err := f.report(t, pix.MandateReport{Accepted: true, Status: pix.MandatePending, Mandate: m}); err != nil {
			t.Fatal(err)
		}
	}
	if got, _, _ := f.recv.Request(ctx, padariaID, req.ID); got.Status != ReqReceived {
		t.Fatalf("request = %+v", got)
	}
	m.Ref = "SC00000000unknown"
	if err := f.report(t, pix.MandateReport{Accepted: true, Status: pix.MandatePending, Mandate: m}); err != nil {
		t.Fatal(err)
	}
}

func TestReceiverConfirmationByJourney(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		journey fakeJourneys
		want    string
		err     bool
	}{
		{"approved", fakeJourneys{journey: "JORNADA_3", txID: "tx", ok: true}, "", false},
		{"not a journey", fakeJourneys{}, "AP07", false},
		{"error", fakeJourneys{err: errors.New("db")}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newReceiverFixture(t)
			f.recv.WithJourneys(tt.journey)
			rec, _ := f.recv.CreateRecurrence(ctx, padariaID, recInput)
			err := f.report(t, pix.MandateReport{Accepted: true, Status: pix.MandateConfirmed, Mandate: f.confirmation(t, rec, "aaaaaaaaaaa")})
			if (err != nil) != tt.err {
				t.Fatalf("err = %v", err)
			}
			if tt.err {
				return
			}
			got, _, _ := f.recv.Recurrence(ctx, padariaID, rec.ID)
			back, _ := pix.ParsePain012(f.bank.last(t, pix.KindPain012))
			if tt.want == "" && (got.Status != RecApproved || got.Journey != "JORNADA_3" || got.JourneyTxID != "tx" || !back[0].Accepted) {
				t.Errorf("recurrence = %+v, answer %+v", got, back)
			}
			if tt.want != "" && (got.Status != RecCreated || back[0].Reason != tt.want) {
				t.Errorf("recurrence = %+v, answer %+v", got, back)
			}
		})
	}
}

func TestReceiverConfirmationAgain(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	rec := f.approved(t)
	before := f.bank.count()
	// the same confirmation is confirmed again; another one of an approved recurrence is refused
	m := f.confirmation(t, rec, "bbbbbbbbbbb")
	m.RequestID = rec.ConfirmationRef
	if err := f.recv.OnReport(ctx, pix.MandateReport{Accepted: true, Status: pix.MandateConfirmed, Mandate: m}); err != nil {
		t.Fatal(err)
	}
	if back, _ := pix.ParsePain012(f.bank.last(t, pix.KindPain012)); !back[0].Accepted || f.bank.count() != before+1 {
		t.Fatalf("again: %+v", back)
	}
	m.RequestID = "IS" + payerISPB + "20261210zzzzzzzzzzz"
	if err := f.recv.OnReport(ctx, pix.MandateReport{Accepted: true, Status: pix.MandateConfirmed, Mandate: m}); err != nil {
		t.Fatal(err)
	}
	if back, _ := pix.ParsePain012(f.bank.last(t, pix.KindPain012)); back[0].Accepted || back[0].Reason != "AP07" {
		t.Fatalf("another: %+v", back)
	}
}

func TestReceiverOnCancellation(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	created, _ := f.recv.CreateRecurrence(ctx, padariaID, recInput)
	cancellation := func(rec Recurrence, reason, id string) pix.MandateCancellation {
		m := f.recv.mandateOf(rec.withPayer(RecurrenceRequest{PayerISPB: payerISPB, PayerTaxID: carlosCPF, PayerAccount: "00456789"}),
			"IC"+payerISPB+id, "")
		return pix.MandateCancellation{Originator: carlosCPF, Reason: reason, Mandate: m}
	}
	refused := func(name string, c pix.MandateCancellation) {
		t.Helper()
		if err := f.recv.OnCancellation(ctx, c); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if back, _ := pix.ParsePain012(f.bank.last(t, pix.KindPain012)); back[0].Accepted || back[0].Reason != "MD01" {
			t.Fatalf("%s: answer = %+v", name, back)
		}
	}
	refused("not approved", cancellation(created, "SLDB", "aaaaaaaaaaa"))
	refused("unknown", cancellation(Recurrence{ID: "RR00000000202612100000000000"}, "SLDB", "bbbbbbbbbbb"))

	rec := f.approved(t)
	other := cancellation(rec, "SLDB", "ccccccccccc")
	other.Mandate.PayerISPB = bankISPB
	refused("another payer's PSP", other)

	for range 2 { // the second is the same cancellation again
		if err := f.recv.OnCancellation(ctx, cancellation(rec, "PCFD", "ddddddddddd")); err != nil {
			t.Fatal(err)
		}
		if back, _ := pix.ParsePain012(f.bank.last(t, pix.KindPain012)); !back[0].Accepted || back[0].Status != pix.MandateCancelled {
			t.Fatalf("answer = %+v", back)
		}
	}
	if got, _, _ := f.recv.Recurrence(ctx, padariaID, rec.ID); got.Closing.By != ByPayerPSP {
		t.Errorf("closing = %+v", got.Closing)
	}
	refused("a different cancellation", cancellation(rec, "SLDB", "eeeeeeeeeee"))

	// the SPI does not take the answer
	rec = f.approved(t)
	f.bank.fail = errors.New("spi down")
	if err := f.recv.OnCancellation(ctx, cancellation(rec, "SLDB", "fffffffffff")); !errors.Is(err, ErrUnavailable) {
		t.Errorf("send failure: %v", err)
	}
}

func TestReceiverCancelRecurrence(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	if _, err := f.recv.CancelRecurrence(ctx, padariaID, "RR00000000202612100000000000"); !errors.Is(err, ErrRecurrenceNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	// with no request out, the payer's PSP has nothing to be told
	rec, _ := f.recv.CreateRecurrence(ctx, padariaID, recInput)
	if got, err := f.recv.CancelRecurrence(ctx, padariaID, rec.ID); err != nil || got.Closing.Code != "ERSL" || f.bank.count() != 0 {
		t.Fatalf("no request: %+v, %v, sent %d", got, err, f.bank.count())
	}
	// with one out, it gets pain.011 ERSL, and the request ends
	rec, _ = f.recv.CreateRecurrence(ctx, padariaID, recInput)
	req := f.request(t, rec)
	if _, err := f.recv.CancelRecurrence(ctx, padariaID, rec.ID); err != nil {
		t.Fatal(err)
	}
	sent, _ := pix.ParsePain011(f.bank.last(t, pix.KindPain011))
	if sent[0].Reason != "ERSL" || sent[0].Mandate.PayerISPB != payerISPB {
		t.Fatalf("pain.011 = %+v", sent)
	}
	if got, _, _ := f.recv.Request(ctx, padariaID, req.ID); got.Status != ReqCancelled {
		t.Errorf("request = %+v", got)
	}
	// the SPI not taking it is reported, the recurrence being cancelled all the same
	rec = f.approved(t)
	f.bank.fail = errors.New("spi down")
	if got, err := f.recv.CancelRecurrence(ctx, padariaID, rec.ID); !errors.Is(err, ErrUnavailable) || got.Status != RecCancelled {
		t.Errorf("send failure: %+v, %v", got, err)
	}
}

func TestReceiverChargeCancellationErrors(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	rec := f.approved(t)
	if _, err := f.recv.CancelCharge(ctx, padariaID, "unknownunknownunknownunknown00"); !errors.Is(err, ErrChargeNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	c, err := f.recv.CreateCharge(ctx, padariaID, "", chargeIn(rec, nil))
	if err != nil {
		t.Fatal(err)
	}
	// without the service that sends the camt.055
	f.recv.cancels = nil
	if _, err := f.recv.CancelCharge(ctx, padariaID, c.TxID); err == nil {
		t.Fatal("cancelled with nothing to send it")
	}

	x := Cancellation{EndToEndID: c.Attempts[0].EndToEndID, Reason: "SLCR"}
	for _, s := range []CancellationStatus{CancellationRejected, "PENDING"} {
		x.Status = s
		if err := f.recv.CancellationAnswered(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	x.Status, x.EndToEndID = CancellationAccepted, "E00000000202612101500unknownunknown"
	if err := f.recv.CancellationAnswered(ctx, x); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.recv.Charge(ctx, padariaID, c.TxID); got.Status != ChargeCreated {
		t.Fatalf("charge = %+v", got)
	}
}

func TestReceiverPayerCancelledRejections(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	rec := f.approved(t)
	c, err := f.recv.CreateCharge(ctx, padariaID, "", chargeIn(rec, nil))
	if err != nil {
		t.Fatal(err)
	}
	e2e := c.Attempts[0].EndToEndID
	tests := []struct {
		name string
		r    pix.CancellationRequest
		want string
	}{
		{"unknown charge", pix.CancellationRequest{EndToEndID: "E00000000202612101500unknownunknown", From: payerISPB}, "FF08"},
		{"another txid", pix.CancellationRequest{EndToEndID: e2e, TxID: "otherotherotherotherotherother", From: payerISPB}, "CH16"},
	}
	for _, tt := range tests {
		if code, err := f.recv.PayerCancelled(ctx, tt.r); err != nil || code != tt.want {
			t.Errorf("%s: %q, %v, want %q", tt.name, code, err, tt.want)
		}
	}
	f.paid.paid[e2e] = payment.Payment{AccountID: padariaID, EndToEndID: e2e, TxID: c.TxID, AmountCents: 4990, Status: payment.Settled}
	if code, err := f.recv.PayerCancelled(ctx, pix.CancellationRequest{EndToEndID: e2e, TxID: c.TxID, From: payerISPB}); err != nil || code != "PRJL" {
		t.Errorf("paid: %q, %v", code, err)
	}
	// a PSP's own reason is the PSP's cancellation
	delete(f.paid.paid, e2e)
	if code, err := f.recv.PayerCancelled(ctx, pix.CancellationRequest{EndToEndID: e2e, TxID: c.TxID, From: payerISPB, Reason: "FRUD"}); err != nil || code != "" {
		t.Errorf("psp: %q, %v", code, err)
	}
	if got, _ := f.recv.Charge(ctx, padariaID, c.TxID); got.Closing.By != ByPayerPSP {
		t.Errorf("closing = %+v", got.Closing)
	}
}

func TestReceiverInstructionStatus(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	rec := f.approved(t)
	c, err := f.recv.CreateCharge(ctx, padariaID, "", chargeIn(rec, nil))
	if err != nil {
		t.Fatal(err)
	}
	e2e := c.Attempts[0].EndToEndID
	if err := f.recv.OnInstructionStatus(ctx, pix.InstructionStatus{EndToEndID: "E00000000202612101500unknownunknown"}); err != nil {
		t.Fatalf("unknown: %v", err)
	}
	if err := f.recv.OnInstructionStatus(ctx, pix.InstructionStatus{TxID: c.TxID, EndToEndID: e2e, Reason: "AM02"}); err != nil {
		t.Fatal(err)
	}
	got, _ := f.recv.Charge(ctx, padariaID, c.TxID)
	if got.Status != ChargeRejected || got.Attempts[0].Reason != "AM02" || got.Closing.Code != "AM02" {
		t.Fatalf("rejected: %+v", got)
	}
	// an answer for a try no longer requested changes nothing
	if err := f.recv.OnInstructionStatus(ctx, pix.InstructionStatus{TxID: c.TxID, EndToEndID: e2e}); err != nil {
		t.Fatal(err)
	}
	if again, _ := f.recv.Charge(ctx, padariaID, c.TxID); again.Status != ChargeRejected {
		t.Fatalf("again: %+v", again)
	}
}

func TestReceiverAutomaticPaymentReason(t *testing.T) {
	f := newReceiverFixture(t)
	ctx := context.Background()
	rec := f.approved(t)
	c, err := f.recv.CreateCharge(ctx, padariaID, "", chargeIn(rec, nil))
	if err != nil {
		t.Fatal(err)
	}
	e2e := c.Attempts[0].EndToEndID
	order := pix.PaymentOrder{EndToEndID: e2e, TxID: c.TxID, AmountCents: 4990, Payer: pix.Party{ISPB: payerISPB, TaxID: carlosCPF}}
	if got, err := f.recv.AutomaticPaymentReason(ctx, anaID, order); err != nil || got != "UPAY" {
		t.Errorf("another account: %q, %v", got, err)
	}
	o := order
	o.TxID = "otherotherotherotherotherother"
	if got, _ := f.recv.AutomaticPaymentReason(ctx, padariaID, o); got != "INDT" {
		t.Errorf("another txid: %q", got)
	}
	o = order
	o.Payer.ISPB = bankISPB
	if got, _ := f.recv.AutomaticPaymentReason(ctx, padariaID, o); got != "INDT" {
		t.Errorf("another payer PSP: %q", got)
	}
	if _, err := f.recv.CancelRecurrence(ctx, padariaID, rec.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.recv.AutomaticPaymentReason(ctx, padariaID, order); got != "UPAY" {
		t.Errorf("cancelled recurrence: %q", got)
	}
}

func TestCycleOf(t *testing.T) {
	d := func(s string) time.Time { v, _ := time.Parse(time.DateOnly, s); return v }
	tests := []struct {
		freq, first string
		a, b        string
		same        bool
	}{
		{"SEMANAL", "2026-12-10", "2026-12-10", "2026-12-16", true},
		{"SEMANAL", "2026-12-10", "2026-12-10", "2026-12-17", false},
		{"MENSAL", "2026-12-10", "2026-12-01", "2026-12-31", true},
		{"MENSAL", "2026-12-10", "2026-12-31", "2027-01-01", false},
		{"TRIMESTRAL", "2026-12-10", "2026-10-01", "2026-12-31", true},
		{"TRIMESTRAL", "2026-12-10", "2026-12-31", "2027-01-01", false},
		{"SEMESTRAL", "2026-12-10", "2026-07-01", "2026-12-31", true},
		{"SEMESTRAL", "2026-12-10", "2026-12-31", "2027-01-01", false},
		{"ANUAL", "2026-12-10", "2026-01-01", "2026-12-31", true},
		{"ANUAL", "2026-12-10", "2026-12-31", "2027-01-01", false},
	}
	for _, tt := range tests {
		r := Recurrence{Frequency: tt.freq, FirstDate: tt.first}
		if got := cycleOf(r, d(tt.a)) == cycleOf(r, d(tt.b)); got != tt.same {
			t.Errorf("%s %s %s: same cycle = %v, want %v", tt.freq, tt.a, tt.b, got, tt.same)
		}
	}
}
