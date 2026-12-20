package customer

import (
	"context"
	"testing"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/platform/db"
	"pixfake/wallet/internal/platform/db/dbtest"
)

func TestMigrationGivesEveryOldAccountOneCustomerAndOneOwner(t *testing.T) {
	pool := dbtest.NewPoolAt(t, 28)
	ctx := context.Background()
	for _, a := range []struct{ id, number, name, taxID string }{
		{"a0000000-0000-4000-8000-000000000001", "00000001", "Ana Souza", "52998224725"},
		{"a0000000-0000-4000-8000-000000000002", "00000002", "Ana Souza (poupança)", "52998224725"},
		{"a0000000-0000-4000-8000-000000000003", "00000003", "Padaria Pão Quente Ltda", "11222333000181"},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO accounts (id, branch, number, holder_name, tax_id) VALUES ($1, '0001', $2, $3, $4)`,
			a.id, a.number, a.name, a.taxID); err != nil {
			t.Fatal(err)
		}
	}
	url := pool.Config().ConnString()

	if err := db.Migrate(url); err != nil {
		t.Fatal(err)
	}

	rows, err := pool.Query(ctx, `
		SELECT a.id::text, c.id::text, c.kind, c.name, c.tax_id, x.role, x.max_amount_cents IS NULL,
		       (SELECT count(*) FROM account_access WHERE account_id = a.id)
		FROM accounts a JOIN customers c ON c.id = a.id JOIN account_access x ON x.account_id = a.id AND x.customer_id = c.id
		ORDER BY a.number`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	want := []struct{ kind, name, taxID string }{
		{"PERSON", "Ana Souza", "52998224725"}, {"PERSON", "Ana Souza (poupança)", "52998224725"}, {"COMPANY", "Padaria Pão Quente Ltda", "11222333000181"},
	}
	n := 0
	for rows.Next() {
		var account, customer, kind, name, taxID, role string
		var noCeiling bool
		var owners int
		if err := rows.Scan(&account, &customer, &kind, &name, &taxID, &role, &noCeiling, &owners); err != nil {
			t.Fatal(err)
		}
		if account != customer || kind != want[n].kind || name != want[n].name || taxID != want[n].taxID || role != "OWNER" || !noCeiling || owners != 1 {
			t.Errorf("row %d = %s %s %s %s %s %s ceilingless=%v owners=%d", n, account, customer, kind, name, taxID, role, noCeiling, owners)
		}
		n++
	}
	if n != 3 {
		t.Fatalf("%d accounts joined to one customer and one owner access; want 3", n)
	}
	var customers, accesses int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM customers), (SELECT count(*) FROM account_access)`).Scan(&customers, &accesses); err != nil {
		t.Fatal(err)
	}
	if customers != 3 || accesses != 3 {
		t.Fatalf("customers = %d, accesses = %d; want 3 and 3", customers, accesses)
	}
}

func TestMigrationRollsBackAndForwardAgain(t *testing.T) {
	pool := dbtest.NewPoolAt(t, 29)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id, branch, number, holder_name, tax_id) VALUES
		('a0000000-0000-4000-8000-000000000001', '0001', '00000001', 'Ana', '52998224725')`); err != nil {
		t.Fatal(err)
	}
	url := pool.Config().ConnString()

	if err := db.MigrateTo(url, 28); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	var tables int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name IN ('customers', 'account_access')`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("after the rollback %d of the new tables remain (%v)", tables, err)
	}
	var accounts int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM accounts`).Scan(&accounts); err != nil || accounts != 1 {
		t.Fatalf("the rollback touched the accounts: %d (%v)", accounts, err)
	}

	if err := db.Migrate(url); err != nil {
		t.Fatalf("forward again: %v", err)
	}
	var customers int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM customers`).Scan(&customers); err != nil || customers != 1 {
		t.Fatalf("customers after going forward again = %d (%v)", customers, err)
	}
}

func TestMigrationDropsTheHolderColumnsAndTheHolderStaysTheCustomers(t *testing.T) {
	pool := dbtest.NewPoolAt(t, 28)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id, branch, number, holder_name, tax_id) VALUES ('a0000000-0000-4000-8000-000000000001', '0001', '00000001', 'Ana Souza', '52998224725')`); err != nil {
		t.Fatal(err)
	}

	if err := db.Migrate(pool.Config().ConnString()); err != nil {
		t.Fatal(err)
	}

	var columns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'accounts' AND column_name IN ('holder_name', 'tax_id')`).Scan(&columns); err != nil || columns != 0 {
		t.Errorf("columns left on accounts = %d, %v; want none", columns, err)
	}
	a, err := ledger.New(pool, LedgerHolders(New(NewPostgres(pool)))).Account(ctx, "a0000000-0000-4000-8000-000000000001")
	if err != nil || a.HolderName != "Ana Souza" || a.TaxID != "52998224725" {
		t.Errorf("account = %+v, %v; want the holder Ana Souza read from her customer", a, err)
	}
}
