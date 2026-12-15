package postgres_test

import (
	"testing"

	"pixfake/mock/sta/internal/postgres"
	"pixfake/mock/sta/internal/postgres/pgtest"
	"pixfake/mock/sta/internal/sta"
	"pixfake/mock/sta/internal/storetest"
)

func TestStoreContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) sta.Store { return postgres.NewRepository(pgtest.NewPool(t)) })
}

func TestMigrateIsIdempotent(t *testing.T) {
	pool := pgtest.NewPool(t)
	if err := postgres.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("migrations applied = %d, %v", n, err)
	}
}
