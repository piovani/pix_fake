package schedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"
)

// Executor makes the payment of a due occurrence. RunDue gives an occurrence to a single run at a time, but a run cut
// short (a crash, a lost claim) is run again: Execute must then give back the payment it made, never make a second one.
// Run.Checkpoint records what it needs to find it (the KindKey executor records the resolution it pays).
//
// Execute returns the id of the payment. An error made by Fail ends the occurrence FAILED; one made by RetryOn moves it
// to another date; any other error is retried at the next runs, up to MaxTries.
type Executor interface {
	Execute(ctx context.Context, run Run) (paymentID string, err error)
}

type ExecutorFunc func(ctx context.Context, run Run) (string, error)

func (f ExecutorFunc) Execute(ctx context.Context, run Run) (string, error) { return f(ctx, run) }

type Run struct {
	Schedule   Schedule // without its occurrences
	Occurrence Occurrence
	// Checkpoint stores progress in the occurrence (Occurrence.Progress of the next run). It fails if the run lost the
	// occurrence to another one, and then the executor must stop.
	Checkpoint func(ctx context.Context, progress string) error
}

type failure struct {
	reason  string
	retryOn time.Time
	after   time.Duration
}

func (f *failure) Error() string {
	if f.after > 0 {
		return fmt.Sprintf("schedule: retry in %s: %s", f.after, f.reason)
	}
	if f.retryOn.IsZero() {
		return "schedule: failed: " + f.reason
	}
	return fmt.Sprintf("schedule: retry on %s: %s", f.retryOn.Format(time.DateOnly), f.reason)
}

// Fail ends an occurrence FAILED with reason: no new try.
func Fail(reason string) error { return &failure{reason: reason} }

// RetryOn keeps an occurrence scheduled, for date (a civil date), with reason as its last failure.
func RetryOn(date time.Time, reason string) error {
	return &failure{reason: reason, retryOn: dateOf(date, time.UTC)}
}

// RetryLater keeps an occurrence scheduled for its date, not run again before after has passed, with reason as its last
// failure (the Pix Automático tries again along the day when the balance is short).
func RetryLater(after time.Duration, reason string) error {
	return &failure{reason: reason, after: after}
}

// RunDue executes the occurrences due (their date is today or past, in Brasília) once the time of day of WithRunAt has
// come. It returns how many it ran.
func (s *Service) RunDue(ctx context.Context) (int, error) {
	now := s.now()
	local := now.In(s.loc)
	if local.Sub(time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, s.loc)) < s.runAt {
		return 0, nil
	}
	kinds := slices.Sorted(maps.Keys(s.executors))
	if len(kinds) == 0 {
		return 0, nil
	}
	done := 0
	for ctx.Err() == nil {
		claims, err := s.store.Claim(ctx, kinds, dateOf(now, s.loc), now, now.Add(s.lease), s.batch)
		if err != nil {
			return done, err
		}
		for _, c := range claims {
			s.execute(ctx, c)
			done++
		}
		if len(claims) < s.batch {
			break
		}
		now = s.now()
	}
	return done, nil
}

func (s *Service) execute(ctx context.Context, c Claim) {
	o := c.Occurrence
	log := slog.With("schedule", c.Schedule.ID, "occurrence", o.ID, "kind", string(c.Schedule.Kind))
	// half the claim, so the run ends before another can take the occurrence
	runCtx, cancel := context.WithTimeout(ctx, s.lease/2)
	defer cancel()
	paymentID, err := s.executors[c.Schedule.Kind].Execute(runCtx, Run{
		Schedule: c.Schedule, Occurrence: o,
		Checkpoint: func(ctx context.Context, progress string) error { return s.store.Checkpoint(ctx, c, progress, s.now()) },
	})

	var f Finish
	var fail *failure
	switch {
	case err == nil:
		f = Finish{Status: Executed, PaymentID: paymentID}
	case errors.As(err, &fail) && fail.after > 0:
		f = Finish{Status: Scheduled, Reason: fail.reason, NotBefore: s.now().Add(fail.after)}
	case errors.As(err, &fail) && fail.retryOn.IsZero():
		f = Finish{Status: Failed, Reason: fail.reason}
	case errors.As(err, &fail):
		f = Finish{Status: Scheduled, Reason: fail.reason, RetryOn: fail.retryOn, NotBefore: s.now().Add(s.retryAfter)}
	case errors.Is(err, errLostClaim):
		log.WarnContext(ctx, "occurrence taken by another run", "err", err)
		return
	case o.Attempts >= MaxTries:
		log.ErrorContext(ctx, "occurrence failed too many times", "attempts", o.Attempts, "err", err)
		f = Finish{Status: Failed, Reason: ReasonError}
	default:
		log.WarnContext(ctx, "occurrence not executed, will retry", "attempts", o.Attempts, "err", err)
		f = Finish{Status: Scheduled, NotBefore: s.now().Add(s.retryAfter)}
	}
	if err := s.store.Finish(context.WithoutCancel(ctx), c, f, s.now()); err != nil {
		// the claim runs out and the next run executes it again, which the executor makes give back the same payment
		log.WarnContext(ctx, "finish occurrence", "status", string(f.Status), "err", err)
		return
	}
	if f.Status == Failed {
		log.InfoContext(ctx, "occurrence failed", "reason", f.Reason)
	}
}
