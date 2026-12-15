package httpapi_test

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"pixfake/mock/dict/internal/dict"
	"pixfake/mock/dict/internal/httpapi"
	"pixfake/mock/dict/internal/memstore"
)

type stubAuth struct {
	ispb string
	err  error
}

func (a stubAuth) Authorize(*http.Request) (string, error) { return a.ispb, a.err }

func newServer(auth httpapi.Authenticator) *httpapi.Server {
	svc := dict.NewService(memstore.New())
	s := httpapi.New(svc, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	s.WithControl(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "control") }))
	if auth != nil {
		s.WithAuth(auth)
	}
	return s
}

func TestCertificateISPBIsTheCaller(t *testing.T) {
	h := newServer(stubAuth{ispb: "12345678"}).APIHandler()

	cases := []struct {
		name   string
		header string
		want   int
	}{
		{"no header", "", http.StatusOK},
		{"the same ISPB in the header", "12345678", http.StatusOK},
		{"another ISPB in the header", "87654321", http.StatusForbidden},
		{"a malformed ISPB in the header", "abc", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := do(t, h, "POST", base+"/keys/check", checkReq, map[string]string{httpapi.ParticipantHeader: tc.header})
			res.wantStatus(t, tc.want)
			if tc.want == http.StatusForbidden {
				res.wantContains(t, "Forbidden", httpapi.ParticipantHeader)
			}
		})
	}
}

func TestSpoofedParticipantCannotCreateAnEntryOfAnother(t *testing.T) {
	svc := dict.NewService(memstore.New())
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	secured := httpapi.New(svc, log, nil).WithAuth(stubAuth{ispb: "87654321"}).APIHandler()
	open := httpapi.New(svc, log, nil).Handler()

	do(t, secured, "POST", base+"/entries", createReq, map[string]string{httpapi.ParticipantHeader: "12345678"}).wantStatus(t, http.StatusForbidden)

	do(t, open, "GET", base+"/entries/+5561988880000", "", getHeaders).wantStatus(t, http.StatusNotFound)
}

func TestCertificateWithoutAcceptanceIsForbidden(t *testing.T) {
	h := newServer(stubAuth{err: errors.New("source IP not allowed")}).APIHandler()

	res := do(t, h, "POST", base+"/keys/check", checkReq, nil)

	res.wantStatus(t, http.StatusForbidden)
	res.wantContains(t, "source IP not allowed")
}

func TestWithoutAuthTheHeaderStillIdentifiesTheCaller(t *testing.T) {
	h := newServer(nil).Handler()

	do(t, h, "POST", base+"/keys/check", checkReq, nil).wantStatus(t, http.StatusOK)
	do(t, h, "POST", base+"/keys/check", checkReq, map[string]string{httpapi.ParticipantHeader: ""}).wantStatus(t, http.StatusForbidden)
}

func TestSplitHandlers(t *testing.T) {
	s := newServer(nil)
	cases := []struct {
		name    string
		handler http.Handler
		method  string
		path    string
		want    int
	}{
		{"full: health", s.Handler(), "GET", "/healthz", http.StatusOK},
		{"full: control", s.Handler(), "GET", "/mock/reset", http.StatusOK},
		{"full: api", s.Handler(), "POST", base + "/keys/check", http.StatusOK},
		{"api: no health", s.APIHandler(), "GET", "/healthz", http.StatusNotFound},
		{"api: no control", s.APIHandler(), "GET", "/mock/reset", http.StatusNotFound},
		{"api: api", s.APIHandler(), "POST", base + "/keys/check", http.StatusOK},
		{"admin: health", s.AdminHandler(), "GET", "/healthz", http.StatusOK},
		{"admin: control", s.AdminHandler(), "GET", "/mock/reset", http.StatusOK},
		{"admin: no api", s.AdminHandler(), "POST", base + "/keys/check", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			do(t, tc.handler, tc.method, tc.path, checkReq, nil).wantStatus(t, tc.want)
		})
	}
}
