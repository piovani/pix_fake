package automatic

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
	"unicode/utf8"

	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/schedule"
)

// The journeys of authorization that start at a composite QR code (2, 3 and 4): there is no pain.009. Reading the code
// records an offer; the customer accepts it and the wallet confirms the authorization to the receiver's PSP (pain.012
// CFDB with AUT2, AUT3 or AUT4). In journey 3 the immediate payment goes first and the confirmation only once it
// settles (Manual de Fluxos 5.1.3); in journey 4 the offer is accepted after the payment (5.1.4).

var ErrOfferNotFound = errors.New("automatic: offer not found")

// OfferTTL is how long the customer has to accept what a QR code offered.
const OfferTTL = 30 * time.Minute

// ReasonNotPaid is the failure of an accepted offer of journey 3 whose payment was never made.
const ReasonNotPaid = "NOT_PAID"

type OfferStatus string

const (
	OfferOpen      OfferStatus = "OPEN"
	OfferAccepted  OfferStatus = "ACCEPTED" // by the customer; waiting for the payment, or for the SPI to take the pain.012
	OfferCompleted OfferStatus = "COMPLETED"
	OfferFailed    OfferStatus = "FAILED" // the payment of journey 3 did not happen
)

// Offer is a recurrence read at the location of a composite QR code, for one account.
type Offer struct {
	ID           string
	AccountID    string
	Journey      int
	Terms        pix.Mandate // as the location served them, without the payer
	JWS          string      // the signed payload, kept for disputes
	ResolutionID string      // of the payment of journeys 3 and 4
	ChargeCents  int64       // the amount the code sets for it; 0 lets the payer choose
	Status       OfferStatus

	// what the customer chose when accepting
	MaxCents     int64
	AmountCents  int64
	Message      string
	AuthorizedAt time.Time

	PaymentID string // journey 3
	Reason    string
	ExpiresAt time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Locations reads the recurrence of a composite QR code, signature checked.
type Locations interface {
	ReadRecurrence(ctx context.Context, location string) (pix.RecPayload, string, error)
}

// WithLocations lets the wallet read composite QR codes (payment.Recurrences).
func (s *Service) WithLocations(l Locations) *Service {
	s.locations = l
	return s
}

var _ payment.Recurrences = (*Service)(nil)

// OfferRecurrence reads the recurrence at the location and records the offer for the account.
func (s *Service) OfferRecurrence(ctx context.Context, in payment.RecurrenceRead) (payment.RecurrenceOffer, error) {
	none := payment.RecurrenceOffer{}
	if s.locations == nil {
		return none, fmt.Errorf("%w: composite QR codes", payment.ErrQRCodeUnsupported)
	}
	acct, err := s.accounts.Account(ctx, in.AccountID)
	if err != nil {
		return none, err
	}
	if _, reason, err := s.payerAccount(ctx, acct.Branch, acct.Number, acct.TaxID); err != nil {
		return none, err
	} else if reason != "" {
		return none, fmt.Errorf("%w: the account cannot be charged (%s)", payment.ErrRecurrenceUnavailable, reason)
	}
	p, token, err := s.locations.ReadRecurrence(ctx, in.Location)
	switch {
	case errors.Is(err, pix.ErrChargeNotFound):
		return none, fmt.Errorf("%w: unknown at the location", payment.ErrRecurrenceUnavailable)
	case errors.Is(err, pix.ErrChargeInvalid):
		return none, fmt.Errorf("%w: %v", payment.ErrQRCodeInvalid, err)
	case err != nil:
		return none, err
	}
	terms, err := p.Mandate()
	if err != nil {
		return none, fmt.Errorf("%w: %v", payment.ErrQRCodeInvalid, err)
	}
	if state, _ := p.State(); state != pix.RecCreated {
		return none, fmt.Errorf("%w: status %s", payment.ErrRecurrenceUnavailable, state)
	}
	switch {
	case terms.FinalDate != "" && terms.FinalDate < s.today().Format(time.DateOnly):
		return none, fmt.Errorf("%w: it ended on %s", payment.ErrRecurrenceUnavailable, terms.FinalDate)
	case terms.CreditorISPB == s.ispb:
		return none, fmt.Errorf("%w: recurrences of the wallet's own customers", payment.ErrQRCodeUnsupported)
	}
	if m, found, err := s.store.Mandate(ctx, terms.ID); err != nil {
		return none, err
	} else if found && (m.AccountID != acct.ID || m.Status != Pending) {
		return none, fmt.Errorf("%w: already %s", payment.ErrRecurrenceUnavailable, m.Status)
	}
	now := s.now()
	o, err := s.store.SaveOffer(ctx, Offer{
		AccountID: acct.ID, Journey: in.Journey, Terms: terms, JWS: token, ResolutionID: in.ResolutionID,
		ChargeCents: in.AmountCents, Status: OfferOpen, ExpiresAt: now.Add(OfferTTL), CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		return none, err
	}
	return payment.RecurrenceOffer{
		ID: o.ID, Journey: o.Journey, RecurrenceID: terms.ID, ReceiverName: terms.CreditorName,
		ReceiverTaxID: terms.CreditorTaxID, ReceiverISPB: terms.CreditorISPB, Frequency: terms.Frequency,
		FirstDate: terms.FirstDate, FinalDate: terms.FinalDate, AmountCents: terms.AmountCents, FloorCents: terms.FloorCents,
		Contract: terms.Contract, Description: terms.Description, DebtorName: terms.DebtorName,
		DebtorTaxID: terms.DebtorTaxID, Retries: terms.Retries(), ExpiresAt: o.ExpiresAt,
	}, nil
}

type AcceptOfferInput struct {
	AccountID string
	OfferID   string
	MaxCents  int64 // as in Accept
	// Journey 3 only: the amount of the immediate payment when the code lets the payer choose it, and its message.
	AmountCents int64
	Message     string
}

// Acceptance is where an accepted offer got: Mandate is zero until the authorization exists.
type Acceptance struct {
	Offer   Offer
	Mandate Mandate
}

// AcceptOffer has the customer authorize what a composite QR code offered. Journey 3 makes the immediate payment and
// leaves the offer ACCEPTED until it settles (TrackOffers confirms the authorization then). Repeating the call returns
// where it got, and finishes what an earlier one could not.
func (s *Service) AcceptOffer(ctx context.Context, in AcceptOfferInput) (Acceptance, error) {
	o, found, err := s.store.Offer(ctx, in.OfferID)
	if err != nil {
		return Acceptance{}, err
	}
	if !found || o.AccountID != in.AccountID {
		return Acceptance{}, ErrOfferNotFound
	}
	if o.Journey == payment.JourneyPayAndAccept && in.AmountCents == 0 {
		in.AmountCents = o.ChargeCents
	}
	if o.Status != OfferOpen {
		if o.MaxCents != in.MaxCents || o.AmountCents != in.AmountCents || o.Message != in.Message {
			return Acceptance{}, fmt.Errorf("%w: the offer was accepted with other data", ErrStatus)
		}
		return s.advance(ctx, o, false)
	}
	if err := s.checkAcceptance(ctx, o, in); err != nil {
		return Acceptance{}, err
	}
	changed := false
	o, err = s.store.UpdateOffer(ctx, o.ID, func(o *Offer) bool {
		if o.Status != OfferOpen {
			return false
		}
		o.Status, o.MaxCents, o.AmountCents, o.Message = OfferAccepted, in.MaxCents, in.AmountCents, in.Message
		o.AuthorizedAt, o.UpdatedAt, changed = s.now(), s.now(), true
		return true
	})
	if err != nil {
		return Acceptance{}, err
	}
	if !changed {
		return Acceptance{}, fmt.Errorf("%w: the offer was taken meanwhile", ErrStatus)
	}
	return s.advance(ctx, o, true)
}

func (s *Service) checkAcceptance(ctx context.Context, o Offer, in AcceptOfferInput) error {
	t := o.Terms
	switch {
	case !s.now().Before(o.ExpiresAt):
		return ErrExpired
	case in.MaxCents < 0 || (in.MaxCents > 0 && t.AmountCents > 0):
		return fmt.Errorf("%w: a maximum only for a recurrence of varying amount", ErrInvalid)
	case in.MaxCents > 0 && in.MaxCents < t.FloorCents:
		return fmt.Errorf("%w: the maximum must be at least %d cents, the receiver's floor", ErrInvalid, t.FloorCents)
	case o.Journey != payment.JourneyPayAndAccept && (in.AmountCents != 0 || in.Message != ""):
		return fmt.Errorf("%w: amount and message only for the immediate payment of journey 3", ErrInvalid)
	case o.Journey == payment.JourneyPayAndAccept && in.AmountCents <= 0:
		return fmt.Errorf("%w: the amount of the immediate payment is required", ErrInvalid)
	case o.Journey == payment.JourneyPayAndAccept && o.ChargeCents > 0 && in.AmountCents != o.ChargeCents:
		return fmt.Errorf("%w: the QR code sets the amount to %d cents", ErrInvalid, o.ChargeCents)
	case utf8.RuneCountInString(in.Message) > payment.MaxMessage:
		return fmt.Errorf("%w: message over %d chars", ErrInvalid, payment.MaxMessage)
	}
	acct, err := s.accounts.Account(ctx, o.AccountID)
	if err != nil {
		return err
	}
	if _, reason, err := s.payerAccount(ctx, acct.Branch, acct.Number, acct.TaxID); err != nil {
		return err
	} else if reason != "" {
		return fmt.Errorf("%w: the account cannot be charged (%s)", ErrInvalid, reason)
	}
	if m, found, err := s.store.Mandate(ctx, t.ID); err != nil {
		return err
	} else if found && (m.AccountID != o.AccountID || m.Status != Pending) {
		return fmt.Errorf("%w: the recurrence is already %s", ErrStatus, m.Status)
	}
	if o.Journey == payment.JourneyPayThenOffer {
		p, paid, err := s.payments.PaymentOfResolution(ctx, o.ResolutionID)
		if err != nil {
			return err
		}
		if !paid || p.Status == payment.Rejected {
			return fmt.Errorf("%w: pay the QR code before authorizing", ErrStatus)
		}
	}
	return nil
}

// advance takes an accepted offer as far as it can go for the customer's call, making the immediate payment of journey 3
// when there is none yet. first is the call that accepted it, which reopens it when the payment cannot be made.
func (s *Service) advance(ctx context.Context, o Offer, first bool) (Acceptance, error) {
	switch {
	case o.Status == OfferFailed:
		return Acceptance{Offer: o}, nil
	case o.Status == OfferCompleted:
		m, found, err := s.store.Mandate(ctx, o.Terms.ID)
		if err != nil || !found {
			return Acceptance{Offer: o}, err
		}
		if m.Status == Active {
			err = s.confirm(ctx, m) // repeated: confirmed again, the receiver answers the same
		}
		return Acceptance{Offer: o, Mandate: s.view(m)}, err
	case o.Journey != payment.JourneyPayAndAccept:
		return s.authorize(ctx, o, o.AuthorizedAt)
	}

	p, paid, err := s.payments.PaymentOfResolution(ctx, o.ResolutionID)
	if err != nil {
		return Acceptance{Offer: o}, err
	}
	if !paid || (p.Status == payment.Pending && !p.Submitted()) {
		p, err = s.payments.Pay(ctx, payment.PayInput{ResolutionID: o.ResolutionID, AmountCents: o.AmountCents, Message: o.Message,
			AcknowledgeRisk: true}) // the holder accepted the offer
		if err != nil {
			if first {
				s.reopen(ctx, o)
			}
			return Acceptance{Offer: o}, err
		}
	}
	return s.follow(ctx, o, p)
}

// reopen lets the customer try again when the payment could not even be made (no funds, say).
func (s *Service) reopen(ctx context.Context, o Offer) {
	ctx = context.WithoutCancel(ctx)
	if _, paid, err := s.payments.PaymentOfResolution(ctx, o.ResolutionID); err != nil || paid {
		return
	}
	if _, err := s.store.UpdateOffer(ctx, o.ID, func(o *Offer) bool {
		if o.Status != OfferAccepted || o.PaymentID != "" {
			return false
		}
		o.Status, o.UpdatedAt = OfferOpen, s.now()
		return true
	}); err != nil {
		slog.WarnContext(ctx, "reopen offer", "offer", o.ID, "err", err)
	}
}

// follow applies what became of the immediate payment of journey 3 to its offer.
func (s *Service) follow(ctx context.Context, o Offer, p payment.Payment) (Acceptance, error) {
	status, reason := o.Status, ""
	if p.Status == payment.Rejected {
		status, reason = OfferFailed, p.RejectCode
	}
	if o.PaymentID != p.ID || o.Status != status {
		var err error
		if o, err = s.store.UpdateOffer(ctx, o.ID, func(o *Offer) bool {
			if o.Status != OfferAccepted {
				return false
			}
			o.PaymentID, o.Status, o.Reason, o.UpdatedAt = p.ID, status, reason, s.now()
			return true
		}); err != nil {
			return Acceptance{Offer: o}, err
		}
	}
	if p.Status != payment.Settled || o.Status != OfferAccepted {
		return Acceptance{Offer: o}, nil
	}
	// UPDT of journey 3 is when the settlement was confirmed to the wallet
	return s.authorize(ctx, o, p.FinishedAt)
}

// authorize makes the authorization of an accepted offer and confirms it to the receiver's PSP. A request of journey 1
// still pending for the same recurrence becomes it.
func (s *Service) authorize(ctx context.Context, o Offer, updatedAt time.Time) (Acceptance, error) {
	t := o.Terms
	m, found, err := s.store.Mandate(ctx, t.ID)
	if err != nil {
		return Acceptance{Offer: o}, err
	}
	if !found || m.Status == Pending {
		acct, err := s.accounts.Account(ctx, o.AccountID)
		if err != nil {
			return Acceptance{Offer: o}, err
		}
		series, err := s.schedules.CreateSeries(ctx, schedule.SeriesInput{AccountID: o.AccountID, Kind: Kind, Reference: t.ID})
		if err != nil {
			return Acceptance{Offer: o}, err
		}
		confirmation, err := pix.NewMandateID("IS", s.ispb, s.now())
		if err != nil {
			return Acceptance{Offer: o}, err
		}
		fill := func(m *Mandate) {
			m.Status, m.MaxCents, m.ScheduleID, m.ConfirmationID = Active, o.MaxCents, series.ID, confirmation
			m.Journey, m.AuthorizedAt, m.UpdatedAt = o.Journey, o.AuthorizedAt, updatedAt
		}
		if !found {
			fresh := Mandate{
				ID: t.ID, AccountID: o.AccountID, CreditorName: t.CreditorName, CreditorTaxID: t.CreditorTaxID,
				CreditorISPB: t.CreditorISPB, PayerTaxID: acct.TaxID, PayerBranch: acct.Branch, PayerAccount: acct.Number,
				Frequency: t.Frequency, FirstDate: t.FirstDate, FinalDate: t.FinalDate, AmountCents: t.AmountCents,
				FloorCents: t.FloorCents, Contract: t.Contract, Description: t.Description, DebtorName: t.DebtorName,
				DebtorTaxID: t.DebtorTaxID, RecCreatedAt: t.At("CRTN"), Retries: t.Retries(), CreatedAt: s.now(),
			}
			fill(&fresh)
			m, _, err = s.store.CreateMandate(ctx, fresh)
		} else {
			m, err = s.store.UpdateMandate(ctx, m.ID, func(m *Mandate) bool {
				if m.Status != Pending {
					return false
				}
				fill(m)
				return true
			})
		}
		if err != nil {
			return Acceptance{Offer: o}, err
		}
		if m.ScheduleID != series.ID {
			if _, err := s.schedules.Cancel(ctx, series.ID); err != nil {
				slog.WarnContext(ctx, "cancel series of an authorization made meanwhile", "schedule", series.ID, "err", err)
			}
		}
	}
	if m.AccountID != o.AccountID {
		o, err = s.finishOffer(ctx, o, OfferFailed, "AM05")
		return Acceptance{Offer: o}, err
	}
	if m.Status == Active {
		if err := s.confirm(ctx, m); err != nil {
			return Acceptance{Offer: o, Mandate: m}, err
		}
	}
	o, err = s.finishOffer(ctx, o, OfferCompleted, "")
	return Acceptance{Offer: o, Mandate: s.view(m)}, err
}

func (s *Service) finishOffer(ctx context.Context, o Offer, status OfferStatus, reason string) (Offer, error) {
	return s.store.UpdateOffer(ctx, o.ID, func(o *Offer) bool {
		if o.Status != OfferAccepted {
			return false
		}
		o.Status, o.Reason, o.UpdatedAt = status, reason, s.now()
		return true
	})
}

// TrackOffers finishes the accepted offers: the authorization of journey 3 once its payment settles, and a pain.012 the
// SPI did not take. It returns how many it finished.
func (s *Service) TrackOffers(ctx context.Context) (int, error) {
	list, err := s.store.AcceptedOffers(ctx, 100)
	if err != nil {
		return 0, err
	}
	done := 0
	var failed []error
	for _, o := range list {
		got, err := s.track(ctx, o)
		if err != nil {
			failed = append(failed, fmt.Errorf("offer %s: %w", o.ID, err))
		} else if got.Offer.Status != OfferAccepted {
			done++
		}
	}
	return done, errors.Join(failed...)
}

func (s *Service) track(ctx context.Context, o Offer) (Acceptance, error) {
	if o.Journey != payment.JourneyPayAndAccept {
		return s.authorize(ctx, o, o.AuthorizedAt)
	}
	p, paid, err := s.payments.PaymentOfResolution(ctx, o.ResolutionID)
	if err != nil {
		return Acceptance{Offer: o}, err
	}
	if paid {
		return s.follow(ctx, o, p)
	}
	// the resolution is gone: no payment can come anymore
	if s.now().Sub(o.AuthorizedAt) > payment.ResolutionTTL {
		o, err = s.finishOffer(ctx, o, OfferFailed, ReasonNotPaid)
	}
	return Acceptance{Offer: o}, err
}
