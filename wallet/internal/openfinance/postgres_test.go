package openfinance

import (
	"context"
	"errors"
	"testing"
	"time"

	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/platform/db/dbtest"
)

func TestPostgres(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPool(t)
	a, err := customer.Ledger(pool).Open(ctx, ledger.Account{Branch: "0001", Number: "001", HolderName: "Ana", TaxID: "52998224725"})
	if err != nil {
		t.Fatal(err)
	}
	s := NewPostgres(pool)
	in := Initiation{AccountID: a.ID, RequestID: "r", Key: "k", Creditor: Creditor{Name: "Bruno"}, AmountCents: 5,
		EndToEndID: "E1", CreatedAt: time.Now()}
	first, err := s.Insert(ctx, in)
	if err != nil || first.Creditor.Name != "Bruno" {
		t.Fatalf("Insert = %+v, %v", first, err)
	}
	in.EndToEndID = "E2"
	if again, err := s.Insert(ctx, in); err != nil || again.ID != first.ID || again.EndToEndID != "E1" {
		t.Fatalf("repeated Insert = %+v, %v", again, err)
	}
	if _, err := s.Get(ctx, "00000000-0000-4000-8000-000000000000", first.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("another account: %v", err)
	}

	paid := first
	paid.PaymentID, paid.PaymentStatus = "p", "RCVD"
	if err := s.Save(ctx, paid); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, first); err != nil { // a reader from before the payment
		t.Fatal(err)
	}
	if got, err := s.Get(ctx, a.ID, first.ID); err != nil || got.PaymentID != "p" {
		t.Errorf("the payment was taken back: %+v, %v", got, err)
	}

	in.RequestID, in.EndToEndID = "r2", "E3"
	second, err := s.Insert(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	no := second
	no.ConsentStatus, no.RejectionCode = Consumed, "NAO_INFORMADO"
	if err := s.Save(ctx, no); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, second); err != nil { // a reader from before the refusal
		t.Fatal(err)
	}
	if got, err := s.Get(ctx, a.ID, second.ID); err != nil || got.RejectionCode != "NAO_INFORMADO" {
		t.Errorf("the refusal was forgotten: %+v, %v", got, err)
	}
	no.PaymentID, no.PaymentStatus, no.RejectionCode = "p2", "RCVD", ""
	if err := s.Save(ctx, no); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get(ctx, a.ID, second.ID); err != nil || got.PaymentID != "p2" {
		t.Errorf("a payment after all: %+v, %v", got, err)
	}
}
