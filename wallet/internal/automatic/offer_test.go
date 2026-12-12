package automatic

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
)

type locations struct {
	payload pix.RecPayload
	err     error
}

func (l *locations) ReadRecurrence(context.Context, string) (pix.RecPayload, string, error) {
	return l.payload, "header.payload.signature", l.err
}

func recPayload(t *testing.T) pix.RecPayload {
	t.Helper()
	seq++
	id := "RR" + bankISPB + "20261210qr" + string(rune('a'+seq%26)) + "bcdefghi"
	var p pix.RecPayload
	if err := json.Unmarshal([]byte(`{"idRec":"`+id+`",
		"vinculo":{"objeto":"Plano","contrato":"CT-2","devedor":{"cpf":"39053344705","nome":"Carlos Mendes"}},
		"calendario":{"dataInicial":"2026-12-10","periodicidade":"MENSAL"},
		"valor":{"valorMinimoRecebedor":"5.00"},
		"recebedor":{"cnpj":"`+cnpj+`","nome":"Mercadinho do Zé ME","ispbParticipante":"`+bankISPB+`"},
		"politicaRetentativa":"PERMITE_3R_7D",
		"atualizacao":[{"status":"CRIADA","data":"2026-12-01T12:00:00Z"}]}`), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// offered reads a composite code of the journey, with a payment resolution of 1234 cents but for journey 2.
func (f *fixture) offered(t *testing.T, journey int) (payment.RecurrenceOffer, string) {
	t.Helper()
	f.svc.WithLocations(&locations{payload: recPayload(t)})
	in := payment.RecurrenceRead{AccountID: anaID, Location: "bank.example/rec/x", Journey: journey}
	if journey != payment.JourneyAuthorize {
		// the offer points at a resolution the payment module saved
		if err := f.pool.QueryRow(context.Background(), `INSERT INTO resolutions (account_id, key, end_to_end_id, payee, expires_at)
			VALUES ($1, 'k', 'E' || substr(md5(random()::text), 1, 31), '{}', $2) RETURNING id::text`,
			anaID, start.Add(time.Hour)).Scan(&in.ResolutionID); err != nil {
			t.Fatal(err)
		}
		in.AmountCents = 1234
	}
	o, err := f.svc.OfferRecurrence(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return o, in.ResolutionID
}

// confirmed checks the pain.012 last sent is the customer's confirmation of the journey.
func (f *fixture) confirmed(t *testing.T, o payment.RecurrenceOffer, event string, updated time.Time) {
	t.Helper()
	r := f.report(t)
	m := r.Mandate
	if !r.Accepted || r.Status != pix.MandateConfirmed || m.ID != o.RecurrenceID || m.Ref != "" || m.PayerCity != "3304557" ||
		m.PayerTaxID != anaTaxID || m.CreditorISPB != bankISPB || m.DebtorTaxID != "39053344705" {
		t.Fatalf("confirmation: %+v", r)
	}
	if !m.At("UPDT").Equal(updated) || !m.At(event).Equal(start) || !m.At("CRTN").Equal(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("events: %+v", m.Events)
	}
}

func TestOfferJourney2(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	o, _ := f.offered(t, payment.JourneyAuthorize)
	if o.Journey != 2 || o.FloorCents != 500 || o.Frequency != "MNTH" || !o.Retries || f.bank.count() != 0 {
		t.Fatalf("offer: %+v", o)
	}
	for name, in := range map[string]AcceptOfferInput{
		"below the floor": {AccountID: anaID, OfferID: o.ID, MaxCents: 100},
		"amount":          {AccountID: anaID, OfferID: o.ID, AmountCents: 100},
	} {
		if _, err := f.svc.AcceptOffer(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := f.svc.AcceptOffer(ctx, AcceptOfferInput{AccountID: "a0000000-0000-4000-8000-000000000009", OfferID: o.ID}); !errors.Is(err, ErrOfferNotFound) {
		t.Errorf("another account: %v", err)
	}

	f.bank.fail = pix.ErrUnavailable
	in := AcceptOfferInput{AccountID: anaID, OfferID: o.ID, MaxCents: 600}
	if _, err := f.svc.AcceptOffer(ctx, in); !errors.Is(err, pix.ErrUnavailable) {
		t.Fatalf("SPI down: %v", err)
	}
	f.bank.fail = nil
	if n, err := f.svc.TrackOffers(ctx); err != nil || n != 1 {
		t.Fatalf("TrackOffers = %d, %v", n, err)
	}
	f.confirmed(t, o, "AUT2", start)
	got, err := f.svc.AcceptOffer(ctx, in)
	if err != nil || got.Offer.Status != OfferCompleted || got.Mandate.Status != Active || got.Mandate.Journey != 2 ||
		got.Mandate.MaxCents != 600 || got.Mandate.ScheduleID == "" {
		t.Fatalf("accepted: %+v, %v", got, err)
	}
	f.confirmed(t, o, "AUT2", start)
	if _, err := f.svc.AcceptOffer(ctx, AcceptOfferInput{AccountID: anaID, OfferID: o.ID}); !errors.Is(err, ErrStatus) {
		t.Errorf("other data: %v", err)
	}
}

func TestOfferJourney3(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	o, _ := f.offered(t, payment.JourneyPayAndAccept)
	in := AcceptOfferInput{AccountID: anaID, OfferID: o.ID, Message: "first"}

	f.payments.payErr = ledger.ErrInsufficientFunds
	if _, err := f.svc.AcceptOffer(ctx, in); !errors.Is(err, ledger.ErrInsufficientFunds) {
		t.Fatalf("no funds: %v", err)
	}
	f.payments.payErr = nil

	got, err := f.svc.AcceptOffer(ctx, in)
	if err != nil || got.Offer.Status != OfferAccepted || got.Offer.PaymentID == "" || got.Mandate.ID != "" {
		t.Fatalf("waiting for the payment: %+v, %v", got, err)
	}
	if n, err := f.svc.TrackOffers(ctx); err != nil || n != 0 || f.bank.count() != 0 {
		t.Fatalf("not settled yet: %d, %v, %d sent", n, err, f.bank.count())
	}
	f.payments.status = payment.Settled
	if n, err := f.svc.Track(ctx); err != nil || n != 1 {
		t.Fatalf("Track = %d, %v", n, err)
	}
	f.confirmed(t, o, "AUT3", start.Add(time.Minute))
	got, err = f.svc.AcceptOffer(ctx, in)
	if err != nil || got.Offer.Status != OfferCompleted || got.Mandate.Journey != 3 {
		t.Fatalf("completed: %+v, %v", got, err)
	}

	// the receiver did not see the payment: no authorization after all
	back := f.report(t).Mandate
	back.Ref = got.Mandate.ConfirmationID
	if err := f.svc.OnReport(ctx, pix.MandateReport{Reason: "AP08", Mandate: back}); err != nil {
		t.Fatal(err)
	}
	if m, err := f.svc.Get(ctx, anaID, o.RecurrenceID); err != nil || m.Status != Rejected || m.Reason != "AP08" {
		t.Fatalf("refused by the receiver: %+v, %v", m, err)
	}
}

func TestOfferJourney3Rejected(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	o, _ := f.offered(t, payment.JourneyPayAndAccept)
	in := AcceptOfferInput{AccountID: anaID, OfferID: o.ID, AmountCents: 1234}
	if _, err := f.svc.AcceptOffer(ctx, in); err != nil {
		t.Fatal(err)
	}
	f.payments.status = payment.Rejected
	got, err := f.svc.AcceptOffer(ctx, in)
	if err != nil || got.Offer.Status != OfferFailed || got.Offer.Reason != "AC06" || f.bank.count() != 0 {
		t.Fatalf("rejected payment: %+v, %v", got, err)
	}
	if _, err := f.svc.Get(ctx, anaID, o.RecurrenceID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no authorization: %v", err)
	}
}

func TestOfferJourney4(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	o, resolution := f.offered(t, payment.JourneyPayThenOffer)
	in := AcceptOfferInput{AccountID: anaID, OfferID: o.ID}
	if _, err := f.svc.AcceptOffer(ctx, in); !errors.Is(err, ErrStatus) {
		t.Fatalf("before paying: %v", err)
	}
	if _, err := f.payments.Pay(ctx, payment.PayInput{ResolutionID: resolution, AmountCents: 1234}); err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.AcceptOffer(ctx, in)
	if err != nil || got.Offer.Status != OfferCompleted || got.Mandate.Journey != 4 {
		t.Fatalf("accepted: %+v, %v", got, err)
	}
	f.confirmed(t, o, "AUT4", start)

	f.set(start.Add(OfferTTL))
	late, _ := f.offered(t, payment.JourneyAuthorize)
	f.set(start.Add(2 * OfferTTL))
	if _, err := f.svc.AcceptOffer(ctx, AcceptOfferInput{AccountID: anaID, OfferID: late.ID}); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired offer: %v", err)
	}
}

func TestOfferRefused(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	read := payment.RecurrenceRead{AccountID: anaID, Location: "bank.example/rec/x", Journey: payment.JourneyAuthorize}
	if _, err := f.svc.OfferRecurrence(ctx, read); !errors.Is(err, payment.ErrQRCodeUnsupported) {
		t.Fatalf("no location client: %v", err)
	}
	approved := recPayload(t)
	approved.Atualizacao = append(approved.Atualizacao, approved.Atualizacao[0])
	approved.Atualizacao[1].Status, approved.Atualizacao[1].Data = "APROVADA", start
	own := recPayload(t)
	own.Recebedor.ISPBParticipante = walletISPB
	ended := recPayload(t)
	ended.Calendario.DataInicial, ended.Calendario.DataFinal = "2026-01-01", "2026-02-01"
	badPolicy := recPayload(t)
	badPolicy.PoliticaRetentativa = pix.RecNoRetries
	for name, c := range map[string]struct {
		l    locations
		want error
	}{
		"approved already": {locations{payload: approved}, payment.ErrRecurrenceUnavailable},
		"ended":            {locations{payload: ended}, payment.ErrRecurrenceUnavailable},
		"own receiver":     {locations{payload: own}, payment.ErrQRCodeUnsupported},
		"policy and id":    {locations{payload: badPolicy}, payment.ErrQRCodeInvalid},
		"unknown":          {locations{err: pix.ErrChargeNotFound}, payment.ErrRecurrenceUnavailable},
		"badly signed":     {locations{err: pix.ErrChargeInvalid}, payment.ErrQRCodeInvalid},
		"location is down": {locations{err: pix.ErrUnavailable}, pix.ErrUnavailable},
	} {
		f.svc.WithLocations(&c.l)
		if _, err := f.svc.OfferRecurrence(ctx, read); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}
