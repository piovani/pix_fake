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

func TestDictSignsWhatChangesDataAndNotQueries(t *testing.T) {
	bodies := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies[r.URL.Path] = string(raw)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	c := NewDictClient(srv.URL, "99000001", WithDictSigner(func(doc []byte) ([]byte, error) {
		return append(doc, "<!--signed-->"...), nil
	}))

	_ = c.DeleteEntry(context.Background(), "a@b.com", "")
	_, _ = c.CheckKeys(context.Background(), []string{"a@b.com"})

	if !strings.HasSuffix(bodies["/entries/a@b.com/delete"], "<!--signed-->") {
		t.Errorf("delete went unsigned: %q", bodies["/entries/a@b.com/delete"])
	}
	if got := bodies["/keys/check"]; got == "" || strings.Contains(got, "signed") {
		t.Errorf("key check: %q", got)
	}
}

func TestDictDoesNotTrustAnUnverifiedAnswer(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNotFound} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, "<GetEntryResponse/>")
		}))
		c := NewDictClient(srv.URL, "99000001", WithDictVerifier(func(context.Context, []byte) error {
			return errors.New("forged")
		}))

		_, err := c.GetEntry(context.Background(), GetEntryParams{Key: "a@b.com"})

		if !errors.Is(err, ErrUnavailable) {
			t.Errorf("status %d: %v", status, err)
		}
		srv.Close()
	}
}
