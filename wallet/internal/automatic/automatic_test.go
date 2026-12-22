package automatic

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/db/dbtest"
	"pixfake/wallet/internal/schedule"
)

const (
	walletISPB = "99000001"
	bankISPB   = "99000003"
	anaID      = "a0000000-0000-4000-8000-000000000001"
	anaTaxID   = "52998224725"
	anaNumber  = "00123456"
	cnpj       = "45678912000155"
)

// 2026-12-10 10:00 in Brasília
var start = time.Date(2026, 12, 10, 13, 0, 0, 0, time.UTC)

type bank struct {
	mu   sync.Mutex
	sent [][]byte
	fail error
}

func (b *bank) Send(_ context.Context, bodies ...[]byte) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fail != nil {
		return nil, b.fail
	}
	b.sent = append(b.sent, bodies...)
	return []string{"R1"}, nil
}

// last returns the last message sent, of kind.
func (b *bank) last(t *testing.T, kind string) []byte {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.sent) == 0 {
		t.Fatalf("nothing sent, want %s", kind)
	}
	body := b.sent[len(b.sent)-1]
	if k, _ := pix.MessageKind(body); k != kind {
		t.Fatalf("last sent %s, want %s", k, kind)
	}
	return body
}

func (b *bank) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.sent)
}

type payments struct {
	mu       sync.Mutex
	resolved map[string]payment.Resolution
	paid     map[string]payment.Payment
	payErr   error
	status   payment.Status
}

func (p *payments) ResolveAutomatic(_ context.Context, o payment.AutomaticOrder) (payment.Resolution, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r, ok := p.resolved[o.EndToEndID]; ok {
		return r, nil
	}
	r := payment.Resolution{ID: "res-" + o.EndToEndID, AccountID: o.AccountID, EndToEndID: o.EndToEndID, TxID: o.TxID,
		AmountCents: o.AmountCents, Payee: o.Payee, ExpiresAt: o.ExpiresAt}
	p.resolved[o.EndToEndID] = r
	return r, nil
}

func (p *payments) Pay(_ context.Context, in payment.PayInput) (payment.Payment, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.payErr != nil {
		return payment.Payment{}, p.payErr
	}
	if pay, ok := p.paid[in.ResolutionID]; ok {
		return pay, nil
	}
	pay := payment.Payment{ID: "b0000000-0000-4000-8000-00000000000" + string(rune('1'+len(p.paid))), Status: payment.Pending,
		AmountCents: in.AmountCents, Message: in.Message}
	p.paid[in.ResolutionID] = pay
	return pay, nil
}

func (p *payments) Get(_ context.Context, id string) (payment.Payment, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, pay := range p.paid {
		if pay.ID == id {
			pay.Status = p.status
			return pay, nil
		}
	}
	return payment.Payment{}, payment.ErrPaymentNotFound
}

func (p *payments) PaymentOfResolution(_ context.Context, resolutionID string) (payment.Payment, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pay, ok := p.paid[resolutionID]
	if ok {
		pay.Status, pay.SubmittedAt = p.status, start
		if p.status == payment.Settled {
			pay.FinishedAt = start.Add(time.Minute)
		}
		if p.status == payment.Rejected {
			pay.RejectCode = "AC06"
		}
	}
	return pay, ok, nil
}

type fixture struct {
	pool      *pgxpool.Pool
	svc       *Service
	store     *Postgres
	bank      *bank
	payments  *payments
	schedules *schedule.Service
	mu        sync.Mutex
	clock     time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := dbtest.NewPool(t)
	accounts := customer.Ledger(pool)
	if _, err := accounts.Open(context.Background(), ledger.Account{ID: anaID, Branch: "0001", Number: anaNumber,
		HolderName: "Ana Souza", TaxID: anaTaxID}); err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		pool: pool, store: NewPostgres(pool), bank: &bank{}, clock: start,
		payments:  &payments{resolved: map[string]payment.Resolution{}, paid: map[string]payment.Payment{}, status: payment.Pending},
		schedules: schedule.New(accounts, schedule.NewPostgres(pool)),
	}
	f.svc = New(accounts, f.schedules, f.payments, f.bank, f.store, walletISPB).WithCity("3304557").WithRetries(2, time.Hour)
	f.svc.SetClock(f.now)
	return f
}

func (f *fixture) now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.clock
}

func (f *fixture) set(t time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clock = t
}

var seq = 0

func request(fixed int64) pix.Mandate {
	seq++
	suffix := string(rune('a'+seq%26)) + "bcdefghijk"
	return pix.Mandate{
		ID: "RR" + bankISPB + "20261210" + suffix, RequestID: "SC" + bankISPB + "20261210" + suffix, Frequency: "MNTH",
		FirstDate: "2026-12-10", AmountCents: fixed, CreditorName: "Mercadinho do Zé ME", CreditorTaxID: cnpj,
		CreditorISPB: bankISPB, PayerTaxID: anaTaxID, PayerISPB: walletISPB, PayerBranch: "0001", PayerAccount: anaNumber,
		Contract: "CT-1", Description: "Plano", Events: []pix.MandateEvent{{Type: "CRTN", At: start}, {Type: "CRAT", At: start},
			{Type: "EXPR", At: start.Add(24 * time.Hour)}},
	}
}

func (f *fixture) report(t *testing.T) pix.MandateReport {
	t.Helper()
	list, err := pix.ParsePain012(f.bank.last(t, pix.KindPain012))
	if err != nil || len(list) != 1 {
		t.Fatalf("pain.012: %v", err)
	}
	return list[0]
}

func (f *fixture) status(t *testing.T) pix.InstructionStatus {
	t.Helper()
	list, err := pix.ParsePain014(f.bank.last(t, pix.KindPain014))
	if err != nil || len(list) != 1 {
		t.Fatalf("pain.014: %v", err)
	}
	return list[0]
}

// active runs Jornada 1 up to the customer's acceptance and the receiver's confirmation.
func (f *fixture) active(t *testing.T, r pix.Mandate, maxCents int64) Mandate {
	t.Helper()
	ctx := context.Background()
	if err := f.svc.OnRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	m, err := f.svc.Accept(ctx, anaID, r.ID, maxCents)
	if err != nil {
		t.Fatal(err)
	}
	confirmation := f.report(t)
	back := confirmation.Mandate
	back.RequestID, back.Ref = "IS"+bankISPB+"20261210backbackbac", confirmation.Mandate.RequestID
	if err := f.svc.OnReport(ctx, pix.MandateReport{Accepted: true, Status: pix.MandateConfirmed, Mandate: back}); err != nil {
		t.Fatal(err)
	}
	if m, _ = f.svc.Get(ctx, anaID, r.ID); m.ConfirmedAt.IsZero() {
		t.Fatalf("receiver's confirmation not recorded: %+v", m)
	}
	return m
}

func charge(r pix.Mandate, e2e, date string, cents int64, purpose string) pix.Instruction {
	return pix.Instruction{
		TxID: "txid" + r.ID[len(r.ID)-11:] + "abcdefghijklm", EndToEndID: e2e, MandateID: r.ID, Date: date, AmountCents: cents,
		Purpose: purpose, PayerTaxID: anaTaxID, PayerISPB: walletISPB, Message: "Dezembro",
		Receiver: pix.Party{ISPB: bankISPB, TaxID: cnpj, Branch: "0001", Account: "00678901", AccountType: pix.AccountChecking},
	}
}

func TestRequestAndAcceptance(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(0)
	r.FloorCents = 5000
	if err := f.svc.OnRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	ack := f.report(t)
	if !ack.Accepted || ack.Status != pix.MandatePending || ack.Mandate.Ref != r.RequestID || ack.Mandate.ID != r.ID {
		t.Fatalf("ack = %+v", ack)
	}
	m, err := f.svc.Get(ctx, anaID, r.ID)
	if err != nil || m.Status != Pending || m.FloorCents != 5000 || !m.Retries || !m.ExpiresAt.Equal(start.Add(24*time.Hour)) {
		t.Fatalf("stored = %+v, %v", m, err)
	}

	// the same request again is acknowledged again; another request for the same recurrence is a duplicate
	n := f.bank.count()
	if err := f.svc.OnRequest(ctx, r); err != nil || f.bank.count() != n+1 || f.report(t).Status != pix.MandatePending {
		t.Fatalf("repeated: %v", err)
	}
	other := r
	other.RequestID = "SC" + bankISPB + "20261210zzzzzzzzzzz"
	if err := f.svc.OnRequest(ctx, other); err != nil || f.report(t).Reason != "AM05" {
		t.Fatalf("duplicate: %v", err)
	}

	if _, err := f.svc.Accept(ctx, anaID, r.ID, 4999); !errors.Is(err, ErrInvalid) {
		t.Fatalf("max under the floor: %v", err)
	}
	if _, err := f.svc.Accept(ctx, "a0000000-0000-4000-8000-000000000099", r.ID, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another account: %v", err)
	}
	m, err = f.svc.Accept(ctx, anaID, r.ID, 8000)
	if err != nil || m.Status != Active || m.MaxCents != 8000 || m.ScheduleID == "" {
		t.Fatalf("accept = %+v, %v", m, err)
	}
	c := f.report(t)
	if !c.Accepted || c.Status != pix.MandateConfirmed || c.Mandate.PayerCity != "3304557" || c.Mandate.At("AUT1").IsZero() ||
		c.Mandate.RequestID != m.ConfirmationID || c.Mandate.Ref != "" {
		t.Fatalf("confirmation = %+v", c)
	}
	if _, err := f.svc.Accept(ctx, anaID, r.ID, 8000); err != nil {
		t.Fatalf("accept again: %v", err)
	}
	if _, err := f.svc.Reject(ctx, anaID, r.ID, false); !errors.Is(err, ErrStatus) {
		t.Fatalf("reject an active one: %v", err)
	}
	sch, err := f.schedules.Get(ctx, m.ScheduleID)
	if err != nil || sch.Kind != Kind || sch.Reference != r.ID {
		t.Fatalf("series = %+v, %v", sch, err)
	}
}

func TestRequestRefusals(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for name, c := range map[string]struct {
		change func(*pix.Mandate)
		want   string
	}{
		"unknown account": {func(m *pix.Mandate) { m.PayerAccount = "999" }, "AC01"},
		"other payer":     {func(m *pix.Mandate) { m.PayerTaxID = "11144477735" }, "AP02"},
		"bad frequency":   {func(m *pix.Mandate) { m.Frequency = "DAY" }, "CH16"},
	} {
		r := request(1000)
		c.change(&r)
		if err := f.svc.OnRequest(ctx, r); err != nil {
			t.Fatal(err)
		}
		if got := f.report(t); got.Accepted || got.Reason != c.want || got.Mandate.Ref != r.RequestID {
			t.Errorf("%s: %+v", name, got)
		}
		if _, found, _ := f.store.Mandate(ctx, r.ID); found {
			t.Errorf("%s: stored", name)
		}
	}

	r := request(1000)
	if err := f.svc.OnRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Accept(ctx, anaID, r.ID, 2000); !errors.Is(err, ErrInvalid) {
		t.Fatalf("max with a fixed amount: %v", err)
	}
	m, err := f.svc.Reject(ctx, anaID, r.ID, true)
	if err != nil || m.Status != Rejected || m.Reason != "AP13" {
		t.Fatalf("reject = %+v, %v", m, err)
	}
	if got := f.report(t); got.Accepted || got.Reason != "AP13" {
		t.Fatalf("refusal = %+v", got)
	}

	late := request(1000)
	if err := f.svc.OnRequest(ctx, late); err != nil {
		t.Fatal(err)
	}
	f.set(start.Add(25 * time.Hour))
	if _, err := f.svc.Accept(ctx, anaID, late.ID, 0); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: %v", err)
	}
	if m, _ := f.svc.Get(ctx, anaID, late.ID); m.Status != Expired {
		t.Fatalf("status = %s", m.Status)
	}
}

func TestInstructions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(0)
	f.active(t, r, 10000)
	f.svc.WithAllowToday(false)

	for name, c := range map[string]struct {
		in   pix.Instruction
		want string
	}{
		"unknown mandate": {func() pix.Instruction {
			i := charge(r, "E99000003202612121500aaaaaaaaaa1", "2026-12-12", 100, "AGND")
			i.MandateID = "RRx"
			return i
		}(), "MIDI"},
		"over the maximum": {charge(r, "E99000003202612121500aaaaaaaaaa2", "2026-12-12", 10001, "AGND"), "AM02"},
		"too early":        {charge(r, "E99000003202612211500aaaaaaaaaa3", "2026-12-21", 100, "AGND"), "FCD1"},
		"too late":         {charge(r, "E99000003202612111500aaaaaaaaaa4", "2026-12-11", 100, "AGND"), "FCD2"},
		"before the first": {charge(r, "E99000003202612091500aaaaaaaaaa5", "2026-12-09", 100, "AGND"), "DTED"},
		"other payer": {func() pix.Instruction {
			i := charge(r, "E99000003202612121500aaaaaaaaaa6", "2026-12-12", 100, "AGND")
			i.PayerTaxID = "11144477735"
			return i
		}(), "DENC"},
		"other receiver": {func() pix.Instruction {
			i := charge(r, "E99000003202612121500aaaaaaaaaa7", "2026-12-12", 100, "AGND")
			i.Receiver.TaxID = "11222333000181"
			return i
		}(), "CRNC"},
		"retry of nothing": {charge(r, "E99000003202612121500aaaaaaaaaa8", "2026-12-12", 100, "NTAG"), "NITX"},
	} {
		if err := f.svc.OnInstruction(ctx, c.in); err != nil {
			t.Fatal(err)
		}
		if got := f.status(t); got.Reason != c.want || got.EndToEndID != c.in.EndToEndID {
			t.Errorf("%s: %+v", name, got)
		}
	}

	ok := charge(r, "E99000003202612121500okokokokok1", "2026-12-12", 4990, "AGND")
	for range 2 { // the same pain.014 for the same pain.013
		if err := f.svc.OnInstruction(ctx, ok); err != nil {
			t.Fatal(err)
		}
		if got := f.status(t); got.Reason != "" || got.TxID != ok.TxID || got.ReceiverISPB != bankISPB {
			t.Fatalf("accepted = %+v", got)
		}
	}
	in, found, _ := f.store.Instruction(ctx, ok.EndToEndID)
	if !found || in.Status != Scheduled || in.OccurrenceID == "" {
		t.Fatalf("stored = %+v", in)
	}
	m, _ := f.svc.Get(ctx, anaID, r.ID)
	sch, _ := f.schedules.Get(ctx, m.ScheduleID)
	if len(sch.Occurrences) != 1 || sch.Occurrences[0].ExternalID != ok.EndToEndID || sch.Occurrences[0].Date.Format(time.DateOnly) != "2026-12-12" {
		t.Fatalf("occurrences = %+v", sch.Occurrences)
	}

	retry := charge(r, "E99000003202612141500retryretry1", "2026-12-14", 4990, "NTAG")
	if err := f.svc.OnInstruction(ctx, retry); err != nil || f.status(t).Reason != "NIEC" {
		t.Fatalf("retry while the first is scheduled: %v", err)
	}
	if _, err := f.store.UpdateInstruction(ctx, ok.EndToEndID, func(i *Instruction) bool { i.Status = Failed; return true }); err != nil {
		t.Fatal(err)
	}
	f.set(time.Date(2026, 12, 13, 13, 0, 0, 0, time.UTC))
	retry.EndToEndID = "E99000003202612141500retryretry2"
	if err := f.svc.OnInstruction(ctx, retry); err != nil || f.status(t).Reason != "" {
		t.Fatalf("retry after the due date: %v", err)
	}
	far := charge(r, "E99000003202612201500retryretry3", "2026-12-20", 4990, "NTAG")
	if _, err := f.store.UpdateInstruction(ctx, retry.EndToEndID, func(i *Instruction) bool { i.Status = Failed; return true }); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.OnInstruction(ctx, far); err != nil || f.status(t).Reason != "DTNT" {
		t.Fatalf("retry past D+7: %v", err)
	}

	fixed := request(4990)
	fixed.ID = "RN" + fixed.ID[2:]
	f.set(start)
	f.active(t, fixed, 0)
	if err := f.svc.OnInstruction(ctx, charge(fixed, "E99000003202612161500fixedfixed1", "2026-12-16", 5000, "AGND")); err != nil || f.status(t).Reason != "AM09" {
		t.Fatalf("fixed amount: %v", err)
	}
	if err := f.svc.OnInstruction(ctx, charge(fixed, "E99000003202612161500fixedfixed2", "2026-12-16", 4990, "NTAG")); err != nil || f.status(t).Reason != "IRNT" {
		t.Fatalf("no retries: %v", err)
	}
}

func run(in Instruction, progress string, attempts int) (schedule.Run, *string) {
	saved := progress
	return schedule.Run{
		Occurrence: schedule.Occurrence{ID: in.OccurrenceID, ExternalID: in.EndToEndID, AmountCents: in.AmountCents, Progress: progress,
			Attempts: attempts},
		Checkpoint: func(_ context.Context, p string) error { saved = p; return nil },
	}, &saved
}

func TestExecute(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.svc.WithAllowToday(true)
	r := request(0)
	f.active(t, r, 0)
	today := charge(r, "E99000003202612101500todaytoday1", "2026-12-10", 4990, "AGND")
	if err := f.svc.OnInstruction(ctx, today); err != nil || f.status(t).Reason != "" {
		t.Fatalf("today: %v", err)
	}
	in, _, _ := f.store.Instruction(ctx, today.EndToEndID)

	f.payments.payErr = ledger.ErrInsufficientFunds
	rn, _ := run(in, "", 1)
	if _, err := f.svc.Execute(ctx, rn); !isRetry(err) {
		t.Fatalf("short balance, first try: %v", err)
	}
	rn, _ = run(in, "", 2)
	if _, err := f.svc.Execute(ctx, rn); isRetry(err) || err == nil {
		t.Fatalf("short balance, last try: %v", err)
	}
	if got, _, _ := f.store.Instruction(ctx, today.EndToEndID); got.Status != Failed || got.Reason != ReasonInsufficientFunds {
		t.Fatalf("after the last try: %+v", got)
	}

	second := charge(r, "E99000003202612101500todaytoday2", "2026-12-10", 4990, "AGND")
	second.TxID = "txidsecondsecondsecondsecond"
	if err := f.svc.OnInstruction(ctx, second); err != nil || f.status(t).Reason != "" {
		t.Fatalf("second: %v", err)
	}
	in, _, _ = f.store.Instruction(ctx, second.EndToEndID)
	f.payments.payErr = nil
	rn, saved := run(in, "", 1)
	id, err := f.svc.Execute(ctx, rn)
	if err != nil || id == "" || *saved != "res-"+second.EndToEndID {
		t.Fatalf("pay: %q, %v, progress %q", id, err, *saved)
	}
	res := f.payments.resolved[second.EndToEndID]
	if res.TxID != second.TxID || res.Payee.AccountNumber != "00678901" || res.Payee.Participant != bankISPB ||
		!res.ExpiresAt.Equal(time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC)) {
		t.Fatalf("resolution = %+v", res)
	}
	rn, _ = run(in, *saved, 2)
	if again, err := f.svc.Execute(ctx, rn); err != nil || again != id {
		t.Fatalf("run again: %q, %v", again, err)
	}

	if n, err := f.svc.Track(ctx); err != nil || n != 0 {
		t.Fatalf("track pending: %d, %v", n, err)
	}
	f.payments.status = payment.Settled
	if n, err := f.svc.Track(ctx); err != nil || n != 1 {
		t.Fatalf("track settled: %d, %v", n, err)
	}
	if got, _, _ := f.store.Instruction(ctx, second.EndToEndID); got.Status != Paid || got.PaymentID != id {
		t.Fatalf("paid = %+v", got)
	}

	// a charge of a day gone by is not paid: the receiver sends a new try
	third := charge(r, "E99000003202612111500todaytoday3", "2026-12-11", 4990, "AGND")
	third.TxID = "txidthirdthirdthirdthirdthi"
	if err := f.svc.OnInstruction(ctx, third); err != nil || f.status(t).Reason != "" {
		t.Fatalf("third: %v", err)
	}
	in, _, _ = f.store.Instruction(ctx, third.EndToEndID)
	f.set(time.Date(2026, 12, 12, 13, 0, 0, 0, time.UTC))
	rn, _ = run(in, "", 1)
	if _, err := f.svc.Execute(ctx, rn); err == nil || isRetry(err) {
		t.Fatalf("past due: %v", err)
	}
	if got, _, _ := f.store.Instruction(ctx, third.EndToEndID); got.Reason != ReasonPastDue {
		t.Fatalf("past due = %+v", got)
	}
}

func isRetry(err error) bool {
	return err != nil && len(err.Error()) > 15 && err.Error()[:15] == "schedule: retry"
}

func TestCancellations(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.svc.WithAllowToday(true)
	r := request(4990)
	m := f.active(t, r, 0)
	in := charge(r, "E99000003202612111500cancelcanc1", "2026-12-11", 4990, "AGND")
	if err := f.svc.OnInstruction(ctx, in); err != nil {
		t.Fatal(err)
	}

	m, err := f.svc.Cancel(ctx, anaID, r.ID)
	if err != nil || m.Status != Cancelled || m.CancelledBy != "PAYER" || m.Reason != "SLDB" {
		t.Fatalf("cancel = %+v, %v", m, err)
	}
	list, err := pix.ParsePain011(f.bank.last(t, pix.KindPain011))
	if err != nil || list[0].Reason != "SLDB" || list[0].Originator != anaTaxID || list[0].Mandate.ID != r.ID ||
		list[0].Mandate.At("CLTN").IsZero() {
		t.Fatalf("pain.011 = %+v, %v", list, err)
	}
	if got, _, _ := f.store.Instruction(ctx, in.EndToEndID); got.Status != Dropped {
		t.Fatalf("charge = %+v", got)
	}
	if sch, _ := f.schedules.Get(ctx, m.ScheduleID); sch.State() != schedule.SeriesCanceled {
		t.Fatalf("series = %+v", sch)
	}
	if err := f.svc.OnInstruction(ctx, charge(r, "E99000003202612121500cancelcanc2", "2026-12-12", 4990, "AGND")); err != nil || f.status(t).Reason != "MSUC" {
		t.Fatalf("charge of a cancelled authorization: %v", err)
	}

	// the receiver cancels another one
	r2 := request(4990)
	f.active(t, r2, 0)
	c := pix.MandateCancellation{Originator: cnpj, Reason: "SLCR", Mandate: r2}
	c.Mandate.RequestID = "IC" + bankISPB + "20261210cancelcance"
	if err := f.svc.OnCancellation(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got := f.report(t); !got.Accepted || got.Status != pix.MandateCancelled || got.Mandate.Ref != c.Mandate.RequestID {
		t.Fatalf("answer = %+v", got)
	}
	if m, _ := f.svc.Get(ctx, anaID, r2.ID); m.Status != Cancelled || m.CancelledBy != "RECEIVER" || m.Reason != "SLCR" {
		t.Fatalf("cancelled by the receiver = %+v", m)
	}
	c.Mandate.ID = "RR" + bankISPB + "20261210nonononono1"
	if err := f.svc.OnCancellation(ctx, c); err != nil || f.report(t).Reason != "MD01" {
		t.Fatalf("unknown: %v", err)
	}
}

func TestHandleMessage(t *testing.T) {
	f := newFixture(t)
	r := request(4990)
	_, body, err := pix.NewPain009(bankISPB, r, start)
	if err != nil {
		t.Fatal(err)
	}
	handled, err := f.svc.HandleMessage(context.Background(), pix.KindPain009, pix.Message{Body: body})
	if !handled || err != nil {
		t.Fatalf("handled %v, %v", handled, err)
	}
	if got := f.report(t); got.Status != pix.MandatePending {
		t.Fatalf("ack = %+v", got)
	}
	if handled, _ := f.svc.HandleMessage(context.Background(), "camt.060", pix.Message{}); handled {
		t.Fatal("handled a message not of the Pix Automático")
	}
	if handled, err := f.svc.HandleMessage(context.Background(), pix.KindPain013, pix.Message{Body: []byte("<x")}); !handled || err != nil {
		t.Fatalf("unreadable: %v %v", handled, err)
	}
}

// A charge waiting for balance keeps its progress: a later try must still see the authorization was cancelled.
func TestExecuteRetryAfterCancellation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.svc.WithAllowToday(true)
	r := request(0)
	m := f.active(t, r, 0)
	p := f.scheduled(t, r, "E99000003202612101500retrycancel", "2026-12-10")
	in, _, _ := f.store.Instruction(ctx, p.EndToEndID)

	f.payments.payErr = ledger.ErrInsufficientFunds
	rn, saved := run(in, "", 1)
	if _, err := f.svc.Execute(ctx, rn); !isRetry(err) || *saved == "" {
		t.Fatalf("short balance: %v, progress %q", err, *saved)
	}
	if _, err := f.svc.Cancel(ctx, anaID, m.ID); err != nil {
		t.Fatal(err)
	}
	f.payments.payErr = nil
	rn, _ = run(in, *saved, 2)
	if id, err := f.svc.Execute(ctx, rn); err == nil || isRetry(err) || len(f.payments.paid) != 0 {
		t.Fatalf("paid a cancelled charge: %q, %v", id, err)
	}
}
