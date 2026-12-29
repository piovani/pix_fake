package automatic

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/schedule"
)

func TestOnRequestSkipsAnotherPayersPSP(t *testing.T) {
	f := newFixture(t)
	r := request(0)
	r.PayerISPB = bankISPB
	if err := f.svc.OnRequest(context.Background(), r); err != nil || f.bank.count() != 0 {
		t.Fatalf("err = %v, sent %d", err, f.bank.count())
	}
}

func TestOnRequestRefusalsByAccount(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	accounts := customer.Ledger(f.pool)
	tests := []struct {
		name   string
		change func(*pix.Mandate)
		status ledger.AccountStatus
		want   string
	}{
		{"closed account", func(*pix.Mandate) {}, ledger.Closed, "AC04"},
		{"blocked account", func(*pix.Mandate) {}, ledger.Blocked, "AC06"},
		{"floor and amount", func(m *pix.Mandate) { m.FloorCents = 100 }, ledger.Active, "CH16"},
		{"no creditor", func(m *pix.Mandate) { m.CreditorTaxID = "" }, ledger.Active, "CH16"},
		{"no id", func(m *pix.Mandate) { m.ID = "" }, ledger.Active, "CH16"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := accounts.SetStatus(ctx, anaID, tt.status); err != nil {
				t.Fatal(err)
			}
			r := request(1000)
			tt.change(&r)
			if err := f.svc.OnRequest(ctx, r); err != nil {
				t.Fatal(err)
			}
			if got := f.report(t); got.Accepted || got.Reason != tt.want {
				t.Errorf("answer = %+v", got)
			}
		})
	}
}

func TestListAndInstructions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.List(ctx, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no account: %v", err)
	}
	r := request(0)
	f.active(t, r, 0)
	in := f.scheduled(t, r, "E99000003202612121500listlistli1", "2026-12-12")
	list, err := f.svc.List(ctx, anaID)
	if err != nil || len(list) != 1 || list[0].ID != r.ID {
		t.Fatalf("list = %+v, %v", list, err)
	}
	got, err := f.svc.Instructions(ctx, anaID, r.ID)
	if err != nil || len(got) != 1 || got[0].EndToEndID != in.EndToEndID {
		t.Fatalf("instructions = %+v, %v", got, err)
	}
	if _, err := f.svc.Instructions(ctx, "a0000000-0000-4000-8000-000000000099", r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("another account: %v", err)
	}
}

func TestAcceptRules(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(0)
	if err := f.svc.OnRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Accept(ctx, anaID, r.ID, -1); !errors.Is(err, ErrInvalid) {
		t.Errorf("negative maximum: %v", err)
	}
	if _, err := f.svc.Accept(ctx, anaID, "RRunknown", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
	// an account blocked since the request cannot be charged
	accounts := customer.Ledger(f.pool)
	if err := accounts.SetStatus(ctx, anaID, ledger.Blocked); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Accept(ctx, anaID, r.ID, 0); !errors.Is(err, ErrInvalid) {
		t.Errorf("blocked account: %v", err)
	}
	if err := accounts.SetStatus(ctx, anaID, ledger.Active); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Accept(ctx, anaID, r.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Accept(ctx, anaID, r.ID, 500); !errors.Is(err, ErrStatus) {
		t.Errorf("accepted with another maximum: %v", err)
	}
}

func TestRejectRules(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Reject(ctx, anaID, "RRunknown", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	r := request(0)
	if err := f.svc.OnRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the same refusal again is sent again
		if m, err := f.svc.Reject(ctx, anaID, r.ID, false); err != nil || m.Reason != "AP14" || f.report(t).Reason != "AP14" {
			t.Fatalf("reject = %+v, %v", m, err)
		}
	}
	if _, err := f.svc.Reject(ctx, anaID, r.ID, true); !errors.Is(err, ErrStatus) {
		t.Errorf("another reason: %v", err)
	}
	late := request(0)
	if err := f.svc.OnRequest(ctx, late); err != nil {
		t.Fatal(err)
	}
	f.set(start.Add(25 * time.Hour))
	if _, err := f.svc.Reject(ctx, anaID, late.ID, false); !errors.Is(err, ErrExpired) {
		t.Errorf("expired: %v", err)
	}
}

func TestCancelRules(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Cancel(ctx, anaID, "RRunknown"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	r := request(0)
	if err := f.svc.OnRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Cancel(ctx, anaID, r.ID); !errors.Is(err, ErrStatus) {
		t.Fatalf("pending: %v", err)
	}
	active := request(0)
	f.active(t, active, 0)
	for range 2 { // cancelling again sends the pain.011 again
		if m, err := f.svc.Cancel(ctx, anaID, active.ID); err != nil || m.Status != Cancelled {
			t.Fatalf("cancel = %+v, %v", m, err)
		}
	}
}

func TestOnCancellationRefusals(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	pending := request(0)
	if err := f.svc.OnRequest(ctx, pending); err != nil {
		t.Fatal(err)
	}
	expired := request(0)
	if err := f.svc.OnRequest(ctx, expired); err != nil {
		t.Fatal(err)
	}
	rejected := request(0)
	if err := f.svc.OnRequest(ctx, rejected); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Reject(ctx, anaID, rejected.ID, false); err != nil {
		t.Fatal(err)
	}
	cancel := func(m pix.Mandate, reason string) pix.MandateCancellation {
		m.RequestID = "IC" + bankISPB + "20261210cancelcance"
		return pix.MandateCancellation{Originator: cnpj, Reason: reason, Mandate: m}
	}
	otherPSP := cancel(pending, "SLCR")
	otherPSP.Mandate.PayerISPB = bankISPB
	otherCreditor := cancel(pending, "SLCR")
	otherCreditor.Mandate.CreditorISPB = "99000009"
	unknown := request(0)
	tests := []struct {
		name string
		c    pix.MandateCancellation
		want string
	}{
		{"request not known, ERSL", cancel(unknown, "ERSL"), "AP09"},
		{"request not known, NRES", cancel(unknown, "NRES"), "AP09"},
		{"request not known, PCFD", cancel(unknown, "PCFD"), "AP09"},
		{"authorization not known", cancel(unknown, "SLCR"), "MD01"},
		{"another creditor", otherCreditor, "AP12"},
		{"rejected", cancel(rejected, "SLCR"), "MD01"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := f.svc.OnCancellation(ctx, tt.c); err != nil {
				t.Fatal(err)
			}
			if got := f.report(t); got.Accepted || got.Reason != tt.want {
				t.Errorf("answer = %+v", got)
			}
		})
	}
	n := f.bank.count()
	if err := f.svc.OnCancellation(ctx, otherPSP); err != nil || f.bank.count() != n {
		t.Errorf("another payer's PSP: %v, sent %d", err, f.bank.count()-n)
	}
	f.set(start.Add(25 * time.Hour))
	if err := f.svc.OnCancellation(ctx, cancel(expired, "SLCR")); err != nil || f.report(t).Reason != "MD20" {
		t.Errorf("expired: %v", err)
	}
	f.set(start)
	if err := f.svc.OnCancellation(ctx, cancel(pending, "SLCR")); err != nil || !f.report(t).Accepted {
		t.Errorf("pending one is cancelled: %v", err)
	}
	f.bank.fail = errors.New("spi down")
	if err := f.svc.OnCancellation(ctx, cancel(unknown, "SLCR")); err == nil {
		t.Error("send failure not reported")
	}
}

func TestOnReportOfTheReceiver(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(0)
	m := f.active(t, r, 0)

	other := pix.MandateReport{Mandate: r}
	other.Mandate.PayerISPB = bankISPB
	n := f.bank.count()
	if err := f.svc.OnReport(ctx, other); err != nil || f.bank.count() != n {
		t.Fatalf("another payer's PSP: %v", err)
	}
	unknown := request(0)
	if err := f.svc.OnReport(ctx, pix.MandateReport{Mandate: unknown}); err != nil {
		t.Fatalf("unknown: %v", err)
	}
	for name, rep := range map[string]pix.MandateReport{
		"cancelled": {Accepted: true, Status: pix.MandateCancelled, Mandate: r},
		"refusal":   {Reason: "AP07", Mandate: r},
	} {
		if err := f.svc.OnReport(ctx, rep); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// the receiver refusing the confirmation undoes the authorization
	refusal := pix.MandateReport{Reason: "AP07", Mandate: r}
	refusal.Mandate.Ref = m.ConfirmationID
	if err := f.svc.OnReport(ctx, refusal); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.svc.Get(ctx, anaID, r.ID); got.Status != Rejected {
		t.Errorf("status = %s", got.Status)
	}
}

func TestOnInstructionRefusalsByAccount(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.svc.WithAllowToday(false)
	r := request(0)
	f.active(t, r, 0)
	accounts := customer.Ledger(f.pool)
	tests := []struct {
		name   string
		in     pix.Instruction
		status ledger.AccountStatus
		want   string
	}{
		{"closed", charge(r, "E99000003202612121500acctacctac1", "2026-12-12", 100, "AGND"), ledger.Closed, "AC05"},
		{"blocked", charge(r, "E99000003202612121500acctacctac2", "2026-12-12", 100, "AGND"), ledger.Blocked, "AC06"},
		{"unknown purpose", charge(r, "E99000003202612121500acctacctac3", "2026-12-12", 100, "XXXX"), ledger.Active, "GRER"},
		{"after the final date", charge(r, "E99000003202612121500acctacctac4", "2027-01-01", 100, "AGND"), ledger.Active, "FCD1"},
		{"bad date", charge(r, "E99000003202612121500acctacctac5", "tomorrow", 100, "AGND"), ledger.Active, "DTED"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := accounts.SetStatus(ctx, anaID, tt.status); err != nil {
				t.Fatal(err)
			}
			if err := f.svc.OnInstruction(ctx, tt.in); err != nil {
				t.Fatal(err)
			}
			if got := f.status(t); got.Reason != tt.want {
				t.Errorf("reason = %q, want %q", got.Reason, tt.want)
			}
		})
	}
	p := charge(r, "E99000003202612121500acctacctac6", "2026-12-12", 100, "AGND")
	p.PayerISPB = bankISPB
	n := f.bank.count()
	if err := f.svc.OnInstruction(ctx, p); err != nil || f.bank.count() != n {
		t.Errorf("another payer's PSP: %v", err)
	}
}

func TestOnInstructionRetryRules(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.svc.WithAllowToday(true)
	r := request(0)
	f.active(t, r, 0)
	first := f.scheduled(t, r, "E99000003202612101500retryrule1", "2026-12-10")
	set := func(e2e string, status InstructionStatus) {
		t.Helper()
		if _, err := f.store.UpdateInstruction(ctx, e2e, func(i *Instruction) bool { i.Status = status; return true }); err != nil {
			t.Fatal(err)
		}
	}
	try := func(e2e, date, purpose, want string) {
		t.Helper()
		in := charge(r, e2e, date, 4990, purpose)
		if err := f.svc.OnInstruction(ctx, in); err != nil || f.status(t).Reason != want {
			t.Fatalf("%s %s: %v, reason %q, want %q", date, purpose, err, f.status(t).Reason, want)
		}
	}
	set(first.EndToEndID, Paid)
	try("E99000003202612111500retryrule2", "2026-12-11", "NTAG", "NIPA")
	set(first.EndToEndID, Failed)
	f.set(time.Date(2026, 12, 11, 13, 0, 0, 0, time.UTC))
	try("E99000003202612111500retryrule3", "2026-12-11", "NTAG", "")
	set("E99000003202612111500retryrule3", Failed)
	try("E99000003202612121500retryrule4", "2026-12-12", "NTAG", "")
	set("E99000003202612121500retryrule4", Failed)
	try("E99000003202612131500retryrule5", "2026-12-13", "NTAG", "")
	set("E99000003202612131500retryrule5", Failed)
	try("E99000003202612141500retryrule6", "2026-12-14", "NTAG", "QUNT")
	// a resend of the same charge goes through whatever the tries
	try("E99000003202612141500retryrule7", "2026-12-14", "RIFL", "")
	set("E99000003202612141500retryrule7", Failed)
	// a retry dated before today
	f.set(time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC))
	try("E99000003202612141500retryrule8", "2026-12-14", "NTAG", "DTNT")
}

func TestExecuteFailures(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.svc.WithAllowToday(true)
	r := request(0)
	f.active(t, r, 0)
	in := f.scheduled(t, r, "E99000003202612101500execfail01", "2026-12-10")
	if _, err := f.svc.Execute(ctx, runOf(Instruction{EndToEndID: "E99000003202612101500unknownunkn", OccurrenceID: "o"})); err == nil || isRetry(err) {
		t.Fatalf("unknown charge: %v", err)
	}
	stored, _, _ := f.store.Instruction(ctx, in.EndToEndID)
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"inactive account": {ledger.ErrAccountNotActive, ReasonAccountNotActive},
		"invalid payment":  {payment.ErrInvalid, ReasonInvalid},
		"no resolution":    {payment.ErrResolutionNotFound, ReasonPastDue},
	} {
		t.Run(name, func(t *testing.T) {
			f.payments.payErr = c.err
			rn, _ := run(stored, "", 1)
			if _, err := f.svc.Execute(ctx, rn); err == nil || isRetry(err) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %s", err, c.want)
			}
			if _, err := f.store.UpdateInstruction(ctx, in.EndToEndID, func(i *Instruction) bool { i.Status = Scheduled; return true }); err != nil {
				t.Fatal(err)
			}
		})
	}
	// an error of another kind is returned as it is
	boom := errors.New("boom")
	f.payments.payErr = boom
	rn, _ := run(stored, "", 1)
	if _, err := f.svc.Execute(ctx, rn); !errors.Is(err, boom) {
		t.Errorf("other: %v", err)
	}
	// a charge a payer's cancellation dropped is failed with its reason
	if _, err := f.store.UpdateInstruction(ctx, in.EndToEndID, func(i *Instruction) bool {
		i.Status, i.Reason = Dropped, ReasonMandateCancelled
		return true
	}); err != nil {
		t.Fatal(err)
	}
	dropped, _, _ := f.store.Instruction(ctx, in.EndToEndID)
	rn, _ = run(dropped, "", 1)
	if _, err := f.svc.Execute(ctx, rn); err == nil || isRetry(err) {
		t.Errorf("dropped: %v", err)
	}
	// a payment that settled is tracked to its end; a rejected one fails the charge
	f.payments.payErr = nil
	if n, err := f.svc.Track(ctx); err != nil || n != 0 {
		t.Errorf("track: %d, %v", n, err)
	}
}

func runOf(in Instruction) schedule.Run {
	r, _ := run(in, "", 1)
	return r
}

func TestTrackRejectedPayment(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.svc.WithAllowToday(true)
	r := request(0)
	f.active(t, r, 0)
	in := f.scheduled(t, r, "E99000003202612101500trackrej01", "2026-12-10")
	stored, _, _ := f.store.Instruction(ctx, in.EndToEndID)
	rn, _ := run(stored, "", 1)
	id, err := f.svc.Execute(ctx, rn)
	if err != nil {
		t.Fatal(err)
	}
	f.payments.status = payment.Rejected
	if n, err := f.svc.Track(ctx); err != nil || n != 1 {
		t.Fatalf("track: %d, %v", n, err)
	}
	if got, _, _ := f.store.Instruction(ctx, in.EndToEndID); got.Status != Failed || got.PaymentID != id {
		t.Fatalf("instruction = %+v", got)
	}
}
