package grpcapi

import (
	"context"
	"errors"
	"net"
	"sort"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/ledger"
)

type fakeAuthorizer struct {
	calls []authorizeCall
	err   error
}

type authorizeCall struct {
	actor, account string
	action         customer.Action
	amount         int64
}

func (f *fakeAuthorizer) Authorize(_ context.Context, actor, account string, action customer.Action, amount int64) error {
	f.calls = append(f.calls, authorizeCall{actor, account, action, amount})
	if f.err != nil {
		return f.err
	}
	if actor == "ana" && account == "acc-1" && (action != customer.Pay || amount <= 100) {
		return nil
	}
	return customer.ErrDenied
}

var requestsByMethod = map[string]any{
	"/wallet.v1.AccountService/GetBalance":              &walletv1.GetBalanceRequest{AccountId: "acc-1"},
	"/wallet.v1.AccountService/GetStatement":            &walletv1.GetStatementRequest{AccountId: "acc-1"},
	"/wallet.v1.AutomaticService/ListAuthorizations":    &walletv1.ListAuthorizationsRequest{AccountId: "acc-1"},
	"/wallet.v1.AutomaticService/GetAuthorization":      &walletv1.GetAuthorizationRequest{AccountId: "acc-1"},
	"/wallet.v1.AutomaticService/AcceptAuthorization":   &walletv1.AcceptAuthorizationRequest{AccountId: "acc-1"},
	"/wallet.v1.AutomaticService/RejectAuthorization":   &walletv1.RejectAuthorizationRequest{AccountId: "acc-1"},
	"/wallet.v1.AutomaticService/CancelAuthorization":   &walletv1.CancelAuthorizationRequest{AccountId: "acc-1"},
	"/wallet.v1.AutomaticService/CancelCharge":          &walletv1.CancelChargeRequest{AccountId: "acc-1"},
	"/wallet.v1.AutomaticService/AcceptRecurrenceOffer": &walletv1.AcceptRecurrenceOfferRequest{AccountId: "acc-1"},
	"/wallet.v1.ContestService/ListContests":            &walletv1.ListContestsRequest{AccountId: "acc-1"},
	"/wallet.v1.KeyService/RegisterKey":                 &walletv1.RegisterKeyRequest{AccountId: "acc-1"},
	"/wallet.v1.KeyService/ListKeys":                    &walletv1.ListKeysRequest{AccountId: "acc-1"},
	"/wallet.v1.KeyService/RemoveKey":                   &walletv1.RemoveKeyRequest{AccountId: "acc-1"},
	"/wallet.v1.PaymentService/ResolveKey":              &walletv1.ResolveKeyRequest{AccountId: "acc-1"},
	"/wallet.v1.PaymentService/ResolveQRCode":           &walletv1.ResolveQRCodeRequest{AccountId: "acc-1"},
	"/wallet.v1.PaymentService/CreateStaticQRCode":      &walletv1.CreateStaticQRCodeRequest{AccountId: "acc-1"},
	"/wallet.v1.PaymentService/ListPayments":            &walletv1.ListPaymentsRequest{AccountId: "acc-1"},
	"/wallet.v1.ScheduleService/SchedulePayment":        &walletv1.SchedulePaymentRequest{AccountId: "acc-1", AmountCents: 100},
	"/wallet.v1.ScheduleService/ListScheduledPayments":  &walletv1.ListScheduledPaymentsRequest{AccountId: "acc-1"},
}

func asActor(actor string) context.Context {
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs(ActorHeader, actor))
}

func run(a Authorizer, require bool, ctx context.Context, method string, req any) (called bool, err error) {
	_, err = AuthorizationInterceptor(a, require)(ctx, req, &grpc.UnaryServerInfo{FullMethod: method},
		func(context.Context, any) (any, error) { called = true; return nil, nil })
	return called, err
}

func TestEveryMethodIsAuthorizedOrListedAsHavingNoAccount(t *testing.T) {
	var all []string
	for _, desc := range []grpc.ServiceDesc{
		walletv1.AccountService_ServiceDesc, walletv1.AutomaticService_ServiceDesc, walletv1.ContestService_ServiceDesc,
		walletv1.KeyService_ServiceDesc, walletv1.PaymentService_ServiceDesc, walletv1.ScheduleService_ServiceDesc,
	} {
		for _, m := range desc.Methods {
			all = append(all, "/"+desc.ServiceName+"/"+m.MethodName)
		}
	}
	var neither, both []string
	for _, method := range all {
		_, covered := methodActions[method]
		without := methodsWithoutAnAccount[method]
		switch {
		case !covered && !without:
			neither = append(neither, method)
		case covered && without:
			both = append(both, method)
		}
	}
	sort.Strings(neither)
	if len(neither) > 0 || len(both) > 0 {
		t.Fatalf("methods in neither list: %v; in both: %v; a new RPC must be given an action or listed as having no account", neither, both)
	}
	if len(methodActions)+len(methodsWithoutAnAccount) != len(all) {
		t.Fatalf("%d actions and %d methods without an account name methods that are not in the services (%d)", len(methodActions), len(methodsWithoutAnAccount), len(all))
	}
}

func TestEveryAuthorizedMethodHasARefusalTest(t *testing.T) {
	for method := range methodActions {
		if _, ok := requestsByMethod[method]; !ok {
			t.Errorf("%s has an action but no request in the refusal test", method)
		}
	}
	for method := range requestsByMethod {
		if _, ok := methodActions[method]; !ok {
			t.Errorf("%s is in the refusal test but has no action", method)
		}
	}
}

func TestAnActorWithoutAccessIsRefusedOnEveryMethodThatTakesAnAccount(t *testing.T) {
	for method, req := range requestsByMethod {
		t.Run(method, func(t *testing.T) {
			for name, actor := range map[string]string{"stranger": "eve", "a customer with another account": "ana-of-acc-2"} {
				a := &fakeAuthorizer{}

				called, err := run(a, false, asActor(actor), method, req)

				if called || status.Code(err) != codes.PermissionDenied {
					t.Errorf("%s: handler called = %v, error = %v; want PermissionDenied", name, called, err)
				}
				if len(a.calls) != 1 || a.calls[0].account != "acc-1" || a.calls[0].action != methodActions[method] {
					t.Errorf("%s: authorizer asked %+v; want the account of the request and the action of the method", name, a.calls)
				}
			}
			a := &fakeAuthorizer{}
			if called, err := run(a, false, asActor("ana"), method, req); !called || err != nil {
				t.Errorf("an actor with access: handler called = %v, error = %v", called, err)
			}
		})
	}
}

func TestACallWithoutAnActorKeepsWorkingUntilItIsRequired(t *testing.T) {
	for method, req := range requestsByMethod {
		a := &fakeAuthorizer{}
		if called, err := run(a, false, context.Background(), method, req); !called || err != nil || len(a.calls) != 0 {
			t.Errorf("%s with no actor and no requirement: called = %v, error = %v, authorizer asked %d times", method, called, err, len(a.calls))
		}
		if called, err := run(a, true, context.Background(), method, req); called || status.Code(err) != codes.Unauthenticated {
			t.Errorf("%s with no actor and the requirement: called = %v, error = %v; want Unauthenticated", method, called, err)
		}
		if called, err := run(a, true, asActor(""), method, req); called || status.Code(err) != codes.Unauthenticated {
			t.Errorf("%s with an empty actor and the requirement: called = %v, error = %v", method, called, err)
		}
	}
}

func TestTheRequirementLeavesTheMethodsWithoutAnAccountAlone(t *testing.T) {
	for method := range methodsWithoutAnAccount {
		a := &fakeAuthorizer{}
		if called, err := run(a, true, context.Background(), method, nil); !called || err != nil || len(a.calls) != 0 {
			t.Errorf("%s: called = %v, error = %v; these are phase 8's, and must not start failing here", method, called, err)
		}
	}
}

func TestAPaymentIsCheckedAgainstTheAmountOfTheRequest(t *testing.T) {
	const method = "/wallet.v1.ScheduleService/SchedulePayment"
	for amount, wantDenied := range map[int64]bool{100: false, 101: true} {
		a := &fakeAuthorizer{}
		called, err := run(a, false, asActor("ana"), method, &walletv1.SchedulePaymentRequest{AccountId: "acc-1", AmountCents: amount})
		if wantDenied != (status.Code(err) == codes.PermissionDenied) || called == wantDenied {
			t.Errorf("amount %d: called = %v, error = %v", amount, called, err)
		}
		if len(a.calls) != 1 || a.calls[0].amount != amount {
			t.Errorf("amount %d: authorizer asked %+v", amount, a.calls)
		}
	}
}

func TestOnlyAPaymentCarriesTheAmountToTheAuthorizer(t *testing.T) {
	a := &fakeAuthorizer{}

	run(a, false, asActor("ana"), "/wallet.v1.AutomaticService/AcceptAuthorization", &walletv1.AcceptAuthorizationRequest{AccountId: "acc-1", MaxAmountCents: 999})

	if len(a.calls) != 1 || a.calls[0].amount != 0 {
		t.Fatalf("authorizer asked %+v; the amount of a mandate is not a payment", a.calls)
	}
}

func TestAnAuthorizerFailureIsInternalAndNamesNothing(t *testing.T) {
	a := &fakeAuthorizer{err: errors.New(`pq: relation "account_access" does not exist`)}

	called, err := run(a, false, asActor("ana"), "/wallet.v1.AccountService/GetBalance", &walletv1.GetBalanceRequest{AccountId: "acc-1"})

	if called || status.Code(err) != codes.Internal || strings.Contains(err.Error(), "account_access") || strings.Contains(err.Error(), "pq:") {
		t.Fatalf("called = %v, error = %v", called, err)
	}
}

func TestADeniedCallSaysTheSameWhateverTheReason(t *testing.T) {
	_, noAccess := run(&fakeAuthorizer{}, false, asActor("eve"), "/wallet.v1.AccountService/GetBalance", &walletv1.GetBalanceRequest{AccountId: "acc-1"})
	_, noAccount := run(&fakeAuthorizer{}, false, asActor("ana"), "/wallet.v1.AccountService/GetBalance", &walletv1.GetBalanceRequest{AccountId: "no-such-account"})

	if noAccess == nil || noAccount == nil || noAccess.Error() != noAccount.Error() || strings.Contains(noAccess.Error(), "acc-1") {
		t.Fatalf("%v vs %v; an unknown account must not be told apart from an account the actor cannot use", noAccess, noAccount)
	}
}

func TestTheOptionGuardsARealServer(t *testing.T) {
	lis := bufconn.Listen(1 << 20)
	a := &fakeAuthorizer{}
	srv := New(fakeLedger{balances: map[string]ledger.Balance{"acc-1": {AvailableCents: 5}}}, nil, nil, Authorization(a, true))
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	client := walletv1.NewAccountServiceClient(conn)
	as := func(actor string) context.Context {
		return metadata.AppendToOutgoingContext(context.Background(), ActorHeader, actor)
	}

	if _, err := client.GetBalance(context.Background(), &walletv1.GetBalanceRequest{AccountId: "acc-1"}); status.Code(err) != codes.Unauthenticated {
		t.Errorf("no actor: %v", err)
	}
	if _, err := client.GetBalance(as("eve"), &walletv1.GetBalanceRequest{AccountId: "acc-1"}); status.Code(err) != codes.PermissionDenied {
		t.Errorf("a stranger: %v", err)
	}
	res, err := client.GetBalance(as("ana"), &walletv1.GetBalanceRequest{AccountId: "acc-1"})
	if err != nil || res.AvailableCents != 5 {
		t.Errorf("the owner: %v, %v", res, err)
	}
}
