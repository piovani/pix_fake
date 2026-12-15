package httpapi_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"pixfake/mock/sta/internal/httpapi"
	"pixfake/mock/sta/internal/memstore"
	"pixfake/mock/sta/internal/sta"
	"pixfake/mock/sta/internal/testpki"
)

type brokenStore struct{ *memstore.Store }

func (brokenStore) ListCertificates(context.Context) ([]sta.Certificate, error) {
	return nil, errors.New("database is down")
}

func serve(t *testing.T, store sta.Store, health func(context.Context) error, control http.Handler) http.Handler {
	t.Helper()
	p := testpki.New(t)
	svc, err := sta.New(store, sta.Config{Env: "t", CAs: p.CAs()}, func() time.Time { return testpki.T0 })
	if err != nil {
		t.Fatal(err)
	}
	s := httpapi.New(svc, slog.New(slog.NewTextHandler(io.Discard, nil)), health)
	if control != nil {
		s.WithControl(control)
	}
	return s.Handler()
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec
}

func TestHealthzReportsAFailingDatabase(t *testing.T) {
	h := serve(t, memstore.New(), func(context.Context) error { return errors.New("down") }, nil)
	if rec := get(h, "/healthz"); rec.Code != 503 {
		t.Fatalf("healthz = %d", rec.Code)
	}
}

func TestPanicsBecomeA500(t *testing.T) {
	h := serve(t, memstore.New(), func(context.Context) error { panic("boom") }, nil)
	if rec := get(h, "/healthz"); rec.Code != 500 {
		t.Fatalf("healthz = %d", rec.Code)
	}
}

func TestStoreFailureBecomesAnUnavailableAnswerWithRetryAfter(t *testing.T) {
	h := serve(t, brokenStore{memstore.New()}, nil, nil)
	rec := get(h, httpapi.PublishPath+"bacen")
	if rec.Code != 503 || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("answer = %d %v", rec.Code, rec.Header())
	}
}

func TestControlHandlerIsMountedUnderMock(t *testing.T) {
	control := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := serve(t, memstore.New(), nil, control)
	if rec := get(h, "/mock/anything"); rec.Code != http.StatusTeapot {
		t.Fatalf("control = %d", rec.Code)
	}
	without := serve(t, memstore.New(), nil, nil)
	if rec := get(without, "/mock/anything"); rec.Code != 404 {
		t.Fatalf("without a control API = %d", rec.Code)
	}
}
