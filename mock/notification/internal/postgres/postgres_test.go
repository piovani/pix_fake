package postgres_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/mock/notification/internal/notification"
	"pixfake/mock/notification/internal/postgres"
)

func TestStore(t *testing.T) {
	url := os.Getenv("NOTIFICATION_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("NOTIFICATION_TEST_DATABASE_URL not set; run `make test-integration`")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s, err := postgres.New(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Reset(ctx); err != nil {
		t.Fatal(err)
	}
	n := notification.Notification{ID: "1", AccountID: "a", Event: "pix.received", Channel: "push", ReceivedAt: time.Now()}
	for _, want := range []bool{true, false} {
		if added, err := s.Add(ctx, n); err != nil || added != want {
			t.Fatalf("added %v, %v; want %v", added, err, want)
		}
	}
	for account, want := range map[string]int{"a": 1, "": 1, "b": 0} {
		if list, err := s.List(ctx, account); err != nil || len(list) != want {
			t.Errorf("list %q: %d, %v", account, len(list), err)
		}
	}
}
