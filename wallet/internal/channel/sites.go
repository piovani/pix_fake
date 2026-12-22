package channel

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"pixfake/wallet/internal/pix"
)

var ErrSiteNotListed = errors.New("channel: the site certificate is not in the published list")

// Sites is the list of the QR code site certificates the STA publishes (certqrc.zip, -h in homologation).
type Sites struct {
	url    string
	client *http.Client
	now    func() time.Time
	every  time.Duration

	mu      sync.Mutex
	etag    string
	fetched time.Time
	listed  map[string]bool
}

func NewSites(staURL, env string, client *http.Client, every time.Duration, now func() time.Time) *Sites {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	if now == nil {
		now = time.Now
	}
	file := "certqrc.zip"
	if env == "t" {
		file = "certqrc-h.zip"
	}
	return &Sites{url: strings.TrimRight(staURL, "/") + "/api/v1/download/pub/cert/" + file, client: client, now: now, every: every}
}

// Check reads the list again when it is older than every, or when cert is not in it, this last no sooner than
// minRefresh. A list that cannot be read is pix.ErrUnavailable, not a refusal.
func (s *Sites) Check(ctx context.Context, cert *x509.Certificate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	age := s.now().Sub(s.fetched)
	if s.listed == nil || age >= s.every || (!s.listed[string(cert.Raw)] && age >= min(minRefresh, s.every)) {
		if err := s.refresh(ctx); err != nil {
			return fmt.Errorf("%w: the list of QR code sites: %w", pix.ErrUnavailable, err)
		}
	}
	if !s.listed[string(cert.Raw)] {
		return ErrSiteNotListed
	}
	return nil
}

func (s *Sites) refresh(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return err
	}
	if s.etag != "" {
		req.Header.Set("If-None-Match", s.etag)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotModified:
		s.fetched = s.now()
		return nil
	case http.StatusOK:
	default:
		return fmt.Errorf("the STA answered %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return err
	}
	listed := map[string]bool{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return err
		}
		body, err := io.ReadAll(io.LimitReader(rc, 1<<20))
		rc.Close()
		if err != nil {
			return err
		}
		if block, _ := pem.Decode(body); block != nil {
			listed[string(block.Bytes)] = true
		}
	}
	s.listed, s.etag, s.fetched = listed, resp.Header.Get("ETag"), s.now()
	return nil
}
