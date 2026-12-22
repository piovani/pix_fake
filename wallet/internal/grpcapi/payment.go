package grpcapi

import (
	"time"

	"context"
	"errors"
	"log/slog"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/risk"
)

// Payments is what the API needs from the payment module.
type Payments interface {
	ResolveKey(ctx context.Context, accountID, key string) (payment.Resolution, error)
	ResolveQRCode(ctx context.Context, accountID, payload string) (payment.QRResolution, error)
	StaticQRCode(ctx context.Context, in payment.StaticQRInput) (string, error)
	Pay(ctx context.Context, in payment.PayInput) (payment.Payment, error)
	Get(ctx context.Context, id string) (payment.Payment, error)
	Receipt(ctx context.Context, paymentID string) (payment.Receipt, error)
	List(ctx context.Context, in payment.ListInput) (payment.Page, error)
	Return(ctx context.Context, in payment.ReturnInput) (payment.Payment, error)
	Statement(ctx context.Context, in payment.StatementInput) (payment.Statement, error)
}

// paymentService answers wallet.v1.PaymentService.
type paymentService struct {
	walletv1.UnimplementedPaymentServiceServer
	payments Payments
}

func (s *paymentService) ResolveKey(ctx context.Context, req *walletv1.ResolveKeyRequest) (*walletv1.ResolveKeyResponse, error) {
	r, err := s.payments.ResolveKey(ctx, req.GetAccountId(), req.GetKey())
	if err != nil {
		return nil, paymentError("resolve key", err)
	}
	return &walletv1.ResolveKeyResponse{ResolutionId: r.ID, Payee: toProtoPayee(r.Payee), BookTransfer: r.BookTransfer,
		Risk: toProtoRisk(r.Risk)}, nil
}

func (s *paymentService) ResolveQRCode(ctx context.Context, req *walletv1.ResolveQRCodeRequest) (*walletv1.ResolveQRCodeResponse, error) {
	r, err := s.payments.ResolveQRCode(ctx, req.GetAccountId(), req.GetPayload())
	if err != nil {
		return nil, paymentError("resolve qr code", err)
	}
	out := &walletv1.ResolveQRCodeResponse{
		ResolutionId: r.ID, Payee: toProtoPayee(r.Payee), BookTransfer: r.BookTransfer, AmountCents: r.AmountCents,
		TxId: r.TxID, Info: r.Info, PayerRequest: r.PayerRequest, AmountEditable: r.AmountCents == 0,
		Risk: toProtoRisk(r.Risk),
	}
	if out.AmountEditable {
		out.AmountCents = r.SuggestedCents
	}
	if !r.ExpiresAt.IsZero() {
		out.ChargeExpiresAt = timestamppb.New(r.ExpiresAt)
	}
	if d := r.Due; d != nil {
		out.DueDate = r.DueDate.Format(time.DateOnly)
		out.DueAmount = &walletv1.DueAmount{
			OriginalCents: d.Original, RebateCents: d.Rebate, DiscountCents: d.Discount, InterestCents: d.Interest,
			FineCents: d.Fine, FinalCents: d.Final,
		}
	}
	if r.Withdrawal != nil {
		out.Withdrawal = toProtoWithdrawal(*r.Withdrawal)
		out.Withdrawal.CashEditable = r.CashEditable
	}
	if r.Recurrence != nil {
		out.Recurrence = toProtoOffer(*r.Recurrence)
	}
	if r.ID == "" { // a code that only offers a recurrence: nothing to pay
		out.AmountEditable, out.AmountCents = false, 0
	}
	return out, nil
}

func (s *paymentService) CreateStaticQRCode(ctx context.Context, req *walletv1.CreateStaticQRCodeRequest) (*walletv1.CreateStaticQRCodeResponse, error) {
	payload, err := s.payments.StaticQRCode(ctx, payment.StaticQRInput{
		AccountID: req.GetAccountId(), Key: req.GetKey(), AmountCents: req.GetAmountCents(), TxID: req.GetTxId(), Info: req.GetInfo(),
		Withdrawal: req.GetWithdrawal(),
	})
	if err != nil {
		return nil, paymentError("create static qr code", err)
	}
	return &walletv1.CreateStaticQRCodeResponse{Payload: payload}, nil
}

func (s *paymentService) CreatePayment(ctx context.Context, req *walletv1.CreatePaymentRequest) (*walletv1.CreatePaymentResponse, error) {
	p, err := s.payments.Pay(ctx, payment.PayInput{
		ResolutionID: req.GetResolutionId(), AmountCents: req.GetAmountCents(), Message: req.GetMessage(),
		AcknowledgeRisk: req.GetAcknowledgeRisk(),
	})
	if err != nil {
		return nil, paymentError("create payment", err)
	}
	return &walletv1.CreatePaymentResponse{Payment: toProtoPayment(p)}, nil
}

func (s *paymentService) GetPayment(ctx context.Context, req *walletv1.GetPaymentRequest) (*walletv1.GetPaymentResponse, error) {
	p, err := s.payments.Get(ctx, req.GetPaymentId())
	if err != nil {
		return nil, paymentError("get payment", err)
	}
	return &walletv1.GetPaymentResponse{Payment: toProtoPayment(p)}, nil
}

func (s *paymentService) ListPayments(ctx context.Context, req *walletv1.ListPaymentsRequest) (*walletv1.ListPaymentsResponse, error) {
	in := payment.ListInput{AccountID: req.GetAccountId(), PageSize: int(req.GetPageSize()), PageToken: req.GetPageToken()}
	for _, st := range req.GetStatuses() {
		if st != walletv1.PaymentStatus_PAYMENT_STATUS_UNSPECIFIED {
			in.Statuses = append(in.Statuses, fromProtoStatus(st))
		}
	}
	page, err := s.payments.List(ctx, in)
	if err != nil {
		return nil, paymentError("list payments", err)
	}
	res := &walletv1.ListPaymentsResponse{NextPageToken: page.NextToken}
	for _, p := range page.Payments {
		res.Payments = append(res.Payments, toProtoPayment(p))
	}
	return res, nil
}

func (s *paymentService) ReturnPayment(ctx context.Context, req *walletv1.ReturnPaymentRequest) (*walletv1.ReturnPaymentResponse, error) {
	p, err := s.payments.Return(ctx, payment.ReturnInput{
		PaymentID: req.GetPaymentId(), AmountCents: req.GetAmountCents(), RequestID: req.GetRequestId(),
	})
	if err != nil {
		return nil, paymentError("return payment", err)
	}
	return &walletv1.ReturnPaymentResponse{Payment: toProtoPayment(p)}, nil
}

func paymentError(op string, err error) error {
	switch {
	case errors.Is(err, payment.ErrInvalid), errors.Is(err, payment.ErrQRCodeInvalid):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, payment.ErrQRCodeUnsupported):
		return status.Error(codes.Unimplemented, err.Error())
	case errors.Is(err, payment.ErrRecurrenceUnavailable):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, payment.ErrChargeUnavailable):
		return chargeUnavailable(err)
	case errors.Is(err, ledger.ErrAccountNotFound):
		return status.Error(codes.NotFound, "account not found")
	case errors.Is(err, payment.ErrKeyNotFound):
		return status.Error(codes.NotFound, "key not registered")
	case errors.Is(err, payment.ErrResolutionNotFound):
		return status.Error(codes.NotFound, "resolution not found or expired")
	case errors.Is(err, payment.ErrPaymentNotFound):
		return status.Error(codes.NotFound, "payment not found")
	case errors.Is(err, payment.ErrResolutionConflict):
		return status.Error(codes.AlreadyExists, "resolution reused with other data")
	case errors.Is(err, payment.ErrRequestConflict):
		return status.Error(codes.AlreadyExists, "request_id reused with other data")
	case errors.Is(err, payment.ErrNotReturnable), errors.Is(err, payment.ErrReturnTooLarge):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, ledger.ErrInsufficientFunds):
		return status.Error(codes.FailedPrecondition, "insufficient funds")
	case errors.Is(err, ledger.ErrLimitExceeded):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, ledger.ErrAccountNotActive):
		return status.Error(codes.FailedPrecondition, "account blocked or closed")
	case errors.Is(err, payment.ErrRiskRefused):
		return riskError(err, "RISK_REFUSED")
	case errors.Is(err, payment.ErrRiskConfirmation):
		return riskError(err, "RISK_CONFIRMATION_REQUIRED")
	case errors.Is(err, pix.ErrRateLimited):
		return status.Error(codes.ResourceExhausted, "dict rate limit, try again later")
	case errors.Is(err, pix.ErrUnavailable):
		return status.Error(codes.Unavailable, "dict, spi or charge location unavailable, try again later")
	}
	slog.Error(op, "err", err)
	return status.Error(codes.Internal, "internal error")
}

// ErrorDomain is the domain of the google.rpc.ErrorInfo details the API attaches.
const ErrorDomain = "pixfake.wallet"

var chargeReasons = []struct {
	err    error
	reason string
}{
	{payment.ErrChargeConcluded, "CHARGE_CONCLUDED"},
	{payment.ErrChargeRemoved, "CHARGE_REMOVED"},
	{payment.ErrChargeExpired, "CHARGE_EXPIRED"},
	{payment.ErrChargeNotFound, "CHARGE_NOT_FOUND"},
}

// chargeUnavailable tells the payer why the charge cannot be paid, so a client can say it was removed (manual, §6.5.2).
func chargeUnavailable(err error) error {
	st := status.New(codes.FailedPrecondition, err.Error())
	for _, r := range chargeReasons {
		if errors.Is(err, r.err) {
			if d, derr := st.WithDetails(&errdetails.ErrorInfo{Reason: r.reason, Domain: ErrorDomain}); derr == nil {
				st = d
			}
			break
		}
	}
	return st.Err()
}

func riskError(err error, reason string) error {
	st := status.New(codes.FailedPrecondition, err.Error())
	if d, derr := st.WithDetails(&errdetails.ErrorInfo{Reason: reason, Domain: ErrorDomain}); derr == nil {
		st = d
	}
	return st.Err()
}

func toProtoRisk(v risk.Verdict) *walletv1.Risk {
	if v.Level == risk.Allow {
		return nil
	}
	return &walletv1.Risk{Level: walletv1.RiskLevel(v.Level), Reasons: v.Reasons} // the levels have the same numbers
}

func toProtoPayee(p payment.Payee) *walletv1.Payee {
	return &walletv1.Payee{
		Name: p.Name, TaxId: p.TaxID, Participant: p.Participant, Branch: p.Branch,
		AccountNumber: p.AccountNumber, AccountType: string(p.AccountType), Key: p.Key,
	}
}

var (
	directions = map[payment.Direction]walletv1.PaymentDirection{
		payment.Outbound: walletv1.PaymentDirection_PAYMENT_DIRECTION_OUTBOUND,
		payment.Inbound:  walletv1.PaymentDirection_PAYMENT_DIRECTION_INBOUND,
	}
	types = map[payment.Type]walletv1.PaymentType{
		payment.TypePix:          walletv1.PaymentType_PAYMENT_TYPE_PIX,
		payment.TypeBookTransfer: walletv1.PaymentType_PAYMENT_TYPE_BOOK_TRANSFER,
		payment.TypeReturn:       walletv1.PaymentType_PAYMENT_TYPE_RETURN,
	}
	statuses = map[payment.Status]walletv1.PaymentStatus{
		payment.Pending:  walletv1.PaymentStatus_PAYMENT_STATUS_PENDING,
		payment.Settled:  walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED,
		payment.Rejected: walletv1.PaymentStatus_PAYMENT_STATUS_REJECTED,
	}
)

func fromProtoStatus(s walletv1.PaymentStatus) payment.Status {
	for d, p := range statuses {
		if p == s {
			return d
		}
	}
	return "" // matches nothing
}

func (s *paymentService) GetReceipt(ctx context.Context, req *walletv1.GetReceiptRequest) (*walletv1.GetReceiptResponse, error) {
	r, err := s.payments.Receipt(ctx, req.GetPaymentId())
	if err != nil {
		return nil, paymentError("get receipt", err)
	}
	party := func(p payment.Party) *walletv1.Party {
		return &walletv1.Party{Name: p.Name, TaxId: p.TaxID, Participant: p.Participant}
	}
	shown := toProtoPayment(r.Payment)
	if shown.GetCounterparty() != nil {
		shown.Counterparty.TaxId = ""
	}
	return &walletv1.GetReceiptResponse{Payment: shown, Payer: party(r.Payer), Payee: party(r.Payee)}, nil
}

func toProtoPayment(p payment.Payment) *walletv1.Payment {
	out := &walletv1.Payment{
		Id: p.ID, AccountId: p.AccountID, Direction: directions[p.Direction], Type: types[p.Type], Status: statuses[p.Status],
		AmountCents: p.AmountCents, EndToEndId: p.EndToEndID, Counterparty: toProtoPayee(p.Counterparty), Message: p.Message,
		RejectCode: p.RejectCode, RejectReason: p.RejectReason, CreatedAt: timestamppb.New(p.CreatedAt),
		OriginalPaymentId: p.OriginalPaymentID, ReturnedCents: p.ReturnedCents, Initiation: p.Initiation, TxId: p.TxID,
	}
	if !p.FinishedAt.IsZero() {
		out.FinishedAt = timestamppb.New(p.FinishedAt)
	}
	if p.Withdrawal != nil {
		out.Withdrawal = toProtoWithdrawal(*p.Withdrawal)
	}
	return out
}

func toProtoWithdrawal(w pix.Withdrawal) *walletv1.Withdrawal {
	kind := walletv1.WithdrawalKind_WITHDRAWAL_KIND_SAQUE
	if w.Change() {
		kind = walletv1.WithdrawalKind_WITHDRAWAL_KIND_TROCO
	}
	return &walletv1.Withdrawal{
		Kind: kind, CashCents: w.CashCents, PurchaseCents: w.PurchaseCents, AgentMode: w.AgentMode, Facilitator: w.Facilitator,
	}
}
