package main

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

type wallet struct {
	issued atomic.Int32
	valid  atomic.Value // the token the API accepts
}

func (w *wallet) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", func(rw http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("grant_type") != "client_credentials" {
			rw.WriteHeader(http.StatusBadRequest)
			return
		}
		tok := "token-" + strconv.Itoa(int(w.issued.Add(1)))
		w.valid.Store(tok)
		_, _ = rw.Write([]byte(`{"access_token":"` + tok + `","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("GET /api/v2/cob", func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+w.valid.Load().(string) {
			rw.WriteHeader(http.StatusUnauthorized)
			return
		}
	})
	return mux
}

func get(t *testing.T, c *http.Client, url string) int {
	t.Helper()
	resp, err := c.Get(url + "/api/v2/cob")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestTheTokenIsAskedOnceAndReusedUntilItIsAboutToExpire(t *testing.T) {
	w := &wallet{}
	w.valid.Store("")
	srv := httptest.NewServer(w.handler())
	defer srv.Close()
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	tt := newTokenTransport(http.DefaultTransport, srv.URL)
	tt.now = func() time.Time { return now }
	c := &http.Client{Transport: tt}

	for range 3 {
		if code := get(t, c, srv.URL); code != http.StatusOK {
			t.Fatalf("status %d, want 200", code)
		}
	}
	if w.issued.Load() != 1 {
		t.Errorf("tokens asked = %d, want 1", w.issued.Load())
	}
	now = now.Add(time.Hour - 10*time.Second) // inside the 30 s margin
	get(t, c, srv.URL)
	if w.issued.Load() != 2 {
		t.Errorf("tokens asked near the end = %d, want a new one", w.issued.Load())
	}
}

func TestARefusedTokenIsForgottenAndTheNextCallAsksAgain(t *testing.T) {
	w := &wallet{}
	w.valid.Store("")
	srv := httptest.NewServer(w.handler())
	defer srv.Close()
	c := &http.Client{Transport: newTokenTransport(http.DefaultTransport, srv.URL)}
	get(t, c, srv.URL)
	w.valid.Store("restarted") // the wallet restarted and lost its tokens

	if code := get(t, c, srv.URL); code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401 from the stale token", code)
	}
	if code := get(t, c, srv.URL); code != http.StatusOK {
		t.Errorf("after asking again: %d, want 200", code)
	}
}

func TestWhenTheWalletRefusesToIssueTheCallFails(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	c := &http.Client{Transport: newTokenTransport(http.DefaultTransport, srv.URL)}

	if _, err := c.Get(srv.URL + "/api/v2/cob"); err == nil {
		t.Error("want an error when no token can be had")
	}
}
