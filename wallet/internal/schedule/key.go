package schedule

import (
	"context"
	"errors"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
)

// KeyPayments is what the KindKey executor needs from the payment module: the path of CreatePayment.
type KeyPayments interface {
	ResolveKey(ctx context.Context, accountID, key string) (payment.Resolution, error)
	Pay(ctx context.Context, in payment.PayInput) (payment.Payment, error)
}

// PayKey executes the occurrences of KindKey: resolves the key on the day and pays it. The resolution is recorded
// before paying, and one resolution makes at most one payment, so a run cut short gives back the same payment.
func PayKey(payments KeyPayments) Executor {
	return ExecutorFunc(func(ctx context.Context, run Run) (string, error) {
		in := payment.PayInput{AmountCents: run.Occurrence.AmountCents, Message: run.Schedule.Message, AcknowledgeRisk: true} // confirmed when scheduled
		if run.Occurrence.Progress != "" {
			in.ResolutionID = run.Occurrence.Progress
			p, err := payments.Pay(ctx, in)
			if err == nil {
				return p.ID, nil
			}
			// expired with no payment made, or its money released by the sweep of orphans: resolve again
			if !errors.Is(err, payment.ErrResolutionNotFound) {
				return "", keyFailure(err)
			}
		}
		res, err := payments.ResolveKey(ctx, run.Schedule.AccountID, run.Schedule.Key)
		if err != nil {
			return "", keyFailure(err)
		}
		if err := run.Checkpoint(ctx, res.ID); err != nil {
			return "", err
		}
		in.ResolutionID = res.ID
		p, err := payments.Pay(ctx, in)
		if err != nil {
			return "", keyFailure(err)
		}
		return p.ID, nil
	})
}

func keyFailure(err error) error {
	switch {
	case errors.Is(err, payment.ErrKeyNotFound):
		return Fail(ReasonKeyNotFound)
	case errors.Is(err, ledger.ErrInsufficientFunds):
		return Fail(ReasonInsufficientFunds)
	case errors.Is(err, payment.ErrRiskRefused):
		return Fail(ReasonRiskRefused)
	case errors.Is(err, ledger.ErrLimitExceeded):
		return Fail(ReasonLimitExceeded)
	case errors.Is(err, ledger.ErrAccountNotActive), errors.Is(err, ledger.ErrAccountNotFound):
		return Fail(ReasonAccountNotActive)
	case errors.Is(err, payment.ErrInvalid), errors.Is(err, payment.ErrKeyNotRecorded):
		return Fail(ReasonInvalid)
	}
	return err
}
