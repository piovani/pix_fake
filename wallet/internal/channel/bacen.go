package channel

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type Bacen struct {
	url    string
	client *http.Client
	now    func() time.Time
	every  time.Duration

	mu      sync.Mutex
	etag    string
	fetched time.Time
	active  [][]byte
	signing []*x509.Certificate
	err     error
}

func NewBacen(staURL string, client *http.Client, every time.Duration, now func() time.Time) *Bacen {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	if now == nil {
		now = time.Now
	}
	return &Bacen{url: strings.TrimRight(staURL, "/") + "/api/v1/download/pub/cert/bacen", client: client, now: now, every: every}
}

func (b *Bacen) Refresh(ctx context.Context) error {
	b.mu.Lock()
	etag := b.etag
	b.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.url, nil)
	if err != nil {
		return err
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return b.fail(err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotModified:
		b.mu.Lock()
		b.fetched, b.err = b.now(), nil
		b.mu.Unlock()
		return nil
	case http.StatusNotFound:
		b.mu.Lock()
		b.active, b.signing, b.etag, b.fetched, b.err = nil, nil, "", b.now(), nil
		b.mu.Unlock()
		return nil
	case http.StatusOK:
	default:
		return b.fail(fmt.Errorf("channel: the STA answered %d", resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return b.fail(err)
	}
	var list [][]byte
	var signing []*x509.Certificate
	for rest := body; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return b.fail(fmt.Errorf("channel: the Bacen file: %w", err))
		}
		if signsMessages(cert) {
			signing = append(signing, cert)
		}
		for _, u := range cert.ExtKeyUsage {
			if u == x509.ExtKeyUsageServerAuth {
				list = append(list, cert.Raw)
				break
			}
		}
	}
	b.mu.Lock()
	b.active, b.signing, b.etag, b.fetched, b.err = list, signing, resp.Header.Get("ETag"), b.now(), nil
	b.mu.Unlock()
	return nil
}

func (b *Bacen) fail(err error) error {
	b.mu.Lock()
	b.err, b.fetched = err, b.now()
	b.mu.Unlock()
	return err
}

func (b *Bacen) Active() [][]byte {
	b.mu.Lock()
	stale := b.fetched.IsZero() || b.now().Sub(b.fetched) >= b.every
	b.mu.Unlock()
	if stale {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = b.Refresh(ctx)
		cancel()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.active
}

func (b *Bacen) LastError() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.err
}
