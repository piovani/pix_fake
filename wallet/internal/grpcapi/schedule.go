package grpcapi

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/schedule"
)

// Schedules is what the API needs from the schedule module.
type Schedules interface {
	SchedulePayment(ctx context.Context, in schedule.ScheduleInput) (schedule.Schedule, error)
	Get(ctx context.Context, id string) (schedule.Schedule, error)
	List(ctx context.Context, accountID string, kind schedule.Kind) ([]schedule.Schedule, error)
	Cancel(ctx context.Context, scheduleID string) (schedule.Schedule, error)
	CancelOccurrence(ctx context.Context, occurrenceID string) (schedule.Schedule, error)
}

// RegisterSchedules serves wallet.v1.ScheduleService on s.
func RegisterSchedules(s *grpc.Server, sch Schedules) {
	walletv1.RegisterScheduleServiceServer(s, &scheduleService{schedules: sch})
}

type scheduleService struct {
	walletv1.UnimplementedScheduleServiceServer
	schedules Schedules
}

var frequencies = map[walletv1.ScheduleFrequency]schedule.Frequency{
	walletv1.ScheduleFrequency_SCHEDULE_FREQUENCY_UNSPECIFIED: schedule.Once,
	walletv1.ScheduleFrequency_SCHEDULE_FREQUENCY_ONCE:        schedule.Once,
	walletv1.ScheduleFrequency_SCHEDULE_FREQUENCY_WEEKLY:      schedule.Weekly,
	walletv1.ScheduleFrequency_SCHEDULE_FREQUENCY_MONTHLY:     schedule.Monthly,
}

func (s *scheduleService) SchedulePayment(ctx context.Context, req *walletv1.SchedulePaymentRequest) (*walletv1.SchedulePaymentResponse, error) {
	freq, ok := frequencies[req.GetFrequency()]
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "unknown frequency")
	}
	in := schedule.ScheduleInput{
		AccountID: req.GetAccountId(), Key: req.GetKey(), AmountCents: req.GetAmountCents(), Message: req.GetMessage(),
		Frequency: freq, Count: int(req.GetCount()), RequestID: req.GetRequestId(),
	}
	var err error
	if in.Date, err = schedule.ParseDate(req.GetDate()); err != nil {
		return nil, scheduleError("schedule payment", err)
	}
	if req.GetEndDate() != "" {
		if in.Until, err = schedule.ParseDate(req.GetEndDate()); err != nil {
			return nil, scheduleError("schedule payment", err)
		}
	}
	sch, err := s.schedules.SchedulePayment(ctx, in)
	if err != nil {
		return nil, scheduleError("schedule payment", err)
	}
	return &walletv1.SchedulePaymentResponse{ScheduledPayment: toProtoSchedule(sch)}, nil
}

func (s *scheduleService) ListScheduledPayments(ctx context.Context, req *walletv1.ListScheduledPaymentsRequest) (*walletv1.ListScheduledPaymentsResponse, error) {
	list, err := s.schedules.List(ctx, req.GetAccountId(), schedule.KindKey)
	if err != nil {
		return nil, scheduleError("list scheduled payments", err)
	}
	res := &walletv1.ListScheduledPaymentsResponse{}
	for _, sch := range list {
		res.ScheduledPayments = append(res.ScheduledPayments, toProtoSchedule(sch))
	}
	return res, nil
}

func (s *scheduleService) GetScheduledPayment(ctx context.Context, req *walletv1.GetScheduledPaymentRequest) (*walletv1.GetScheduledPaymentResponse, error) {
	sch, err := s.keySchedule(ctx, req.GetScheduledPaymentId())
	if err != nil {
		return nil, scheduleError("get scheduled payment", err)
	}
	return &walletv1.GetScheduledPaymentResponse{ScheduledPayment: toProtoSchedule(sch)}, nil
}

func (s *scheduleService) CancelScheduledPayment(ctx context.Context, req *walletv1.CancelScheduledPaymentRequest) (*walletv1.CancelScheduledPaymentResponse, error) {
	sch, err := s.keySchedule(ctx, req.GetScheduledPaymentId())
	if err == nil {
		if id := req.GetOccurrenceId(); id != "" {
			if !hasOccurrence(sch, id) {
				err = schedule.ErrNotFound
			} else {
				sch, err = s.schedules.CancelOccurrence(ctx, id)
			}
		} else {
			sch, err = s.schedules.Cancel(ctx, sch.ID)
		}
	}
	if err != nil {
		return nil, scheduleError("cancel scheduled payment", err)
	}
	return &walletv1.CancelScheduledPaymentResponse{ScheduledPayment: toProtoSchedule(sch)}, nil
}

// keySchedule hides the series of other products (the Pix Automático), which have their own API.
func (s *scheduleService) keySchedule(ctx context.Context, id string) (schedule.Schedule, error) {
	sch, err := s.schedules.Get(ctx, id)
	if err == nil && sch.Kind != schedule.KindKey {
		return schedule.Schedule{}, schedule.ErrNotFound
	}
	return sch, err
}

func hasOccurrence(sch schedule.Schedule, id string) bool {
	for _, o := range sch.Occurrences {
		if o.ID == id {
			return true
		}
	}
	return false
}

func scheduleError(op string, err error) error {
	switch {
	case errors.Is(err, schedule.ErrInvalid):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, schedule.ErrNotFound):
		return status.Error(codes.NotFound, "scheduled payment or occurrence not found")
	case errors.Is(err, ledger.ErrAccountNotFound):
		return status.Error(codes.NotFound, "account not found")
	case errors.Is(err, schedule.ErrNotCancellable):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, schedule.ErrRequestConflict):
		return status.Error(codes.AlreadyExists, "request_id reused with other data")
	}
	slog.Error(op, "err", err)
	return status.Error(codes.Internal, "internal error")
}

var (
	toProtoFrequency = map[schedule.Frequency]walletv1.ScheduleFrequency{
		schedule.Once:    walletv1.ScheduleFrequency_SCHEDULE_FREQUENCY_ONCE,
		schedule.Weekly:  walletv1.ScheduleFrequency_SCHEDULE_FREQUENCY_WEEKLY,
		schedule.Monthly: walletv1.ScheduleFrequency_SCHEDULE_FREQUENCY_MONTHLY,
	}
	toProtoScheduleStatus = map[schedule.State]walletv1.ScheduleStatus{
		schedule.Active:         walletv1.ScheduleStatus_SCHEDULE_STATUS_ACTIVE,
		schedule.Finished:       walletv1.ScheduleStatus_SCHEDULE_STATUS_FINISHED,
		schedule.SeriesCanceled: walletv1.ScheduleStatus_SCHEDULE_STATUS_CANCELLED,
	}
	toProtoOccurrenceStatus = map[schedule.Status]walletv1.OccurrenceStatus{
		schedule.Scheduled: walletv1.OccurrenceStatus_OCCURRENCE_STATUS_SCHEDULED,
		schedule.Executed:  walletv1.OccurrenceStatus_OCCURRENCE_STATUS_EXECUTED,
		schedule.Failed:    walletv1.OccurrenceStatus_OCCURRENCE_STATUS_FAILED,
		schedule.Cancelled: walletv1.OccurrenceStatus_OCCURRENCE_STATUS_CANCELLED,
	}
)

func toProtoSchedule(s schedule.Schedule) *walletv1.ScheduledPayment {
	out := &walletv1.ScheduledPayment{
		Id: s.ID, AccountId: s.AccountID, Key: s.Key, AmountCents: s.AmountCents, Message: s.Message,
		Frequency: toProtoFrequency[s.Frequency], Status: toProtoScheduleStatus[s.State()], CreatedAt: timestamppb.New(s.CreatedAt),
	}
	if !s.CancelledAt.IsZero() {
		out.CancelledAt = timestamppb.New(s.CancelledAt)
	}
	for _, o := range s.Occurrences {
		out.Occurrences = append(out.Occurrences, &walletv1.ScheduledOccurrence{
			Id: o.ID, Sequence: int32(o.Seq), Date: o.Date.Format(time.DateOnly), AmountCents: o.AmountCents,
			Status: toProtoOccurrenceStatus[o.Status], PaymentId: o.PaymentID, FailureReason: o.FailureReason,
			UpdatedAt: timestamppb.New(o.UpdatedAt),
		})
	}
	return out
}
