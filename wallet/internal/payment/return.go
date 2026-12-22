package payment

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"time"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pix"
)

const returnDeadline = 90 * 24 * time.Hour

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

type ReturnInput struct {
	PaymentID   string
	AmountCents int64
	RequestID   string // UUID v4, chosen by the caller
	// Reason is the return reason: empty when the customer returns it (SL02 for a Pix Saque or Troco, MD06 for any other),
	// BE08 or FR01 when the MED does. A return of the MED takes the money even from a blocked account, the block FromBlock first.
	Reason    string
	FromBlock string // a block of the ledger (ledger.Block) to give back into the return
	// Of a return asked through the API Pix. Nature is ORIGINAL (the Pix, or the purchase of a Pix Troco), RETIRADA (the
	// cash of a Pix Saque or Troco) or empty, which takes it from the payment.
	Nature   string
	ClientID string
	Message  string // to the payer, up to 140 characters
}

var medReasons = map[string]bool{pix.ReturnReasonOperationalFlaw: true, pix.ReturnReasonFraud: true}

func customerReason(code string) bool {
	return code == pix.ReturnReasonCustomer || code == pix.ReturnReasonWithdrawal
}

// Repeating a call with the same RequestID returns the same return.
func (s *Service) Return(ctx context.Context, in ReturnInput) (Payment, error) {
	switch {
	case in.PaymentID == "":
		return Payment{}, fmt.Errorf("%w: payment required", ErrInvalid)
	case in.AmountCents <= 0:
		return Payment{}, fmt.Errorf("%w: amount must be positive", ErrInvalid)
	case !uuidV4.MatchString(in.RequestID):
		return Payment{}, fmt.Errorf("%w: request id must be uuid v4", ErrInvalid)
	case in.Reason != "" && !medReasons[in.Reason]:
		return Payment{}, fmt.Errorf("%w: return reason must be empty, BE08 or FR01", ErrInvalid)
	case in.FromBlock != "" && in.Reason == "":
		return Payment{}, fmt.Errorf("%w: only a return of the MED takes a block", ErrInvalid)
	}
	if existing, found, err := s.store.ByRequestID(ctx, in.RequestID); err != nil {
		return Payment{}, err
	} else if found {
		return s.repeatReturn(ctx, existing, in)
	}

	orig, err := s.Get(ctx, in.PaymentID)
	if err != nil {
		return Payment{}, err
	}
	if err := s.checkReturnable(orig, in.AmountCents); err != nil {
		if errors.Is(err, ErrReturnTooLarge) {
			// a call with the same request id may have used up what was left since the lookup above
			if existing, found, rerr := s.store.ByRequestID(ctx, in.RequestID); rerr == nil && found {
				return s.repeatReturn(ctx, existing, in)
			}
		}
		return Payment{}, err
	}

	reason := in.Reason
	switch {
	case reason != "":
	case orig.Withdrawal != nil:
		reason = pix.ReturnReasonWithdrawal
	default:
		reason = pix.ReturnReasonCustomer
	}

	var limit int64
	if in.Nature != "" && in.Reason == "" {
		if reason, limit, err = natureOf(orig, in.Nature); err != nil {
			return Payment{}, err
		}
		if in.AmountCents > limit {
			return Payment{}, ErrReturnTooLarge
		}
	}

	at := s.now()
	rtrID, err := pix.NewReturnID(s.ispb, at)
	if err != nil {
		return Payment{}, err
	}
	tag(ctx, orig.EndToEndID, rtrID)
	var rsv ledger.Reservation
	if customerReason(reason) {
		rsv, err = s.accounts.Reserve(ctx, orig.AccountID, in.AmountCents, in.RequestID)
	} else {
		rsv, err = s.accounts.ReserveFromBlock(ctx, orig.AccountID, in.FromBlock, in.AmountCents, in.RequestID)
	}
	if errors.Is(err, ledger.ErrReferenceConflict) {
		return Payment{}, ErrRequestConflict
	}
	if err != nil {
		return Payment{}, err
	}
	if rsv.Status != ledger.Held {
		return Payment{}, ErrRequestConflict // released by the sweep of orphans: this request id is spent
	}

	stored, created, err := s.store.InsertReturn(ctx, Payment{
		AccountID: orig.AccountID, Direction: Outbound, Type: TypeReturn, Status: Pending, AmountCents: in.AmountCents,
		EndToEndID: rtrID, ReservationID: rsv.ID, Counterparty: orig.Counterparty, OriginalPaymentID: orig.ID,
		RequestID: in.RequestID, ReturnReason: reason, CreatedAt: at,
		ClientID: in.ClientID, Message: in.Message, NatureLimitCents: limit,
	})
	if err != nil {
		if rerr := s.accounts.Release(context.WithoutCancel(ctx), rsv.ID); rerr != nil {
			slog.ErrorContext(ctx, "release after failed insert", "request_id", in.RequestID, "err", rerr)
		}
		return Payment{}, err
	}
	if !created {
		return s.repeatReturn(ctx, stored, in)
	}
	return s.submit(ctx, stored)
}

const (
	NatureOriginal   = "ORIGINAL"
	NatureWithdrawal = "RETIRADA"
)

// natureOf gives the reason code of a devolution of the nature and how much of the payment that nature covers.
func natureOf(orig Payment, nature string) (string, int64, error) {
	w := orig.Withdrawal
	switch {
	case nature == NatureOriginal && w == nil:
		return pix.ReturnReasonCustomer, orig.AmountCents, nil
	case nature == NatureOriginal && w.Change():
		return pix.ReturnReasonCustomer, w.PurchaseCents, nil
	case nature == NatureWithdrawal && w != nil:
		return pix.ReturnReasonWithdrawal, w.CashCents, nil
	}
	return "", 0, fmt.Errorf("%w: a payment of this kind has no devolution of nature %s", ErrNotReturnable, nature)
}

// ReturnsOf lists the returns of the payments, the oldest first.
func (s *Service) ReturnsOf(ctx context.Context, originalIDs ...string) ([]Payment, error) {
	if len(originalIDs) == 0 {
		return nil, nil
	}
	return s.store.ReturnsOf(ctx, originalIDs)
}

func (s *Service) checkReturnable(orig Payment, cents int64) error {
	switch {
	case orig.Direction != Inbound || orig.Type != TypePix:
		return fmt.Errorf("%w: only inbound pix payments", ErrNotReturnable)
	case orig.Status != Settled:
		return fmt.Errorf("%w: not settled", ErrNotReturnable)
	case s.now().Sub(orig.FinishedAt) > returnDeadline:
		return fmt.Errorf("%w: older than 90 days", ErrNotReturnable)
	case cents > orig.AmountCents-orig.ReturnedCents:
		return ErrReturnTooLarge
	}
	return nil
}

func (s *Service) repeatReturn(ctx context.Context, p Payment, in ReturnInput) (Payment, error) {
	sameReason := p.ReturnReason == in.Reason || (in.Reason == "" && customerReason(p.ReturnReason))
	if p.OriginalPaymentID != in.PaymentID || p.AmountCents != in.AmountCents || !sameReason {
		return Payment{}, ErrRequestConflict
	}
	if p.Status == Pending && !p.Submitted() {
		return s.submit(ctx, p)
	}
	return p, nil
}

func (s *Service) returnOrderOf(ctx context.Context, p Payment) ([]byte, error) {
	orig, found, err := s.store.ByID(ctx, p.OriginalPaymentID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("original %s of return %s missing", p.OriginalPaymentID, p.ID)
	}
	_, body, err := pix.NewPacs004(s.ispb, pix.PaymentReturn{
		ReturnID: p.EndToEndID, EndToEndID: orig.EndToEndID, AmountCents: p.AmountCents, To: orig.Counterparty.Participant,
		ReasonCode: p.ReturnReason, Message: p.Message,
	}, s.now())
	return body, err
}

// Received returns the payment the wallet received with the EndToEndId.
func (s *Service) Received(ctx context.Context, endToEndID string) (Payment, bool, error) {
	return s.store.ByEndToEnd(ctx, endToEndID, Inbound)
}
