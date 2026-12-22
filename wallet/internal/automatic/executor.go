package automatic

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/schedule"
)

// Reasons a charge is not paid on its date.
const (
	ReasonMandateCancelled  = "MANDATE_CANCELLED"
	ReasonInsufficientFunds = schedule.ReasonInsufficientFunds
	ReasonAccountNotActive  = schedule.ReasonAccountNotActive
	ReasonPastDue           = "PAST_DUE" // the date went by unpaid: a new try is a new pain.013 (NTAG)
	ReasonInvalid           = schedule.ReasonInvalid
)

// Execute pays a charge on its date (schedule.Executor of Kind). The resolution is recorded before paying and there is
// one per EndToEndId, so a run cut short gives back the same payment. With the balance short it tries again later in
// the day, up to the configured number of tries.
func (s *Service) Execute(ctx context.Context, run schedule.Run) (string, error) {
	in, found, err := s.store.Instruction(ctx, run.Occurrence.ExternalID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", schedule.Fail(ReasonInvalid)
	}
	// A try waiting for balance keeps its progress: only a payment already made skips the checks.
	paid := false
	if run.Occurrence.Progress != "" {
		if _, paid, err = s.payments.PaymentOfResolution(ctx, run.Occurrence.Progress); err != nil {
			return "", err
		}
	}
	if !paid {
		m, _, err := s.store.Mandate(ctx, in.MandateID)
		if err != nil {
			return "", err
		}
		switch {
		case in.Status == Dropped:
			return "", schedule.Fail(in.Reason)
		case m.Status != Active:
			return "", s.fail(ctx, in, ReasonMandateCancelled)
		case s.today().After(in.Date):
			return "", s.fail(ctx, in, ReasonPastDue)
		}
	}
	res, err := s.payments.ResolveAutomatic(ctx, payment.AutomaticOrder{
		AccountID: in.AccountID, EndToEndID: in.EndToEndID, TxID: in.TxID, AmountCents: in.AmountCents,
		ExpiresAt: s.endOf(in.Date),
		Payee: payment.Payee{
			TaxID: in.Receiver.TaxID, Participant: in.Receiver.ISPB, Branch: in.Receiver.Branch,
			AccountNumber: in.Receiver.Account, AccountType: in.Receiver.AccountType,
		},
	})
	if err != nil {
		return "", s.failure(ctx, in, run, err)
	}
	if run.Occurrence.Progress != res.ID {
		if err := run.Checkpoint(ctx, res.ID); err != nil {
			return "", err
		}
	}
	p, err := s.payments.Pay(ctx, payment.PayInput{ResolutionID: res.ID, AmountCents: in.AmountCents, Message: in.Message, Unattended: true})
	if err != nil {
		return "", s.failure(ctx, in, run, err)
	}
	if _, err := s.store.UpdateInstruction(ctx, in.EndToEndID, func(i *Instruction) bool {
		if i.PaymentID == p.ID {
			return false
		}
		i.PaymentID, i.UpdatedAt = p.ID, s.now()
		return true
	}); err != nil {
		slog.WarnContext(ctx, "record payment of a charge", "end_to_end_id", in.EndToEndID, "err", err)
	}
	return p.ID, nil
}

// endOf is the last moment of a civil date in Brasília: the resolution of a charge lasts its due date.
func (s *Service) endOf(date time.Time) time.Time {
	return time.Date(date.Year(), date.Month(), date.Day()+1, 0, 0, 0, 0, s.loc)
}

func (s *Service) failure(ctx context.Context, in Instruction, run schedule.Run, err error) error {
	switch {
	case errors.Is(err, ledger.ErrInsufficientFunds):
		later := s.now().Add(s.retryEvery)
		if run.Occurrence.Attempts < s.retries && !s.endOf(in.Date).Before(later) {
			return schedule.RetryLater(s.retryEvery, ReasonInsufficientFunds)
		}
		return s.fail(ctx, in, ReasonInsufficientFunds)
	case errors.Is(err, payment.ErrRiskRefused):
		return s.fail(ctx, in, schedule.ReasonRiskRefused)
	case errors.Is(err, ledger.ErrLimitExceeded):
		return s.fail(ctx, in, schedule.ReasonLimitExceeded)
	case errors.Is(err, ledger.ErrAccountNotActive), errors.Is(err, ledger.ErrAccountNotFound):
		return s.fail(ctx, in, ReasonAccountNotActive)
	case errors.Is(err, payment.ErrInvalid), errors.Is(err, payment.ErrResolutionConflict):
		return s.fail(ctx, in, ReasonInvalid)
	case errors.Is(err, payment.ErrResolutionNotFound):
		return s.fail(ctx, in, ReasonPastDue) // its resolution lasted the due date
	}
	return err
}

func (s *Service) fail(ctx context.Context, in Instruction, reason string) error {
	if _, err := s.store.UpdateInstruction(ctx, in.EndToEndID, func(i *Instruction) bool {
		if i.Status != Scheduled {
			return false
		}
		i.Status, i.Reason, i.UpdatedAt = Failed, reason, s.now()
		return true
	}); err != nil {
		return err
	}
	return schedule.Fail(reason)
}

// Track follows the payments of the charges to their end: a settled one marks the charge PAID, a rejected one FAILED.
// It also finishes the offers of QR codes (TrackOffers). It returns how many it finished.
func (s *Service) Track(ctx context.Context) (int, error) {
	offers, offersErr := s.TrackOffers(ctx)
	charges, err := s.trackCharges(ctx)
	return offers + charges, errors.Join(offersErr, err)
}

func (s *Service) trackCharges(ctx context.Context) (int, error) {
	list, err := s.store.Unfinished(ctx, 100)
	if err != nil {
		return 0, err
	}
	done := 0
	for _, in := range list {
		p, err := s.payments.Get(ctx, in.PaymentID)
		if err != nil {
			return done, err
		}
		status, reason := Paid, ""
		switch p.Status {
		case payment.Settled:
		case payment.Rejected:
			status, reason = Failed, p.RejectCode
		default:
			continue
		}
		if _, err := s.store.UpdateInstruction(ctx, in.EndToEndID, func(i *Instruction) bool {
			if i.Status != Scheduled {
				return false
			}
			i.Status, i.Reason, i.UpdatedAt = status, reason, s.now()
			return true
		}); err != nil {
			return done, err
		}
		done++
	}
	return done, nil
}
