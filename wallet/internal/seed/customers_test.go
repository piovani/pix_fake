package seed_test

import (
	"context"
	"errors"
	"testing"

	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/pixkey"
	"pixfake/wallet/internal/platform/db/dbtest"
	"pixfake/wallet/internal/seed"
)

func TestCustomersAreSeededOnceWithAJointAccountAndADelegate(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPool(t)
	svc := customer.New(customer.NewPostgres(pool))
	if err := seed.Run(ctx, customer.Ledger(pool), pixkey.NewPostgres(pool)); err != nil {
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
	// the old shape: the holder is in the account's own columns, there is no customer yet
	for _, a := range []struct{ id, number, name, taxID, typ string }{
		{seed.AnaID, "00123456", "Ana Souza", "52998224725", "CACC"},
		{seed.BrunoID, "00234567", "Bruno Lima", "11144477735", "SVGS"},
		{seed.PadariaID, "00345678", "Padaria Pão Quente Ltda", "11222333000181", "CACC"},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO accounts (id, branch, number, holder_name, tax_id, account_type) VALUES ($1, '0001', $2, $3, $4, $5)`,
			a.id, a.number, a.name, a.taxID, a.typ); err != nil {
			t.Fatal(err)
		}
	}
	if err := dbtest.MigrateUp(t, pool); err != nil {
		t.Fatal(err)
	}
	if err := seed.Run(ctx, customer.Ledger(pool), pixkey.NewPostgres(pool)); err != nil {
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
