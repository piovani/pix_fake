// Package webhook tells a receiver's system about the Pix that arrived (the webhooks of the API Pix): a receiver
// registers a URL for a key, and every Pix with a txid sent to that key, and every devolution of one that ended, is
// posted to it, retried until it is accepted or given up.
package webhook

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"pixfake/wallet/internal/platform/clock"
	"strings"
	"syscall"
	"time"
)

var (
	ErrInvalid  = errors.New("webhook: invalid")
	ErrNotFound = errors.New("webhook: not found")
)

const (
	maxURL   = 2048
	attempts = 8
	lease    = time.Minute // how long a delivery taken by one worker is left alone by the others
)

type Webhook struct {
	Key       string
	AccountID string
	URL       string
	CNPJ      string
	CreatedAt time.Time
}

type Delivery struct {
	EventID   string
	PaymentID string
	URL       string
	Attempts  int
}

type Store interface {
	// Put stores w, replacing the URL of a key that has one.
	Put(ctx context.Context, w Webhook) error
	Get(ctx context.Context, accountID, key string) (Webhook, bool, error)
	Delete(ctx context.Context, accountID, key string) (bool, error)
	List(ctx context.Context, accountID string, from, to time.Time, limit, offset int) ([]Webhook, int, error)
	// Enqueue creates the deliveries owed for what ended since the instant and has none yet.
	Enqueue(ctx context.Context, since, now time.Time) error
	// Due takes the deliveries to try now, leaving each alone for the lease.
	Due(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]Delivery, error)
	Delivered(ctx context.Context, eventID string, at time.Time) error
	// Failed records an attempt: the next one is at next, and with givenUp there is none.
	Failed(ctx context.Context, eventID string, next time.Time, givenUp bool) error
}

type Keys interface {
	AccountOf(ctx context.Context, key string) (accountID string, found bool, err error)
}

// Options say where a webhook may point. The zero value accepts only https to a public address.
type Options struct {
	AllowHTTP    bool
	AllowPrivate bool
	Roots        *x509.CertPool   // nil uses the system's
	Certificate  *tls.Certificate // presented to the receiver (the callback is over mTLS)
	RetryAfter   time.Duration    // wait after the first failure, doubled at each one; 0 is 10s
}

type Service struct {
	store  Store
	keys   Keys
	opts   Options
	client *http.Client
	render func(ctx context.Context, paymentID string) ([]byte, error)
	now    func() time.Time
}

func New(store Store, keys Keys, opts Options) *Service {
	if opts.RetryAfter == 0 {
		opts.RetryAfter = 10 * time.Second
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	if !opts.AllowPrivate {
		dialer.Control = refuseNonPublic
	}
	t.DialContext = dialer.DialContext
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: opts.Roots}
	if opts.Certificate != nil {
		t.TLSClientConfig.Certificates = []tls.Certificate{*opts.Certificate}
	}
	client := &http.Client{Transport: t, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Service{store: store, keys: keys, opts: opts, client: client, now: clock.Now}
}

// WithRender sets how the body posted for a payment is made; only what delivers needs it.
func (s *Service) WithRender(f func(ctx context.Context, paymentID string) ([]byte, error)) *Service {
	s.render = f
	return s
}

func refuseNonPublic(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	cgnat := net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() ||
		cgnat.Contains(ip) {
		return fmt.Errorf("address %s is not a public one", host)
	}
	return nil
}

func (s *Service) checkURL(raw string) error {
	u, err := url.Parse(raw)
	switch {
	case err != nil || len(raw) > maxURL || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "":
		return fmt.Errorf("%w: webhookUrl is an address with no user, query or fragment, up to %d characters", ErrInvalid, maxURL)
	case u.Scheme != "https" && (u.Scheme != "http" || !s.opts.AllowHTTP):
		return fmt.Errorf("%w: webhookUrl is https", ErrInvalid)
	}
	return nil
}

// Set registers the URL of the notifications of a key of the account.
func (s *Service) Set(ctx context.Context, accountID, key, url, cnpj string) error {
	if err := s.checkURL(url); err != nil {
		return err
	}
	owner, found, err := s.keys.AccountOf(ctx, key)
	if err != nil {
		return err
	}
	if !found || owner != accountID {
		return fmt.Errorf("%w: the chave is not of the account", ErrInvalid)
	}
	return s.store.Put(ctx, Webhook{Key: key, AccountID: accountID, URL: url, CNPJ: cnpj, CreatedAt: s.now()})
}

func (s *Service) Get(ctx context.Context, accountID, key string) (Webhook, error) {
	w, found, err := s.store.Get(ctx, accountID, key)
	if err == nil && !found {
		err = ErrNotFound
	}
	return w, err
}

func (s *Service) Delete(ctx context.Context, accountID, key string) error {
	found, err := s.store.Delete(ctx, accountID, key)
	if err == nil && !found {
		err = ErrNotFound
	}
	return err
}

func (s *Service) List(ctx context.Context, accountID string, from, to time.Time, limit, offset int) ([]Webhook, int, error) {
	return s.store.List(ctx, accountID, from, to, limit, offset)
}

// Sweep creates the deliveries owed and tries the ones that are due.
func (s *Service) Sweep(ctx context.Context) error {
	now := s.now()
	// ponytail: looks back a day on every sweep; a cursor when the payments table makes that slow
	if err := s.store.Enqueue(ctx, now.Add(-24*time.Hour), now); err != nil {
		return err
	}
	due, err := s.store.Due(ctx, now, lease, 50)
	if err != nil {
		return err
	}
	var errs []error
	for _, d := range due {
		errs = append(errs, s.deliver(ctx, d))
	}
	return errors.Join(errs...)
}

func (s *Service) deliver(ctx context.Context, d Delivery) error {
	body, err := s.render(ctx, d.PaymentID)
	if err != nil {
		return err
	}
	if err := s.post(ctx, d.URL, body); err != nil {
		n := d.Attempts + 1
		slog.WarnContext(ctx, "webhook not delivered", "payment", d.PaymentID, "attempt", n, "err", err)
		return s.store.Failed(ctx, d.EventID, s.now().Add(s.opts.RetryAfter<<d.Attempts), n >= attempts)
	}
	return s.store.Delivered(ctx, d.EventID, s.now())
}

// post sends the body to {url}/pix, as the callback of the API Pix is defined.
func (s *Service) post(ctx context.Context, base string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/pix", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("the receiver answered %d", resp.StatusCode)
	}
	return nil
}
