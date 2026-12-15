package pki

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pixfake/mock/dict/internal/dict"
	"pixfake/mock/dict/internal/httpapi"
	"pixfake/mock/dict/internal/memstore"
)

const checkBody = `<CheckKeysRequest><Keys><Key>+5561988880000</Key></Keys></CheckKeysRequest>`

func (f *fixture) startDICT(t *testing.T) *httptest.Server {
	t.Helper()
	svc := dict.NewService(memstore.New())
	api := httpapi.New(svc, slog.New(slog.NewTextHandler(io.Discard, nil)), nil).WithAuth(f.guard)
	srv := httptest.NewUnstartedServer(api.APIHandler())
	srv.TLS = f.guard.TLSConfig()
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func (f *fixture) post(t *testing.T, srv *httptest.Server, c issued, header string) int {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(f.root.cert)
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "dict-h", Certificates: []tls.Certificate{c.tls()}}}}
	req, err := http.NewRequest(http.MethodPost, srv.URL+httpapi.BasePath+"/keys/check", strings.NewReader(checkBody))
	if err != nil {
		t.Fatal(err)
	}
	if header != "" {
		req.Header.Set(httpapi.ParticipantHeader, header)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestDICTOverMutualTLS(t *testing.T) {
	f := newFixture(t, "t")
	c := clientCert(t, f, "99000001", "T")
	srv := f.startDICT(t)

	cases := []struct {
		name   string
		header string
		want   int
	}{
		{"the ISPB comes from the certificate", "", http.StatusOK},
		{"the header repeats the certificate ISPB", "99000001", http.StatusOK},
		{"the header names another participant", "99000002", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := f.post(t, srv, c, tc.header); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestDICTRefusesAnAddressOutsideTheList(t *testing.T) {
	f := newFixture(t, "t")
	c := f.inter.client(t, "99000001", "T")
	f.sta.setActive(c)
	f.sta.setIPs("99000001", "10.9.9.9")
	srv := f.startDICT(t)

	if got := f.post(t, srv, c, ""); got != http.StatusForbidden {
		t.Fatalf("got %d", got)
	}
}
