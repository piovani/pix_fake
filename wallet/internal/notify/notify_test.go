package notify_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/wallet/internal/notify"
	"pixfake/wallet/internal/platform/clock"
	"pixfake/wallet/internal/platform/db/dbtest"
)

const account = "a0000000-0000-4000-8000-000000000001"

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func events(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT event || ' ' || status FROM notification_outbox ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func seed(t *testing.T) *pgxpool.Pool {
	pool := dbtest.NewPool(t)
	exec(t, pool, `INSERT INTO accounts (id, branch, number) VALUES ($1, '0001', '00000001')`, account)
	return pool
}

func pay(t *testing.T, pool *pgxpool.Pool, direction, kind, status, e2e string) {
	exec(t, pool, `INSERT INTO payments (id, account_id, direction, type, status, amount_cents, end_to_end_id, counterparty, created_at)
		VALUES (gen_random_uuid(), $1, $2, $3, $4, 100, $5, '{}', now())`, account, direction, kind, status, e2e)
}

func TestEventsReachTheOutboxOnce(t *testing.T) {
	pool := seed(t)
	pay(t, pool, "INBOUND", "PIX", "SETTLED", "E1")
	pay(t, pool, "OUTBOUND", "PIX", "PENDING", "E2")
	exec(t, pool, `UPDATE payments SET status = 'SETTLED' WHERE end_to_end_id = 'E2'`)
	exec(t, pool, `UPDATE payments SET status = 'SETTLED' WHERE end_to_end_id = 'E2'`)
	exec(t, pool, `UPDATE payments SET message = 'x' WHERE end_to_end_id = 'E2'`)
	pay(t, pool, "OUTBOUND", "PIX", "REJECTED", "E3")
	pay(t, pool, "INBOUND", "PIX", "REJECTED", "E4")
	pay(t, pool, "OUTBOUND", "RETURN", "SETTLED", "D1")
	exec(t, pool, `INSERT INTO med_reports (id, transaction_id, account_id, status, situation, details, amount_cents, blocked_cents, block_status, result, created_at, updated_at)
		VALUES ('r1', 'E1', $1, 'ACKNOWLEDGED', 'SCAM', '', 100, 100, 'HELD', '', now(), now())`, account)
	exec(t, pool, `UPDATE med_reports SET details = 'again' WHERE id = 'r1'`)

	exec(t, pool, `DELETE FROM notification_outbox WHERE event = 'money.blocked'`)
	exec(t, pool, `UPDATE med_reports SET details = 'once more' WHERE id = 'r1'`)
	if got := events(t, pool); slices.Contains(got, "money.blocked ") {
		t.Fatalf("a report already held was told again: %q", got)
	}
	exec(t, pool, `UPDATE med_reports SET block_status = 'RELEASED' WHERE id = 'r1'`)
	exec(t, pool, `UPDATE med_reports SET block_status = 'HELD' WHERE id = 'r1'`)
	// a transfer inside the wallet tells both sides
	pay(t, pool, "OUTBOUND", "BOOK_TRANSFER", "PENDING", "B1")
	exec(t, pool, `UPDATE payments SET status = 'SETTLED' WHERE end_to_end_id = 'B1'`)
	pay(t, pool, "INBOUND", "BOOK_TRANSFER", "SETTLED", "B1")

	want := []string{"money.blocked ", "pix.failed REJECTED", "pix.received SETTLED", "pix.received SETTLED", "pix.returned SETTLED", "pix.sent SETTLED", "pix.sent SETTLED"}
	if got := events(t, pool); !slices.Equal(got, want) {
		t.Fatalf("outbox = %q", got)
	}
}

// The service being down loses nothing, and what it takes is not sent again.
func TestSweepSurvivesTheServiceBeingDown(t *testing.T) {
	ctx := context.Background()
	pool := seed(t)
	status, got := http.StatusServiceUnavailable, []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct{ ID, AccountID, Event, Channel string }
		_ = json.NewDecoder(r.Body).Decode(&m)
		if status < 300 {
			got = append(got, m.Event+" "+m.AccountID+" "+m.Channel)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	pay(t, pool, "INBOUND", "PIX", "SETTLED", "E1")
	s := notify.New(pool, srv.URL)

	if n, err := s.Sweep(ctx); n != 0 || err == nil {
		t.Fatalf("down: %d, %v", n, err)
	}
	if n, err := s.Sweep(ctx); n != 0 || err != nil {
		t.Fatalf("before the delay: %d, %v", n, err)
	}
	status = http.StatusCreated
	t.Cleanup(func() { clock.Set(0) })
	clock.Set(time.Minute)
	if n, err := s.Sweep(ctx); n != 1 || err != nil {
		t.Fatalf("up: %d, %v", n, err)
	}
	if n, _ := s.Sweep(ctx); n != 0 || !slices.Equal(got, []string{"pix.received " + account + " push"}) {
		t.Fatalf("sent %d more, got %q", n, got)
	}

	// a refusal of the message itself is not tried again
	status = http.StatusBadRequest
	pay(t, pool, "INBOUND", "PIX", "SETTLED", "E2")
	if n, err := s.Sweep(ctx); n != 0 || err != nil {
		t.Fatalf("refused: %d, %v", n, err)
	}
	status = http.StatusCreated
	clock.Set(24 * time.Hour)
	if n, _ := s.Sweep(ctx); n != 0 {
		t.Fatalf("a refused one was sent again")
	}
}

func TestScheduleThatFailsWithoutAPaymentIsTold(t *testing.T) {
	pool := seed(t)
	const series, occurrence = "a0000000-0000-4000-8000-0000000000c1", "a0000000-0000-4000-8000-0000000000d1"
	exec(t, pool, `INSERT INTO scheduled_payments (id, account_id, kind, amount_cents, frequency, created_at)
		VALUES ($1, $2, 'KEY', 700, 'MONTHLY', now())`, series, account)
	exec(t, pool, `INSERT INTO scheduled_occurrences (id, schedule_id, seq, due_date, amount_cents, status, updated_at)
		VALUES ($1, $2, 1, now(), 700, 'SCHEDULED', now()),
		(gen_random_uuid(), $2, 2, now(), 700, 'SCHEDULED', now())`, occurrence, series)
	// postponed: still to be tried
	exec(t, pool, `UPDATE scheduled_occurrences SET status = 'SCHEDULED', failure_reason = 'INSUFFICIENT_FUNDS' WHERE seq = 1`)
	// failed after its payment was created: the payment tells it
	exec(t, pool, `UPDATE scheduled_occurrences SET status = 'FAILED', payment_id = gen_random_uuid() WHERE seq = 2`)
	// its payment exists but the run stopped before recording it: the payment tells it too
	var resolution string
	if err := pool.QueryRow(context.Background(), `INSERT INTO resolutions (account_id, key, end_to_end_id, payee, expires_at)
		VALUES ($1, 'k', 'E9', '{}', now()) RETURNING id::text`, account).Scan(&resolution); err != nil {
		t.Fatal(err)
	}
	pay(t, pool, "OUTBOUND", "PIX", "PENDING", "E9")
	exec(t, pool, `UPDATE payments SET resolution_id = $1 WHERE end_to_end_id = 'E9'`, resolution)
	exec(t, pool, `INSERT INTO scheduled_occurrences (id, schedule_id, seq, due_date, amount_cents, status, progress, updated_at)
		VALUES (gen_random_uuid(), $1, 3, now(), 700, 'SCHEDULED', $2, now())`, series, resolution)
	exec(t, pool, `UPDATE scheduled_occurrences SET status = 'FAILED' WHERE seq = 3`)
	if got := events(t, pool); len(got) != 0 {
		t.Fatalf("outbox = %q", got)
	}
	for range 2 {
		exec(t, pool, `UPDATE scheduled_occurrences SET status = 'FAILED' WHERE id = $1`, occurrence)
	}
	if got := events(t, pool); !slices.Equal(got, []string{"pix.schedule_failed FAILED"}) {
		t.Fatalf("outbox = %q", got)
	}
	var told bool
	err := pool.QueryRow(context.Background(), `SELECT account_id = $1 AND ref_id = $2 AND data = jsonb_build_object(
		'scheduleId', $3::text, 'occurrenceId', $2::text, 'amountCents', 700, 'reason', 'INSUFFICIENT_FUNDS')
		FROM notification_outbox`, account, occurrence, series).Scan(&told)
	if err != nil || !told {
		t.Fatalf("event: %v %v", told, err)
	}
}
