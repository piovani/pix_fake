// Package chargetest is the contract every charge.Store must meet, run against each implementation.
package chargetest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"pixfake/mock/spi/internal/charge"
	"pixfake/mock/spi/internal/pix"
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

	t.Run("a cobv", func(t *testing.T) {
		s := newStore(t)
		due := c
		due.Expiration, due.Editable, due.DueDate, due.ValidityAfterDue = 0, false, "2026-12-10", 5
		due.Terms, due.DebtorName, due.DebtorTaxID = `{"multa":{"modalidade":2,"valorPerc":"2.00"}}`, "Ana Souza", "12345678909"
		if err := s.CreateCharge(ctx, due); err != nil {
			t.Fatal(err)
		}
		got, err := s.ChargeByToken(ctx, due.Token)
		if err != nil {
			t.Fatal(err)
		}
		got.CreatedAt = at
		if got != due {
			t.Fatalf("read = %+v\nwant %+v", got, due)
		}
	})

	t.Run("a troco", func(t *testing.T) {
		s := newStore(t)
		troco := c
		troco.Editable = false
		troco.Withdrawal = charge.Withdrawal{Kind: charge.KindTroco, CashCents: 5000, AgentMode: "AGTEC", Facilitator: "99000002"}
		if err := s.CreateCharge(ctx, troco); err != nil {
			t.Fatal(err)
		}
		got, err := s.Charge(ctx, troco.Participant, troco.TxID)
		if err != nil {
			t.Fatal(err)
		}
		got.CreatedAt = at
		if got != troco {
			t.Fatalf("read = %+v\nwant %+v", got, troco)
		}
	})

	t.Run("conclude once", func(t *testing.T) {
		s := newStore(t)
		if err := s.CreateCharge(ctx, c); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.ConcludeCharge(ctx, c.Participant, c.TxID, "E1", at); err != nil || ok {
			t.Fatalf("conclude without holding it: %v %v", ok, err)
		}
		if ok, err := s.ReserveCharge(ctx, c.Participant, c.TxID, "E1"); err != nil || !ok {
			t.Fatalf("reserve: %v %v", ok, err)
		}
		if ok, err := s.ConcludeCharge(ctx, c.Participant, c.TxID, "E2", at); err != nil || ok {
			t.Fatalf("conclude by a payment that does not hold it: %v %v", ok, err)
		}
		if ok, err := s.ConcludeCharge(ctx, c.Participant, c.TxID, "E1", at.Add(time.Minute)); err != nil || !ok {
			t.Fatalf("conclude: %v %v", ok, err)
		}
		if ok, err := s.ConcludeCharge(ctx, c.Participant, c.TxID, "E2", at); err != nil || ok {
			t.Fatalf("conclude again: %v %v", ok, err)
		}
		got, _ := s.Charge(ctx, c.Participant, c.TxID)
		if got.Status != charge.Concluded || got.EndToEndID != "E1" || !got.ConcludedAt.Equal(at.Add(time.Minute)) || got.ReservedBy != "" {
			t.Fatalf("concluded = %+v", got)
		}
		if ok, err := s.ReserveCharge(ctx, c.Participant, c.TxID, "E1"); err != nil || ok {
			t.Fatalf("reserve a concluded charge: %v %v", ok, err)
		}
		if ok, err := s.RemoveCharge(ctx, c.Participant, c.TxID); err != nil || ok {
			t.Fatalf("remove a concluded charge: %v %v", ok, err)
		}
		if ok, err := s.ConcludeCharge(ctx, c.Participant, "nope", "E3", at); err != nil || ok {
			t.Fatalf("conclude unknown: %v %v", ok, err)
		}
	})

	t.Run("reserve and release", func(t *testing.T) {
		s := newStore(t)
		if err := s.CreateCharge(ctx, c); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.ReserveCharge(ctx, c.Participant, "nope", "E1"); err != nil || ok {
			t.Fatalf("reserve unknown: %v %v", ok, err)
		}
		if ok, err := s.ReserveCharge(ctx, c.Participant, c.TxID, "E1"); err != nil || !ok {
			t.Fatalf("reserve: %v %v", ok, err)
		}
		if ok, err := s.ReserveCharge(ctx, c.Participant, c.TxID, "E1"); err != nil || !ok {
			t.Fatalf("reserve again by the same payment: %v %v", ok, err)
		}
		if ok, err := s.ReserveCharge(ctx, c.Participant, c.TxID, "E2"); err != nil || ok {
			t.Fatalf("reserve by another payment: %v %v", ok, err)
		}
		if got, _ := s.Charge(ctx, c.Participant, c.TxID); got.ReservedBy != "E1" || got.Status != charge.Active {
			t.Fatalf("reserved = %+v", got)
		}
		if err := s.ReleaseCharge(ctx, c.Participant, c.TxID, "E2"); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.Charge(ctx, c.Participant, c.TxID); got.ReservedBy != "E1" {
			t.Fatalf("released by a payment that did not hold it: %+v", got)
		}
		if err := s.ReleaseCharge(ctx, c.Participant, c.TxID, "E1"); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.Charge(ctx, c.Participant, c.TxID); got.ReservedBy != "" {
			t.Fatalf("after release = %+v", got)
		}
		if ok, err := s.ReserveCharge(ctx, c.Participant, c.TxID, "E2"); err != nil || !ok {
			t.Fatalf("reserve after release: %v %v", ok, err)
		}
	})

	t.Run("remove while held", func(t *testing.T) {
		s := newStore(t)
		if err := s.CreateCharge(ctx, c); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.ReserveCharge(ctx, c.Participant, c.TxID, "E1"); err != nil || !ok {
			t.Fatalf("reserve: %v %v", ok, err)
		}
		if ok, err := s.RemoveCharge(ctx, c.Participant, c.TxID); !errors.Is(err, charge.ErrInProgress) || ok {
			t.Fatalf("remove a held charge: %v %v", ok, err)
		}
		if got, _ := s.Charge(ctx, c.Participant, c.TxID); got.Status != charge.Active || got.ReservedBy != "E1" {
			t.Fatalf("after refused removal = %+v", got)
		}
		if err := s.ReleaseCharge(ctx, c.Participant, c.TxID, "E1"); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.RemoveCharge(ctx, c.Participant, c.TxID); err != nil || !ok {
			t.Fatalf("remove after release: %v %v", ok, err)
		}
		if ok, err := s.RemoveCharge(ctx, c.Participant, c.TxID); err != nil || ok {
			t.Fatalf("remove twice: %v %v", ok, err)
		}
		if ok, err := s.RemoveCharge(ctx, c.Participant, "nope"); err != nil || ok {
			t.Fatalf("remove unknown: %v %v", ok, err)
		}
	})

	t.Run("concurrent reservations", func(t *testing.T) {
		s := newStore(t)
		if err := s.CreateCharge(ctx, c); err != nil {
			t.Fatal(err)
		}
		const n = 8
		var wg sync.WaitGroup
		held := make([]bool, n)
		errs := make([]error, n)
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				held[i], errs[i] = s.ReserveCharge(ctx, c.Participant, c.TxID, fmt.Sprintf("E%d", i))
			}()
		}
		close(start)
		wg.Wait()
		winners := 0
		for i := range n {
			if errs[i] != nil {
				t.Fatal(errs[i])
			}
			if held[i] {
				winners++
			}
		}
		if winners != 1 {
			t.Fatalf("%d payments held the charge; want 1", winners)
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

// Backend is a charge store that also keeps the simulated banks' accounts.
type Backend interface {
	charge.Store
	pix.AccountStore
}

// RunResponder checks, against a store, that a charge is paid once however many payments arrive together, and that a
// rejected payment lets it be paid again.
func RunResponder(t *testing.T, newStore func(t *testing.T) Backend) {
	ctx := context.Background()
	const bank, number, key = "99000002", "00456789", "+5521999990003"
	setup := func(t *testing.T) (*charge.Service, charge.Charge) {
		t.Helper()
		s := newStore(t)
		if _, err := s.CreateAccount(ctx, pix.Account{
			ISPB: bank, Branch: "0001", Number: number, Type: "CACC", HolderTaxID: "39053344705", HolderName: "Carlos Mendes",
			Status: "ACTIVE", Scenario: pix.ScenarioNormal,
		}); err != nil {
			t.Fatal(err)
		}
		svc := charge.New(s, s, pix.DefaultParticipants(), "http://localhost:8081")
		c, _, err := svc.Create(ctx, charge.Input{Participant: bank, Account: number, Key: key, AmountCents: 1050})
		if err != nil {
			t.Fatal(err)
		}
		return svc, c
	}
	pay := func(c charge.Charge, e2e string) pix.Payment {
		return pix.Payment{Kind: pix.KindPayment, Initiation: "QRDN", TxID: c.TxID, EndToEndID: e2e, PayeeISPB: bank,
			PayeeAccount: number, PayeeKey: key, AmountCents: 1050, Status: pix.StatusSettled, SettledAt: time.Now()}
	}

	t.Run("concurrent payments", func(t *testing.T) {
		svc, c := setup(t)
		r := charge.Responder{Charges: svc, Next: pix.AcceptAll{}}
		const n = 8
		decisions := make([]pix.Decision, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				decisions[i] = r.Decide(ctx, pay(c, fmt.Sprintf("E%d", i)))
			}()
		}
		close(start)
		wg.Wait()
		winner := -1
		for i, d := range decisions {
			switch {
			case d.Accept && winner >= 0:
				t.Fatalf("payments %d and %d both accepted", winner, i)
			case d.Accept:
				winner = i
			case d.ReasonCode != "DUPL":
				t.Fatalf("payment %d: %+v; want DUPL", i, d)
			}
		}
		if winner < 0 {
			t.Fatal("no payment accepted")
		}
		if err := svc.OnSettled(ctx, pay(c, fmt.Sprintf("E%d", winner))); err != nil {
			t.Fatal(err)
		}
		if got, _, _ := svc.Get(ctx, bank, c.TxID); got.Status != charge.Concluded || got.EndToEndID != fmt.Sprintf("E%d", winner) {
			t.Fatalf("after settlement = %+v", got)
		}
	})

	t.Run("paid again after a rejection", func(t *testing.T) {
		svc, c := setup(t)
		r := charge.Responder{Charges: svc, Next: pix.AcceptAll{}}
		if d := r.Decide(ctx, pay(c, "E1")); !d.Accept {
			t.Fatalf("first payment: %+v", d)
		}
		if d := r.Decide(ctx, pay(c, "E2")); d.ReasonCode != "DUPL" {
			t.Fatalf("second payment while the first is in flight: %+v; want DUPL", d)
		}
		// The receiver or the SPI rejects the first after all (a refused pacs.002, a timeout).
		rejected := pay(c, "E1")
		rejected.Status = pix.StatusRejected
		if err := svc.OnRejected(ctx, rejected); err != nil {
			t.Fatal(err)
		}
		if d := r.Decide(ctx, pay(c, "E2")); !d.Accept {
			t.Fatalf("payment after the rejection: %+v", d)
		}
		if err := svc.OnSettled(ctx, pay(c, "E2")); err != nil {
			t.Fatal(err)
		}
		if got, _, _ := svc.Get(ctx, bank, c.TxID); got.Status != charge.Concluded || got.EndToEndID != "E2" {
			t.Fatalf("after settlement = %+v", got)
		}
	})
}
