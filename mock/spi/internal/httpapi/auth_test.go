package httpapi_test

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"pixfake/mock/spi/internal/httpapi"
	"pixfake/mock/spi/internal/memstore"
	"pixfake/mock/spi/internal/spi"
)

type stubAuth struct {
	ispb string
	err  error
}

func (a stubAuth) Authorize(*http.Request) (string, error) { return a.ispb, a.err }

func newAuthEnv(t *testing.T, auth httpapi.Authenticator, handler func(*httpapi.Server) http.Handler) *env {
	t.Helper()
	store := memstore.New()
	svc := spi.NewService(store, 0)
	s := httpapi.New(svc, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	s.WithControl(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "control") }))
	s.WithSites(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "site") }))
	if auth != nil {
		s.WithAuth(auth)
	}
	srv := httptest.NewServer(handler(s))
	t.Cleanup(srv.Close)
	return &env{t: t, url: srv.URL, svc: svc, store: store}
}

func TestPathISPBMustBeTheCertificateISPB(t *testing.T) {
	e := newAuthEnv(t, stubAuth{ispb: psp}, (*httpapi.Server).APIHandler)

	if r := e.do(http.MethodPost, base+"/in/"+psp+"/msgs", []byte("<m/>"), xmlHeaders()); r.status != http.StatusCreated {
		t.Fatalf("own ISPB = %d %s", r.status, r.body)
	}

	other := "22222222"
	assertProblem(t, e.do(http.MethodPost, base+"/in/"+other+"/msgs", []byte("<m/>"), xmlHeaders()), http.StatusForbidden, "forbidden")
	assertProblem(t, e.do(http.MethodGet, base+"/out/"+other+"/stream/start", nil, nil), http.StatusForbidden, "forbidden")
	assertProblem(t, e.do(http.MethodGet, base+"/out/"+other+"/stream/0", nil, nil), http.StatusForbidden, "forbidden")
	assertProblem(t, e.do(http.MethodDelete, base+"/out/"+other+"/stream/0", nil, nil), http.StatusForbidden, "forbidden")
	assertProblem(t, e.do(http.MethodPost, base+"/in/abc/msgs", []byte("<m/>"), xmlHeaders()), http.StatusForbidden, "forbidden")
	if n := len(e.store.Inbound()); n != 1 {
		t.Fatalf("stored %d messages, only the participant's own should be there", n)
	}
}

func TestReadingAnotherParticipantsMessagesIsForbidden(t *testing.T) {
	e := newAuthEnv(t, stubAuth{ispb: psp}, (*httpapi.Server).APIHandler)
	other := "22222222"
	e.deliver(other, "<secret/>")

	r := e.do(http.MethodGet, base+"/out/"+other+"/stream/start", nil, nil)

	assertProblem(t, r, http.StatusForbidden, "forbidden")
}

func TestPathlessEndpointsNeedOnlyTheCertificate(t *testing.T) {
	e := newAuthEnv(t, stubAuth{ispb: psp}, (*httpapi.Server).APIHandler)

	if r := e.do(http.MethodGet, base+"/in/catalog", nil, nil); r.status != http.StatusOK {
		t.Fatalf("catalog = %d", r.status)
	}
}

func TestCertificateNotAcceptedIsForbidden(t *testing.T) {
	e := newAuthEnv(t, stubAuth{err: errors.New("source IP not allowed")}, (*httpapi.Server).APIHandler)

	assertProblem(t, e.do(http.MethodPost, base+"/in/"+psp+"/msgs", []byte("<m/>"), xmlHeaders()), http.StatusForbidden, "forbidden")
	assertProblem(t, e.do(http.MethodGet, base+"/in/catalog", nil, nil), http.StatusForbidden, "forbidden")
	if n := len(e.store.Inbound()); n != 0 {
		t.Fatalf("stored %d messages", n)
	}
}

func TestMethodIsCheckedBeforeTheCertificate(t *testing.T) {
	e := newAuthEnv(t, stubAuth{err: errors.New("no")}, (*httpapi.Server).APIHandler)

	assertProblem(t, e.do(http.MethodGet, base+"/in/"+psp+"/msgs", nil, nil), http.StatusMethodNotAllowed, "method-not-allowed")
}

func TestWithoutAuthThePathStillIdentifiesTheCaller(t *testing.T) {
	e := newAuthEnv(t, nil, (*httpapi.Server).Handler)

	if r := e.do(http.MethodPost, base+"/in/22222222/msgs", []byte("<m/>"), xmlHeaders()); r.status != http.StatusCreated {
		t.Fatalf("status %d", r.status)
	}
}

func TestSplitHandlers(t *testing.T) {
	cases := []struct {
		name    string
		handler func(*httpapi.Server) http.Handler
		path    string
		want    int
	}{
		{"full: health", (*httpapi.Server).Handler, "/healthz", http.StatusOK},
		{"full: control", (*httpapi.Server).Handler, "/mock/reset", http.StatusOK},
		{"full: sites", (*httpapi.Server).Handler, "/qr/x", http.StatusOK},
		{"full: api", (*httpapi.Server).Handler, base + "/in/catalog", http.StatusOK},
		{"api: no health", (*httpapi.Server).APIHandler, "/healthz", http.StatusNotFound},
		{"api: no control", (*httpapi.Server).APIHandler, "/mock/reset", http.StatusNotFound},
		{"api: no sites", (*httpapi.Server).APIHandler, "/qr/x", http.StatusNotFound},
		{"api: api", (*httpapi.Server).APIHandler, base + "/in/catalog", http.StatusOK},
		{"admin: health", (*httpapi.Server).AdminHandler, "/healthz", http.StatusOK},
		{"admin: control", (*httpapi.Server).AdminHandler, "/mock/reset", http.StatusOK},
		{"admin: sites", (*httpapi.Server).AdminHandler, "/qr/x", http.StatusOK},
		{"admin: no api", (*httpapi.Server).AdminHandler, base + "/in/catalog", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newAuthEnv(t, nil, tc.handler)

			if r := e.do(http.MethodGet, tc.path, nil, nil); r.status != tc.want {
				t.Fatalf("got %d want %d", r.status, tc.want)
			}
		})
	}
}
