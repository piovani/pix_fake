package customer

import (
	"context"
	"errors"
	"testing"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/platform/db/dbtest"
)

const (
	openID  = "d0000000-0000-4000-8000-000000000001"
	open2ID = "d0000000-0000-4000-8000-000000000002"
)

func TestOpeningAnAccountMakesItsCustomerTheOwnerAndHolder(t *testing.T) {
	pool := dbtest.NewPool(t)
	ctx := context.Background()
	svc, accounts := New(NewPostgres(pool)), Ledger(pool)

	for _, a := range []ledger.Account{
		{ID: openID, Branch: "0001", Number: "00000001", HolderName: "Ana Souza", TaxID: cpfAna},
		{ID: open2ID, Branch: "0001", Number: "00000002", HolderName: "Padaria Ltda", TaxID: cnpjLtd},
	} {
		if _, err := accounts.Open(ctx, a); err != nil {
			t.Fatal(err)
		}
	}

	for id, want := range map[string]struct {
		kind Kind
		name string
	}{openID: {Person, "Ana Souza"}, open2ID: {Company, "Padaria Ltda"}} {
		holder, err := svc.Holder(ctx, id)
		if err != nil || holder.ID != id || holder.Kind != want.kind || holder.Name != want.name {
			t.Errorf("Holder(%s) = %+v, %v; want the customer %s, %s %q", id, holder, err, id, want.kind, want.name)
		}
		if err := svc.Authorize(ctx, id, id, Manage, 0); err != nil {
			t.Errorf("the new customer on its own account: %v", err)
		}
	}
}

func TestOpeningAnAccountForAnExistingCustomerLinksThatCustomer(t *testing.T) {
	pool := dbtest.NewPool(t)
	ctx := context.Background()
	svc, accounts := New(NewPostgres(pool)), Ledger(pool)
	ana, err := svc.Create(ctx, Customer{Kind: Person, Name: "Ana Souza", TaxID: cpfAna})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := accounts.Open(ctx, ledger.Account{ID: openID, Branch: "0001", Number: "00000001", HolderName: "Casa da Ana", TaxID: cpfAna, HolderID: ana.ID}); err != nil {
		t.Fatal(err)
	}

	if holder, err := svc.Holder(ctx, openID); err != nil || holder.ID != ana.ID {
		t.Errorf("Holder = %+v, %v; want Ana", holder, err)
	}
	if _, err := svc.Get(ctx, openID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a customer with the account's id exists (%v); linking an existing customer must not make another", err)
	}
}

func TestOpeningAnAccountForAnUnknownCustomerLeavesNoAccount(t *testing.T) {
	pool := dbtest.NewPool(t)
	ctx := context.Background()
	accounts := Ledger(pool)

	_, err := accounts.Open(ctx, ledger.Account{ID: openID, Branch: "0001", Number: "00000001", HolderName: "Nobody", TaxID: cpfAna,
		HolderID: "d0000000-0000-4000-8000-0000000000ff"})

	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Open = %v; want ErrNotFound", err)
	}
	if _, err := accounts.Account(ctx, openID); !errors.Is(err, ledger.ErrAccountNotFound) {
		t.Errorf("the account exists after a failed Open: %v", err)
	}
}

func TestOpeningTheSameAccountAgainIsStillRefusedAndKeepsItsHolder(t *testing.T) {
	pool := dbtest.NewPool(t)
	ctx := context.Background()
	svc, accounts := New(NewPostgres(pool)), Ledger(pool)
	a := ledger.Account{ID: openID, Branch: "0001", Number: "00000001", HolderName: "Ana Souza", TaxID: cpfAna}
	if _, err := accounts.Open(ctx, a); err != nil {
		t.Fatal(err)
	}

	if _, err := accounts.Open(ctx, a); !errors.Is(err, ledger.ErrAccountExists) {
		t.Errorf("second Open = %v; want ErrAccountExists", err)
	}
	if holder, err := svc.Holder(ctx, openID); err != nil || holder.Name != "Ana Souza" {
		t.Errorf("Holder = %+v, %v", holder, err)
	}
}

// noHolders is a ledger.Holders that knows nobody: an account opened with it has no customer, which is what the tests of the
// customer module need to grant access to customers they make themselves.
type noHolders struct{}

func (noHolders) HolderOf(context.Context, string) (string, string, bool, error) {
	return "", "", false, nil
}
func (noHolders) OpenHolder(context.Context, string, string, string, string) error { return nil }
