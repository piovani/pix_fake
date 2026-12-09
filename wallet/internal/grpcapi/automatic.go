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
	"pixfake/wallet/internal/automatic"
	"pixfake/wallet/internal/ledger"
)

// Automatic is what the API needs from the Pix Automático module.
type Automatic interface {
	List(ctx context.Context, accountID string) ([]automatic.Mandate, error)
	Get(ctx context.Context, accountID, id string) (automatic.Mandate, error)
	Instructions(ctx context.Context, accountID, id string) ([]automatic.Instruction, error)
	Accept(ctx context.Context, accountID, id string, maxCents int64) (automatic.Mandate, error)
	Reject(ctx context.Context, accountID, id string, unknownReceiver bool) (automatic.Mandate, error)
	Cancel(ctx context.Context, accountID, id string) (automatic.Mandate, error)
	CancelCharge(ctx context.Context, accountID, id, endToEndID string) (automatic.Instruction, error)
	AcceptOffer(ctx context.Context, in automatic.AcceptOfferInput) (automatic.Acceptance, error)
}

// RegisterAutomatic serves wallet.v1.AutomaticService on s.
func RegisterAutomatic(s *grpc.Server, a Automatic) {
	walletv1.RegisterAutomaticServiceServer(s, &automaticService{automatic: a})
}

type automaticService struct {
	walletv1.UnimplementedAutomaticServiceServer
	automatic Automatic
}

func (s *automaticService) ListAuthorizations(ctx context.Context, req *walletv1.ListAuthorizationsRequest) (*walletv1.ListAuthorizationsResponse, error) {
	list, err := s.automatic.List(ctx, req.GetAccountId())
	if err != nil {
		return nil, automaticError("list authorizations", err)
	}
	res := &walletv1.ListAuthorizationsResponse{}
	for _, m := range list {
		res.Authorizations = append(res.Authorizations, toProtoAuthorization(m))
	}
	return res, nil
}

func (s *automaticService) GetAuthorization(ctx context.Context, req *walletv1.GetAuthorizationRequest) (*walletv1.GetAuthorizationResponse, error) {
	m, err := s.automatic.Get(ctx, req.GetAccountId(), req.GetAuthorizationId())
	if err != nil {
		return nil, automaticError("get authorization", err)
	}
	list, err := s.automatic.Instructions(ctx, req.GetAccountId(), req.GetAuthorizationId())
	if err != nil {
		return nil, automaticError("get authorization", err)
	}
	res := &walletv1.GetAuthorizationResponse{Authorization: toProtoAuthorization(m)}
	for _, in := range list {
		res.Charges = append(res.Charges, toProtoCharge(in))
	}
	return res, nil
}

func (s *automaticService) AcceptAuthorization(ctx context.Context, req *walletv1.AcceptAuthorizationRequest) (*walletv1.AcceptAuthorizationResponse, error) {
	m, err := s.automatic.Accept(ctx, req.GetAccountId(), req.GetAuthorizationId(), req.GetMaxAmountCents())
	if err := sentOrFailed("accept authorization", m, err); err != nil {
		return nil, err
	}
	return &walletv1.AcceptAuthorizationResponse{Authorization: toProtoAuthorization(m)}, nil
}

func (s *automaticService) RejectAuthorization(ctx context.Context, req *walletv1.RejectAuthorizationRequest) (*walletv1.RejectAuthorizationResponse, error) {
	m, err := s.automatic.Reject(ctx, req.GetAccountId(), req.GetAuthorizationId(), req.GetUnknownReceiver())
	if err := sentOrFailed("reject authorization", m, err); err != nil {
		return nil, err
	}
	return &walletv1.RejectAuthorizationResponse{Authorization: toProtoAuthorization(m)}, nil
}

func (s *automaticService) CancelAuthorization(ctx context.Context, req *walletv1.CancelAuthorizationRequest) (*walletv1.CancelAuthorizationResponse, error) {
	m, err := s.automatic.Cancel(ctx, req.GetAccountId(), req.GetAuthorizationId())
	if err := sentOrFailed("cancel authorization", m, err); err != nil {
		return nil, err
	}
	return &walletv1.CancelAuthorizationResponse{Authorization: toProtoAuthorization(m)}, nil
}

func (s *automaticService) CancelCharge(ctx context.Context, req *walletv1.CancelChargeRequest) (*walletv1.CancelChargeResponse, error) {
	in, err := s.automatic.CancelCharge(ctx, req.GetAccountId(), req.GetAuthorizationId(), req.GetEndToEndId())
	switch {
	case err == nil:
		return &walletv1.CancelChargeResponse{Charge: toProtoCharge(in)}, nil
	case errors.Is(err, automatic.ErrStatus), errors.Is(err, automatic.ErrDeadline):
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	case in.Status == automatic.Dropped:
		slog.Warn("cancel charge", "end_to_end_id", in.EndToEndID, "err", err)
		return nil, status.Error(codes.Unavailable, "recorded, but the SPI could not be told: repeat the call")
	}
	return nil, automaticError("cancel charge", err)
}

// sentOrFailed maps err; a decision recorded but whose message did not reach the SPI is UNAVAILABLE, and repeating the
// call sends it again.
func sentOrFailed(op string, m automatic.Mandate, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, automatic.ErrStatus), errors.Is(err, automatic.ErrExpired):
		return status.Error(codes.FailedPrecondition, err.Error())
	case m.ID != "" && !errors.Is(err, automatic.ErrInvalid):
		slog.Warn(op, "authorization", m.ID, "err", err)
		return status.Error(codes.Unavailable, "recorded, but the SPI could not be told: repeat the call")
	}
	return automaticError(op, err)
}

func automaticError(op string, err error) error {
	switch {
	case errors.Is(err, automatic.ErrInvalid):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, automatic.ErrNotFound):
		return status.Error(codes.NotFound, "authorization not found")
	case errors.Is(err, automatic.ErrChargeNotFound):
		return status.Error(codes.NotFound, "charge not found")
	case errors.Is(err, ledger.ErrAccountNotFound):
		return status.Error(codes.NotFound, "account not found")
	}
	slog.Error(op, "err", err)
	return status.Error(codes.Internal, "internal error")
}

var (
	toProtoAuthorizationStatus = map[automatic.Status]walletv1.AuthorizationStatus{
		automatic.Pending:   walletv1.AuthorizationStatus_AUTHORIZATION_STATUS_PENDING,
		automatic.Active:    walletv1.AuthorizationStatus_AUTHORIZATION_STATUS_ACTIVE,
		automatic.Rejected:  walletv1.AuthorizationStatus_AUTHORIZATION_STATUS_REJECTED,
		automatic.Cancelled: walletv1.AuthorizationStatus_AUTHORIZATION_STATUS_CANCELLED,
		automatic.Expired:   walletv1.AuthorizationStatus_AUTHORIZATION_STATUS_EXPIRED,
	}
	toProtoChargeStatus = map[automatic.InstructionStatus]walletv1.AutomaticChargeStatus{
		automatic.Scheduled: walletv1.AutomaticChargeStatus_AUTOMATIC_CHARGE_STATUS_SCHEDULED,
		automatic.Refused:   walletv1.AutomaticChargeStatus_AUTOMATIC_CHARGE_STATUS_REFUSED,
		automatic.Paid:      walletv1.AutomaticChargeStatus_AUTOMATIC_CHARGE_STATUS_PAID,
		automatic.Failed:    walletv1.AutomaticChargeStatus_AUTOMATIC_CHARGE_STATUS_FAILED,
		automatic.Dropped:   walletv1.AutomaticChargeStatus_AUTOMATIC_CHARGE_STATUS_CANCELLED,
	}
)

func optionalTime(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func toProtoAuthorization(m automatic.Mandate) *walletv1.Authorization {
	return &walletv1.Authorization{
		Id: m.ID, AccountId: m.AccountID, Status: toProtoAuthorizationStatus[m.Status], ReceiverName: m.CreditorName,
		ReceiverTaxId: m.CreditorTaxID, ReceiverParticipant: m.CreditorISPB, Frequency: m.Frequency, FirstDate: m.FirstDate,
		FinalDate: m.FinalDate, AmountCents: m.AmountCents, MinimumAmountCents: m.FloorCents, MaxAmountCents: m.MaxCents,
		Contract: m.Contract, Description: m.Description, RetriesAllowed: m.Retries, ExpiresAt: optionalTime(m.ExpiresAt),
		Reason: m.Reason, CancelledBy: m.CancelledBy, ConfirmedAt: optionalTime(m.ConfirmedAt),
		Journey: int32(max(m.Journey, 1)), DebtorName: m.DebtorName, DebtorTaxId: m.DebtorTaxID,
		CreatedAt: timestamppb.New(m.CreatedAt), UpdatedAt: timestamppb.New(m.UpdatedAt),
	}
}

func toProtoCharge(in automatic.Instruction) *walletv1.AutomaticCharge {
	return &walletv1.AutomaticCharge{
		EndToEndId: in.EndToEndID, TxId: in.TxID, Date: in.Date.Format(time.DateOnly), AmountCents: in.AmountCents,
		Purpose: in.Purpose, Message: in.Message, Status: toProtoChargeStatus[in.Status], Reason: in.Reason,
		PaymentId: in.PaymentID, ReceivedAt: timestamppb.New(in.ReceivedAt), UpdatedAt: timestamppb.New(in.UpdatedAt),
	}
}
