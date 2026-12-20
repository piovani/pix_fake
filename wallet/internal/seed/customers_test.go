package seed_test

import (
	"context"
	"errors"
	"testing"

	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pixkey"
	"pixfake/wallet/internal/platform/db/dbtest"
	"pixfake/wallet/internal/seed"
)

func TestCustomersAreSeededOnceWithAJointAccountAndADelegate(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPool(t)
	svc := customer.New(customer.NewPostgres(pool))
	if err := seed.Run(ctx, ledger.New(pool), pixkey.NewPostgres(pool)); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := seed.Customers(ctx, svc); err != nil {
			t.Fatal(err)
		}
	}

	for _, tt := range []struct {
		actor, account string
		action         customer.Action
		amount         int64
		want           error
	}{
		{seed.AnaID, seed.AnaID, customer.Manage, 0, nil},
		{seed.BrunoID, seed.BrunoID, customer.Manage, 0, nil},
		{seed.PadariaID, seed.PadariaID, customer.Manage, 0, nil},
		{seed.AnaID, seed.ConjuntaID, customer.Manage, 0, nil},
		{seed.BrunoID, seed.ConjuntaID, customer.Pay, 1_000_000, nil},
		{seed.EduardaID, seed.PadariaID, customer.Pay, seed.EduardaCeilingCents, nil},
		{seed.EduardaID, seed.PadariaID, customer.Pay, seed.EduardaCeilingCents + 1, customer.ErrDenied},
		{seed.EduardaID, seed.PadariaID, customer.Manage, 0, customer.ErrDenied},
		{seed.EduardaID, seed.AnaID, customer.Read, 0, customer.ErrDenied},
		{seed.PadariaID, seed.ConjuntaID, customer.Read, 0, customer.ErrDenied},
	} {
		if err := svc.Authorize(ctx, tt.actor, tt.account, tt.action, tt.amount); !errors.Is(err, tt.want) {
			t.Errorf("%+v: %v", tt, err)
		}
	}
	joint, err := svc.AccessOf(ctx, seed.ConjuntaID)
	if err != nil || len(joint) != 2 {
		t.Fatalf("the joint account has %+v, %v; want its two owners", joint, err)
	}
	if c, err := svc.Get(ctx, seed.PadariaID); err != nil || c.Kind != customer.Company {
		t.Fatalf("Padaria = %+v, %v", c, err)
	}
}

func TestCustomersOfADatabaseSeededBeforeThemAreNotDuplicated(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPoolAt(t, 28)
	l := ledger.New(pool)
	for _, a := range []ledger.Account{
		{ID: seed.AnaID, Branch: "0001", Number: "00123456", HolderName: "Ana Souza", TaxID: "52998224725"},
		{ID: seed.BrunoID, Branch: "0001", Number: "00234567", HolderName: "Bruno Lima", TaxID: "11144477735", Type: "SVGS"},
		{ID: seed.PadariaID, Branch: "0001", Number: "00345678", HolderName: "Padaria Pão Quente Ltda", TaxID: "11222333000181"},
	} {
		if _, err := l.Open(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	if err := dbtest.MigrateUp(t, pool); err != nil {
		t.Fatal(err)
	}
	if err := seed.Run(ctx, l, pixkey.NewPostgres(pool)); err != nil {
		t.Fatal(err)
	}

	if err := seed.Customers(ctx, customer.New(customer.NewPostgres(pool))); err != nil {
		t.Fatal(err)
	}

	var customers, accesses, ownersOfJoint int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM customers), (SELECT count(*) FROM account_access),
		(SELECT count(*) FROM account_access WHERE account_id = $1 AND role = 'OWNER')`, seed.ConjuntaID).Scan(&customers, &accesses, &ownersOfJoint); err != nil {
		t.Fatal(err)
	}
	if customers != 4 || accesses != 6 || ownersOfJoint != 2 {
		t.Fatalf("customers = %d, accesses = %d, owners of the joint account = %d; want 4 (the 3 migrated plus Eduarda), 6 and 2", customers, accesses, ownersOfJoint)
	}
}

func TestTheJointAccountOfTheSeedIsHeldByAna(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPool(t)
	svc := customer.New(customer.NewPostgres(pool))
	if err := seed.Run(ctx, customer.Ledger(pool), pixkey.NewPostgres(pool)); err != nil {
		t.Fatal(err)
	}
	if err := seed.Customers(ctx, svc); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[string]string{seed.AnaID: seed.AnaID, seed.BrunoID: seed.BrunoID, seed.PadariaID: seed.PadariaID, seed.ConjuntaID: seed.AnaID} {
		if holder, err := svc.Holder(ctx, id); err != nil || holder.ID != want {
			t.Errorf("holder of %s = %+v, %v; want %s", id, holder, err, want)
		}
	}
	if _, err := svc.Get(ctx, seed.ConjuntaID); !errors.Is(err, customer.ErrNotFound) {
		t.Errorf("the joint account got a customer of its own (%v); Ana holds it", err)
	}
}
