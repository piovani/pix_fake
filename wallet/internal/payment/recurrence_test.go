package payment

import (
	"context"
	"errors"
	"testing"

	"pixfake/wallet/internal/brcode"
)

type fakeRecurrences struct {
	asked []RecurrenceRead
	err   error
}

func (f *fakeRecurrences) OfferRecurrence(_ context.Context, in RecurrenceRead) (RecurrenceOffer, error) {
	f.asked = append(f.asked, in)
	return RecurrenceOffer{ID: "offer", Journey: in.Journey, ReceiverName: "Loja", ReceiverISPB: "99000003"}, f.err
}

func composite(t *testing.T, c brcode.Code) string {
	t.Helper()
	c.RecURL, c.Name, c.City = "pix.alfa.example/qr/v2/rec/tok", "Carla Dias", "Recife"
	s, err := brcode.Encode(c)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestResolveCompositeQRCode(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.charge("12.00", false)
	only := composite(t, brcode.Code{})
	immediate := composite(t, brcode.Code{URL: "pix.alfa.example/qr/v2/cob/tok"})
	static := composite(t, brcode.Code{Key: "bruno@example.com", AmountCents: 500})

	if _, err := f.svc.ResolveQRCode(ctx, anaID, only); !errors.Is(err, ErrQRCodeUnsupported) {
		t.Fatalf("no recurrences: %v", err)
	}
	rec := &fakeRecurrences{}
	f.svc.WithRecurrences(rec)

	r, err := f.svc.ResolveQRCode(ctx, anaID, only)
	if err != nil || r.ID != "" || r.Recurrence == nil || r.Recurrence.Journey != JourneyAuthorize || r.Payee.Name != "Loja" {
		t.Fatalf("journey 2: %+v, %v", r, err)
	}
	r, err = f.svc.ResolveQRCode(ctx, anaID, immediate)
	if err != nil || r.ID == "" || r.AmountCents != 1200 || r.Recurrence == nil || r.Recurrence.Journey != JourneyPayAndAccept {
		t.Fatalf("journey 3: %+v, %v", r, err)
	}
	if got := rec.asked[1]; got.ResolutionID != r.ID || got.AmountCents != 1200 || got.Location != "pix.alfa.example/qr/v2/rec/tok" {
		t.Fatalf("asked %+v", got)
	}
	r, err = f.svc.ResolveQRCode(ctx, anaID, static)
	if err != nil || r.AmountCents != 500 || r.Recurrence == nil || r.Recurrence.Journey != JourneyPayThenOffer {
		t.Fatalf("journey 4: %+v, %v", r, err)
	}

	otherHost := composite(t, brcode.Code{URL: "pix.beta.example/qr/v2/cob/tok"})
	if _, err := f.svc.ResolveQRCode(ctx, anaID, otherHost); !errors.Is(err, ErrQRCodeInvalid) {
		t.Fatalf("two hosts: %v", err)
	}
	rec.err = ErrRecurrenceUnavailable
	for _, code := range []string{only, immediate} {
		if _, err := f.svc.ResolveQRCode(ctx, anaID, code); !errors.Is(err, ErrRecurrenceUnavailable) {
			t.Fatalf("recurrence unavailable: %v", err)
		}
	}
	r, err = f.svc.ResolveQRCode(ctx, anaID, static)
	if err != nil || r.ID == "" || r.Recurrence != nil {
		t.Fatalf("journey 4 without the offer: %+v, %v", r, err)
	}
}
