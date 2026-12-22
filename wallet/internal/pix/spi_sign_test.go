package pix

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendSignsEveryMessage(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.Header().Set("PI-ResourceId", "a,b")
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	c := NewSPIClient(srv.URL, "99000001", WithSPISigner(func(b []byte) ([]byte, error) { return append(b, "-signed"...), nil }))

	if _, err := c.Send(context.Background(), []byte("first"), []byte("second")); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(got, "first-signed") || !strings.Contains(got, "second-signed") {
		t.Fatalf("sent %q", got)
	}
}

func TestSendThatCannotSignSendsNothing(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer srv.Close()
	broken := errors.New("key gone")
	c := NewSPIClient(srv.URL, "99000001", WithSPISigner(func([]byte) ([]byte, error) { return nil, broken }))

	_, err := c.Send(context.Background(), []byte("m"))

	// ErrUnavailable: the message never left, so it is tried again
	if !errors.Is(err, broken) || !errors.Is(err, ErrUnavailable) || calls != 0 {
		t.Fatalf("err %v, calls %d", err, calls)
	}
}
