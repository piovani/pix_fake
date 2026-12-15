package e2e

import (
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/seed"
)

func TestExploitL1_ACallerWithNoAccountContestsAndCancelsAPayment(t *testing.T) {
	e := needMED(t)
	paid := e.paidToCarlos(t, 100)

	res, err := e.contests.ContestPayment(ctx(t), &walletv1.ContestPaymentRequest{
		PaymentId: paid.Id, Situation: walletv1.ContestSituation_CONTEST_SITUATION_OTHER, Details: "contested by a caller with no account", RequestId: requestID(t),
	})
	if err != nil {
		t.Fatalf("ContestPayment with only the payment id: %v", err)
	}

	list, err := e.contests.ListContests(ctx(t), &walletv1.ListContestsRequest{AccountId: seed.AnaID})
	if err != nil {
		t.Fatalf("ListContests(Ana): %v", err)
	}
	found := false
	for _, c := range list.Contests {
		found = found || c.Id == res.Contest.Id
	}
	cancelled, err := e.contests.CancelContest(ctx(t), &walletv1.CancelContestRequest{ContestId: res.Contest.Id})
	if !found || err != nil || cancelled.Contest.Status != walletv1.ContestStatus_CONTEST_STATUS_CANCELLED {
		t.Fatalf("listed by Ana: %v; CancelContest: %v, %v; the finding is that the contest of Ana is opened, read and cancelled by a caller who proves nothing", found, cancelled, err)
	}
}

func TestLDefense_ContestRulesHoldForTheStateOfThePayment(t *testing.T) {
	e := needMED(t)
	paid := e.paidToCarlos(t, 100)
	first, err := e.contests.ContestPayment(ctx(t), &walletv1.ContestPaymentRequest{
		PaymentId: paid.Id, Situation: walletv1.ContestSituation_CONTEST_SITUATION_OTHER, Details: "first", RequestId: requestID(t),
	})
	if err != nil {
		t.Fatalf("first contest: %v", err)
	}
	t.Cleanup(func() {
		_, _ = e.contests.CancelContest(ctx(t), &walletv1.CancelContestRequest{ContestId: first.Contest.Id})
	})
	contest := func(paymentID, requestID string) error {
		_, err := e.contests.ContestPayment(ctx(t), &walletv1.ContestPaymentRequest{
			PaymentId: paymentID, Situation: walletv1.ContestSituation_CONTEST_SITUATION_OTHER, Details: "x", RequestId: requestID,
		})
		return err
	}

	missing := contest("00000000-0000-4000-8000-00000000dead", requestID(t))
	malformed := contest("not-a-uuid", requestID(t))
	again := contest(paid.Id, requestID(t))
	badRequestID := contest(paid.Id, "not-a-uuid")

	wantCode(t, "payment that does not exist", missing, codes.NotFound)
	for name, err := range map[string]error{"payment id that is not a uuid": malformed, "request id that is not a uuid": badRequestID} {
		if c := status.Code(err); c != codes.InvalidArgument && c != codes.NotFound {
			t.Errorf("%s: %v; want InvalidArgument or NotFound", name, err)
		}
	}
	if again == nil {
		t.Fatal("a second contest of the same payment, with another request id, was accepted")
	}
}

func TestLDefense_ContestOfAPaymentThatIsNotASettledPixToAnotherBankIsRefused(t *testing.T) {
	e := needMED(t)
	p, err := e.pay(t, e.resolve(t, brunoPhone).ResolutionId, 1, "book transfer")
	if err != nil {
		t.Fatal(err)
	}

	_, err = e.contests.ContestPayment(ctx(t), &walletv1.ContestPaymentRequest{
		PaymentId: p.Id, Situation: walletv1.ContestSituation_CONTEST_SITUATION_OTHER, Details: "x", RequestId: requestID(t),
	})

	if err == nil {
		t.Fatal("a transfer inside the wallet was contested; the MED is for payments sent to another bank")
	}
}
