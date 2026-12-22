package grpcapi

import (
	"context"
	"log/slog"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/platform/clock"
)

type clockService struct {
	walletv1.UnimplementedClockServiceServer
	save func(context.Context, time.Duration) error
}

// RegisterClock serves wallet.v1.ClockService; save makes every process follow the offset.
func RegisterClock(s *grpc.Server, save func(context.Context, time.Duration) error) {
	walletv1.RegisterClockServiceServer(s, &clockService{save: save})
}

// The clock is everybody's, so a customer cannot move it.
func operatorOnly(ctx context.Context) error {
	if actor, operator, certified := actorOf(ctx); !operator && (actor != "" || certified) {
		return status.Error(codes.PermissionDenied, "only an operator")
	}
	return nil
}

func (s *clockService) GetClock(ctx context.Context, _ *walletv1.GetClockRequest) (*walletv1.GetClockResponse, error) {
	if err := operatorOnly(ctx); err != nil {
		return nil, err
	}
	return &walletv1.GetClockResponse{Now: timestamppb.New(clock.Now()), OffsetSeconds: int64(clock.Offset().Seconds())}, nil
}

func (s *clockService) SetClock(ctx context.Context, req *walletv1.SetClockRequest) (*walletv1.SetClockResponse, error) {
	if err := operatorOnly(ctx); err != nil {
		return nil, err
	}
	d := time.Duration(req.GetOffsetSeconds()) * time.Second
	if i := req.GetInstant(); i != nil {
		d = time.Until(i.AsTime())
	}
	if err := s.save(ctx, d); err != nil {
		slog.ErrorContext(ctx, "set the clock", "err", err)
		return nil, status.Error(codes.Internal, "internal error")
	}
	return &walletv1.SetClockResponse{Now: timestamppb.New(clock.Now())}, nil
}
