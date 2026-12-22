package webhook

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pixkey"
	"pixfake/wallet/internal/platform/db/dbtest"
	"pixfake/wallet/internal/seed"
)

type keys map[string]string

func (k keys) AccountOf(_ context.Context, key string) (string, bool, error) {
	a, ok := k[key]
	return a, ok, nil
}

const ana = "0a1b2c3d-0001-4000-8000-000000000001"

func TestOnlyAnAllowedAddressAndAnOwnKey(t *testing.T) {
	s := New(nil, keys{"ana@example.com": ana}, Options{})
	for name, in := range map[string][2]string{
		"plain http":   {"ana@example.com", "http://example.com/hook"},
		"with a user":  {"ana@example.com", "https://u:p@example.com/hook"},
		"with a query": {"ana@example.com", "https://example.com/hook?a=1"},
		"no host":      {"ana@example.com", "https:///hook"},
		"not her key":  {"bruno@example.com", "https://example.com/hook"},
	} {
		if err := s.Set(context.Background(), ana, in[0], in[1], "0"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPrivateAddressesAreRefused(t *testing.T) {
	var called atomic.Bool
	receiver := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called.Store(true) }))
	defer receiver.Close()

	err := New(nil, nil, Options{AllowHTTP: true}).post(context.Background(), receiver.URL, []byte("{}"))

	if err == nil || called.Load() {
		t.Fatalf("a loopback receiver was reached: %v", err)
	}
}

func TestDeliveriesAreRetriedAndGivenUp(t *testing.T) {
	pool := dbtest.NewPool(t)
	ctx := context.Background()
	if err := seed.Run(ctx, customer.Ledger(pool), pixkey.NewPostgres(pool)); err != nil {
		t.Fatal(err)
	}
	var status atomic.Int32
	var calls atomic.Int32
	status.Store(http.StatusInternalServerError)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/hook/pix" {
			t.Errorf("path = %s", r.URL.Path)
		}
		calls.Add(1)
		w.WriteHeader(int(status.Load()))
	}))
	defer receiver.Close()

	s := New(NewPostgres(pool), keys{"ana@example.com": seed.AnaID}, Options{AllowHTTP: true, AllowPrivate: true}).
		WithRender(func(context.Context, string) ([]byte, error) { return []byte(`{"pix":[]}`), nil })
	clock := time.Now()
	s.now = func() time.Time { return clock }
	if err := s.Set(ctx, seed.AnaID, "ana@example.com", receiver.URL+"/hook", "12345678909"); err != nil {
		t.Fatal(err)
	}
	pay := func(e2e, txid string) {
		if _, _, err := payment.NewPostgres(pool).Insert(ctx, payment.Payment{AccountID: seed.AnaID, Direction: payment.Inbound,
			Type: payment.TypePix, Status: payment.Settled, AmountCents: 100, EndToEndID: e2e, TxID: txid,
			ReceivedKey: "ana@example.com", CreatedAt: clock, FinishedAt: clock.Add(time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	pay("E1", "")  // no txid: nobody is told
	pay("E2", "A") // told, and retried
	sweep := func(want int32) {
		t.Helper()
		clock = clock.Add(2 * time.Hour)
		if err := s.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		if calls.Load() != want {
			t.Fatalf("calls = %d, want %d", calls.Load(), want)
		}
	}

	sweep(1)
	sweep(2)
	status.Store(http.StatusOK)
	sweep(3)
	sweep(3) // delivered once

	status.Store(http.StatusInternalServerError)
	pay("E3", "B")
	for i := range int32(attempts) {
		sweep(4 + i)
	}
	sweep(3 + attempts) // given up
}
