package e2e

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/seed"
)

func (e env) payConcurrently(t *testing.T, calls []*walletv1.CreatePaymentRequest) ([]*walletv1.Payment, []error) {
	t.Helper()
	payments := make([]*walletv1.Payment, len(calls))
	errs := make([]error, len(calls))
	var start, done sync.WaitGroup
	start.Add(1)
	for i, call := range calls {
		done.Add(1)
		go func() {
			defer done.Done()
			start.Wait()
			res, err := e.payments.CreatePayment(ctx(t), call)
			payments[i], errs[i] = res.GetPayment(), err
		}()
	}
	start.Done()
	done.Wait()
	return payments, errs
}

func TestEDefense_ConcurrentPaymentsOfOneResolutionPayOnce(t *testing.T) {
	const callers = 20
	e := setup(t)
	before := e.balance(t)
	r := e.resolve(t, brunoPhone)
	calls := make([]*walletv1.CreatePaymentRequest, callers)
	for i := range calls {
		calls[i] = &walletv1.CreatePaymentRequest{ResolutionId: r.ResolutionId, AmountCents: 1, Message: "race one resolution"}
	}

	payments, errs := e.payConcurrently(t, calls)

	ids := map[string]bool{}
	for i := range calls {
		if errs[i] != nil {
			t.Fatalf("call %d: %v; the repeats of one resolution must return the one payment", i, errs[i])
		}
		ids[payments[i].Id] = true
	}
	if len(ids) != 1 {
		t.Fatalf("%d concurrent calls made %d payments; want 1", callers, len(ids))
	}
	for id := range ids {
		e.waitFinished(t, id, 30*time.Second)
	}
	e.eventuallyAvailable(t, before.AvailableCents-1)
}

func TestEDefense_ConcurrentPaymentsOfDistinctResolutionsDebitExactlyEach(t *testing.T) {
	const callers = 10
	e := setup(t)
	before := e.balance(t)
	calls := make([]*walletv1.CreatePaymentRequest, callers)
	for i := range calls {
		calls[i] = &walletv1.CreatePaymentRequest{ResolutionId: e.resolve(t, brunoPhone).ResolutionId, AmountCents: 1, Message: "race distinct"}
	}

	payments, errs := e.payConcurrently(t, calls)

	for i := range calls {
		if errs[i] != nil {
			t.Fatalf("call %d: %v", i, errs[i])
		}
		e.waitFinished(t, payments[i].Id, 30*time.Second)
	}
	e.eventuallyAvailable(t, before.AvailableCents-callers)
}

func TestEDefense_AnotherAmountOnAnUsedResolutionIsRefused(t *testing.T) {
	e := setup(t)
	r := e.resolve(t, brunoPhone)
	first, err := e.pay(t, r.ResolutionId, 1, "first")
	if err != nil {
		t.Fatal(err)
	}
	e.waitFinished(t, first.Id, 30*time.Second)
	before := e.balance(t)

	if _, err := e.pay(t, r.ResolutionId, 2, "first"); err == nil {
		t.Fatal("the resolution of a payment of 1 centavo was used to pay 2")
	}

	if got := e.balance(t); got.AvailableCents != before.AvailableCents {
		t.Fatalf("balance %d -> %d after a refused call", before.AvailableCents, got.AvailableCents)
	}
}

func TestEDefense_ATxIDOfOneAccountDoesNotShowTheChargeOfAnother(t *testing.T) {
	e := needPixAPI(t)
	txID := uniqueTxID("e5shared")
	e.createCob(t, seed.AnaID, txID, anaEmail, "1.00", "ana")

	status := e.pixAPIDo(t, http.MethodPut, "/api/v2/cob/"+txID, seed.BrunoID,
		fmt.Sprintf(`{"calendario":{"expiracao":3600},"valor":{"original":"2.00"},"chave":%q}`, brunoPhone), nil)

	var seenByBruno walletCob
	readStatus := e.pixAPIDo(t, http.MethodGet, "/api/v2/cob/"+txID, seed.BrunoID, "", &seenByBruno)
	var seenByAna walletCob
	e.pixAPIDo(t, http.MethodGet, "/api/v2/cob/"+txID, seed.AnaID, "", &seenByAna)
	if seenByAna.Chave != anaEmail || seenByAna.Valor.Original != "1.00" {
		t.Fatalf("Ana's charge changed: %+v (Bruno's PUT answered %d)", seenByAna, status)
	}
	if readStatus == http.StatusOK && seenByBruno.Chave == anaEmail {
		t.Fatalf("Bruno read the charge of Ana through the shared txid: %+v", seenByBruno)
	}
}

func (e env) eventuallyAvailable(t *testing.T, want int64) {
	t.Helper()
	eventually(t, fmt.Sprintf("the available balance of Ana to be %d", want), func() bool {
		return e.balance(t).AvailableCents == want
	})
}
