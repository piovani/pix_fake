// Package automatictest is the contract every automatic.Store must meet, run against each implementation.
package automatictest

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"pixfake/mock/spi/internal/automatic"
)

// Resetter is a store whose Reset clears the Pix Automático too.
type Resetter interface {
	automatic.Store
	Reset(ctx context.Context) error
}

func Run(t *testing.T, newStore func(t *testing.T) Resetter) {
	ctx := context.Background()
	at := time.Date(2026, 12, 10, 13, 0, 0, 0, time.UTC)
	r := automatic.Recurrence{
		ID: "RR9900000320261210abcdefghijk", Participant: "99000003", RequestID: "SC9900000320261210abcdefghijk", Account: "00678901",
		Branch: "0001", AccountType: "CACC", CreditorName: "Mercadinho do Zé ME", CreditorTaxID: "45678912000155", PayerISPB: "99000001",
		PayerBranch: "0001", PayerAccount: "00123456", PayerTaxID: "52998224725", Frequency: "MNTH", FirstDate: "2026-12-10",
		AmountCents: 4990, Contract: "C1", Description: "Plano", Status: automatic.Sent, CreatedAt: at, ExpiresAt: at.Add(time.Hour),
		UpdatedAt: at,
	}
	in := automatic.Instruction{
		EndToEndID: "E9900000320261210150012345678901", Participant: r.Participant, TxID: "abcdefghijklmnopqrstuvwxyz12",
		MandateID: r.ID, Date: "2026-12-10", AmountCents: 4990, Purpose: "AGND", Message: "Dezembro", Status: automatic.InstructionSent,
		CreatedAt: at, UpdatedAt: at, CancellationID: "CA9900000320261210abcdefghijk", CancellationBy: "RECEIVER",
		CancellationReason: "SLCR", CancellationStatus: automatic.CancellationRejected, CancellationRejection: "FBRD",
	}

	t.Run("recurrences", func(t *testing.T) {
		s := newStore(t)
		if err := s.CreateRecurrence(ctx, r); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateRecurrence(ctx, r); !errors.Is(err, automatic.ErrExists) {
			t.Fatalf("again: %v", err)
		}
		got, err := s.Recurrence(ctx, r.ID)
		if err != nil || !got.CreatedAt.Equal(at) || !got.ExpiresAt.Equal(r.ExpiresAt) {
			t.Fatalf("read = %+v, %v", got, err)
		}
		got.CreatedAt, got.ExpiresAt, got.UpdatedAt = r.CreatedAt, r.ExpiresAt, r.UpdatedAt
		if got != r {
			t.Fatalf("read = %+v\nwant %+v", got, r)
		}
		if _, err := s.Recurrence(ctx, "nope"); !errors.Is(err, automatic.ErrNotFound) {
			t.Fatalf("unknown: %v", err)
		}
		got, err = s.UpdateRecurrence(ctx, r.ID, func(r *automatic.Recurrence) bool {
			r.Status, r.ConfirmationID, r.PayerCity = automatic.Approved, "IS1", "0000000"
			return true
		})
		if err != nil || got.Status != automatic.Approved {
			t.Fatalf("update = %+v, %v", got, err)
		}
		got, err = s.UpdateRecurrence(ctx, r.ID, func(r *automatic.Recurrence) bool {
			r.Status = automatic.Rejected
			return false
		})
		if err != nil || got.Status != automatic.Approved {
			t.Fatalf("unchanged = %+v, %v", got, err)
		}
		if got, _ := s.Recurrence(ctx, r.ID); got.Status != automatic.Approved || got.PayerCity != "0000000" {
			t.Fatalf("stored = %+v", got)
		}
		if _, err := s.UpdateRecurrence(ctx, "nope", func(*automatic.Recurrence) bool { return true }); !errors.Is(err, automatic.ErrNotFound) {
			t.Fatalf("update unknown: %v", err)
		}
	})

	t.Run("recurrences offered by QR code", func(t *testing.T) {
		s := newStore(t)
		if err := s.CreateRecurrence(ctx, r); err != nil {
			t.Fatal(err)
		}
		offer := r
		offer.ID, offer.Status, offer.Journey, offer.Token = "RR9900000320261210qrqrqrqrqrq", automatic.Offered, 4, "tok"
		offer.RequestID, offer.PayerISPB, offer.PayerBranch, offer.PayerAccount, offer.PayerTaxID = "", "", "", "", ""
		offer.ChargeTxID, offer.StaticKey, offer.StaticAmountCents = "tx", "key", 100
		offer.DebtorName, offer.DebtorTaxID = "Carlos Mendes", "39053344705"
		if err := s.CreateRecurrence(ctx, offer); err != nil {
			t.Fatal(err)
		}
		got, err := s.RecurrenceByToken(ctx, "tok")
		got.CreatedAt, got.ExpiresAt, got.UpdatedAt = offer.CreatedAt, offer.ExpiresAt, offer.UpdatedAt
		if err != nil || got != offer {
			t.Fatalf("by token = %+v, %v", got, err)
		}
		for _, token := range []string{"nope", ""} {
			if _, err := s.RecurrenceByToken(ctx, token); !errors.Is(err, automatic.ErrNotFound) {
				t.Fatalf("token %q: %v", token, err)
			}
		}
	})

	t.Run("instructions", func(t *testing.T) {
		s := newStore(t)
		if err := s.CreateRecurrence(ctx, r); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateInstruction(ctx, in); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateInstruction(ctx, in); !errors.Is(err, automatic.ErrExists) {
			t.Fatalf("again: %v", err)
		}
		later := in
		later.EndToEndID, later.CreatedAt = "E9900000320261211150012345678901", at.Add(time.Minute)
		if err := s.CreateInstruction(ctx, later); err != nil {
			t.Fatal(err)
		}
		got, err := s.Instruction(ctx, in.EndToEndID)
		if err != nil || !got.CreatedAt.Equal(at) {
			t.Fatalf("read = %+v, %v", got, err)
		}
		got.CreatedAt, got.UpdatedAt = in.CreatedAt, in.UpdatedAt
		if got != in {
			t.Fatalf("read = %+v\nwant %+v", got, in)
		}
		list, err := s.Instructions(ctx, r.ID)
		if err != nil || len(list) != 2 || list[0].EndToEndID != in.EndToEndID {
			t.Fatalf("list = %+v, %v", list, err)
		}

		// Concurrent updates are applied one at a time.
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = s.UpdateInstruction(ctx, in.EndToEndID, func(i *automatic.Instruction) bool {
					i.AmountCents++
					return true
				})
			}()
		}
		wg.Wait()
		if got, _ := s.Instruction(ctx, in.EndToEndID); got.AmountCents != in.AmountCents+8 {
			t.Fatalf("amount after concurrent updates = %d", got.AmountCents)
		}
		if _, err := s.Instruction(ctx, "nope"); !errors.Is(err, automatic.ErrNotFound) {
			t.Fatalf("unknown: %v", err)
		}
		if err := s.Reset(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Recurrence(ctx, r.ID); !errors.Is(err, automatic.ErrNotFound) {
			t.Fatalf("after reset: %v", err)
		}
	})
}
