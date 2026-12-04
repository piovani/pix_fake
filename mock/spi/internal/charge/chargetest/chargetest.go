// Package chargetest is the contract every charge.Store must meet, run against each implementation.
package chargetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"pixfake/mock/spi/internal/charge"
)

// Resetter is a charge store whose Reset clears the charges too.
type Resetter interface {
	charge.Store
	Reset(ctx context.Context) error
}

func Run(t *testing.T, newStore func(t *testing.T) Resetter) {
	ctx := context.Background()
	at := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	c := charge.Charge{
		Participant: "99000002", TxID: "abcdefghijklmnopqrstuvwxyz0123", Token: "tok1", Account: "00456789", Name: "Carlos Mendes",
		Key: "+5521999990003", AmountCents: 1050, Editable: true, Expiration: 600, PayerRequest: "Pedido?", Status: charge.Active,
		CreatedAt: at,
	}

	t.Run("create and read", func(t *testing.T) {
		s := newStore(t)
		if err := s.CreateCharge(ctx, c); err != nil {
			t.Fatal(err)
		}
		other := c
		other.Token = "tok2"
		if err := s.CreateCharge(ctx, other); !errors.Is(err, charge.ErrExists) {
			t.Fatalf("same txid: %v", err)
		}
		other.Participant = "99000003"
		if err := s.CreateCharge(ctx, other); err != nil {
			t.Fatalf("same txid at another bank: %v", err)
		}
		for _, get := range []func() (charge.Charge, error){
			func() (charge.Charge, error) { return s.Charge(ctx, c.Participant, c.TxID) },
			func() (charge.Charge, error) { return s.ChargeByToken(ctx, c.Token) },
		} {
			got, err := get()
			if err != nil || !got.CreatedAt.Equal(at) {
				t.Fatalf("read = %+v, %v", got, err)
			}
			got.CreatedAt = at
			if got != c {
				t.Fatalf("read = %+v\nwant %+v", got, c)
			}
		}
		if _, err := s.Charge(ctx, c.Participant, "nope"); !errors.Is(err, charge.ErrNotFound) {
			t.Fatalf("unknown txid: %v", err)
		}
		if _, err := s.ChargeByToken(ctx, "nope"); !errors.Is(err, charge.ErrNotFound) {
			t.Fatalf("unknown token: %v", err)
		}
	})

	t.Run("conclude once", func(t *testing.T) {
		s := newStore(t)
		if err := s.CreateCharge(ctx, c); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.ConcludeCharge(ctx, c.Participant, c.TxID, "E1", at.Add(time.Minute)); err != nil || !ok {
			t.Fatalf("conclude: %v %v", ok, err)
		}
		if ok, err := s.ConcludeCharge(ctx, c.Participant, c.TxID, "E2", at); err != nil || ok {
			t.Fatalf("conclude again: %v %v", ok, err)
		}
		got, _ := s.Charge(ctx, c.Participant, c.TxID)
		if got.Status != charge.Concluded || got.EndToEndID != "E1" || !got.ConcludedAt.Equal(at.Add(time.Minute)) {
			t.Fatalf("concluded = %+v", got)
		}
		if ok, err := s.RemoveCharge(ctx, c.Participant, c.TxID); err != nil || ok {
			t.Fatalf("remove a concluded charge: %v %v", ok, err)
		}
		if ok, err := s.ConcludeCharge(ctx, c.Participant, "nope", "E3", at); err != nil || ok {
			t.Fatalf("conclude unknown: %v %v", ok, err)
		}
	})

	t.Run("remove", func(t *testing.T) {
		s := newStore(t)
		if err := s.CreateCharge(ctx, c); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.RemoveCharge(ctx, c.Participant, c.TxID); err != nil || !ok {
			t.Fatalf("remove: %v %v", ok, err)
		}
		if got, _ := s.Charge(ctx, c.Participant, c.TxID); got.Status != charge.Removed {
			t.Fatalf("removed = %+v", got)
		}
		if ok, _ := s.ConcludeCharge(ctx, c.Participant, c.TxID, "E1", at); ok {
			t.Fatal("a removed charge was concluded")
		}
	})

	t.Run("reset", func(t *testing.T) {
		s := newStore(t)
		if err := s.CreateCharge(ctx, c); err != nil {
			t.Fatal(err)
		}
		if err := s.Reset(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Charge(ctx, c.Participant, c.TxID); !errors.Is(err, charge.ErrNotFound) {
			t.Fatalf("after reset: %v", err)
		}
	})
}
