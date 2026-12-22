package automatic

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
)

func TestAcceptOfferRules(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	two, _ := f.offered(t, payment.JourneyAuthorize)
	three, _ := f.offered(t, payment.JourneyPayAndAccept) // the code sets no amount: the payer chooses it
	tests := []struct {
		name string
		in   AcceptOfferInput
	}{
		{"negative maximum", AcceptOfferInput{OfferID: two.ID, MaxCents: -1}},
		{"message of journey 2", AcceptOfferInput{OfferID: two.ID, Message: "oi"}},
		{"amount required in journey 3", AcceptOfferInput{OfferID: three.ID, AmountCents: -5}},
		{"long message", AcceptOfferInput{OfferID: three.ID, AmountCents: 100, Message: strings.Repeat("a", payment.MaxMessage+1)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.in.AccountID = anaID
			if _, err := f.svc.AcceptOffer(ctx, tt.in); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
	if _, err := f.svc.AcceptOffer(ctx, AcceptOfferInput{AccountID: anaID, OfferID: "b0000000-0000-4000-8000-0000000000aa"}); !errors.Is(err, ErrOfferNotFound) {
		t.Errorf("unknown offer: %v", err)
	}

	// the account is blocked by the time the customer accepts
	accounts := customer.Ledger(f.pool)
	if err := accounts.SetStatus(ctx, anaID, ledger.Blocked); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AcceptOffer(ctx, AcceptOfferInput{AccountID: anaID, OfferID: two.ID}); !errors.Is(err, ErrInvalid) {
		t.Errorf("blocked account: %v", err)
	}
	if _, err := f.svc.OfferRecurrence(ctx, payment.RecurrenceRead{AccountID: anaID, Location: "x", Journey: payment.JourneyAuthorize}); !errors.Is(err, payment.ErrRecurrenceUnavailable) {
		t.Errorf("offer for a blocked account: %v", err)
	}
	if _, err := f.svc.OfferRecurrence(ctx, payment.RecurrenceRead{AccountID: "a0000000-0000-4000-8000-0000000000ff", Location: "x"}); err == nil {
		t.Error("offer for an unknown account")
	}
}

func TestAcceptOfferChargeSetByTheCode(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	o, _ := f.offered(t, payment.JourneyPayAndAccept) // 1234 cents
	if _, err := f.svc.AcceptOffer(ctx, AcceptOfferInput{AccountID: anaID, OfferID: o.ID, AmountCents: 999}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("another amount: %v", err)
	}
	if _, err := f.svc.AcceptOffer(ctx, AcceptOfferInput{AccountID: anaID, OfferID: o.ID, MaxCents: 100}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("maximum under the floor: %v", err)
	}
	got, err := f.svc.AcceptOffer(ctx, AcceptOfferInput{AccountID: anaID, OfferID: o.ID})
	if err != nil || got.Offer.AmountCents != 1234 || got.Offer.Status != OfferAccepted {
		t.Fatalf("accepted: %+v, %v", got, err)
	}
}

func TestAcceptOfferJourney4PaymentRejected(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	o, resolution := f.offered(t, payment.JourneyPayThenOffer)
	if _, err := f.payments.Pay(ctx, payment.PayInput{ResolutionID: resolution, AmountCents: 1234}); err != nil {
		t.Fatal(err)
	}
	f.payments.status = payment.Rejected
	if _, err := f.svc.AcceptOffer(ctx, AcceptOfferInput{AccountID: anaID, OfferID: o.ID}); !errors.Is(err, ErrStatus) {
		t.Fatalf("payment rejected: %v", err)
	}
}

func TestOfferTakesAPendingRequest(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(0)
	if err := f.svc.OnRequest(ctx, r); err != nil {
		t.Fatal(err)
	}
	// a request of journey 1 still pending for the same recurrence becomes the authorization
	p := recPayload(t)
	p.IDRec = r.ID
	f.svc.WithLocations(&locations{payload: p})
	o, err := f.svc.OfferRecurrence(ctx, payment.RecurrenceRead{AccountID: anaID, Location: "x", Journey: payment.JourneyAuthorize})
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.AcceptOffer(ctx, AcceptOfferInput{AccountID: anaID, OfferID: o.ID})
	if err != nil || got.Mandate.ID != r.ID || got.Mandate.Status != Active || got.Mandate.Journey != 2 || got.Offer.Status != OfferCompleted {
		t.Fatalf("accepted: %+v, %v", got, err)
	}
	// the recurrence is no longer to be offered
	if _, err := f.svc.OfferRecurrence(ctx, payment.RecurrenceRead{AccountID: anaID, Location: "x", Journey: payment.JourneyAuthorize}); !errors.Is(err, payment.ErrRecurrenceUnavailable) {
		t.Errorf("offer of an active one: %v", err)
	}
}

func TestTrackOffersGivesUpWithoutPayment(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	o, resolution := f.offered(t, payment.JourneyPayAndAccept)
	in := AcceptOfferInput{AccountID: anaID, OfferID: o.ID, AmountCents: 1234}
	if _, err := f.svc.AcceptOffer(ctx, in); err != nil {
		t.Fatal(err)
	}
	// the payment is gone and its resolution expired: no payment can come anymore
	delete(f.payments.paid, resolution)
	if n, err := f.svc.TrackOffers(ctx); err != nil || n != 0 {
		t.Fatalf("early: %d, %v", n, err)
	}
	f.set(start.Add(payment.ResolutionTTL + time.Minute))
	if n, err := f.svc.TrackOffers(ctx); err != nil || n != 1 {
		t.Fatalf("late: %d, %v", n, err)
	}
	got, err := f.svc.AcceptOffer(ctx, in)
	if err != nil || got.Offer.Status != OfferFailed || got.Offer.Reason != ReasonNotPaid {
		t.Fatalf("offer = %+v, %v", got.Offer, err)
	}
}

func TestOfferReadsOfAnotherAccountsRecurrence(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	other := request(0)
	other.PayerAccount = anaNumber
	if err := f.svc.OnRequest(ctx, other); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Accept(ctx, anaID, other.ID, 0); err != nil {
		t.Fatal(err)
	}
	p := recPayload(t)
	p.IDRec = other.ID
	f.svc.WithLocations(&locations{payload: p})
	if _, err := f.svc.OfferRecurrence(ctx, payment.RecurrenceRead{AccountID: anaID, Location: "x", Journey: payment.JourneyAuthorize}); !errors.Is(err, payment.ErrRecurrenceUnavailable) {
		t.Errorf("already active: %v", err)
	}
	bad := recPayload(t)
	bad.Calendario.Periodicidade = "DIARIA"
	f.svc.WithLocations(&locations{payload: bad})
	if _, err := f.svc.OfferRecurrence(ctx, payment.RecurrenceRead{AccountID: anaID, Location: "x"}); err == nil {
		t.Error("an invalid payload was offered")
	}
}
