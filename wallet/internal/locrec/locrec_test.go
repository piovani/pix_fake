package locrec

import (
	"context"
	"testing"
	"time"

	"pixfake/wallet/internal/automatic"
	"pixfake/wallet/internal/brcode"
	"pixfake/wallet/internal/cob"
	"pixfake/wallet/internal/pix"
)

type oneLocation struct {
	Store
	l Location
}

func (s *oneLocation) ByRec(_ context.Context, recID string) (Location, bool, error) {
	return s.l, s.l.RecID == recID, nil
}

func (s *oneLocation) SetTxID(_ context.Context, _ int64, txID string) error {
	s.l.TxID = txID
	return nil
}

type charges struct{ immediate, due map[string]cob.Charge }

func (c charges) get(m map[string]cob.Charge, txID string) (cob.Charge, error) {
	got, ok := m[txID]
	if !ok {
		return cob.Charge{}, cob.ErrNotFound
	}
	return got, nil
}

func (c charges) Get(_ context.Context, _, txID string) (cob.Charge, error) {
	return c.get(c.immediate, txID)
}

func (c charges) GetDue(_ context.Context, _, txID string) (cob.Charge, error) {
	return c.get(c.due, txID)
}

func TestTheJourneysWithAPayment(t *testing.T) {
	ctx := context.Background()
	charge := func(kind string) cob.Charge {
		return cob.Charge{Kind: kind, Status: "ATIVA", Location: cob.Location{ID: 1, Token: "t" + kind}}
	}
	ch := charges{immediate: map[string]cob.Charge{"now": charge(cob.KindCob)}, due: map[string]cob.Charge{"later": charge(cob.KindCobV)}}
	store := &oneLocation{l: Location{ID: 1, AccountID: "a", Token: "r", RecID: "RN1"}}
	s := New(store, nil, ch, nil, "wallet.example", "SAO PAULO", "99000001")
	rec := automatic.Recurrence{ID: "RN1", AccountID: "a", CreditorName: "Padaria"}
	confirmation := func(typ string) pix.Mandate {
		return pix.Mandate{Events: []pix.MandateEvent{{Type: typ, At: time.Now()}}}
	}

	for txID, want := range map[string]struct{ journey, url string }{
		"now":   {automatic.Journey3, "wallet.example/qr/v2/cob/tcob"},
		"later": {automatic.Journey4, "wallet.example/qr/v2/cobv/tcobv"},
	} {
		journey, code, err := s.Offer(ctx, "a", rec, txID)
		if err != nil || journey != want.journey {
			t.Fatalf("%s: %s, %v", txID, journey, err)
		}
		parsed, err := brcode.Parse(code)
		if err != nil || parsed.URL != want.url || parsed.RecURL != "wallet.example/qr/v2/rec/r" {
			t.Fatalf("%s: %+v, %v", txID, parsed, err)
		}
	}
	if _, _, err := s.Offer(ctx, "a", rec, "unknown"); err == nil {
		t.Fatal("an unknown txid made a code")
	}

	store.l.TxID = "now"
	if _, _, ok, err := s.Journey(ctx, rec, confirmation("AUT3")); ok || err != nil {
		t.Fatalf("journey 3 before the payment: %v, %v", ok, err)
	}
	paid := ch.immediate["now"]
	paid.Status = "CONCLUIDA"
	ch.immediate["now"] = paid
	if journey, txID, ok, err := s.Journey(ctx, rec, confirmation("AUT3")); !ok || err != nil || journey != automatic.Journey3 || txID != "now" {
		t.Fatalf("journey 3 after the payment: %s %s %v %v", journey, txID, ok, err)
	}
	if _, _, ok, _ := s.Journey(ctx, automatic.Recurrence{ID: "other"}, confirmation("AUT2")); ok {
		t.Fatal("a recurrence with no location was confirmed with no request")
	}
}
