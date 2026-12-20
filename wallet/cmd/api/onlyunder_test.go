package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOnlyUnderServesItsPrefixesAndNotFoundsTheRest(t *testing.T) {
	h := onlyUnder(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }), "/qr/", "/oauth/")
	for path, want := range map[string]int{
		"/qr/v2/loc/abc": http.StatusTeapot,
		"/qr/v2/jwks":    http.StatusTeapot,
		"/oauth/token":   http.StatusTeapot,
		"/api/v2/cob":    http.StatusNotFound,
		"/qr":            http.StatusNotFound,
		"/":              http.StatusNotFound,
		"/x/qr/v2":       http.StatusNotFound,
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("%s: %d, want %d", path, rec.Code, want)
		}
	}
}
