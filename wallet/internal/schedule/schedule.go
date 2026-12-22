// Package schedule is the Pix Agendado: payments scheduled for a date, once or repeated weekly or monthly. The worker
// executes the occurrences that are due. A key is resolved on the day of the payment, not when it is scheduled, as the
// banks do.
//
// The execution of an occurrence belongs to an Executor chosen by the kind of the series: KindKey pays a Pix key through
// the payment module; another product (the Pix Automático) registers its own kind and adds its occurrences one by one.
package schedule

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"
	_ "time/tzdata" // the zone of the dates must load where the system has no tz database
	"unicode/utf8"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/platform/clock"
)

var (
	ErrInvalid         = errors.New("schedule: invalid request")
	ErrNotFound        = errors.New("schedule: not found")
	ErrNotCancellable  = errors.New("schedule: occurrence executed, failed, cancelled or being executed")
	ErrCancelled       = errors.New("schedule: series cancelled")
	ErrRequestConflict = errors.New("schedule: request id already used with other data")
	errLostClaim       = errors.New("schedule: claim lost")
)

type (
	Kind      string
	Frequency string
	Status    string // of an occurrence
	State     string // of a series, derived from its occurrences
)

const (
	KindKey Kind = "KEY"

	Once    Frequency = "ONCE"
	Weekly  Frequency = "WEEKLY"
	Monthly Frequency = "MONTHLY"
	// Manual is a series whose occurrences the product that owns it adds (AddOccurrence).
	Manual Frequency = "MANUAL"

	Scheduled Status = "SCHEDULED"
	Executed  Status = "EXECUTED"
	Failed    Status = "FAILED"
	Cancelled Status = "CANCELLED"

	Active         State = "ACTIVE"
	Finished       State = "FINISHED"
	SeriesCanceled State = "CANCELLED"
)

// Reasons an occurrence of KindKey fails with.
const (
	ReasonKeyNotFound       = "KEY_NOT_FOUND"
	ReasonInsufficientFunds = "INSUFFICIENT_FUNDS"
	ReasonAccountNotActive  = "ACCOUNT_NOT_ACTIVE"
	ReasonLimitExceeded     = "LIMIT_EXCEEDED"
	ReasonRiskRefused       = "RISK_REFUSED"
	ReasonInvalid           = "INVALID"
	// the executor kept failing with an unexpected error, MaxTries times
	ReasonError = "ERROR"
)

const (
	// The zone of the dates of the Pix: a date is a day in Brasília.
	Zone = "America/Sao_Paulo"

	MaxOccurrences = 60
	MaxKey         = 77
	// An unexpected error (the DICT unavailable, say) is retried at the next runs up to this many tries, then fails.
	MaxTries = 20
)

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// Schedule is a series of payments. Dates are civil dates: midnight UTC of the day in Brasília.
type Schedule struct {
	ID          string
	AccountID   string
	Kind        Kind
	Key         string // KindKey
	AmountCents int64  // of each occurrence it makes; 0 for Manual
	Message     string
	Frequency   Frequency
	Reference   string // the owner's id for the series (Manual)
	RequestID   string
	CreatedAt   time.Time
	CancelledAt time.Time
	Occurrences []Occurrence // by date
}

func (s Schedule) State() State {
	if !s.CancelledAt.IsZero() {
		return SeriesCanceled
	}
	if s.Frequency == Manual {
		return Active
	}
	cancelled := 0
	for _, o := range s.Occurrences {
		switch o.Status {
		case Scheduled:
			return Active
		case Cancelled:
			cancelled++
		}
	}
	if cancelled == len(s.Occurrences) {
		return SeriesCanceled
	}
	return Finished
}

type Occurrence struct {
	ID            string
	ScheduleID    string
	Seq           int
	Date          time.Time
	AmountCents   int64
	ExternalID    string // the owner's id for the occurrence (Manual), unique in the series
	Status        Status
	PaymentID     string
	FailureReason string
	Progress      string // what the executor recorded with Run.Checkpoint
	Attempts      int
	UpdatedAt     time.Time
}

type Accounts interface {
	Account(ctx context.Context, id string) (ledger.Account, error)
}

type Store interface {
	// Create stores a series with its occurrences; one with the same request id is returned instead, created false.
	Create(ctx context.Context, s Schedule) (stored Schedule, created bool, err error)
	Schedule(ctx context.Context, id string) (Schedule, bool, error)
	ScheduleOf(ctx context.Context, occurrenceID string) (Schedule, bool, error)
	List(ctx context.Context, accountID string, kind Kind) ([]Schedule, error)
	// AddOccurrence appends to a series; one with the same external id is returned instead, created false.
	AddOccurrence(ctx context.Context, o Occurrence, at time.Time) (stored Occurrence, created bool, err error)
	// Cancel cancels the occurrences that are scheduled and not being executed: one, or all of the series with
	// occurrenceID empty (which also marks the series cancelled). It returns how many it cancelled.
	Cancel(ctx context.Context, scheduleID, occurrenceID string, at time.Time) (int, error)

	Claim(ctx context.Context, kinds []Kind, today, now, until time.Time, limit int) ([]Claim, error)
	Checkpoint(ctx context.Context, c Claim, progress string, at time.Time) error
	Finish(ctx context.Context, c Claim, f Finish, at time.Time) error
}

// Claim is an occurrence taken by one run of the job, until Until or until it finishes.
type Claim struct {
	Token      string
	Until      time.Time
	Schedule   Schedule // without its occurrences
	Occurrence Occurrence
}

// Finish says how a claimed occurrence ended. Status Scheduled releases it, moved to RetryOn when set, not claimed again
// before NotBefore.
type Finish struct {
	Status    Status
	PaymentID string
	Reason    string
	RetryOn   time.Time
	NotBefore time.Time
}

type Service struct {
	accounts   Accounts
	store      Store
	executors  map[Kind]Executor
	loc        *time.Location
	runAt      time.Duration // after midnight
	allowToday bool
	lease      time.Duration
	retryAfter time.Duration
	batch      int
	now        func() time.Time
}

func New(accounts Accounts, store Store) *Service {
	loc, err := time.LoadLocation(Zone)
	if err != nil {
		panic(err) // embedded by time/tzdata
	}
	return &Service{
		accounts: accounts, store: store, executors: map[Kind]Executor{}, loc: loc, runAt: 6 * time.Hour,
		lease: 2 * time.Minute, retryAfter: time.Minute, batch: 20, now: clock.Now,
	}
}

// WithRunAt sets the time of day ("15:04", in Brasília) from which the occurrences of a day are executed.
func (s *Service) WithRunAt(hhmm string) (*Service, error) {
	t, err := time.Parse("15:04", hhmm)
	if err != nil {
		return s, fmt.Errorf("run at %q: want HH:MM", hhmm)
	}
	s.runAt = time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute
	return s, nil
}

// WithAllowToday lets SchedulePayment take today's date, so a test executes a payment without waiting for tomorrow.
func (s *Service) WithAllowToday(allow bool) *Service {
	s.allowToday = allow
	return s
}

// Handle has RunDue execute the occurrences of kind with e.
func (s *Service) Handle(kind Kind, e Executor) *Service {
	s.executors[kind] = e
	return s
}

// Today is the date in Brasília.
func (s *Service) Today() time.Time { return dateOf(s.now(), s.loc) }

func dateOf(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// ParseDate reads YYYY-MM-DD.
func ParseDate(s string) (time.Time, error) {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: date %q: want YYYY-MM-DD", ErrInvalid, s)
	}
	return d, nil
}

type ScheduleInput struct {
	AccountID   string
	Key         string
	AmountCents int64
	Message     string
	Date        time.Time // the first payment; from tomorrow
	Frequency   Frequency // Once when empty
	Count       int       // of a repeated series: the number of payments, up to MaxOccurrences; or
	Until       time.Time // the last date a payment can fall on
	RequestID   string    // optional UUID v4: repeating the call returns the same series
}

// SchedulePayment schedules payments to a Pix key.
func (s *Service) SchedulePayment(ctx context.Context, in ScheduleInput) (Schedule, error) {
	if in.Frequency == "" {
		in.Frequency = Once
	}
	if err := s.validate(in); err != nil {
		return Schedule{}, err
	}
	dates, err := Dates(in.Date, in.Frequency, in.Count, in.Until)
	if err != nil {
		return Schedule{}, err
	}
	if _, err := s.accounts.Account(ctx, in.AccountID); err != nil {
		return Schedule{}, err
	}
	sch := Schedule{
		AccountID: in.AccountID, Kind: KindKey, Key: in.Key, AmountCents: in.AmountCents, Message: in.Message,
		Frequency: in.Frequency, RequestID: in.RequestID, CreatedAt: s.now(),
	}
	for i, d := range dates {
		sch.Occurrences = append(sch.Occurrences, Occurrence{Seq: i + 1, Date: d, AmountCents: in.AmountCents, Status: Scheduled})
	}
	stored, created, err := s.store.Create(ctx, sch)
	if err != nil {
		return Schedule{}, err
	}
	if !created && !sameSchedule(stored, sch) {
		return Schedule{}, ErrRequestConflict
	}
	return stored, nil
}

func (s *Service) validate(in ScheduleInput) error {
	first := s.Today().AddDate(0, 0, 1)
	if s.allowToday {
		first = s.Today()
	}
	switch {
	case in.AccountID == "":
		return fmt.Errorf("%w: account required", ErrInvalid)
	case in.Key == "" || utf8.RuneCountInString(in.Key) > MaxKey:
		return fmt.Errorf("%w: key required, up to %d chars", ErrInvalid, MaxKey)
	case in.AmountCents <= 0:
		return fmt.Errorf("%w: amount must be positive", ErrInvalid)
	case utf8.RuneCountInString(in.Message) > payment.MaxMessage:
		return fmt.Errorf("%w: message over %d chars", ErrInvalid, payment.MaxMessage)
	case in.Date.IsZero():
		return fmt.Errorf("%w: date required", ErrInvalid)
	case in.Date.Before(first):
		return fmt.Errorf("%w: date must be from %s", ErrInvalid, first.Format(time.DateOnly))
	case in.RequestID != "" && !uuidV4.MatchString(in.RequestID):
		return fmt.Errorf("%w: request id must be uuid v4", ErrInvalid)
	}
	return nil
}

// Dates are the dates of a series from first: once, or count (or up to until) weekly or monthly. A monthly payment
// on a day the month lacks falls on its last day.
func Dates(first time.Time, f Frequency, count int, until time.Time) ([]time.Time, error) {
	switch f {
	case Once:
		if count > 1 || !until.IsZero() {
			return nil, fmt.Errorf("%w: a single payment takes no count or end date", ErrInvalid)
		}
		return []time.Time{first}, nil
	case Weekly, Monthly:
	default:
		return nil, fmt.Errorf("%w: frequency %q", ErrInvalid, f)
	}
	switch {
	case (count > 0) == !until.IsZero():
		return nil, fmt.Errorf("%w: a repeated payment takes a count or an end date, not both", ErrInvalid)
	case count < 0 || count > MaxOccurrences:
		return nil, fmt.Errorf("%w: count must be 1 to %d", ErrInvalid, MaxOccurrences)
	case !until.IsZero() && until.Before(first):
		return nil, fmt.Errorf("%w: end date before the first date", ErrInvalid)
	}
	var dates []time.Time
	for i := 0; ; i++ {
		d := first.AddDate(0, 0, 7*i)
		if f == Monthly {
			d = addMonths(first, i)
		}
		if (count > 0 && i == count) || (!until.IsZero() && d.After(until)) {
			return dates, nil
		}
		if i == MaxOccurrences {
			return nil, fmt.Errorf("%w: more than %d payments up to the end date", ErrInvalid, MaxOccurrences)
		}
		dates = append(dates, d)
	}
}

func addMonths(d time.Time, n int) time.Time {
	y, m, day := d.Date()
	first := time.Date(y, m+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(day, last)-1)
}

func sameSchedule(a, b Schedule) bool {
	if a.AccountID != b.AccountID || a.Kind != b.Kind || a.Key != b.Key || a.AmountCents != b.AmountCents ||
		a.Message != b.Message || a.Frequency != b.Frequency || a.Reference != b.Reference ||
		len(a.Occurrences) != len(b.Occurrences) {
		return false
	}
	for i := range a.Occurrences {
		if !a.Occurrences[i].Date.Equal(b.Occurrences[i].Date) {
			return false
		}
	}
	return true
}

func (s *Service) Get(ctx context.Context, id string) (Schedule, error) {
	if !uuidLike(id) {
		return Schedule{}, ErrNotFound
	}
	sch, found, err := s.store.Schedule(ctx, id)
	if err != nil {
		return Schedule{}, err
	}
	if !found {
		return Schedule{}, ErrNotFound
	}
	return sch, nil
}

// OccurrenceAccount is the account of the series an occurrence belongs to.
func (s *Service) OccurrenceAccount(ctx context.Context, occurrenceID string) (string, error) {
	if !uuidLike(occurrenceID) {
		return "", ErrNotFound
	}
	sch, found, err := s.store.ScheduleOf(ctx, occurrenceID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ErrNotFound
	}
	return sch.AccountID, nil
}

// List lists the series of kind of an account, newest first.
func (s *Service) List(ctx context.Context, accountID string, kind Kind) ([]Schedule, error) {
	if accountID == "" {
		return nil, fmt.Errorf("%w: account required", ErrInvalid)
	}
	if !uuidLike(accountID) {
		return nil, nil
	}
	return s.store.List(ctx, accountID, kind)
}

// Cancel cancels what is left of a series: the occurrences scheduled and not being executed. Those already executed,
// failed or being executed stay as they are.
func (s *Service) Cancel(ctx context.Context, scheduleID string) (Schedule, error) {
	sch, err := s.Get(ctx, scheduleID)
	if err != nil {
		return Schedule{}, err
	}
	if !sch.CancelledAt.IsZero() {
		return sch, nil
	}
	if _, err := s.store.Cancel(ctx, sch.ID, "", s.now()); err != nil {
		return Schedule{}, err
	}
	return s.Get(ctx, sch.ID)
}

// CancelOccurrence cancels one occurrence while it is scheduled and its execution has not started.
func (s *Service) CancelOccurrence(ctx context.Context, occurrenceID string) (Schedule, error) {
	if !uuidLike(occurrenceID) {
		return Schedule{}, ErrNotFound
	}
	sch, found, err := s.store.ScheduleOf(ctx, occurrenceID)
	if err != nil {
		return Schedule{}, err
	}
	if !found {
		return Schedule{}, ErrNotFound
	}
	i := slices.IndexFunc(sch.Occurrences, func(o Occurrence) bool { return o.ID == occurrenceID })
	if sch.Occurrences[i].Status == Cancelled {
		return sch, nil
	}
	n, err := s.store.Cancel(ctx, sch.ID, occurrenceID, s.now())
	if err != nil {
		return Schedule{}, err
	}
	if n == 0 {
		return Schedule{}, ErrNotCancellable
	}
	return s.Get(ctx, sch.ID)
}

// SeriesInput opens a series of another product, whose occurrences it adds with AddOccurrence and RunDue executes with
// the Executor registered for its kind.
type SeriesInput struct {
	AccountID string
	Kind      Kind
	Reference string // the product's id for the series, given back to the executor
	Message   string
	RequestID string // optional UUID v4: repeating the call returns the same series
}

func (s *Service) CreateSeries(ctx context.Context, in SeriesInput) (Schedule, error) {
	switch {
	case in.AccountID == "":
		return Schedule{}, fmt.Errorf("%w: account required", ErrInvalid)
	case in.Kind == "" || in.Kind == KindKey:
		return Schedule{}, fmt.Errorf("%w: kind %q", ErrInvalid, in.Kind)
	case utf8.RuneCountInString(in.Message) > payment.MaxMessage:
		return Schedule{}, fmt.Errorf("%w: message over %d chars", ErrInvalid, payment.MaxMessage)
	case in.RequestID != "" && !uuidV4.MatchString(in.RequestID):
		return Schedule{}, fmt.Errorf("%w: request id must be uuid v4", ErrInvalid)
	}
	if _, err := s.accounts.Account(ctx, in.AccountID); err != nil {
		return Schedule{}, err
	}
	sch := Schedule{
		AccountID: in.AccountID, Kind: in.Kind, Message: in.Message, Frequency: Manual, Reference: in.Reference,
		RequestID: in.RequestID, CreatedAt: s.now(),
	}
	stored, created, err := s.store.Create(ctx, sch)
	if err != nil {
		return Schedule{}, err
	}
	if !created && !sameSchedule(stored, sch) {
		return Schedule{}, ErrRequestConflict
	}
	return stored, nil
}

type OccurrenceInput struct {
	ScheduleID  string
	Date        time.Time // executed from RunAt of that day; a past date is executed at the next run
	AmountCents int64
	ExternalID  string // the product's id for the occurrence: adding it again returns the one there is
}

// AddOccurrence adds a payment to a series of CreateSeries.
func (s *Service) AddOccurrence(ctx context.Context, in OccurrenceInput) (Occurrence, error) {
	switch {
	case in.Date.IsZero():
		return Occurrence{}, fmt.Errorf("%w: date required", ErrInvalid)
	case in.AmountCents <= 0:
		return Occurrence{}, fmt.Errorf("%w: amount must be positive", ErrInvalid)
	}
	sch, err := s.Get(ctx, in.ScheduleID)
	if err != nil {
		return Occurrence{}, err
	}
	switch {
	case sch.Frequency != Manual:
		return Occurrence{}, fmt.Errorf("%w: the series is not manual", ErrInvalid)
	case !sch.CancelledAt.IsZero():
		return Occurrence{}, ErrCancelled
	}
	o, created, err := s.store.AddOccurrence(ctx, Occurrence{
		ScheduleID: sch.ID, Date: dateOf(in.Date, time.UTC), AmountCents: in.AmountCents, ExternalID: in.ExternalID, Status: Scheduled,
	}, s.now())
	if err != nil {
		return Occurrence{}, err
	}
	if !created && (o.AmountCents != in.AmountCents || !o.Date.Equal(dateOf(in.Date, time.UTC))) {
		return Occurrence{}, ErrRequestConflict
	}
	return o, nil
}

var uuidAny = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func uuidLike(s string) bool { return uuidAny.MatchString(s) }
