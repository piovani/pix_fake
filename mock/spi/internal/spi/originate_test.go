package spi_test

import (
	"context"
	"errors"
	"testing"

	"pixfake/mock/spi/internal/memstore"
	"pixfake/mock/spi/internal/spi"
)

type recorder struct{ bodies []string }

func (r *recorder) Handle(_ context.Context, _ string, m spi.Message) {
	r.bodies = append(r.bodies, string(m.Body))
}

func TestOriginateSignsAsTheSimulatedBankBeforeReceiving(t *testing.T) {
	svc := spi.NewService(memstore.New(), 0)
	r := &recorder{}
	svc.SetHandler(r)
	svc.Sign = func(ispb string, body []byte) ([]byte, error) { return append(body, ispb...), nil }

	if _, err := svc.Originate(context.Background(), "99000002", []byte("<a/>")); err != nil {
		t.Fatal(err)
	}

	if len(r.bodies) != 1 || r.bodies[0] != "<a/>99000002" {
		t.Fatalf("handled %q", r.bodies)
	}
}

func TestOriginateReceivesNothingWhenSigningFails(t *testing.T) {
	svc := spi.NewService(memstore.New(), 0)
	r := &recorder{}
	svc.SetHandler(r)
	broken := errors.New("no key")
	svc.Sign = func(string, []byte) ([]byte, error) { return nil, broken }

	if _, err := svc.Originate(context.Background(), "99000002", []byte("<a/>")); !errors.Is(err, broken) || len(r.bodies) != 0 {
		t.Fatalf("err %v, handled %q", err, r.bodies)
	}
}

func TestDeliverQueuesTheSignedMessage(t *testing.T) {
	ctx := context.Background()
	svc := spi.NewService(memstore.New(), 0)
	svc.Seal = func(body []byte) ([]byte, error) { return append(body, "signed"...), nil }
	if _, err := svc.Deliver(ctx, "99000001", []byte("<a/>")); err != nil {
		t.Fatal(err)
	}

	token, err := svc.StartStream(ctx, "99000001")
	if err != nil {
		t.Fatal(err)
	}
	msgs, _, err := svc.Pull(ctx, "99000001", token, 1)

	if err != nil || len(msgs) != 1 || string(msgs[0].Body) != "<a/>signed" {
		t.Fatalf("%v, %v", msgs, err)
	}
}
