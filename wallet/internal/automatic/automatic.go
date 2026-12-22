// Package automatic is the Pix Automático at the wallet as the payer's PSP (Manual de Fluxos 5, catalog spi.5.13.2).
//
// A receiver's PSP asks the wallet to have a customer authorize a recurrence (pain.009). The wallet stores the request
// and acknowledges it (pain.012 PDNG); the customer accepts it, with an optional maximum amount, or refuses it, and the
// wallet tells the receiver's PSP (pain.012 CFDB, or a refusal). Each charge then comes as a pain.013, which the wallet
// checks against the authorization and schedules (pain.014 ACSP) or refuses (pain.014 RJCT). On the due date the
// scheduled payments (package schedule) pay it with a pacs.008 AUTO, trying again along the day while the balance is
// short. Either side may cancel the authorization (pain.011) or one charge (camt.055, see cancel.go).
//
// The receiver's side, where a customer of the wallet charges a payer of another PSP, is in receiver*.go.
package automatic

import (
	"context"
	"errors"
	"log/slog"
	"time"
	_ "time/tzdata" // the dates of the Pix are days in Brasília

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/clock"
	"pixfake/wallet/internal/schedule"
)

var (
	ErrInvalid  = errors.New("automatic: invalid request")
	ErrNotFound = errors.New("automatic: authorization not found")
	ErrStatus   = errors.New("automatic: not possible in the current status")
	ErrExpired  = errors.New("automatic: the request expired")

	ErrChargeNotFound = errors.New("automatic: charge not found")
)

// Kind is the kind of the scheduled series that pays the charges of an authorization.
const Kind schedule.Kind = "AUTOMATIC"

type Status string

const (
	Pending   Status = "PENDING" // waiting for the customer
	Active    Status = "ACTIVE"  // accepted: charges are scheduled
	Rejected  Status = "REJECTED"
	Cancelled Status = "CANCELLED"
	Expired   Status = "EXPIRED" // a pending request past its expiry; computed when read
)

// Mandate is an authorization the wallet keeps for its customer, the payer.
type Mandate struct {
	ID             string // idRecorrencia
	AccountID      string
	RequestID      string // the SC... of the pain.009
	Status         Status
	CreditorName   string
	CreditorTaxID  string
	CreditorISPB   string
	PayerTaxID     string
	PayerBranch    string
	PayerAccount   string
	Frequency      string
	FirstDate      string
	FinalDate      string
	AmountCents    int64 // fixed amount of each charge; 0 when it varies
	FloorCents     int64 // the lowest maximum the customer may set, when the amount varies
	MaxCents       int64 // the customer's maximum; 0 for none
	Contract       string
	Description    string
	Retries        bool // the receiver may try again after a due date
	ExpiresAt      time.Time
	Reason         string // of a rejection or cancellation
	CancelledBy    string // PAYER or RECEIVER
	Journey        int    // of the authorization: 1 (pain.009) to 4; 0 reads as 1
	DebtorName     string // who owes, when not the payer
	DebtorTaxID    string
	RecCreatedAt   time.Time // of the recurrence at the receiver, from a QR code
	AuthorizedAt   time.Time // when the customer authorized
	ScheduleID     string
	ConfirmationID string // the IS... of the wallet's confirmation, which the receiver's answer refers to
	ConfirmedAt    time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type InstructionStatus string

const (
	Scheduled InstructionStatus = "SCHEDULED"
	Refused   InstructionStatus = "REFUSED" // answered with a pain.014 RJCT
	Paid      InstructionStatus = "PAID"
	Failed    InstructionStatus = "FAILED" // not paid on its date
	Dropped   InstructionStatus = "CANCELLED"
)

// Instruction is a charge (pain.013) the wallet got for an authorization.
type Instruction struct {
	EndToEndID   string
	MandateID    string
	AccountID    string
	TxID         string
	Date         time.Time // civil date, midnight UTC
	AmountCents  int64
	Purpose      string
	Message      string
	Receiver     pix.Party // the receiver's account, from the pain.013
	Status       InstructionStatus
	Reason       string // pain.014 code, or why it was not paid
	OccurrenceID string
	PaymentID    string
	ReceivedAt   time.Time
	UpdatedAt    time.Time
}

type Store interface {
	// CreateMandate stores m; one with the same id is returned instead, created false.
	CreateMandate(ctx context.Context, m Mandate) (stored Mandate, created bool, err error)
	Mandate(ctx context.Context, id string) (Mandate, bool, error)
	// UpdateMandate applies change under a lock and stores the result when it returns true.
	UpdateMandate(ctx context.Context, id string, change func(*Mandate) bool) (Mandate, error)
	Mandates(ctx context.Context, accountID string) ([]Mandate, error)

	CreateInstruction(ctx context.Context, in Instruction) (stored Instruction, created bool, err error)
	Instruction(ctx context.Context, endToEndID string) (Instruction, bool, error)
	UpdateInstruction(ctx context.Context, endToEndID string, change func(*Instruction) bool) (Instruction, error)
	Instructions(ctx context.Context, mandateID string) ([]Instruction, error)
	// Unfinished lists scheduled instructions that already have a payment, oldest first.
	Unfinished(ctx context.Context, limit int) ([]Instruction, error)

	CreateCancellation(ctx context.Context, c Cancellation) (stored Cancellation, created bool, err error)
	Cancellation(ctx context.Context, id string) (Cancellation, bool, error)
	// Cancellations lists those of a charge, oldest first.
	Cancellations(ctx context.Context, endToEndID string) ([]Cancellation, error)
	UpdateCancellation(ctx context.Context, id string, change func(*Cancellation) bool) (Cancellation, error)

	SaveOffer(ctx context.Context, o Offer) (Offer, error)
	Offer(ctx context.Context, id string) (Offer, bool, error)
	// UpdateOffer is UpdateMandate for offers.
	UpdateOffer(ctx context.Context, id string, change func(*Offer) bool) (Offer, error)
	// AcceptedOffers lists the offers still ACCEPTED, the longest untouched first.
	AcceptedOffers(ctx context.Context, limit int) ([]Offer, error)
}

type Accounts interface {
	Account(ctx context.Context, id string) (ledger.Account, error)
	AccountByNumber(ctx context.Context, branch, number string) (ledger.Account, error)
}

type Schedules interface {
	CreateSeries(ctx context.Context, in schedule.SeriesInput) (schedule.Schedule, error)
	AddOccurrence(ctx context.Context, in schedule.OccurrenceInput) (schedule.Occurrence, error)
	Cancel(ctx context.Context, scheduleID string) (schedule.Schedule, error)
	CancelOccurrence(ctx context.Context, occurrenceID string) (schedule.Schedule, error)
}

type Payments interface {
	ResolveAutomatic(ctx context.Context, o payment.AutomaticOrder) (payment.Resolution, error)
	Pay(ctx context.Context, in payment.PayInput) (payment.Payment, error)
	Get(ctx context.Context, id string) (payment.Payment, error)
	PaymentOfResolution(ctx context.Context, resolutionID string) (payment.Payment, bool, error)
}

type Bank interface {
	Send(ctx context.Context, bodies ...[]byte) ([]string, error)
}

type Service struct {
	accounts   Accounts
	schedules  Schedules
	payments   Payments
	bank       Bank
	store      Store
	ispb       string
	city       string // codMun IBGE the wallet tells the receiver its customers are in
	retries    int
	retryEvery time.Duration
	allowToday bool
	loc        *time.Location
	now        func() time.Time
	receiver   *Receiver      // the wallet as the receiver's PSP; nil when it is not
	charges    ChargeReceiver // takes the cancellations of the charges the wallet sends; nil when it sends none
	locations  Locations
}

const (
	// DefaultRetries is how many times a charge is tried on its date while the balance is short (the manual asks for
	// tries along the day and leaves how many to the PSP).
	DefaultRetries    = 3
	DefaultRetryEvery = 2 * time.Hour
)

func New(accounts Accounts, schedules Schedules, payments Payments, bank Bank, store Store, ispb string) *Service {
	loc, err := time.LoadLocation(schedule.Zone)
	if err != nil {
		panic(err) // embedded by time/tzdata
	}
	return &Service{
		accounts: accounts, schedules: schedules, payments: payments, bank: bank, store: store, ispb: ispb,
		city: pix.DefaultMunicipality, retries: DefaultRetries, retryEvery: DefaultRetryEvery, loc: loc, now: clock.Now,
	}
}

// WithCity sets the codMun IBGE sent with the customer's confirmation.
func (s *Service) WithCity(codMun string) *Service {
	if codMun != "" {
		s.city = codMun
	}
	return s
}

// WithRetries sets how many times a charge is tried on its date, and how far apart.
func (s *Service) WithRetries(tries int, every time.Duration) *Service {
	if tries > 0 {
		s.retries = tries
	}
	if every > 0 {
		s.retryEvery = every
	}
	return s
}

// WithAllowToday accepts charges due today or tomorrow, for tests and demos; the rule is two days ahead (FCD2).
func (s *Service) WithAllowToday(allow bool) *Service {
	s.allowToday = allow
	return s
}

// WithReceiver hands r the messages about the recurrences and charges of the wallet's customers as receivers, and has r
// ask through s for the cancellation of a charge.
func (s *Service) WithReceiver(r *Receiver) *Service {
	s.receiver, s.charges, r.cancels = r, r, s
	return s
}

// receives tells whether m is a recurrence the wallet holds as the receiver's PSP.
func (s *Service) receives(m pix.Mandate) bool {
	return s.receiver != nil && m.CreditorISPB == s.ispb && m.PayerISPB != s.ispb
}

// SetClock replaces the clock, for tests.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

func (s *Service) today() time.Time {
	y, m, d := s.now().In(s.loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// view fills what is computed when read: a pending request past its expiry is EXPIRED.
func (s *Service) view(m Mandate) Mandate {
	if m.Status == Pending && !m.ExpiresAt.IsZero() && !s.now().Before(m.ExpiresAt) {
		m.Status = Expired
	}
	return m
}

func (s *Service) send(ctx context.Context, kind string, body []byte, err error) error {
	if err != nil {
		return err
	}
	if _, err := s.bank.Send(ctx, body); err != nil {
		slog.WarnContext(ctx, "send pain message", "kind", kind, "err", err)
		return err
	}
	return nil
}

// HandleMessage reads the pain.*, camt.055 and camt.029 of the stream (payment.MessageHandler). A message it cannot read is skipped.
func (s *Service) HandleMessage(ctx context.Context, kind string, m pix.Message) (bool, error) {
	var err error
	switch kind {
	case pix.KindPain009:
		var list []pix.Mandate
		if list, err = pix.ParsePain009(m.Body); err == nil {
			for _, r := range list {
				if err := s.OnRequest(ctx, r); err != nil {
					return true, err
				}
			}
		}
	case pix.KindPain011:
		var list []pix.MandateCancellation
		if list, err = pix.ParsePain011(m.Body); err == nil {
			for _, c := range list {
				handle := s.OnCancellation
				if s.receives(c.Mandate) {
					handle = s.receiver.OnCancellation
				}
				if err := handle(ctx, c); err != nil {
					return true, err
				}
			}
		}
	case pix.KindPain012:
		var list []pix.MandateReport
		if list, err = pix.ParsePain012(m.Body); err == nil {
			for _, r := range list {
				handle := s.OnReport
				if s.receives(r.Mandate) {
					handle = s.receiver.OnReport
				}
				if err := handle(ctx, r); err != nil {
					return true, err
				}
			}
		}
	case pix.KindPain013:
		var list []pix.Instruction
		if list, err = pix.ParsePain013(m.Body); err == nil {
			for _, in := range list {
				if err := s.OnInstruction(ctx, in); err != nil {
					return true, err
				}
			}
		}
	case pix.KindCamt055:
		var r pix.CancellationRequest
		if r, err = pix.ParseCamt055(m.Body); err == nil {
			if err := s.OnCancellationRequest(ctx, r); err != nil {
				return true, err
			}
		}
	case pix.KindCamt029:
		var r pix.CancellationAnswer
		if r, err = pix.ParseCamt029(m.Body); err == nil {
			if err := s.OnCancellationAnswer(ctx, r); err != nil {
				return true, err
			}
		}
	case pix.KindPain014:
		if s.receiver == nil {
			slog.WarnContext(ctx, "skip pain.014: the wallet sends no charges", "resource", m.ResourceID)
			break
		}
		var list []pix.InstructionStatus
		if list, err = pix.ParsePain014(m.Body); err == nil {
			for _, st := range list {
				if err := s.receiver.OnInstructionStatus(ctx, st); err != nil {
					return true, err
				}
			}
		}
	default:
		return false, nil
	}
	if err != nil {
		slog.ErrorContext(ctx, "skip bad Pix Automático message", "kind", kind, "resource", m.ResourceID, "err", err)
	}
	return true, nil
}
