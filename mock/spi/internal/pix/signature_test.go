package pix_test

import (
	"context"
	"errors"
	"testing"

	"pixfake/mock/spi/internal/iso"
)

func TestAMessageThatFailsVerificationGetsAnAdmi002AndMovesNothing(t *testing.T) {
	e := newEnv(t, nil)
	e.proc.Verify = func(string, []byte) error { return errors.New("xmldsig: digest does not match") }

	ids, err := e.svc.Receive(context.Background(), wallet, [][]byte{order{sender: wallet}.body(t)})
	if err != nil {
		t.Fatal(err)
	}

	got := e.read(wallet)
	if len(got) != 1 {
		t.Fatalf("got %d messages", len(got))
	}
	a, err := iso.ParseAdmi002(got[0].Body)
	if err != nil {
		t.Fatal(err)
	}
	if a.Ref() != ids[0] || a.Reason() != "Assinatura inválida" || a.Document.Admi.Rsn.Description != "xmldsig: digest does not match" {
		t.Fatalf("admi.002 = %+v", a.Document.Admi)
	}
}
