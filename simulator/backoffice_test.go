package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpsAddsTheTokenAndStaysUnderOps(t *testing.T) {
	var got, auth string
	wallet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, auth = r.Method+" "+r.URL.EscapedPath(), r.Header.Get("Authorization")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer wallet.Close()
	s := &sim{cfg: config{Backoffice: wallet.URL, BackofficeToken: "t"}, http: wallet.Client()}
	rec := httptest.NewRecorder()
	s.ops(rec, httptest.NewRequest(http.MethodPost, "/api/ops/reports/r%2F1/agree", strings.NewReader("{}")))
	if got != "POST /ops/reports/r%2F1/agree" || auth != "Bearer t" || rec.Code != http.StatusForbidden {
		t.Fatalf("sent %q with %q, answered %d", got, auth, rec.Code)
	}
}
