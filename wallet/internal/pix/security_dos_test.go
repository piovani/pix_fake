package pix

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func serveLocation(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://") + "/loc/x"
}

func TestIDefense_ASlowLocationIsGivenUpAfterTheClientTimeout(t *testing.T) {
	release := make(chan struct{})
	loc := serveLocation(t, func(http.ResponseWriter, *http.Request) { <-release })
	t.Cleanup(func() { close(release) })
	start := time.Now()

	_, _, err := NewLocationClient("http").ReadCharge(context.Background(), loc)

	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Fatalf("the wallet waited %s for a location that never answered", elapsed)
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v; want ErrUnavailable", err)
	}
}

func TestIDefense_ALocationThatDripsItsBodyIsGivenUpAfterTheClientTimeout(t *testing.T) {
	release := make(chan struct{})
	loc := serveLocation(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/jose")
		w.WriteHeader(http.StatusOK)
		for {
			select {
			case <-release:
				return
			case <-time.After(100 * time.Millisecond):
				_, _ = w.Write([]byte("a"))
				w.(http.Flusher).Flush()
			}
		}
	})
	t.Cleanup(func() { close(release) })
	start := time.Now()

	_, _, err := NewLocationClient("http").ReadCharge(context.Background(), loc)

	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Fatalf("the wallet waited %s for a body that kept dripping", elapsed)
	}
	if err == nil {
		t.Fatal("a body of dripped bytes was accepted as a charge")
	}
}

func TestIDefense_AnEndlessLocationBodyIsReadUpToTheLimitOnly(t *testing.T) {
	var sent atomic.Int64
	loc := serveLocation(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/jose")
		chunk := []byte(strings.Repeat("a", 32<<10))
		for r.Context().Err() == nil && sent.Load() < 64<<20 {
			n, err := w.Write(chunk)
			sent.Add(int64(n))
			if err != nil {
				return
			}
		}
	})

	_, _, err := NewLocationClient("http").ReadCharge(context.Background(), loc)

	if !errors.Is(err, ErrChargeInvalid) {
		t.Fatalf("err = %v; want ErrChargeInvalid", err)
	}
	if got := sent.Load(); got >= 64<<20 {
		t.Fatalf("the wallet let the server send %d bytes; want it to stop near the 1 MiB limit", got)
	}
}

func TestIDefense_ManyConcurrentReadsOfASlowLocationDoNotBlockTheCaller(t *testing.T) {
	release := make(chan struct{})
	loc := serveLocation(t, func(http.ResponseWriter, *http.Request) { <-release })
	t.Cleanup(func() { close(release) })
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	done := make(chan error, 50)

	for range 50 {
		go func() { _, _, err := NewLocationClient("http").ReadCharge(ctx, loc); done <- err }()
	}

	for range 50 {
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("a read of a location that never answers succeeded")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("a read ignored the deadline of its context")
		}
	}
}
