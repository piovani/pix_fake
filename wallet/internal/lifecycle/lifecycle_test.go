package lifecycle_test

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/wallet/internal/invariant"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/lifecycle"
	"pixfake/wallet/internal/platform/db/dbtest"
)

var update = flag.Bool("update", false, "rewrite the golden file")

const (
	ana, bia                 = "c0000000-0000-4000-8000-000000000001", "c0000000-0000-4000-8000-000000000002"
	anaAccount, biaAccount   = "a0000000-0000-4000-8000-000000000001", "a0000000-0000-4000-8000-000000000002"
	oldPaid, disputed, fresh = "d0000000-0000-4000-8000-000000000001", "d0000000-0000-4000-8000-000000000002", "d0000000-0000-4000-8000-000000000003"
)

var now = time.Date(2040, 6, 1, 12, 0, 0, 0, time.UTC)

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
}

// seed has Ana, whose account closed in 2028, and Bia, who is active and may also use Ana's account. Ana paid Bia
// inside the wallet; Bia was paid three times, one of them disputed and one recent.
func seed(t *testing.T) *pgxpool.Pool {
	pool := dbtest.NewPool(t)
	created := time.Date(2027, 3, 1, 10, 0, 0, 0, time.UTC)
	exec(t, pool, `INSERT INTO customers (id, kind, name, tax_id, created_at) VALUES
		($1, 'PERSON', 'Ana Souza Lima', '11144477735', $3), ($2, 'PERSON', 'Bia Alves', '39053344705', $3)`, ana, bia, created)
	exec(t, pool, `INSERT INTO accounts (id, branch, number, status, closed_at) VALUES
		($1, '0001', '00000001', 'CLOSED', '2028-01-15'), ($2, '0001', '00000002', 'ACTIVE', NULL)`, anaAccount, biaAccount)
	exec(t, pool, `INSERT INTO account_access (account_id, customer_id, role, is_holder, created_at) VALUES
		($1, $3, 'OWNER', true, $5), ($2, $4, 'OWNER', true, $5), ($1, $4, 'READ_ONLY', false, $5)`, anaAccount, biaAccount, ana, bia, created)
	exec(t, pool, `INSERT INTO pix_keys (key, key_type, account_id, request_id, created_at) VALUES
		('ana@example.com', 'EMAIL', $1, gen_random_uuid(), $3), ('bia@example.com', 'EMAIL', $2, gen_random_uuid(), $3)`,
		anaAccount, biaAccount, created)
	exec(t, pool, `INSERT INTO contacts (id, account_id, nickname, key, key_type, created_at) VALUES
		(gen_random_uuid(), $1, 'Carlos', 'carlos@alfa.example', 'EMAIL', $3), (gen_random_uuid(), $2, 'Carlos', 'carlos@alfa.example', 'EMAIL', $3)`,
		anaAccount, biaAccount, created)
	pay := func(id, account, direction, e2e string, cents int, at time.Time, name, taxID string) {
		exec(t, pool, `INSERT INTO payments (id, account_id, direction, type, status, amount_cents, end_to_end_id, counterparty, message, created_at)
			VALUES ($1, $2, $3, 'PIX', 'SETTLED', $4, $5, jsonb_build_object('name', $6::text, 'tax_id', $7::text, 'participant', '99000002'), 'aluguel', $8)`,
			id, account, direction, cents, e2e, name, taxID, at)
	}
	pay("d0000000-0000-4000-8000-000000000004", anaAccount, "OUTBOUND", "E1", 2500, created, "Bia Alves", "39053344705")
	pay(oldPaid, biaAccount, "INBOUND", "E2", 1000, created, "Carlos Mendes Rocha", "52998224725")
	pay(disputed, biaAccount, "INBOUND", "E3", 2000, created.Add(time.Hour), "Davi Reis", "15350946056")
	pay(fresh, biaAccount, "INBOUND", "E4", 3000, time.Date(2039, 3, 1, 10, 0, 0, 0, time.UTC), "Eva Dias", "86288366757")
	exec(t, pool, `INSERT INTO med_reports (id, transaction_id, payment_id, account_id, status, situation, details, amount_cents,
		block_id, blocked_cents, block_status, result, created_at, updated_at)
		VALUES ('r1', 'E3', $1, $2, 'ACKNOWLEDGED', 'SCAM', 'golpe', 2000, NULL, 0, '', '', $3, $3)`, disputed, biaAccount, created)
	return pool
}

func text(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) (s string) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSweep(t *testing.T) {
	ctx := context.Background()
	pool := seed(t)
	money := `SELECT string_agg(concat_ws(' ', amount_cents, created_at, status, end_to_end_id), ',' ORDER BY id) FROM payments`
	before := text(t, pool, money)
	// the seeded payments have no ledger entries, so what the check finds must only not change
	found, err := invariant.Check(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}

	// a day before the tenth year is over nothing of 2027 goes; what was only a convenience already did
	early, err := lifecycle.Sweep(ctx, pool, time.Date(2037, 12, 31, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if early["payments"] != 0 || early["customers"] != 0 || early["contacts"] != 1 {
		t.Fatalf("in 2037: %v", early)
	}

	changed, err := lifecycle.Sweep(ctx, pool, now)
	if err != nil {
		t.Fatal(err)
	}
	if changed["customers"] != 1 || changed["payments"] != 2 || changed["pix_keys"] != 1 {
		t.Fatalf("changed %v", changed)
	}
	counterparty := func(id string) string {
		return text(t, pool, `SELECT counterparty::text || message FROM payments WHERE id = $1`, id)
	}
	if got := counterparty(oldPaid); got != `{"name": "", "tax_id": "", "participant": "99000002"}` {
		t.Errorf("old payment = %s", got)
	}
	for _, id := range []string{disputed, fresh} {
		if !strings.Contains(counterparty(id), "aluguel") || strings.Contains(counterparty(id), `"name": ""`) {
			t.Errorf("%s was touched: %s", id, counterparty(id))
		}
	}
	if got := text(t, pool, `SELECT name || '|' || tax_id FROM customers WHERE id = $1`, ana); got != "ANONYMIZED|" {
		t.Errorf("Ana = %s", got)
	}
	if got := text(t, pool, `SELECT name FROM customers WHERE id = $1`, bia); got != "Bia Alves" {
		t.Errorf("Bia = %s", got)
	}
	if after := text(t, pool, money); after != before {
		t.Errorf("amounts or dates changed:\n%s\n%s", before, after)
	}
	findings, err := invariant.Check(ctx, pool)
	if err != nil || len(findings) != len(found) {
		t.Errorf("invariants: %v, %v", findings, err)
	}
	again, err := lifecycle.Sweep(ctx, pool, now)
	if err != nil || len(again) != 0 {
		t.Errorf("second sweep changed %v, %v", again, err)
	}
}

func TestExport(t *testing.T) {
	ctx := context.Background()
	pool := seed(t)
	var out bytes.Buffer
	if err := lifecycle.Export(ctx, pool, bia, &out); err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile("testdata/export.golden.json", out.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("testdata/export.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	if out.String() != string(want) {
		t.Errorf("export:\n%s", out.String())
	}
	// Bia may see Ana's account, which is still Ana's
	for _, other := range []string{"Ana", "11144477735", "ana@example.com", anaAccount, "00000001", "E1", "52998224725", "Mendes Rocha", "carlos@alfa.example"} {
		if strings.Contains(out.String(), other) {
			t.Errorf("the export has %q", other)
		}
	}
	if err := lifecycle.Export(ctx, pool, "nobody", &out); !errors.Is(err, lifecycle.ErrNoCustomer) {
		t.Errorf("unknown customer: %v", err)
	}
}

func TestPolicyCoversEveryTable(t *testing.T) {
	pool := dbtest.NewPool(t)
	doc, err := os.ReadFile("../../../docs/security/data-retention.md")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(context.Background(), `SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema()`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(doc), "| `"+table+"` |") {
			t.Errorf("docs/security/data-retention.md has no row for %s", table)
		}
	}
}

func TestClosingDatesTheAccount(t *testing.T) {
	ctx := context.Background()
	pool := seed(t)
	accounts := ledger.New(pool, nil)
	closedAt := func() string {
		return text(t, pool, `SELECT COALESCE(to_char(closed_at, 'YYYY'), '-') FROM accounts WHERE id = $1`, biaAccount)
	}
	for _, step := range []struct {
		status ledger.AccountStatus
		closed bool
	}{{ledger.Blocked, false}, {ledger.Closed, true}, {ledger.Active, false}} {
		if err := accounts.SetStatus(ctx, biaAccount, step.status); err != nil {
			t.Fatal(err)
		}
		if got := closedAt(); (got != "-") != step.closed {
			t.Errorf("%s: closed_at %s", step.status, got)
		}
	}
}

func TestSweepKeepsNotificationsNotYetSent(t *testing.T) {
	pool := seed(t)
	old := now.AddDate(-1, 0, 0)
	for ref, column := range map[string]string{"waiting": "next_at", "sent": "sent_at", "failed": "failed_at"} {
		if _, err := pool.Exec(context.Background(), `INSERT INTO notification_outbox (account_id, event, ref_id, status, data, created_at, `+column+`)
			VALUES (gen_random_uuid(), 'pix.sent', $1, '', '{}', $2, $2)`, ref, old); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := lifecycle.Sweep(context.Background(), pool, now); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, `SELECT string_agg(ref_id, ',') FROM notification_outbox WHERE created_at = $1`, old); got != "waiting" {
		t.Errorf("left %q", got)
	}
}
