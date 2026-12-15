package payment

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"pixfake/wallet/internal/pix"
)

func TestJDefense_AnOwnKeyMissingLocallyIsLoggedWithoutTheKey(t *testing.T) {
	f := newFixture(t)
	const key = "ana.secret.key@example.com"
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	f.dict.err = pix.ErrBookTransfer

	_, err := f.svc.ResolveKey(context.Background(), anaID, key)

	if !errors.Is(err, ErrKeyNotRecorded) {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(logs.String(), "own key missing locally") {
		t.Fatalf("nothing was logged: %q", logs.String())
	}
	if strings.Contains(logs.String(), key) {
		t.Fatalf("the log carries the key: %s", logs.String())
	}
	if !strings.Contains(logs.String(), anaID) {
		t.Fatalf("the log does not name the account: %s", logs.String())
	}
}
