package payment_test

import (
	"context"
	"testing"

	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/platform/db/dbtest"
)

// The statement finds a movement's payment by its EndToEndId or by its request id, which only the second is a uuid.
func TestByReferences(t *testing.T) {
	pool := dbtest.NewPool(t)
	ctx := context.Background()
	const account, request = "a0000000-0000-4000-8000-000000000001", "b0000000-0000-4000-8000-000000000001"
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id, branch, number) VALUES ($1, '0001', '00000001')`, account); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO payments (id, account_id, direction, type, status, amount_cents, end_to_end_id, request_id, counterparty, created_at)
		VALUES (gen_random_uuid(), $1, 'OUTBOUND', 'PIX', 'SETTLED', 1, 'E1', NULL, '{}', now()),
			(gen_random_uuid(), $1, 'OUTBOUND', 'PIX', 'SETTLED', 2, 'E2', $2, '{}', now())`, account, request); err != nil {
		t.Fatal(err)
	}
	store := payment.NewPostgres(pool)
	for _, tt := range []struct {
		refs []string
		want int
	}{{[]string{"E1", request}, 2}, {[]string{"E1"}, 1}, {[]string{"nothing"}, 0}} {
		got, err := store.ByReferences(ctx, account, tt.refs)
		if err != nil || len(got) != tt.want {
			t.Errorf("%v: %d payments, %v", tt.refs, len(got), err)
		}
	}
}
