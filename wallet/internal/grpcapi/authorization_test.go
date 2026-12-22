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
	"/wallet.v1.OpenFinanceService/CreateInitiation":    &walletv1.CreateInitiationRequest{AccountId: "acc-1"},
	"/wallet.v1.OpenFinanceService/SubmitInitiation":    &walletv1.SubmitInitiationRequest{AccountId: "acc-1"},
	"/wallet.v1.OpenFinanceService/GetInitiation":       &walletv1.GetInitiationRequest{AccountId: "acc-1"},
	"/wallet.v1.OpenFinanceService/ListInitiations":     &walletv1.ListInitiationsRequest{AccountId: "acc-1"},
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
	"/wallet.v1.AccountService/GetLimits":               &walletv1.GetLimitsRequest{AccountId: "acc-1"},
	"/wallet.v1.AccountService/SetLimits":               &walletv1.SetLimitsRequest{AccountId: "acc-1"},
	"/wallet.v1.ContactService/AddContact":              &walletv1.AddContactRequest{AccountId: "acc-1"},
	"/wallet.v1.ContactService/ListContacts":            &walletv1.ListContactsRequest{AccountId: "acc-1"},
	"/wallet.v1.ContactService/RemoveContact":           &walletv1.RemoveContactRequest{AccountId: "acc-1"},
	"/wallet.v1.KeyService/RegisterKey":                 &walletv1.RegisterKeyRequest{AccountId: "acc-1"},
	"/wallet.v1.KeyService/ListKeys":                    &walletv1.ListKeysRequest{AccountId: "acc-1"},
	"/wallet.v1.KeyService/RemoveKey":                   &walletv1.RemoveKeyRequest{AccountId: "acc-1"},
	"/wallet.v1.KeyService/ClaimKey":                    &walletv1.ClaimKeyRequest{AccountId: "acc-1"},
	"/wallet.v1.KeyService/ListClaims":                  &walletv1.ListClaimsRequest{AccountId: "acc-1"},
	"/wallet.v1.KeyService/ConfirmClaim":                &walletv1.ClaimRequest{AccountId: "acc-1"},
	"/wallet.v1.KeyService/CancelClaim":                 &walletv1.ClaimRequest{AccountId: "acc-1"},
	"/wallet.v1.KeyService/CompleteClaim":               &walletv1.ClaimRequest{AccountId: "acc-1"},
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
	return runWith(a, nil, require, ctx, method, req)
}

func runWith(a Authorizer, o Owners, require bool, ctx context.Context, method string, req any) (called bool, err error) {
	_, err = AuthorizationInterceptor(a, o, require)(ctx, req, &grpc.UnaryServerInfo{FullMethod: method},
		func(context.Context, any) (any, error) { called = true; return nil, nil })
	return called, err
}

func TestEveryMethodIsAuthorizedOnAnAccountOrOnAnObject(t *testing.T) {
	var all []string
	for _, desc := range []grpc.ServiceDesc{
		walletv1.AccountService_ServiceDesc, walletv1.AutomaticService_ServiceDesc, walletv1.ContestService_ServiceDesc, walletv1.ContactService_ServiceDesc, walletv1.OpenFinanceService_ServiceDesc,
		walletv1.KeyService_ServiceDesc, walletv1.PaymentService_ServiceDesc, walletv1.ScheduleService_ServiceDesc,
	} {
		for _, m := range desc.Methods {
			all = append(all, "/"+desc.ServiceName+"/"+m.MethodName)
		}
	}
	var neither, both []string
	for _, method := range all {
		_, covered := methodActions[method]
		_, without := methodObjects[method]
		switch {
		case !covered && !without:
			neither = append(neither, method)
		case covered && without:
			both = append(both, method)
		}
	}
	sort.Strings(neither)
	if len(neither) > 0 || len(both) > 0 {
		t.Fatalf("methods in neither list: %v; in both: %v; a new RPC must be given an action on an account or on an object", neither, both)
	}
	if len(methodActions)+len(methodObjects) != len(all) {
		t.Fatalf("%d account actions and %d object actions name methods that are not in the services (%d)", len(methodActions), len(methodObjects), len(all))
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
	srv := New(fakeLedger{balances: map[string]ledger.Balance{"acc-1": {AvailableCents: 5}}}, nil, nil, Authorization(a, nil, true))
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

type fakeOwners struct {
	accounts map[ObjectKind]map[string]string
	err      error
	asked    []string
}

func (f *fakeOwners) OwnerOf(_ context.Context, kind ObjectKind, id string) (string, error) {
	f.asked = append(f.asked, string(kind)+":"+id)
	if f.err != nil {
		return "", f.err
	}
	if acc, ok := f.accounts[kind][id]; ok {
		return acc, nil
	}
	return "", ErrUnknownObject
}

// owned: every object below belongs to acc-1 (ana's account), except what is marked as another customer's.
func owned() *fakeOwners {
	return &fakeOwners{accounts: map[ObjectKind]map[string]string{
		PaymentObject:    {"pay-1": "acc-1", "pay-2": "acc-2"},
		ResolutionObject: {"res-1": "acc-1", "res-2": "acc-2"},
		ContestObject:    {"con-1": "acc-1", "con-2": "acc-2"},
		ScheduleObject:   {"sch-1": "acc-1", "sch-2": "acc-2"},
		OccurrenceObject: {"occ-1": "acc-1", "occ-2": "acc-2"},
	}}
}

// objectRequests holds, per method, a request for an object of acc-1 and one for an object of acc-2.
var objectRequests = map[string][2]any{
	"/wallet.v1.ContestService/ContestPayment": {&walletv1.ContestPaymentRequest{PaymentId: "pay-1"}, &walletv1.ContestPaymentRequest{PaymentId: "pay-2"}},
	"/wallet.v1.ContestService/GetContest":     {&walletv1.GetContestRequest{ContestId: "con-1"}, &walletv1.GetContestRequest{ContestId: "con-2"}},
	"/wallet.v1.ContestService/CancelContest":  {&walletv1.CancelContestRequest{ContestId: "con-1"}, &walletv1.CancelContestRequest{ContestId: "con-2"}},
	"/wallet.v1.PaymentService/CreatePayment": {
		&walletv1.CreatePaymentRequest{ResolutionId: "res-1", AmountCents: 100}, &walletv1.CreatePaymentRequest{ResolutionId: "res-2", AmountCents: 100}},
	"/wallet.v1.PaymentService/GetReceipt":    {&walletv1.GetReceiptRequest{PaymentId: "pay-1"}, &walletv1.GetReceiptRequest{PaymentId: "pay-2"}},
	"/wallet.v1.PaymentService/GetPayment":    {&walletv1.GetPaymentRequest{PaymentId: "pay-1"}, &walletv1.GetPaymentRequest{PaymentId: "pay-2"}},
	"/wallet.v1.PaymentService/ReturnPayment": {&walletv1.ReturnPaymentRequest{PaymentId: "pay-1", AmountCents: 100}, &walletv1.ReturnPaymentRequest{PaymentId: "pay-2", AmountCents: 100}},
	"/wallet.v1.ScheduleService/GetScheduledPayment": {
		&walletv1.GetScheduledPaymentRequest{ScheduledPaymentId: "sch-1"}, &walletv1.GetScheduledPaymentRequest{ScheduledPaymentId: "sch-2"}},
	"/wallet.v1.ScheduleService/CancelScheduledPayment": {
		&walletv1.CancelScheduledPaymentRequest{ScheduledPaymentId: "sch-1"}, &walletv1.CancelScheduledPaymentRequest{ScheduledPaymentId: "sch-2"}},
}

func TestEveryObjectMethodHasARefusalTest(t *testing.T) {
	for method := range methodObjects {
		if _, ok := objectRequests[method]; !ok {
			t.Errorf("%s carries an object but has no request in the refusal test", method)
		}
	}
	for method := range objectRequests {
		if _, ok := methodObjects[method]; !ok {
			t.Errorf("%s is in the object refusal test but is not authorized on an object", method)
		}
	}
}

func TestAnObjectIsAuthorizedAgainstItsOwnAccount(t *testing.T) {
	for method, reqs := range objectRequests {
		t.Run(method, func(t *testing.T) {
			a := &fakeAuthorizer{}
			if called, err := runWith(a, owned(), false, asActor("ana"), method, reqs[0]); !called || err != nil {
				t.Errorf("ana on her own object: handler called = %v, error = %v", called, err)
			}
			if len(a.calls) != 1 || a.calls[0].account != "acc-1" || a.calls[0].action != methodObjects[method].action {
				t.Errorf("authorizer asked %+v; want the account of the object and the action of the method", a.calls)
			}

			a = &fakeAuthorizer{}
			called, err := runWith(a, owned(), false, asActor("ana"), method, reqs[1])
			if called || status.Code(err) != codes.PermissionDenied {
				t.Errorf("ana on an object of another customer: handler called = %v, error = %v; want PermissionDenied", called, err)
			}
			if len(a.calls) != 1 || a.calls[0].account != "acc-2" {
				t.Errorf("authorizer asked %+v; want the account that owns the object, not one the caller names", a.calls)
			}
		})
	}
}

func TestACallerWhoOwnsNoAccountIsRefusedOnEveryObjectMethod(t *testing.T) {
	for method, reqs := range objectRequests {
		for _, req := range reqs {
			if called, err := runWith(&fakeAuthorizer{}, owned(), false, asActor("eve"), method, req); called || status.Code(err) != codes.PermissionDenied {
				t.Errorf("%s as a stranger: called = %v, error = %v; want PermissionDenied", method, called, err)
			}
		}
	}
}

func TestAnObjectCallWithoutAnActorKeepsWorkingUntilItIsRequired(t *testing.T) {
	for method, reqs := range objectRequests {
		o := owned()
		if called, err := runWith(&fakeAuthorizer{}, o, false, context.Background(), method, reqs[0]); !called || err != nil || len(o.asked) != 0 {
			t.Errorf("%s with no actor and no requirement: called = %v, error = %v, owners asked %v", method, called, err, o.asked)
		}
		if called, err := runWith(&fakeAuthorizer{}, o, true, context.Background(), method, reqs[0]); called || status.Code(err) != codes.Unauthenticated {
			t.Errorf("%s with no actor and the requirement: called = %v, error = %v; want Unauthenticated", method, called, err)
		}
	}
}

func TestAnUnknownObjectIsRefusedLikeAnObjectOfAnotherCustomer(t *testing.T) {
	const method = "/wallet.v1.PaymentService/GetPayment"
	_, other := runWith(&fakeAuthorizer{}, owned(), false, asActor("ana"), method, &walletv1.GetPaymentRequest{PaymentId: "pay-2"})
	called, unknown := runWith(&fakeAuthorizer{}, owned(), false, asActor("ana"), method, &walletv1.GetPaymentRequest{PaymentId: "no-such-payment"})

	if called || other == nil || unknown == nil || other.Error() != unknown.Error() || strings.Contains(unknown.Error(), "acc-2") {
		t.Fatalf("%v vs %v; an unknown id must not be told apart from an object the actor cannot use", other, unknown)
	}
}

func TestAnOccurrenceIsLookedUpWhenTheCallNamesOne(t *testing.T) {
	const method = "/wallet.v1.ScheduleService/CancelScheduledPayment"
	o := owned()

	called, err := runWith(&fakeAuthorizer{}, o, false, asActor("ana"), method, &walletv1.CancelScheduledPaymentRequest{ScheduledPaymentId: "sch-2", OccurrenceId: "occ-1"})

	if !called || err != nil || len(o.asked) != 1 || o.asked[0] != "occurrence:occ-1" {
		t.Fatalf("called = %v, error = %v, owners asked %v; an occurrence id decides over the series id, as the handler does", called, err, o.asked)
	}
}

func TestAnOwnersFailureIsInternalAndNamesNothing(t *testing.T) {
	o := &fakeOwners{err: errors.New(`pq: relation "payments" does not exist`)}

	called, err := runWith(&fakeAuthorizer{}, o, false, asActor("ana"), "/wallet.v1.PaymentService/GetPayment", &walletv1.GetPaymentRequest{PaymentId: "pay-1"})

	if called || status.Code(err) != codes.Internal || strings.Contains(err.Error(), "payments") || strings.Contains(err.Error(), "pq:") {
		t.Fatalf("called = %v, error = %v", called, err)
	}
}

func TestAnObjectMethodWithNoOwnersWiredFailsClosed(t *testing.T) {
	called, err := runWith(&fakeAuthorizer{}, nil, false, asActor("ana"), "/wallet.v1.PaymentService/GetPayment", &walletv1.GetPaymentRequest{PaymentId: "pay-1"})

	if called || status.Code(err) != codes.Internal {
		t.Fatalf("called = %v, error = %v; a method that carries an object must not run unchecked", called, err)
	}
}

func TestAPaymentOnAnObjectIsCheckedAgainstTheAmount(t *testing.T) {
	const method = "/wallet.v1.PaymentService/CreatePayment"
	for amount, wantDenied := range map[int64]bool{100: false, 101: true} {
		a := &fakeAuthorizer{}
		called, err := runWith(a, owned(), false, asActor("ana"), method, &walletv1.CreatePaymentRequest{ResolutionId: "res-1", AmountCents: amount})
		if wantDenied != (status.Code(err) == codes.PermissionDenied) || called == wantDenied {
			t.Errorf("amount %d: called = %v, error = %v", amount, called, err)
		}
		if len(a.calls) != 1 || a.calls[0].amount != amount {
			t.Errorf("amount %d: authorizer asked %+v", amount, a.calls)
		}
	}
}
