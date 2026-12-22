package pix

import (
	"context"
	"testing"
	"time"
)

type settledStore struct {
	PaymentStore
	stored Payment
}

func (s settledStore) GetPayment(context.Context, string) (Payment, error) { return s.stored, nil }

func (s settledStore) PIPosition(context.Context, string, []string, time.Time) (PIPosition, error) {
	return PIPosition{Set: true}, nil
}

// A repeat older than the idempotency window is still the same order, not a new one the funds must cover.
func TestCreatePaymentFindsAnOldOrderBeforeTheFunds(t *testing.T) {
	stored := Payment{ID: "E1", PayerISPB: "99000002", PayeeISPB: "99000001", AmountCents: 100, Status: StatusSettled}
	p := &Processor{participants: DefaultParticipants(), payments: settledStore{stored: stored}}
	existing, created, refused, err := p.createPayment(context.Background(), stored)
	if err != nil || created || refused != nil || existing != stored {
		t.Fatalf("existing %+v created %v refused %+v err %v", existing, created, refused, err)
	}
}
