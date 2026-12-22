package channel

import (
	"archive/zip"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"pixfake/wallet/internal/pix"
)

func TestSites(t *testing.T) {
	listed := &x509.Certificate{Raw: []byte("listed")}
	other := &x509.Certificate{Raw: []byte("other")}
	down, hits := false, 0
	sta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if down || r.URL.Path != "/api/v1/download/pub/cert/certqrc-h.zip" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		zw := zip.NewWriter(w)
		f, _ := zw.Create("a.pem")
		_, _ = f.Write(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: listed.Raw}))
		_ = zw.Close()
	}))
	defer sta.Close()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := NewSites(sta.URL, "t", nil, 24*time.Hour, func() time.Time { return now })
	ctx := context.Background()

	if err := s.Check(ctx, listed); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx, other); !errors.Is(err, ErrSiteNotListed) || hits != 1 {
		t.Fatalf("a miss just after a read: %v, %d reads", err, hits)
	}
	now = now.Add(time.Minute)
	if err := s.Check(ctx, other); !errors.Is(err, ErrSiteNotListed) || hits != 2 {
		t.Fatalf("a miss later: %v, %d reads", err, hits)
	}
	now, down = now.Add(25*time.Hour), true
	if err := s.Check(ctx, listed); !errors.Is(err, pix.ErrUnavailable) {
		t.Fatalf("a stale list that cannot be read: %v", err)
	}
}
