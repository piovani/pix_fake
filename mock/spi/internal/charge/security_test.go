package charge_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"pixfake/mock/spi/internal/charge"
	"pixfake/mock/spi/internal/pix"
)

type countingNext struct{ calls atomic.Int32 }

func (c *countingNext) Decide(context.Context, pix.Payment) pix.Decision {
	c.calls.Add(1)
	return pix.Decision{Accept: true}
}

func TestEDefense_ConcurrentPaymentsOfOneChargeLetOnlyOneThrough(t *testing.T) {
	const payers = 50
	e := newEnv(t)
	c, _ := e.create(t, charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 1050, Expiration: 600})
	next := &countingNext{}
	responder := charge.Responder{Charges: e.svc, Next: next}
	decisions := make([]pix.Decision, payers)

	var start, done sync.WaitGroup
	start.Add(1)
	for i := range payers {
		done.Add(1)
		go func() {
			defer done.Done()
			start.Wait()
			decisions[i] = responder.Decide(context.Background(), pix.Payment{
				Kind: pix.KindPayment, Initiation: "QRDN", TxID: c.TxID, PayeeISPB: alfa, PayeeAccount: carlos, PayeeKey: key,
				AmountCents: 1050, EndToEndID: "E99000001202612141200" + string(rune('A'+i/26)) + string(rune('a'+i%26)) + "xxxxxxxx",
			})
		}()
	}
	start.Done()
	done.Wait()

	if got := next.calls.Load(); got != 1 {
		t.Fatalf("%d of %d concurrent payments of one charge reached the account; want 1", got, payers)
	}
	accepted, duplicates := 0, 0
	for _, d := range decisions {
		switch {
		case d.Accept:
			accepted++
		case d.ReasonCode == "DUPL":
			duplicates++
		}
	}
	if accepted != 1 || duplicates != payers-1 {
		t.Fatalf("accepted %d, refused as DUPL %d; want 1 and %d", accepted, duplicates, payers-1)
	}
}

func TestEDefense_AChargeHeldByAPaymentInFlightRefusesAnother(t *testing.T) {
	e := newEnv(t)
	c, _ := e.create(t, charge.Input{Participant: alfa, Account: carlos, Key: key, AmountCents: 1050, Expiration: 600})
	next := &countingNext{}
	responder := charge.Responder{Charges: e.svc, Next: next}
	pay := func(endToEnd string) pix.Decision {
		return responder.Decide(context.Background(), pix.Payment{
			Kind: pix.KindPayment, Initiation: "QRDN", TxID: c.TxID, PayeeISPB: alfa, PayeeAccount: carlos, PayeeKey: key,
			AmountCents: 1050, EndToEndID: endToEnd,
		})
	}

	first := pay("E99000001202612141200firstfirst01")
	second := pay("E99000001202612141200secondsecond1")

	if !first.Accept || second.Accept || second.ReasonCode != "DUPL" {
		t.Fatalf("first %+v, second %+v; want the first accepted and the second DUPL while the first is in flight", first, second)
	}
}
