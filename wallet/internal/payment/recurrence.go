package payment

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"pixfake/wallet/internal/brcode"
)

// ErrRecurrenceUnavailable is a recurrence that can no longer be authorized, or not by this account.
var ErrRecurrenceUnavailable = errors.New("payment: recurrence not available for authorization")

// Journeys of authorization of the Pix Automático that start at a composite QR code (Manual de Padrões para Iniciação
// do Pix 2.10.0, section 3.3).
const (
	JourneyAuthorize    = 2 // authorization only
	JourneyPayAndAccept = 3 // authorization and the immediate payment together
	JourneyPayThenOffer = 4 // a payment, then the offer of the authorization
)

// RecurrenceRead asks for the offer of the recurrence at Location, read along the QR code of an account.
type RecurrenceRead struct {
	AccountID    string
	Location     string
	Journey      int
	ResolutionID string // of the payment of journeys 3 and 4
	AmountCents  int64  // the amount the code sets for that payment; 0 lets the payer choose
}

// RecurrenceOffer is the recurrence a composite QR code offers the payer, accepted with
// AutomaticService.AcceptRecurrenceOffer.
type RecurrenceOffer struct {
	ID            string
	Journey       int
	RecurrenceID  string // idRec
	ReceiverName  string
	ReceiverTaxID string
	ReceiverISPB  string
	Frequency     string // WEEK, MNTH, QURT, MIAN, YEAR
	FirstDate     string
	FinalDate     string
	AmountCents   int64 // fixed amount of each charge; 0 when it varies
	FloorCents    int64 // the lowest maximum the payer may set
	Contract      string
	Description   string
	DebtorName    string
	DebtorTaxID   string
	Retries       bool
	ExpiresAt     time.Time // of the offer
}

// Recurrences reads and records the recurrences offered by composite QR codes (package automatic).
type Recurrences interface {
	OfferRecurrence(ctx context.Context, in RecurrenceRead) (RecurrenceOffer, error)
}

// WithRecurrences lets the wallet take composite QR codes; without it those that need the recurrence are
// ErrQRCodeUnsupported.
func (s *Service) WithRecurrences(r Recurrences) *Service {
	s.recurrences = r
	return s
}

// resolveComposite reads a composite QR code. Without a payment (journey 2) the resolution has no id: only the receiver
// and the offer. With an immediate charge (journey 3) an error at either location fails the whole; with a static code or
// a charge with a due date (journey 4) an error at the recurrence leaves a plain payment (section 3.3.2).
func (s *Service) resolveComposite(ctx context.Context, accountID string, code brcode.Code) (QRResolution, error) {
	journey := JourneyAuthorize
	switch {
	case code.Dynamic() && !dueDate(code.URL):
		journey = JourneyPayAndAccept
	case code.Dynamic() || code.Key != "":
		journey = JourneyPayThenOffer
	}

	var out QRResolution
	var err error
	if journey != JourneyAuthorize {
		plain := code
		plain.RecURL = ""
		if out, err = s.resolveCode(ctx, accountID, plain); err != nil {
			return QRResolution{}, err
		}
		if journey == JourneyPayAndAccept && out.Withdrawal != nil {
			return QRResolution{}, fmt.Errorf("%w: a composite code takes no Pix Saque or Troco", ErrQRCodeInvalid)
		}
	}

	offer, err := s.offer(ctx, code, RecurrenceRead{
		AccountID: accountID, Location: code.RecURL, Journey: journey, ResolutionID: out.ID, AmountCents: out.AmountCents,
	})
	switch {
	case err != nil && journey == JourneyPayThenOffer:
		slog.WarnContext(ctx, "recurrence of a composite code not offered", "err", err)
		return out, nil
	case err != nil:
		return QRResolution{}, err
	}
	out.Recurrence = &offer
	if journey == JourneyAuthorize {
		out.AccountID = accountID
		out.Payee = Payee{Name: offer.ReceiverName, TaxID: offer.ReceiverTaxID, Participant: offer.ReceiverISPB}
	}
	return out, nil
}

func (s *Service) offer(ctx context.Context, code brcode.Code, in RecurrenceRead) (RecurrenceOffer, error) {
	if s.recurrences == nil {
		return RecurrenceOffer{}, fmt.Errorf("%w: composite QR codes", ErrQRCodeUnsupported)
	}
	// the two locations must be of the same PSP (section 2.8.3)
	host := func(location string) string { h, _, _ := strings.Cut(location, "/"); return h }
	if code.Dynamic() && !strings.EqualFold(host(code.URL), host(code.RecURL)) {
		return RecurrenceOffer{}, fmt.Errorf("%w: the two locations are of different hosts", ErrQRCodeInvalid)
	}
	return s.recurrences.OfferRecurrence(ctx, in)
}

// PaymentOfResolution is the payment made with a resolution, if any.
func (s *Service) PaymentOfResolution(ctx context.Context, resolutionID string) (Payment, bool, error) {
	return s.store.ByResolution(ctx, resolutionID)
}
