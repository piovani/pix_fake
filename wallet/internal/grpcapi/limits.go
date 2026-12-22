package grpcapi

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/ledger"
)

// PayerLimits is what the account service needs, on top of Ledger, for the limits.
type PayerLimits interface {
	Limits(ctx context.Context, accountID string) (ledger.Limits, []ledger.PendingLimit, error)
	SetLimit(ctx context.Context, accountID string, kind ledger.LimitKind, cents int64) error
}

func (s *accountService) limits() (PayerLimits, error) {
	l, ok := s.ledger.(PayerLimits)
	if !ok {
		return nil, status.Error(codes.Unimplemented, "limits are not available")
	}
	return l, nil
}

func (s *accountService) GetLimits(ctx context.Context, req *walletv1.GetLimitsRequest) (*walletv1.GetLimitsResponse, error) {
	l, err := s.limits()
	if err != nil {
		return nil, err
	}
	return limitsOf(ctx, l, req.GetAccountId())
}

func (s *accountService) SetLimits(ctx context.Context, req *walletv1.SetLimitsRequest) (*walletv1.GetLimitsResponse, error) {
	l, err := s.limits()
	if err != nil {
		return nil, err
	}
	changes := []struct {
		kind  ledger.LimitKind
		cents *int64
	}{{ledger.LimitPerTransaction, req.PerTransactionCents}, {ledger.LimitDaily, req.DailyCents}, {ledger.LimitNight, req.NightCents}}
	for _, c := range changes { // all checked first, so a bad value changes nothing
		if c.cents != nil && *c.cents < 0 {
			return nil, status.Error(codes.InvalidArgument, "a limit cannot be negative")
		}
	}
	for _, c := range changes {
		if c.cents == nil {
			continue
		}
		if err := l.SetLimit(ctx, req.GetAccountId(), c.kind, *c.cents); err != nil {
			return nil, limitError(err)
		}
	}
	return limitsOf(ctx, l, req.GetAccountId())
}

func limitsOf(ctx context.Context, l PayerLimits, accountID string) (*walletv1.GetLimitsResponse, error) {
	limits, pending, err := l.Limits(ctx, accountID)
	if err != nil {
		return nil, limitError(err)
	}
	res := &walletv1.GetLimitsResponse{Limits: &walletv1.Limits{
		PerTransactionCents: limits.PerTransaction, DailyCents: limits.Daily, NightCents: limits.Night}}
	for _, p := range pending {
		res.Pending = append(res.Pending, &walletv1.PendingLimit{Kind: string(p.Kind), Cents: p.Cents, EffectiveAt: timestamppb.New(p.EffectiveAt)})
	}
	return res, nil
}

func limitError(err error) error {
	if errors.Is(err, ledger.ErrAccountNotFound) {
		return status.Error(codes.NotFound, "account not found")
	}
	slog.Error("limits", "err", err)
	return status.Error(codes.Internal, "internal error")
}
