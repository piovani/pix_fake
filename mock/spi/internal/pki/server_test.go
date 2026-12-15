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

	"pixfake/mock/spi/internal/httpapi"
	"pixfake/mock/spi/internal/memstore"
	"pixfake/mock/spi/internal/spi"
)

func (f *fixture) startSPI(t *testing.T) *httptest.Server {
	t.Helper()
	svc := spi.NewService(memstore.New(), 0)
	api := httpapi.New(svc, slog.New(slog.NewTextHandler(io.Discard, nil)), nil).WithAuth(f.guard)
	srv := httptest.NewUnstartedServer(api.APIHandler())
	srv.TLS = f.guard.TLSConfig()
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func (f *fixture) send(t *testing.T, srv *httptest.Server, c issued, ispb string) int {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(f.root.cert)
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "spi-h", Certificates: []tls.Certificate{c.tls()}}}}
	req, err := http.NewRequest(http.MethodPost, srv.URL+httpapi.BasePath+"/in/"+ispb+"/msgs", strings.NewReader("<m/>"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestSPIOverMutualTLS(t *testing.T) {
	f := newFixture(t, "t")
	c := clientCert(t, f, "99000001", "T")
	srv := f.startSPI(t)

	cases := []struct {
		name string
		ispb string
		want int
	}{
		{"the path names the certificate ISPB", "99000001", http.StatusCreated},
		{"the path names another participant", "99000002", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := f.send(t, srv, c, tc.ispb); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestSPIRefusesAnAddressOutsideTheList(t *testing.T) {
	f := newFixture(t, "t")
	c := f.inter.client(t, "99000001", "T")
	f.sta.setActive(c)
	f.sta.setIPs("99000001", "10.9.9.9")
	srv := f.startSPI(t)

	if got := f.send(t, srv, c, "99000001"); got != http.StatusForbidden {
		t.Fatalf("got %d", got)
	}
}
