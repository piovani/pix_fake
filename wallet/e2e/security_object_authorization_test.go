package e2e

import (
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
)

func wantDenied(t *testing.T, what string, err error) {
	t.Helper()
	wantRefused(t, what, err, codes.PermissionDenied)
}

// The methods that carry an object id and no account (L1 and the payments) are authorized against the account that owns
// the object: Bruno cannot read, return, pay with or contest what is Ana's.
func TestAnObjectOfAnotherCustomerIsRefusedOnEveryMethodThatCarriesOne(t *testing.T) {
	e := setup(t)
	needMTLS(t)
	paid := e.paidToCarlos(t, 100)
	resolution := e.resolve(t, "+5511999990002")

	ana, bruno := e.asCustomer(t, "ana"), e.asCustomer(t, "bruno")

	_, err := bruno.payments.GetPayment(ctx(t), &walletv1.GetPaymentRequest{PaymentId: paid.Id})
	wantDenied(t, "GetPayment of Ana's payment as Bruno", err)
	_, err = bruno.payments.ReturnPayment(ctx(t), &walletv1.ReturnPaymentRequest{PaymentId: paid.Id, AmountCents: 10, RequestId: requestID(t)})
	wantDenied(t, "ReturnPayment of Ana's payment as Bruno", err)
	_, err = bruno.payments.CreatePayment(ctx(t), &walletv1.CreatePaymentRequest{ResolutionId: resolution.ResolutionId, AmountCents: 100})
	wantDenied(t, "CreatePayment with Ana's resolution as Bruno", err)
	_, err = bruno.contests.ContestPayment(ctx(t), &walletv1.ContestPaymentRequest{
		PaymentId: paid.Id, Situation: walletv1.ContestSituation_CONTEST_SITUATION_OTHER, Details: "not mine", RequestId: requestID(t),
	})
	wantDenied(t, "ContestPayment of Ana's payment as Bruno", err)

	got, err := ana.payments.GetPayment(ctx(t), &walletv1.GetPaymentRequest{PaymentId: paid.Id})
	if err != nil || got.Payment.Id != paid.Id {
		t.Errorf("GetPayment of her own payment as Ana: %v, %v", got, err)
	}
}

// An id that points at nothing is refused as an object of someone else is, so a caller learns nothing from the answer.
func TestAnUnknownObjectIsRefusedLikeAnObjectOfAnotherCustomer(t *testing.T) {
	e := setup(t)
	needMTLS(t)
	paid := e.paidToCarlos(t, 100)
	bruno := e.asCustomer(t, "bruno")

	_, other := bruno.payments.GetPayment(ctx(t), &walletv1.GetPaymentRequest{PaymentId: paid.Id})
	_, unknown := bruno.payments.GetPayment(ctx(t), &walletv1.GetPaymentRequest{PaymentId: "0a1b2c3d-ffff-4000-8000-00000000ffff"})
	_, malformed := bruno.payments.GetPayment(ctx(t), &walletv1.GetPaymentRequest{PaymentId: "not-an-id"})

	for what, err := range map[string]error{"an unknown id": unknown, "a malformed id": malformed} {
		if other == nil || err == nil || status.Code(err) != codes.PermissionDenied || err.Error() != other.Error() {
			t.Errorf("%s: %v; want the answer an object of another customer gets (%v)", what, err, other)
		}
	}
}

// L1: a contest is opened and cancelled only by a customer with access to the account of the payment.
func TestAContestIsOpenedAndCancelledOnlyThroughTheOwningAccount(t *testing.T) {
	e := needMED(t)
	needMTLS(t)
	paid := e.paidToCarlos(t, 100)
	ana, bruno := e.asCustomer(t, "ana"), e.asCustomer(t, "bruno")

	res, err := ana.contests.ContestPayment(ctx(t), &walletv1.ContestPaymentRequest{
		PaymentId: paid.Id, Situation: walletv1.ContestSituation_CONTEST_SITUATION_OTHER, Details: "contested by its owner", RequestId: requestID(t),
	})
	if err != nil {
		t.Fatalf("ContestPayment as Ana: %v", err)
	}
	cancelled := false
	t.Cleanup(func() {
		if !cancelled {
			_, _ = ana.contests.CancelContest(ctx(t), &walletv1.CancelContestRequest{ContestId: res.Contest.Id})
		}
	})

	_, err = bruno.contests.GetContest(ctx(t), &walletv1.GetContestRequest{ContestId: res.Contest.Id})
	wantDenied(t, "GetContest of Ana's contest as Bruno", err)
	_, err = bruno.contests.CancelContest(ctx(t), &walletv1.CancelContestRequest{ContestId: res.Contest.Id})
	wantDenied(t, "CancelContest of Ana's contest as Bruno", err)

	got, err := ana.contests.CancelContest(ctx(t), &walletv1.CancelContestRequest{ContestId: res.Contest.Id})
	cancelled = err == nil
	if err != nil || got.Contest.Status != walletv1.ContestStatus_CONTEST_STATUS_CANCELLED {
		t.Errorf("CancelContest as Ana: %v, %v", got, err)
	}
}
