package automatic

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/schedule"
)

// The cancellation of one charge not yet settled (camt.055, answered with a camt.029; Manual de Fluxos 5.2.3 and 5.2.4).
// The payer's PSP cancels first and informs the receiver's; the receiver's PSP asks and waits for the answer.

// ErrDeadline refuses a cancellation asked too late.
var ErrDeadline = errors.New("automatic: too late to cancel the charge")

type CancellationStatus string

const (
	CancellationPending  CancellationStatus = "PENDING" // not decided, or not answered yet
	CancellationAccepted CancellationStatus = "ACCEPTED"
	CancellationRejected CancellationStatus = "REJECTED"
)

// Sides that start a cancellation.
const (
	InitiatorPayer    = "PAYER"
	InitiatorReceiver = "RECEIVER"
)

// Reasons of a camt.055.
const (
	CancelByPayerRequest    = "SLBD"
	CancelByReceiverRequest = "SLCR"
	CancelMandateEnded      = "CCLD" // payer's PSP only
	cancelAccountClosed     = "ACCT"
	cancelAccountBlocked    = "BLCK"
	cancelOther             = "OTHR"
)

// Cancellation is a camt.055 the wallet sent or got, and its outcome.
type Cancellation struct {
	ID           string // idCancelamentoAgendamento
	EndToEndID   string
	TxID         string
	Initiator    string // InitiatorPayer or InitiatorReceiver
	Sent         bool   // the wallet asked: the camt.029 comes from Counterparty
	Counterparty string // ISPB of the other PSP
	Originator   string // CPF or CNPJ
	Reason       string
	Status       CancellationStatus
	Rejection    string // camt.029 code
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ChargeReceiver is the wallet as the receiver's PSP of a charge, when it acts as one. Both methods must be safe to
// repeat.
type ChargeReceiver interface {
	// PayerCancelled records that the payer's PSP cancelled a charge the wallet sent. It returns "" to confirm it, or
	// the camt.029 code that rejects it (FF08 unknown charge, PRJL already paid, CH16 another txid...).
	PayerCancelled(ctx context.Context, r pix.CancellationRequest) (rejection string, err error)
	// CancellationAnswered tells the outcome of a RequestCancellation.
	CancellationAnswered(ctx context.Context, c Cancellation) error
}

// WithChargeReceiver has r take the cancellations of the charges the wallet sends as the receiver's PSP.
func (s *Service) WithChargeReceiver(r ChargeReceiver) *Service {
	s.charges = r
	return s
}

// CancellationDeadline is the last moment the payer's PSP takes a receiver's cancellation of a charge due on date: 22:00
// of the day before, in Brasília.
func CancellationDeadline(date time.Time) time.Time {
	loc, err := time.LoadLocation(schedule.Zone)
	if err != nil {
		panic(err) // embedded by time/tzdata
	}
	return time.Date(date.Year(), date.Month(), date.Day()-1, 22, 0, 0, 0, loc)
}

// CancelCharge has the customer cancel one scheduled charge, up to the day before its date and never a new try after the
// due date (NTAG): the debit is cancelled at once and the receiver's PSP is told (camt.055 SLBD). Repeating it sends
// the message again while it has no answer.
func (s *Service) CancelCharge(ctx context.Context, accountID, id, endToEndID string) (Instruction, error) {
	m, err := s.Get(ctx, accountID, id)
	if err != nil {
		return Instruction{}, err
	}
	in, found, err := s.store.Instruction(ctx, endToEndID)
	if err != nil {
		return Instruction{}, err
	}
	if !found || in.MandateID != m.ID {
		return Instruction{}, ErrChargeNotFound
	}
	c, asked, err := s.payerCancellation(ctx, endToEndID)
	if err != nil {
		return Instruction{}, err
	}
	switch {
	case asked && in.Status == Dropped:
		return in, s.sendCancellation(ctx, c)
	case in.Status != Scheduled || in.PaymentID != "":
		return in, ErrStatus
	case !asked && (in.Purpose == pix.PurposeRetry || !s.today().Before(in.Date)):
		return in, ErrDeadline
	}
	if err := s.dropOccurrence(ctx, in); errors.Is(err, schedule.ErrNotCancellable) {
		return in, ErrStatus
	} else if err != nil {
		return in, err
	}
	if !asked {
		if c, err = s.newPayerCancellation(ctx, m, in, CancelByPayerRequest); err != nil {
			return in, err
		}
	}
	if in, err = s.drop(ctx, in.EndToEndID, c.Reason); err != nil {
		return in, err
	}
	return in, s.sendCancellation(ctx, c)
}

func (s *Service) dropOccurrence(ctx context.Context, in Instruction) error {
	if in.OccurrenceID == "" {
		return nil
	}
	_, err := s.schedules.CancelOccurrence(ctx, in.OccurrenceID)
	return err
}

func (s *Service) drop(ctx context.Context, endToEndID, reason string) (Instruction, error) {
	return s.store.UpdateInstruction(ctx, endToEndID, func(i *Instruction) bool {
		if i.Status != Scheduled || i.PaymentID != "" {
			return false
		}
		i.Status, i.Reason, i.UpdatedAt = Dropped, reason, s.now()
		return true
	})
}

// payerCancellation finds the camt.055 the wallet already made, as the payer's PSP, for a charge.
func (s *Service) payerCancellation(ctx context.Context, endToEndID string) (Cancellation, bool, error) {
	list, err := s.store.Cancellations(ctx, endToEndID)
	if err != nil {
		return Cancellation{}, false, err
	}
	for _, c := range list {
		if c.Sent && c.Initiator == InitiatorPayer {
			return c, true, nil
		}
	}
	return Cancellation{}, false, nil
}

func (s *Service) newPayerCancellation(ctx context.Context, m Mandate, in Instruction, reason string) (Cancellation, error) {
	id, err := pix.NewCancellationID(s.ispb, s.now())
	if err != nil {
		return Cancellation{}, err
	}
	c, _, err := s.store.CreateCancellation(ctx, Cancellation{
		ID: id, EndToEndID: in.EndToEndID, TxID: in.TxID, Initiator: InitiatorPayer, Sent: true, Counterparty: in.Receiver.ISPB,
		Originator: m.PayerTaxID, Reason: reason, Status: CancellationPending, CreatedAt: s.now(), UpdatedAt: s.now(),
	})
	return c, err
}

// sendCancellation sends the camt.055 of a cancellation the wallet asked for and has no answer to. Between customers of
// the wallet nothing goes through the SPI.
func (s *Service) sendCancellation(ctx context.Context, c Cancellation) error {
	if c.Status != CancellationPending {
		return nil
	}
	r := pix.CancellationRequest{
		ID: c.ID, TxID: c.TxID, EndToEndID: c.EndToEndID, Originator: c.Originator, Reason: c.Reason,
		FromPayer: c.Initiator == InitiatorPayer, From: s.ispb, To: c.Counterparty, At: c.CreatedAt,
	}
	if c.Counterparty == s.ispb {
		var rejection string
		var err error
		if r.FromPayer {
			rejection, err = s.payerCancelled(ctx, r)
		} else {
			rejection, err = s.decideCancellation(ctx, r, c.CreatedAt)
		}
		if err != nil {
			return err
		}
		return s.settleCancellation(ctx, c.ID, rejection)
	}
	_, body, err := pix.NewCamt055(s.ispb, r, s.now())
	if err != nil {
		return err
	}
	if err := s.send(ctx, pix.KindCamt055, body, nil); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}

// ChargeCancellation is what the wallet, as the receiver's PSP, knows of a charge it sent (pain.013).
type ChargeCancellation struct {
	PayerISPB     string
	EndToEndID    string
	TxID          string
	ReceiverTaxID string
	Date          time.Time // due date of the charge, midnight UTC
	Reason        string    // SLCR when empty; ACCT, BLCK or OTHR
}

// RequestCancellation asks the payer's PSP to cancel a charge the wallet sent (camt.055), up to CancellationDeadline.
// The charge stays as it is until the answer, given to ChargeReceiver.CancellationAnswered. Asking again while there
// is no answer sends the same request; after an acceptance it returns it.
func (s *Service) RequestCancellation(ctx context.Context, in ChargeCancellation) (Cancellation, error) {
	if in.Reason == "" {
		in.Reason = CancelByReceiverRequest
	}
	switch in.Reason {
	case CancelByReceiverRequest, cancelAccountClosed, cancelAccountBlocked, cancelOther:
	default:
		return Cancellation{}, fmt.Errorf("%w: reason %q", ErrInvalid, in.Reason)
	}
	if in.PayerISPB == "" || in.EndToEndID == "" || in.TxID == "" || in.ReceiverTaxID == "" || in.Date.IsZero() {
		return Cancellation{}, fmt.Errorf("%w: payer ISPB, EndToEndId, txid, receiver CPF/CNPJ and date required", ErrInvalid)
	}
	list, err := s.store.Cancellations(ctx, in.EndToEndID)
	if err != nil {
		return Cancellation{}, err
	}
	var c Cancellation
	for _, x := range list {
		if x.Sent && x.Initiator == InitiatorReceiver && x.Status != CancellationRejected {
			c = x
		}
	}
	if c.ID == "" {
		if s.now().After(CancellationDeadline(in.Date)) {
			return Cancellation{}, ErrDeadline
		}
		id, err := pix.NewCancellationID(s.ispb, s.now())
		if err != nil {
			return Cancellation{}, err
		}
		if c, _, err = s.store.CreateCancellation(ctx, Cancellation{
			ID: id, EndToEndID: in.EndToEndID, TxID: in.TxID, Initiator: InitiatorReceiver, Sent: true, Counterparty: in.PayerISPB,
			Originator: in.ReceiverTaxID, Reason: in.Reason, Status: CancellationPending, CreatedAt: s.now(), UpdatedAt: s.now(),
		}); err != nil {
			return Cancellation{}, err
		}
	}
	if err := s.sendCancellation(ctx, c); err != nil {
		return c, err
	}
	c, _, err = s.store.Cancellation(ctx, c.ID)
	return c, err
}

// OnCancellationRequest handles a camt.055: a receiver's request is applied to the scheduled payment, a payer's notice
// goes to the ChargeReceiver; both are answered with a camt.029. The same request again gets the same answer.
func (s *Service) OnCancellationRequest(ctx context.Context, r pix.CancellationRequest) error {
	if r.To != s.ispb {
		return nil
	}
	initiator := InitiatorReceiver
	if r.FromPayer {
		initiator = InitiatorPayer
	}
	c, _, err := s.store.CreateCancellation(ctx, Cancellation{
		ID: r.ID, EndToEndID: r.EndToEndID, TxID: r.TxID, Initiator: initiator, Counterparty: r.From, Originator: r.Originator,
		Reason: r.Reason, Status: CancellationPending, CreatedAt: s.now(), UpdatedAt: s.now(),
	})
	if err != nil {
		return err
	}
	if c.Sent || c.Counterparty != r.From || c.EndToEndID != r.EndToEndID {
		slog.WarnContext(ctx, "camt.055 reuses a cancellation id", "id", r.ID, "from", r.From)
		return nil
	}
	if c.Status == CancellationPending {
		var rejection string
		if r.FromPayer {
			rejection, err = s.payerCancelled(ctx, r)
		} else {
			// the deadline counts from when it first arrived, not from a redelivery
			rejection, err = s.decideCancellation(ctx, r, c.CreatedAt)
		}
		if err != nil {
			return err
		}
		if err := s.settleCancellation(ctx, c.ID, rejection); err != nil {
			return err
		}
		if c, _, err = s.store.Cancellation(ctx, c.ID); err != nil {
			return err
		}
	}
	_, body, err := pix.NewCamt029(s.ispb, pix.CancellationAnswer{
		ID: c.ID, TxID: c.TxID, EndToEndID: c.EndToEndID, Rejection: c.Rejection, To: c.Counterparty, At: c.UpdatedAt,
	}, s.now())
	return s.send(ctx, pix.KindCamt029, body, err)
}

func (s *Service) payerCancelled(ctx context.Context, r pix.CancellationRequest) (string, error) {
	if s.charges == nil {
		return "FF08", nil // the wallet sent no such charge
	}
	return s.charges.PayerCancelled(ctx, r)
}

// decideCancellation cancels the scheduled payment a receiver's request names, or returns the code that rejects it.
func (s *Service) decideCancellation(ctx context.Context, r pix.CancellationRequest, receivedAt time.Time) (string, error) {
	in, found, err := s.store.Instruction(ctx, r.EndToEndID)
	switch {
	case err != nil:
		return "", err
	case !found:
		return "FF08", nil
	case in.Receiver.ISPB != r.From:
		return "CRNC", nil
	case in.TxID != r.TxID:
		return "CH16", nil
	case in.Status == Paid:
		return "PRJL", nil
	case in.Status != Scheduled:
		return "", nil // nothing left to debit
	case in.PaymentID != "":
		return "PRJL", nil
	case receivedAt.After(CancellationDeadline(in.Date)):
		return "FBRD", nil
	}
	if err := s.dropOccurrence(ctx, in); errors.Is(err, schedule.ErrNotCancellable) {
		return "PRJL", nil
	} else if err != nil {
		return "", err
	}
	in, err = s.drop(ctx, in.EndToEndID, r.Reason)
	if err != nil {
		return "", err
	}
	if in.Status != Dropped {
		return "PRJL", nil
	}
	return "", nil
}

// settleCancellation records the outcome of a cancellation and tells the ChargeReceiver of one it asked for.
func (s *Service) settleCancellation(ctx context.Context, id, rejection string) error {
	c, err := s.store.UpdateCancellation(ctx, id, func(c *Cancellation) bool {
		if c.Status != CancellationPending {
			return false
		}
		c.Status, c.Rejection, c.UpdatedAt = CancellationAccepted, rejection, s.now()
		if rejection != "" {
			c.Status = CancellationRejected
		}
		return true
	})
	if err != nil {
		return err
	}
	if c.Sent && c.Initiator == InitiatorReceiver && s.charges != nil {
		return s.charges.CancellationAnswered(ctx, c)
	}
	return nil
}

// OnCancellationAnswer handles the camt.029 of a camt.055 of the wallet.
func (s *Service) OnCancellationAnswer(ctx context.Context, a pix.CancellationAnswer) error {
	if a.To != s.ispb {
		return nil
	}
	c, found, err := s.store.Cancellation(ctx, a.ID)
	if err != nil {
		return err
	}
	if !found || !c.Sent || c.Counterparty != a.From {
		slog.WarnContext(ctx, "camt.029 of an unknown cancellation", "id", a.ID, "from", a.From)
		return nil
	}
	if a.Rejection != "" {
		slog.WarnContext(ctx, "cancellation of a charge rejected", "id", a.ID, "end_to_end_id", c.EndToEndID, "reason", a.Rejection)
	}
	return s.settleCancellation(ctx, a.ID, a.Rejection)
}

// informMandateEnded tells the receiver's PSP of the charges dropped with their authorization (camt.055 CCLD).
func (s *Service) informMandateEnded(ctx context.Context, instructions []Instruction) error {
	for _, in := range instructions {
		c, asked, err := s.payerCancellation(ctx, in.EndToEndID)
		if err != nil {
			return err
		}
		if asked && c.Reason == CancelMandateEnded {
			if err := s.sendCancellation(ctx, c); err != nil {
				return err
			}
		}
	}
	return nil
}
