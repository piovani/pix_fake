package schedule

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/db/dbtest"
)

const anaID = "a0000000-0000-4000-8000-000000000001"

type fixture struct {
	svc   *Service
	store *Postgres
	clock time.Time
	mu    sync.Mutex
}

// 2026-12-04 09:00 in Brasília
var start = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := dbtest.NewPool(t)
	accounts := customer.Ledger(pool)
	if _, err := accounts.Open(context.Background(), ledger.Account{ID: anaID, Branch: "0001", Number: "00123450",
		HolderName: "Ana", TaxID: "12345678900"}); err != nil {
		t.Fatal(err)
	}
	f := &fixture{store: NewPostgres(pool), clock: start}
	f.svc = f.service(accounts)
	return f
}

func (f *fixture) service(accounts Accounts) *Service {
	s := New(accounts, f.store)
	s.now = f.now
	return s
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

func paying(id string) Executor {
	return ExecutorFunc(func(context.Context, Run) (string, error) { return id, nil })
}

func (f *fixture) schedule(t *testing.T, in ScheduleInput) Schedule {
	t.Helper()
	if in.AccountID == "" {
		in.AccountID = anaID
	}
	if in.Key == "" {
		in.Key = "+5521999990003"
	}
	if in.AmountCents == 0 {
		in.AmountCents = 1000
	}
	if in.Date.IsZero() {
		in.Date = day("2026-12-05")
	}
	s, err := f.svc.SchedulePayment(context.Background(), in)
	if err != nil {
		t.Fatalf("SchedulePayment: %v", err)
	}
	return s
}

func (f *fixture) get(t *testing.T, id string) Schedule {
	t.Helper()
	s, err := f.svc.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSchedulePayment(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	s := f.schedule(t, ScheduleInput{Frequency: Monthly, Count: 3, Message: "rent", Date: day("2027-01-31")})
	if s.ID == "" || s.Kind != KindKey || s.State() != Active || len(s.Occurrences) != 3 || s.Message != "rent" ||
		s.Occurrences[1].Date.Format(time.DateOnly) != "2027-02-28" || s.Occurrences[2].Seq != 3 ||
		s.Occurrences[0].Status != Scheduled || s.Occurrences[0].AmountCents != 1000 {
		t.Fatalf("scheduled: %+v", s)
	}

	bad := []ScheduleInput{
		{AccountID: anaID, Key: "k", AmountCents: 1, Date: day("2026-12-04")}, // today
		{AccountID: anaID, Key: "k", AmountCents: 1, Date: day("2026-12-01")},
		{AccountID: anaID, Key: "k", AmountCents: 0, Date: day("2026-12-05")},
		{AccountID: anaID, Key: "", AmountCents: 1, Date: day("2026-12-05")},
		{AccountID: anaID, Key: "k", AmountCents: 1, Date: day("2026-12-05"), RequestID: "nope"},
		{AccountID: anaID, Key: "k", AmountCents: 1, Date: day("2026-12-05"), Frequency: Weekly},
	}
	for i, in := range bad {
		if _, err := f.svc.SchedulePayment(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%d: want ErrInvalid, got %v", i, err)
		}
	}
	if _, err := f.svc.SchedulePayment(ctx, ScheduleInput{AccountID: newID(t), Key: "k", AmountCents: 1,
		Date: day("2026-12-05")}); !errors.Is(err, ledger.ErrAccountNotFound) {
		t.Errorf("unknown account: %v", err)
	}

	f.svc.WithAllowToday(true)
	f.set(start.Add(time.Minute)) // listed first, newest
	if _, err := f.svc.SchedulePayment(ctx, ScheduleInput{AccountID: anaID, Key: "k", AmountCents: 1, Date: day("2026-12-04")}); err != nil {
		t.Errorf("today with allow today: %v", err)
	}

	list, err := f.svc.List(ctx, anaID, KindKey)
	if err != nil || len(list) != 2 || list[1].ID != s.ID || len(list[1].Occurrences) != 3 {
		t.Fatalf("list: %+v, %v", list, err)
	}
	if list, err := f.svc.List(ctx, "not-a-uuid", KindKey); err != nil || len(list) != 0 {
		t.Fatalf("list of a bad account: %v, %v", list, err)
	}
	if _, err := f.svc.Get(ctx, newID(t)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get unknown: %v", err)
	}
}

func TestScheduleRequestID(t *testing.T) {
	f := newFixture(t)
	req := newID(t)
	in := ScheduleInput{Frequency: Weekly, Count: 2, RequestID: req}
	first := f.schedule(t, in)
	again := f.schedule(t, in)
	if again.ID != first.ID || len(again.Occurrences) != 2 {
		t.Fatalf("replay: %+v vs %+v", again, first)
	}
	if _, err := f.svc.SchedulePayment(context.Background(), ScheduleInput{AccountID: anaID, Key: "+5521999990003",
		AmountCents: 5, Date: day("2026-12-05"), Frequency: Weekly, Count: 2, RequestID: req}); !errors.Is(err, ErrRequestConflict) {
		t.Fatalf("other data: %v", err)
	}
}

func TestRunDue(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	s := f.schedule(t, ScheduleInput{Frequency: Weekly, Count: 2})
	pid := newID(t)
	f.svc.Handle(KindKey, paying(pid))

	if n, err := f.svc.RunDue(ctx); err != nil || n != 0 {
		t.Fatalf("nothing due today: %d, %v", n, err)
	}
	f.set(time.Date(2026, 12, 5, 8, 59, 0, 0, time.UTC)) // 05:59 in Brasília, the day of the first payment
	if n, err := f.svc.RunDue(ctx); err != nil || n != 0 {
		t.Fatalf("before 06:00: %d, %v", n, err)
	}
	f.set(time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC))
	if n, err := f.svc.RunDue(ctx); err != nil || n != 1 {
		t.Fatalf("at 06:00: %d, %v", n, err)
	}
	got := f.get(t, s.ID)
	if o := got.Occurrences[0]; o.Status != Executed || o.PaymentID != pid || o.Attempts != 1 {
		t.Fatalf("first: %+v", o)
	}
	if o := got.Occurrences[1]; o.Status != Scheduled || got.State() != Active {
		t.Fatalf("second: %+v", o)
	}
	if n, _ := f.svc.RunDue(ctx); n != 0 {
		t.Fatal("an executed occurrence ran again")
	}

	// the worker was down for a week: the late one runs at the next look
	f.set(time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC))
	f.svc.Handle(KindKey, paying(newID(t)))
	if n, err := f.svc.RunDue(ctx); err != nil || n != 1 {
		t.Fatalf("late: %d, %v", n, err)
	}
	if got := f.get(t, s.ID); got.State() != Finished {
		t.Fatalf("state: %s", got.State())
	}
}

func TestRunDueOutcomes(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	failed := f.schedule(t, ScheduleInput{Key: "fail"})
	moved := f.schedule(t, ScheduleInput{Key: "retry"})
	flaky := f.schedule(t, ScheduleInput{Key: "flaky"})
	f.svc.Handle(KindKey, ExecutorFunc(func(_ context.Context, r Run) (string, error) {
		switch r.Schedule.Key {
		case "fail":
			return "", Fail(ReasonInsufficientFunds)
		case "retry":
			return "", RetryOn(day("2026-12-07"), "NO_FUNDS_YET")
		}
		return "", errors.New("dict unavailable")
	}))
	f.set(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	if n, err := f.svc.RunDue(ctx); err != nil || n != 3 {
		t.Fatalf("run: %d, %v", n, err)
	}
	if o := f.get(t, failed.ID).Occurrences[0]; o.Status != Failed || o.FailureReason != ReasonInsufficientFunds || o.PaymentID != "" {
		t.Fatalf("failed: %+v", o)
	}
	if o := f.get(t, moved.ID).Occurrences[0]; o.Status != Scheduled || o.FailureReason != "NO_FUNDS_YET" ||
		o.Date.Format(time.DateOnly) != "2026-12-07" {
		t.Fatalf("moved: %+v", o)
	}
	if o := f.get(t, flaky.ID).Occurrences[0]; o.Status != Scheduled || o.Attempts != 1 {
		t.Fatalf("flaky: %+v", o)
	}

	// a transient failure waits before the next try, and fails after MaxTries
	if n, _ := f.svc.RunDue(ctx); n != 0 {
		t.Fatalf("retried at once: %d", n)
	}
	for i := 2; i <= MaxTries; i++ {
		f.set(f.now().Add(2 * time.Minute))
		if n, err := f.svc.RunDue(ctx); err != nil || n != 1 {
			t.Fatalf("try %d: %d, %v", i, n, err)
		}
	}
	if o := f.get(t, flaky.ID).Occurrences[0]; o.Status != Failed || o.FailureReason != ReasonError || o.Attempts != MaxTries {
		t.Fatalf("flaky at the end: %+v", o)
	}
}

func TestRunDueOncePerOccurrence(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	s := f.schedule(t, ScheduleInput{})
	f.set(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))

	var calls atomic.Int32
	pid := newID(t)
	exec := ExecutorFunc(func(context.Context, Run) (string, error) {
		calls.Add(1)
		time.Sleep(50 * time.Millisecond)
		return pid, nil
	})
	workers := []*Service{f.svc.Handle(KindKey, exec), f.service(nil).Handle(KindKey, exec), f.service(nil).Handle(KindKey, exec)}
	var wg sync.WaitGroup
	for _, w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := w.RunDue(ctx); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("executed %d times", calls.Load())
	}
	if o := f.get(t, s.ID).Occurrences[0]; o.Status != Executed || o.PaymentID != pid {
		t.Fatalf("occurrence: %+v", o)
	}
}

func TestRunCutShort(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	s := f.schedule(t, ScheduleInput{})
	f.set(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))

	// a worker claims the occurrence, records progress and dies
	claims, err := f.store.Claim(ctx, []Kind{KindKey}, day("2026-12-05"), f.now(), f.now().Add(time.Minute), 10)
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim: %v, %v", claims, err)
	}
	if err := f.store.Checkpoint(ctx, claims[0], "res-1", f.now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CancelOccurrence(ctx, s.Occurrences[0].ID); !errors.Is(err, ErrNotCancellable) {
		t.Fatalf("cancel while being executed: %v", err)
	}

	var seen Run
	f.svc.Handle(KindKey, ExecutorFunc(func(_ context.Context, r Run) (string, error) { seen = r; return newID(t), nil }))
	if n, _ := f.svc.RunDue(ctx); n != 0 {
		t.Fatal("claimed twice")
	}
	f.set(f.now().Add(2 * time.Minute))
	if n, err := f.svc.RunDue(ctx); err != nil || n != 1 {
		t.Fatalf("after the claim ran out: %d, %v", n, err)
	}
	if seen.Occurrence.Progress != "res-1" || seen.Occurrence.Attempts != 2 {
		t.Fatalf("the second run must see the progress: %+v", seen.Occurrence)
	}
	// the first worker wakes up: its claim is gone
	if err := f.store.Finish(ctx, claims[0], Finish{Status: Failed, Reason: "X"}, f.now()); !errors.Is(err, errLostClaim) {
		t.Fatalf("finish with a lost claim: %v", err)
	}
	if err := f.store.Checkpoint(ctx, claims[0], "res-2", f.now()); !errors.Is(err, errLostClaim) {
		t.Fatalf("checkpoint with a lost claim: %v", err)
	}
	if o := f.get(t, s.ID).Occurrences[0]; o.Status != Executed {
		t.Fatalf("occurrence: %+v", o)
	}
}

func TestCancel(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	s := f.schedule(t, ScheduleInput{Frequency: Weekly, Count: 3})

	got, err := f.svc.CancelOccurrence(ctx, s.Occurrences[1].ID)
	if err != nil || got.Occurrences[1].Status != Cancelled || got.Occurrences[0].Status != Scheduled || got.State() != Active {
		t.Fatalf("cancel one: %+v, %v", got, err)
	}
	if _, err := f.svc.CancelOccurrence(ctx, s.Occurrences[1].ID); err != nil {
		t.Fatalf("cancel one again: %v", err)
	}

	f.svc.Handle(KindKey, paying(newID(t)))
	f.set(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	if _, err := f.svc.RunDue(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CancelOccurrence(ctx, s.Occurrences[0].ID); !errors.Is(err, ErrNotCancellable) {
		t.Fatalf("cancel executed: %v", err)
	}

	got, err = f.svc.Cancel(ctx, s.ID)
	if err != nil || got.State() != SeriesCanceled || got.CancelledAt.IsZero() || got.Occurrences[0].Status != Executed ||
		got.Occurrences[2].Status != Cancelled {
		t.Fatalf("cancel all: %+v, %v", got, err)
	}
	if again, err := f.svc.Cancel(ctx, s.ID); err != nil || !again.CancelledAt.Equal(got.CancelledAt) {
		t.Fatalf("cancel all again: %v", err)
	}
	if _, err := f.svc.CancelOccurrence(ctx, newID(t)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cancel unknown: %v", err)
	}
}

func TestManualSeries(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	const automatic Kind = "AUTOMATIC"
	s, err := f.svc.CreateSeries(ctx, SeriesInput{AccountID: anaID, Kind: automatic, Reference: "RR123", Message: "gym"})
	if err != nil || s.Frequency != Manual || s.State() != Active || len(s.Occurrences) != 0 {
		t.Fatalf("series: %+v, %v", s, err)
	}
	if _, err := f.svc.CreateSeries(ctx, SeriesInput{AccountID: anaID, Kind: KindKey}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("kind KEY: %v", err)
	}

	o, err := f.svc.AddOccurrence(ctx, OccurrenceInput{ScheduleID: s.ID, Date: day("2026-12-10"), AmountCents: 4990, ExternalID: "instr-1"})
	if err != nil || o.Seq != 1 || o.Status != Scheduled || o.ExternalID != "instr-1" {
		t.Fatalf("add: %+v, %v", o, err)
	}
	again, err := f.svc.AddOccurrence(ctx, OccurrenceInput{ScheduleID: s.ID, Date: day("2026-12-10"), AmountCents: 4990, ExternalID: "instr-1"})
	if err != nil || again.ID != o.ID {
		t.Fatalf("add again: %+v, %v", again, err)
	}
	if _, err := f.svc.AddOccurrence(ctx, OccurrenceInput{ScheduleID: s.ID, Date: day("2026-12-10"), AmountCents: 1, ExternalID: "instr-1"}); !errors.Is(err, ErrRequestConflict) {
		t.Fatalf("other amount: %v", err)
	}
	second, err := f.svc.AddOccurrence(ctx, OccurrenceInput{ScheduleID: s.ID, Date: day("2027-01-10"), AmountCents: 4990, ExternalID: "instr-2"})
	if err != nil || second.Seq != 2 {
		t.Fatalf("second: %+v, %v", second, err)
	}
	keySeries := f.schedule(t, ScheduleInput{})
	if _, err := f.svc.AddOccurrence(ctx, OccurrenceInput{ScheduleID: keySeries.ID, Date: day("2026-12-10"), AmountCents: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("add to a key series: %v", err)
	}

	// a worker without the executor of the kind leaves it alone
	f.set(time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
	f.svc.Handle(KindKey, paying(newID(t)))
	if n, err := f.svc.RunDue(ctx); err != nil || n != 1 {
		t.Fatalf("key only: %d, %v", n, err)
	}
	var seen Run
	f.svc.Handle(automatic, ExecutorFunc(func(_ context.Context, r Run) (string, error) { seen = r; return newID(t), nil }))
	if n, err := f.svc.RunDue(ctx); err != nil || n != 1 {
		t.Fatalf("automatic: %d, %v", n, err)
	}
	if seen.Schedule.Reference != "RR123" || seen.Occurrence.ExternalID != "instr-1" || seen.Occurrence.AmountCents != 4990 {
		t.Fatalf("run: %+v", seen)
	}

	if list, _ := f.svc.List(ctx, anaID, KindKey); len(list) != 1 {
		t.Fatalf("the key list must not show the automatic series: %d", len(list))
	}
	if _, err := f.svc.Cancel(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AddOccurrence(ctx, OccurrenceInput{ScheduleID: s.ID, Date: day("2027-02-10"), AmountCents: 1}); !errors.Is(err, ErrCancelled) {
		t.Fatalf("add to a cancelled series: %v", err)
	}
}

func newID(t *testing.T) string {
	t.Helper()
	id, err := pix.NewRequestID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}
