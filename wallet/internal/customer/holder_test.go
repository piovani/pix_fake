package customer

import (
	"context"
	"errors"
	"testing"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/platform/db"
	"pixfake/wallet/internal/platform/db/dbtest"
)

func (f *fixture) grant(t *testing.T, account string, c Customer, role Role) {
	t.Helper()
	if err := f.svc.Grant(context.Background(), Access{AccountID: account, CustomerID: c.ID, Role: role}); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) holder(t *testing.T, account string) Customer {
	t.Helper()
	c, err := f.svc.Holder(context.Background(), account)
	if err != nil {
		t.Fatalf("Holder(%s): %v", account, err)
	}
	return c
}

func TestTheFirstOwnerOfAnAccountIsItsHolder(t *testing.T) {
	f := newFixture(t)
	f.grant(t, jointID, f.ana, Owner)
	f.grant(t, jointID, f.bru, Owner)

	if got := f.holder(t, jointID); got.ID != f.ana.ID {
		t.Errorf("holder = %s; want the first owner, Ana", got.Name)
	}
}

func TestADelegateOrAReaderIsNeverTheHolder(t *testing.T) {
	f := newFixture(t)
	f.grant(t, soloID, f.bru, Delegate)
	f.grant(t, soloID, f.ltd, ReadOnly)

	if _, err := f.svc.Holder(context.Background(), soloID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Holder with no owner: %v; want ErrNotFound", err)
	}
	f.grant(t, soloID, f.ana, Owner)
	if got := f.holder(t, soloID); got.ID != f.ana.ID {
		t.Errorf("holder = %s; want Ana, the only owner", got.Name)
	}
}

func TestSetHolderMovesItToAnotherOwnerOnly(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.grant(t, jointID, f.ana, Owner)
	f.grant(t, jointID, f.bru, Owner)
	f.grant(t, jointID, f.ltd, Delegate)

	if err := f.svc.SetHolder(ctx, jointID, f.bru.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.holder(t, jointID); got.ID != f.bru.ID {
		t.Errorf("holder = %s; want Bruno", got.Name)
	}
	if err := f.svc.SetHolder(ctx, jointID, f.ltd.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("SetHolder to a delegate: %v; want ErrInvalid", err)
	}
	if err := f.svc.SetHolder(ctx, jointID, "c0000000-0000-4000-8000-0000000000ff"); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetHolder to a customer with no access: %v; want ErrNotFound", err)
	}
	if got := f.holder(t, jointID); got.ID != f.bru.ID {
		t.Errorf("a refused SetHolder changed the holder to %s", got.Name)
	}
}

func TestTheHolderPassesToAnotherOwnerWhenItLeavesOrIsDemoted(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.grant(t, jointID, f.ana, Owner)
	f.grant(t, jointID, f.bru, Owner)

	if err := f.svc.Grant(ctx, Access{AccountID: jointID, CustomerID: f.ana.ID, Role: ReadOnly}); err != nil {
		t.Fatal(err)
	}
	if got := f.holder(t, jointID); got.ID != f.bru.ID {
		t.Errorf("after Ana was demoted the holder is %s; want Bruno", got.Name)
	}

	f.grant(t, jointID, f.ana, Owner)
	if err := f.svc.SetHolder(ctx, jointID, f.ana.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Revoke(ctx, jointID, f.ana.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.holder(t, jointID); got.ID != f.bru.ID {
		t.Errorf("after Ana was revoked the holder is %s; want Bruno", got.Name)
	}
}

func TestTwoFirstOwnersGrantedAtOnceLeaveOneHolder(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	done := make(chan error, 2)
	for _, c := range []Customer{f.ana, f.bru} {
		go func() { done <- f.svc.Grant(ctx, Access{AccountID: soloID, CustomerID: c.ID, Role: Owner}) }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}

	if _, err := f.svc.Holder(ctx, soloID); err != nil {
		t.Errorf("Holder: %v; want exactly one", err)
	}
}

func TestTheLedgerReadsTheHolderThroughTheCustomer(t *testing.T) {
	pool := dbtest.NewPool(t)
	ctx := context.Background()
	svc := New(NewPostgres(pool))
	accounts := ledger.New(pool, LedgerHolders(svc))
	// an account of the old shape: opened by a ledger that knows no holders, so it has no customer of its own
	if _, err := ledger.New(pool, noHolders{}).Open(ctx, ledger.Account{ID: jointID, Branch: "0001", Number: "00000001", HolderName: "old name", TaxID: cpfBru}); err != nil {
		t.Fatal(err)
	}
	ana, err := svc.Create(ctx, Customer{Kind: Person, Name: "Ana Souza", TaxID: cpfAna})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Grant(ctx, Access{AccountID: jointID, CustomerID: ana.ID, Role: Owner}); err != nil {
		t.Fatal(err)
	}

	byID, err := accounts.Account(ctx, jointID)
	if err != nil {
		t.Fatal(err)
	}
	byNumber, err := accounts.AccountByNumber(ctx, "0001", "00000001")
	if err != nil {
		t.Fatal(err)
	}

	for how, a := range map[string]ledger.Account{"Account": byID, "AccountByNumber": byNumber} {
		if a.HolderName != "Ana Souza" || a.TaxID != cpfAna {
			t.Errorf("%s: holder %q %q; want Ana Souza %s from the customer, not the account's columns", how, a.HolderName, a.TaxID, cpfAna)
		}
	}
}

func TestMigrationMakesTheOldestOwnerTheHolder(t *testing.T) {
	pool := dbtest.NewPoolAt(t, 29)
	ctx := context.Background()
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(`INSERT INTO accounts (id, branch, number, holder_name, tax_id) VALUES ('a0000000-0000-4000-8000-000000000001', '0001', '00000001', 'Casa', '52998224725')`)
	mustExec(`INSERT INTO customers (id, kind, name, tax_id) VALUES
		('c0000000-0000-4000-8000-000000000001', 'PERSON', 'Ana', '52998224725'), ('c0000000-0000-4000-8000-000000000002', 'PERSON', 'Bruno', '11144477735'),
		('c0000000-0000-4000-8000-000000000003', 'PERSON', 'Eduarda', '71428793860')`)
	mustExec(`INSERT INTO account_access (account_id, customer_id, role, created_at) VALUES
		('a0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000003', 'DELEGATE', now() - interval '3 day'),
		('a0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000002', 'OWNER', now() - interval '1 day'),
		('a0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'OWNER', now() - interval '2 day')`)

	if err := db.Migrate(pool.Config().ConnString()); err != nil {
		t.Fatal(err)
	}

	var name string
	if err := pool.QueryRow(ctx, `SELECT c.name FROM account_access x JOIN customers c ON c.id = x.customer_id WHERE x.is_holder`).Scan(&name); err != nil || name != "Ana" {
		t.Errorf("holder = %q, %v; want Ana, the oldest owner (not the older delegate)", name, err)
	}
}
