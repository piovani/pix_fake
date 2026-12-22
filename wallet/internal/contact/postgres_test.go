package contact_test

import (
	"context"
	"errors"
	"testing"

	"pixfake/wallet/internal/contact"
	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/db/dbtest"
)

func TestContacts(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPool(t)
	l := customer.Ledger(pool)
	var ids []string
	for _, number := range []string{"001", "002"} {
		a, err := l.Open(ctx, ledger.Account{Branch: "0001", Number: number, HolderName: "Ana", TaxID: "52998224725"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a.ID)
	}
	ana, other := ids[0], ids[1]
	s := contact.New(contact.NewPostgres(pool), 2)
	add := func(account, nickname, key string) (contact.Contact, error) {
		return s.Add(ctx, contact.Contact{AccountID: account, Nickname: nickname, Key: key, KeyType: pix.KeyEmail})
	}

	b, err := add(ana, " Bruno ", "bruno@example.com")
	if err != nil || b.ID == "" || b.Nickname != "Bruno" || b.CreatedAt.IsZero() {
		t.Fatalf("add = %+v, %v", b, err)
	}
	if _, err := add(ana, "again", "bruno@example.com"); !errors.Is(err, contact.ErrExists) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := add(ana, "Alice", "alice@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := add(ana, "Carol", "carol@example.com"); !errors.Is(err, contact.ErrFull) {
		t.Fatalf("over the cap: %v", err)
	}
	if _, err := add(other, "Carol", "carol@example.com"); err != nil {
		t.Fatalf("the cap is per account: %v", err)
	}
	for name, c := range map[string]contact.Contact{
		"no nickname": {AccountID: ana, Key: "x@example.com", KeyType: pix.KeyEmail},
		"wrong type":  {AccountID: ana, Nickname: "x", Key: "x@example.com", KeyType: pix.KeyCPF},
	} {
		if _, err := s.Add(ctx, c); !errors.Is(err, contact.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if err := s.Remove(ctx, other, b.ID); err != nil {
		t.Fatal(err)
	}
	list, err := s.List(ctx, ana)
	if err != nil || len(list) != 2 || list[0].Nickname != "Alice" {
		t.Fatalf("another account removed a contact, or list = %+v, %v", list, err)
	}
	for range 2 {
		if err := s.Remove(ctx, ana, b.ID); err != nil {
			t.Fatal(err)
		}
	}
	if list, _ := s.List(ctx, ana); len(list) != 1 {
		t.Fatalf("list = %+v", list)
	}
}
