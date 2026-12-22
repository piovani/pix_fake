package pix

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func streamOfOne(t *testing.T, verify func(context.Context, []byte) error) ([]Message, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", xmlType)
		w.Header().Set("PI-ResourceId", "r1")
		w.Header().Set("PI-Pull-Next", "/api/v1/out/99000001/stream/1")
		_, _ = w.Write([]byte("<m/>"))
	}))
	t.Cleanup(srv.Close)
	msgs, _, err := NewSPIClient(srv.URL, "99000001", WithSPIVerifier(verify)).Pull(context.Background(), "")
	return msgs, err
}

func TestPullMarksAMessageThatDoesNotVerify(t *testing.T) {
	bad := errors.New("digest does not match")

	msgs, err := streamOfOne(t, func(context.Context, []byte) error { return bad })

	// it stays in the batch so that the batch is acknowledged and it does not come back forever
	if err != nil || len(msgs) != 1 || !errors.Is(msgs[0].Invalid, bad) {
		t.Fatalf("%+v, %v", msgs, err)
	}
}

func TestPullFailsWhenItCannotTellWhetherAMessageVerifies(t *testing.T) {
	msgs, err := streamOfOne(t, func(context.Context, []byte) error { return fmt.Errorf("%w: STA down", ErrUnavailable) })

	if !errors.Is(err, ErrUnavailable) || msgs != nil {
		t.Fatalf("%+v, %v", msgs, err)
	}
}
