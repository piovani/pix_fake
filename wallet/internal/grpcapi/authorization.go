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
	"pixfake/wallet/internal/identity"
	"pixfake/wallet/internal/platform/audit"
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
	"/wallet.v1.AccountService/GetLimits":               customer.Read,
	"/wallet.v1.AccountService/SetLimits":               customer.Manage,
	"/wallet.v1.ContactService/AddContact":              customer.Manage,
	"/wallet.v1.ContactService/ListContacts":            customer.Read,
	"/wallet.v1.ContactService/RemoveContact":           customer.Manage,
	"/wallet.v1.KeyService/RegisterKey":                 customer.Manage,
	"/wallet.v1.KeyService/ListKeys":                    customer.Read,
	"/wallet.v1.KeyService/RemoveKey":                   customer.Manage,
	"/wallet.v1.KeyService/ClaimKey":                    customer.Manage,
	"/wallet.v1.KeyService/ListClaims":                  customer.Read,
	"/wallet.v1.KeyService/ConfirmClaim":                customer.Manage,
	"/wallet.v1.KeyService/CancelClaim":                 customer.Manage,
	"/wallet.v1.KeyService/CompleteClaim":               customer.Manage,
	"/wallet.v1.OpenFinanceService/CreateInitiation":    customer.Pay,
	"/wallet.v1.OpenFinanceService/SubmitInitiation":    customer.Pay,
	"/wallet.v1.OpenFinanceService/GetInitiation":       customer.Read,
	"/wallet.v1.OpenFinanceService/ListInitiations":     customer.Read,
	"/wallet.v1.PaymentService/ResolveKey":              customer.Read,
	"/wallet.v1.PaymentService/ResolveQRCode":           customer.Read,
	"/wallet.v1.PaymentService/CreateStaticQRCode":      customer.Manage,
	"/wallet.v1.PaymentService/ListPayments":            customer.Read,
	"/wallet.v1.ScheduleService/SchedulePayment":        customer.Pay,
	"/wallet.v1.ScheduleService/ListScheduledPayments":  customer.Read,
}

// ObjectKind names what an id in a request points at, for the methods that carry an object and not an account.
type ObjectKind string

const (
	PaymentObject    ObjectKind = "payment"
	ResolutionObject ObjectKind = "resolution"
	ContestObject    ObjectKind = "contest"
	ScheduleObject   ObjectKind = "schedule"
	OccurrenceObject ObjectKind = "occurrence"
)

// ErrUnknownObject is what Owners answers for an id that points at nothing.
var ErrUnknownObject = errors.New("unknown object")

// Owners tells which account an object belongs to, so a method that carries only an object id is authorized against
// the account of that object and not against one the caller names.
type Owners interface {
	OwnerOf(ctx context.Context, kind ObjectKind, id string) (accountID string, err error)
}

// methodObjects are the methods whose request carries an object id and no account id: the object says whose it is.
var methodObjects = map[string]struct {
	action customer.Action
	object func(req any) (ObjectKind, string)
}{
	"/wallet.v1.ContestService/ContestPayment": {customer.Manage, func(r any) (ObjectKind, string) {
		return PaymentObject, r.(interface{ GetPaymentId() string }).GetPaymentId()
	}},
	"/wallet.v1.ContestService/GetContest": {customer.Read, func(r any) (ObjectKind, string) {
		return ContestObject, r.(interface{ GetContestId() string }).GetContestId()
	}},
	"/wallet.v1.ContestService/CancelContest": {customer.Manage, func(r any) (ObjectKind, string) {
		return ContestObject, r.(interface{ GetContestId() string }).GetContestId()
	}},
	"/wallet.v1.PaymentService/CreatePayment": {customer.Pay, func(r any) (ObjectKind, string) {
		return ResolutionObject, r.(interface{ GetResolutionId() string }).GetResolutionId()
	}},
	"/wallet.v1.PaymentService/GetPayment": {customer.Read, func(r any) (ObjectKind, string) {
		return PaymentObject, r.(interface{ GetPaymentId() string }).GetPaymentId()
	}},
	"/wallet.v1.PaymentService/GetReceipt": {customer.Read, func(r any) (ObjectKind, string) {
		return PaymentObject, r.(interface{ GetPaymentId() string }).GetPaymentId()
	}},
	"/wallet.v1.PaymentService/ReturnPayment": {customer.Pay, func(r any) (ObjectKind, string) {
		return PaymentObject, r.(interface{ GetPaymentId() string }).GetPaymentId()
	}},
	"/wallet.v1.ScheduleService/GetScheduledPayment": {customer.Read, func(r any) (ObjectKind, string) {
		return ScheduleObject, r.(interface{ GetScheduledPaymentId() string }).GetScheduledPaymentId()
	}},
	"/wallet.v1.ScheduleService/CancelScheduledPayment": {customer.Manage, func(r any) (ObjectKind, string) {
		c := r.(interface {
			GetScheduledPaymentId() string
			GetOccurrenceId() string
		})
		if c.GetOccurrenceId() != "" {
			return OccurrenceObject, c.GetOccurrenceId()
		}
		return ScheduleObject, c.GetScheduledPaymentId()
	}},
}

type accountRequest interface{ GetAccountId() string }
type amountRequest interface{ GetAmountCents() int64 }

// AuthorizationInterceptor asks a whether the actor named in the request's metadata may do what the method does on the
// account it reaches: the account the request names or, for a method that carries an object id, the account of that
// object. Without an actor the call goes on, unless require is set.
func AuthorizationInterceptor(a Authorizer, owners Owners, require bool) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		action, onAccount := methodActions[info.FullMethod]
		object, onObject := methodObjects[info.FullMethod]
		if !onAccount && !onObject {
			return next(ctx, req)
		}
		actor, operator, certified := actorOf(ctx)
		ctx = audit.WithActor(ctx, actor)
		if operator {
			// An operator is allowed everywhere (phase 8); the call is logged with who made it.
			slog.InfoContext(ctx, "operator call", "method", info.FullMethod, "operator", actor)
			return next(ctx, req)
		}
		if actor == "" && !certified {
			if require {
				return nil, status.Error(codes.Unauthenticated, "the caller must say which customer it acts as")
			}
			return next(ctx, req)
		}
		var account string
		if onObject {
			action = object.action
			if owners == nil {
				slog.ErrorContext(ctx, "authorize", "err", "no owners wired for a method that carries an object", "method", info.FullMethod)
				return nil, status.Error(codes.Internal, "internal error")
			}
			kind, id := object.object(req)
			owner, err := owners.OwnerOf(ctx, kind, id)
			switch {
			case errors.Is(err, ErrUnknownObject):
				return nil, denied() // the same answer as an object of another customer
			case err != nil:
				slog.ErrorContext(ctx, "authorize", "err", err)
				return nil, status.Error(codes.Internal, "internal error")
			}
			account = owner
		} else if r, ok := req.(accountRequest); ok {
			account = r.GetAccountId()
		}
		var amount int64
		if r, ok := req.(amountRequest); ok && action == customer.Pay {
			amount = r.GetAmountCents()
		}
		switch err := a.Authorize(ctx, actor, account, action, amount); {
		case errors.Is(err, customer.ErrDenied):
			return nil, denied()
		case err != nil:
			slog.ErrorContext(ctx, "authorize", "err", err)
			return nil, status.Error(codes.Internal, "internal error")
		}
		return next(ctx, req)
	}
}

// actorOf is who the call acts as. With a principal from a client certificate, a customer acts as itself and the
// x-customer-id header is not read at all; an operator is allowed everywhere. Without one (mTLS off) the header is the
// stand-in of phase 27.
func actorOf(ctx context.Context) (actor string, operator, certified bool) {
	if p, ok := identity.FromContext(ctx); ok {
		return p.ID, p.Kind == identity.Operator, true
	}
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if values := md.Get(ActorHeader); len(values) > 0 {
			return values[0], false, false
		}
	}
	return "", false, false
}

func denied() error { return status.Error(codes.PermissionDenied, "access denied") }

func Authorization(a Authorizer, owners Owners, require bool) grpc.ServerOption {
	return grpc.ChainUnaryInterceptor(AuthorizationInterceptor(a, owners, require))
}
