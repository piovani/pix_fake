package grpcapi

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/automatic"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
)

var toProtoOfferStatus = map[automatic.OfferStatus]walletv1.RecurrenceOfferStatus{
	automatic.OfferOpen:      walletv1.RecurrenceOfferStatus_RECURRENCE_OFFER_STATUS_OPEN,
	automatic.OfferAccepted:  walletv1.RecurrenceOfferStatus_RECURRENCE_OFFER_STATUS_ACCEPTED,
	automatic.OfferCompleted: walletv1.RecurrenceOfferStatus_RECURRENCE_OFFER_STATUS_COMPLETED,
	automatic.OfferFailed:    walletv1.RecurrenceOfferStatus_RECURRENCE_OFFER_STATUS_FAILED,
}

func (s *automaticService) AcceptRecurrenceOffer(ctx context.Context, req *walletv1.AcceptRecurrenceOfferRequest) (*walletv1.AcceptRecurrenceOfferResponse, error) {
	a, err := s.automatic.AcceptOffer(ctx, automatic.AcceptOfferInput{
		AccountID: req.GetAccountId(), OfferID: req.GetOfferId(), MaxCents: req.GetMaxAmountCents(),
		AmountCents: req.GetAmountCents(), Message: req.GetMessage(),
	})
	if err != nil {
		return nil, offerError(err)
	}
	res := &walletv1.AcceptRecurrenceOfferResponse{
		Status: toProtoOfferStatus[a.Offer.Status], PaymentId: a.Offer.PaymentID, FailureReason: a.Offer.Reason,
	}
	if a.Mandate.ID != "" {
		res.Authorization = toProtoAuthorization(a.Mandate)
	}
	return res, nil
}

func offerError(err error) error {
	switch {
	case errors.Is(err, automatic.ErrOfferNotFound):
		return status.Error(codes.NotFound, "offer not found")
	case errors.Is(err, automatic.ErrInvalid), errors.Is(err, payment.ErrInvalid):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, automatic.ErrStatus), errors.Is(err, automatic.ErrExpired),
		errors.Is(err, ledger.ErrInsufficientFunds), errors.Is(err, ledger.ErrAccountNotActive), errors.Is(err, ledger.ErrLimitExceeded),
		errors.Is(err, payment.ErrRiskRefused),
		errors.Is(err, payment.ErrResolutionNotFound), errors.Is(err, payment.ErrResolutionConflict),
		errors.Is(err, payment.ErrChargeUnavailable):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, ledger.ErrAccountNotFound):
		return status.Error(codes.NotFound, "account not found")
	case errors.Is(err, pix.ErrUnavailable):
		return status.Error(codes.Unavailable, "spi unavailable: repeat the call")
	}
	slog.Error("accept recurrence offer", "err", err)
	return status.Error(codes.Unavailable, "could not finish: repeat the call")
}

func toProtoOffer(o payment.RecurrenceOffer) *walletv1.RecurrenceOffer {
	return &walletv1.RecurrenceOffer{
		OfferId: o.ID, Journey: int32(o.Journey), AuthorizationId: o.RecurrenceID, ReceiverName: o.ReceiverName,
		ReceiverTaxId: o.ReceiverTaxID, ReceiverParticipant: o.ReceiverISPB, Frequency: o.Frequency, FirstDate: o.FirstDate,
		FinalDate: o.FinalDate, AmountCents: o.AmountCents, MinimumAmountCents: o.FloorCents, Contract: o.Contract,
		Description: o.Description, DebtorName: o.DebtorName, DebtorTaxId: o.DebtorTaxID, RetriesAllowed: o.Retries,
		ExpiresAt: optionalTime(o.ExpiresAt),
	}
}
