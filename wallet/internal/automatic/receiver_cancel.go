package automatic

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"pixfake/wallet/internal/pix"
)

var _ ChargeReceiver = (*Receiver)(nil)

// CancelCharge has the customer cancel a charge not yet paid: the payer's PSP is asked (camt.055 SLCR), up to
// CancellationDeadline, and the charge stays as it is until it accepts (CancellationAnswered).
func (s *Receiver) CancelCharge(ctx context.Context, accountID, txID string) (RecurringCharge, error) {
	c, err := s.Charge(ctx, accountID, txID)
	if err != nil {
		return RecurringCharge{}, err
	}
	var try Attempt
	for _, a := range c.Attempts {
		if a.Status == TryRequested || a.Status == TryScheduled {
			try = a
		}
	}
	if (c.Status != ChargeCreated && c.Status != ChargeActive) || try.EndToEndID == "" {
		return c, fmt.Errorf("%w: the charge is %s", ErrStatus, c.Status)
	}
	rec, _, err := s.Recurrence(ctx, accountID, c.RecurrenceID)
	if err != nil {
		return c, err
	}
	date, err := time.Parse(time.DateOnly, try.Date)
	if err != nil {
		return c, err
	}
	if s.cancels == nil {
		return c, errors.New("automatic: nothing to send the cancellation with")
	}
	answer, err := s.cancels.RequestCancellation(ctx, ChargeCancellation{
		PayerISPB: rec.PayerISPB, EndToEndID: try.EndToEndID, TxID: c.TxID, ReceiverTaxID: c.Receiver.TaxID, Date: date,
	})
	if err != nil {
		return c, err
	}
	if err := s.CancellationAnswered(ctx, answer); err != nil {
		return c, err
	}
	return s.Charge(ctx, accountID, txID)
}

// PayerCancelled records a charge the payer's PSP cancelled (camt.055), or returns the camt.029 code that rejects it.
func (s *Receiver) PayerCancelled(ctx context.Context, r pix.CancellationRequest) (string, error) {
	c, found, err := s.store.ChargeByEndToEnd(ctx, r.EndToEndID)
	if err != nil || !found {
		return "FF08", err
	}
	rec, found, err := s.store.Recurrence(ctx, c.RecurrenceID)
	switch {
	case err != nil:
		return "", err
	case !found:
		return "FF08", nil
	case rec.PayerISPB != r.From:
		return "DENC", nil
	case c.TxID != r.TxID:
		return "CH16", nil
	}
	if paid, err := s.paid(ctx, c); err != nil {
		return "", err
	} else if paid {
		return "PRJL", nil
	}
	by := ByPayerPSP
	if r.Reason == CancelByPayerRequest {
		by = ByPayer
	}
	return "", s.closeCharge(ctx, c.TxID, &Closing{By: by, Code: r.Reason, Detail: describe(r.Reason)})
}

// CancellationAnswered cancels the charge whose cancellation the payer's PSP accepted.
func (s *Receiver) CancellationAnswered(ctx context.Context, x Cancellation) error {
	if x.Status != CancellationAccepted {
		if x.Status == CancellationRejected {
			slog.InfoContext(ctx, "the payer's PSP kept a charge", "end_to_end_id", x.EndToEndID, "reason", x.Rejection)
		}
		return nil
	}
	c, found, err := s.store.ChargeByEndToEnd(ctx, x.EndToEndID)
	if err != nil || !found {
		return err
	}
	return s.closeCharge(ctx, c.TxID, &Closing{By: ByReceiver, Code: x.Reason, Detail: describe(x.Reason)})
}

// closeCharge cancels a charge still open; any other is left as it is.
func (s *Receiver) closeCharge(ctx context.Context, txID string, why *Closing) error {
	_, err := s.store.UpdateCharge(ctx, txID, func(c *RecurringCharge) bool {
		if c.Status != ChargeCreated && c.Status != ChargeActive {
			return false
		}
		s.markCancelled(c, why)
		return true
	})
	return err
}
