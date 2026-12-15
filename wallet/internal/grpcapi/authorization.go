package grpcapi

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"pixfake/wallet/internal/customer"
)

const ActorHeader = "x-customer-id"

type Authorizer interface {
	Authorize(ctx context.Context, actor, accountID string, action customer.Action, amountCents int64) error
}

var methodActions = map[string]customer.Action{
	"/wallet.v1.AccountService/GetBalance":              customer.Read,
	"/wallet.v1.AccountService/GetStatement":            customer.Read,
	"/wallet.v1.AutomaticService/ListAuthorizations":    customer.Read,
	"/wallet.v1.AutomaticService/GetAuthorization":      customer.Read,
	"/wallet.v1.AutomaticService/AcceptAuthorization":   customer.Manage,
	"/wallet.v1.AutomaticService/RejectAuthorization":   customer.Manage,
	"/wallet.v1.AutomaticService/CancelAuthorization":   customer.Manage,
	"/wallet.v1.AutomaticService/CancelCharge":          customer.Manage,
	"/wallet.v1.AutomaticService/AcceptRecurrenceOffer": customer.Manage,
	"/wallet.v1.ContestService/ListContests":            customer.Read,
	"/wallet.v1.KeyService/RegisterKey":                 customer.Manage,
	"/wallet.v1.KeyService/ListKeys":                    customer.Read,
	"/wallet.v1.KeyService/RemoveKey":                   customer.Manage,
	"/wallet.v1.PaymentService/ResolveKey":              customer.Read,
	"/wallet.v1.PaymentService/ResolveQRCode":           customer.Read,
	"/wallet.v1.PaymentService/CreateStaticQRCode":      customer.Manage,
	"/wallet.v1.PaymentService/ListPayments":            customer.Read,
	"/wallet.v1.ScheduleService/SchedulePayment":        customer.Pay,
	"/wallet.v1.ScheduleService/ListScheduledPayments":  customer.Read,
}

var methodsWithoutAnAccount = map[string]bool{
	"/wallet.v1.ContestService/ContestPayment":          true,
	"/wallet.v1.ContestService/GetContest":              true,
	"/wallet.v1.ContestService/CancelContest":           true,
	"/wallet.v1.PaymentService/CreatePayment":           true,
	"/wallet.v1.PaymentService/GetPayment":              true,
	"/wallet.v1.PaymentService/ReturnPayment":           true,
	"/wallet.v1.ScheduleService/GetScheduledPayment":    true,
	"/wallet.v1.ScheduleService/CancelScheduledPayment": true,
}

type accountRequest interface{ GetAccountId() string }

type amountRequest interface{ GetAmountCents() int64 }

func AuthorizationInterceptor(a Authorizer, require bool) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		action, covered := methodActions[info.FullMethod]
		if !covered {
			return next(ctx, req)
		}
		var actor string
		if md, ok := metadata.FromIncomingContext(ctx); ok {
			if values := md.Get(ActorHeader); len(values) > 0 {
				actor = values[0]
			}
		}
		if actor == "" {
			if require {
				return nil, status.Error(codes.Unauthenticated, "the caller must say which customer it acts as")
			}
			return next(ctx, req)
		}
		var account string
		if r, ok := req.(accountRequest); ok {
			account = r.GetAccountId()
		}
		var amount int64
		if r, ok := req.(amountRequest); ok && action == customer.Pay {
			amount = r.GetAmountCents()
		}
		switch err := a.Authorize(ctx, actor, account, action, amount); {
		case errors.Is(err, customer.ErrDenied):
			return nil, status.Error(codes.PermissionDenied, "access denied")
		case err != nil:
			slog.ErrorContext(ctx, "authorize", "err", err)
			return nil, status.Error(codes.Internal, "internal error")
		}
		return next(ctx, req)
	}
}

func Authorization(a Authorizer, require bool) grpc.ServerOption {
	return grpc.ChainUnaryInterceptor(AuthorizationInterceptor(a, require))
}
