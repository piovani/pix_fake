package grpcapi

import (
	"context"
	"errors"

	"pixfake/wallet/internal/med"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/schedule"
)

// OwnerPayments is what the owner lookup needs from the payment module.
type OwnerPayments interface {
	Get(ctx context.Context, id string) (payment.Payment, error)
	ResolutionAccount(ctx context.Context, id string) (string, error)
}

// OwnerSchedules is what the owner lookup needs from the schedule module.
type OwnerSchedules interface {
	Get(ctx context.Context, id string) (schedule.Schedule, error)
	OccurrenceAccount(ctx context.Context, occurrenceID string) (string, error)
}

// OwnerContests is what the owner lookup needs from the med module.
type OwnerContests interface {
	GetContest(ctx context.Context, id string) (med.Contest, error)
}

type owners struct {
	payments  OwnerPayments
	contests  OwnerContests
	schedules OwnerSchedules
}

// NewOwners finds the account that an object of the payment, med and schedule modules belongs to.
func NewOwners(p OwnerPayments, c OwnerContests, s OwnerSchedules) Owners {
	return &owners{payments: p, contests: c, schedules: s}
}

func (o *owners) OwnerOf(ctx context.Context, kind ObjectKind, id string) (string, error) {
	var (
		account string
		err     error
	)
	switch kind {
	case PaymentObject:
		var p payment.Payment
		p, err = o.payments.Get(ctx, id)
		account = p.AccountID
	case ResolutionObject:
		account, err = o.payments.ResolutionAccount(ctx, id)
	case ContestObject:
		var c med.Contest
		c, err = o.contests.GetContest(ctx, id)
		account = c.AccountID
	case ScheduleObject:
		var s schedule.Schedule
		s, err = o.schedules.Get(ctx, id)
		account = s.AccountID
	case OccurrenceObject:
		account, err = o.schedules.OccurrenceAccount(ctx, id)
	default:
		return "", ErrUnknownObject
	}
	switch {
	case errors.Is(err, payment.ErrPaymentNotFound), errors.Is(err, payment.ErrResolutionNotFound),
		errors.Is(err, payment.ErrInvalid), errors.Is(err, med.ErrContestNotFound), errors.Is(err, med.ErrInvalid),
		errors.Is(err, schedule.ErrNotFound), errors.Is(err, schedule.ErrInvalid):
		return "", ErrUnknownObject
	case err != nil:
		return "", err
	case account == "":
		return "", ErrUnknownObject
	}
	return account, nil
}
