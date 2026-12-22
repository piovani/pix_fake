package payment

import (
	"context"
	"errors"
	"testing"
	"time"

	"pixfake/wallet/internal/pix"
)

func TestAMessageWithABadSignatureMovesNothing(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, body, err := pix.NewPacs008(bancoAlfa, anaOrder(), time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	forged := pix.Message{ResourceID: "r1", Body: body, Invalid: errors.New("digest does not match")}

	if err := f.svc.Handle(ctx, forged); err != nil {
		t.Fatal(err)
	}
	if len(f.received(t)) != 0 || len(f.answers(t)) != 0 || f.balanceOf(t, anaID) != 100000 {
		t.Fatal("a forged order was taken")
	}

	// the same bytes with a good signature are an order
	if err := f.svc.Handle(ctx, pix.Message{ResourceID: "r1", Body: body}); err != nil {
		t.Fatal(err)
	}
	if len(f.received(t)) != 1 {
		t.Fatal("the genuine order was not taken")
	}

	_, settlement, err := pix.NewPacs002("00038166", credited(inboundID), time.Date(2026, 11, 21, 12, 0, 2, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Handle(ctx, pix.Message{ResourceID: "r2", Body: settlement, Invalid: errors.New("signer unknown")}); err != nil {
		t.Fatal(err)
	}
	if f.balanceOf(t, anaID) != 100000 {
		t.Fatal("a forged settlement credited the account")
	}
	if err := f.svc.Handle(ctx, pix.Message{ResourceID: "r2", Body: settlement}); err != nil {
		t.Fatal(err)
	}
	if f.balanceOf(t, anaID) != 101050 {
		t.Fatalf("the genuine settlement left %d", f.balanceOf(t, anaID))
	}
}
