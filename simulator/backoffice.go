package main

import (
	"io"
	"net/http"
	"strings"
)

// ops passes the back-office page through to the wallet's operator API, adding the operator's token.
func (s *sim) ops(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := ctxFor(r)
	defer cancel()
	path := strings.TrimPrefix(r.URL.EscapedPath(), "/api")
	code, out, err := s.call(ctx, r.Method, s.cfg.Backoffice+path, body, bearer(s.cfg.BackofficeToken))
	if err != nil {
		fail(w, http.StatusBadGateway, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(out)
}
