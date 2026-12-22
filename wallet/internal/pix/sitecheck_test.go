package pix

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSiteCheck(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	defer srv.Close()
	_, port, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	read := func(check SiteCheck, host string) error {
		c := NewLocationClient("https", WithSiteCheck(check))
		_, _, err := c.ReadCharge(context.Background(), host+":"+port+"/qr/v2/99000001/cob/abc")
		return err
	}
	// the certificate of httptest names example.com and, with a wildcard, *.example.com
	listed := func(context.Context, *x509.Certificate) error { return nil }
	hosts := map[string]string{"example.com": "127.0.0.1"}

	if err := read(SiteCheck{Roots: roots, Listed: listed, Hosts: hosts}, "example.com"); !errors.Is(err, ErrUnavailable) ||
		!strings.Contains(err.Error(), "wildcard") {
		t.Errorf("wildcard: %v", err)
	}
	if err := read(SiteCheck{Roots: x509.NewCertPool(), Listed: listed, Hosts: hosts}, "example.com"); !errors.Is(err, ErrUnavailable) ||
		!strings.Contains(err.Error(), "authority") {
		t.Errorf("wrong chain: %v", err)
	}
	if err := read(SiteCheck{Roots: roots, Listed: listed}, "127.0.0.1"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a local address that no host is mapped to: %v", err)
	}
}
