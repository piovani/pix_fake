package postgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/mock/openfinance/internal/openfinance"
)

func TestStore(t *testing.T) {
	url := os.Getenv("OPENFINANCE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("OPENFINANCE_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s, err := New(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Reset(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	c := openfinance.NewConsent("urn:pixfake:1", openfinance.ConsentData{}, now)
	c.Request = openfinance.Request{Key: "k", Hash: "h", Response: []byte(`{"a": 1}`)}
	if _, err := s.CreateConsent(ctx, c); err != nil {
		t.Fatal(err)
	}
	second := c
	second.ID = "urn:pixfake:2"
	first, err := s.CreateConsent(ctx, second)
	if !errors.Is(err, openfinance.ErrExists) || first.ID != c.ID || string(first.Request.Response) != `{"a": 1}` {
		t.Fatalf("same key = %+v, %v", first, err)
	}

	p := openfinance.Payment{ID: "p", ConsentID: c.ID, Status: openfinance.Received, Request: openfinance.Request{Key: "pk"}}
	failed := errors.New("no")
	_, err = s.Consume(ctx, c.ID, func(c *openfinance.Consent) (openfinance.Payment, error) {
		c.Status = openfinance.Consumed
		return p, failed
	})
	if got, _ := s.Consent(ctx, c.ID); !errors.Is(err, failed) || got.Status != openfinance.AwaitingAuthorisation {
		t.Fatalf("a failed payment changed the consent: %v, %v", got.Status, err)
	}
	if _, err := s.Consume(ctx, c.ID, func(c *openfinance.Consent) (openfinance.Payment, error) {
		c.Status = openfinance.Consumed
		return p, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdatePayment(ctx, "p", func(p *openfinance.Payment) error {
		return p.Advance(openfinance.Settled, nil, now)
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.PaymentByKey(ctx, "pk")
	if err != nil || got.Status != openfinance.Settled {
		t.Fatalf("payment = %+v, %v", got, err)
	}
	if _, err := s.Payment(ctx, "none"); !errors.Is(err, openfinance.ErrNotFound) {
		t.Fatalf("unknown payment: %v", err)
	}
}
