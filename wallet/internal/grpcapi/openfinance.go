package grpcapi

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/openfinance"
	"pixfake/wallet/internal/pix"
)

// Initiator is what the API needs from the openfinance module.
type Initiator interface {
	Create(ctx context.Context, in openfinance.CreateInput) (openfinance.Initiation, error)
	Submit(ctx context.Context, accountID, id string, amountCents int64) (openfinance.Initiation, error)
	Get(ctx context.Context, accountID, id string) (openfinance.Initiation, error)
	List(ctx context.Context, accountID string) ([]openfinance.Initiation, error)
}

type openFinanceService struct {
	walletv1.UnimplementedOpenFinanceServiceServer
	initiator Initiator
}

// RegisterOpenFinance serves wallet.v1.OpenFinanceService.
func RegisterOpenFinance(s *grpc.Server, i Initiator) {
	walletv1.RegisterOpenFinanceServiceServer(s, &openFinanceService{initiator: i})
}

func (s *openFinanceService) CreateInitiation(ctx context.Context, req *walletv1.CreateInitiationRequest) (*walletv1.CreateInitiationResponse, error) {
	i, err := s.initiator.Create(ctx, openfinance.CreateInput{AccountID: req.GetAccountId(), RequestID: req.GetRequestId(),
		Key: req.GetKey(), AmountCents: req.GetAmountCents(), Description: req.GetDescription()})
	if err != nil {
		return nil, openFinanceError("create initiation", err)
	}
	return &walletv1.CreateInitiationResponse{Initiation: toProtoInitiation(i)}, nil
}

func (s *openFinanceService) SubmitInitiation(ctx context.Context, req *walletv1.SubmitInitiationRequest) (*walletv1.SubmitInitiationResponse, error) {
	i, err := s.initiator.Submit(ctx, req.GetAccountId(), req.GetInitiationId(), req.GetAmountCents())
	if err != nil {
		return nil, openFinanceError("submit initiation", err)
	}
	return &walletv1.SubmitInitiationResponse{Initiation: toProtoInitiation(i)}, nil
}

func (s *openFinanceService) GetInitiation(ctx context.Context, req *walletv1.GetInitiationRequest) (*walletv1.GetInitiationResponse, error) {
	i, err := s.initiator.Get(ctx, req.GetAccountId(), req.GetInitiationId())
	if err != nil {
		return nil, openFinanceError("get initiation", err)
	}
	return &walletv1.GetInitiationResponse{Initiation: toProtoInitiation(i)}, nil
}

func (s *openFinanceService) ListInitiations(ctx context.Context, req *walletv1.ListInitiationsRequest) (*walletv1.ListInitiationsResponse, error) {
	list, err := s.initiator.List(ctx, req.GetAccountId())
	if err != nil {
		return nil, openFinanceError("list initiations", err)
	}
	res := &walletv1.ListInitiationsResponse{}
	for _, i := range list {
		res.Initiations = append(res.Initiations, toProtoInitiation(i))
	}
	return res, nil
}

func toProtoInitiation(i openfinance.Initiation) *walletv1.Initiation {
	return &walletv1.Initiation{Id: i.ID, AccountId: i.AccountID, Key: i.Key, CreditorName: i.Creditor.Name, CreditorIspb: i.Creditor.ISPB,
		AmountCents: i.AmountCents, Description: i.Description, EndToEndId: i.EndToEndID, ConsentId: i.ConsentID,
		ConsentStatus: i.ConsentStatus, PaymentId: i.PaymentID, PaymentStatus: i.PaymentStatus, RejectionCode: i.RejectionCode,
		CreatedAt: timestamppb.New(i.CreatedAt)}
}

func openFinanceError(op string, err error) error {
	var refused *openfinance.HolderError
	switch {
	case errors.Is(err, openfinance.ErrDisabled):
		return status.Error(codes.FailedPrecondition, "Open Finance is not configured (WALLET_OPENFINANCE_URL)")
	case errors.Is(err, openfinance.ErrInvalid):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, openfinance.ErrConflict):
		return status.Error(codes.AlreadyExists, "the request id was used for another payment")
	case errors.Is(err, openfinance.ErrNotFound), errors.Is(err, ledger.ErrAccountNotFound):
		return status.Error(codes.NotFound, "not found")
	case errors.Is(err, openfinance.ErrState):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.As(err, &refused):
		return status.Error(codes.FailedPrecondition, "the account holder refused: "+refused.Code)
	case errors.Is(err, openfinance.ErrHolder):
		slog.Warn(op, "err", err)
		return status.Error(codes.Unavailable, "the account holder did not answer")
	case errors.Is(err, pix.ErrRateLimited):
		return status.Error(codes.ResourceExhausted, "dict rate limit, try again later")
	case errors.Is(err, pix.ErrUnavailable):
		return status.Error(codes.Unavailable, "dict unavailable, try again later")
	}
	slog.Error(op, "err", err)
	return status.Error(codes.Internal, "internal error")
}
