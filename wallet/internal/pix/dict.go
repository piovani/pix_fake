package pix

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	dictTimeout     = 10 * time.Second
	maxResponseSize = 1 << 20
)

// It does not retry: the caller decides, using Retryable and APIError.RetryAfter.
type DictClient struct {
	baseURL string
	ispb    string
	http    *http.Client
	sign    func([]byte) ([]byte, error)
	verify  func(context.Context, []byte) error
}

// baseURL includes /api/v2.
func NewDictClient(baseURL, ispb string, opts ...DictOption) *DictClient {
	c := &DictClient{baseURL: strings.TrimRight(baseURL, "/"), ispb: ispb, http: &http.Client{Timeout: dictTimeout, Transport: tracedTransport()}}
	for _, o := range opts {
		o(c)
	}
	return c
}

type DictOption func(*DictClient)

func WithHTTPClient(h *http.Client) DictOption { return func(c *DictClient) { c.http = h } }

func WithTLSConfig(cfg *tls.Config) DictOption {
	return func(c *DictClient) { c.http.Transport = tlsTransport(cfg) }
}

// WithDictSigner signs every request that includes or alters data; queries go unsigned.
func WithDictSigner(sign func([]byte) ([]byte, error)) DictOption {
	return func(c *DictClient) { c.sign = sign }
}

// WithDictVerifier refuses any answer that is not signed by the Bacen.
func WithDictVerifier(verify func(context.Context, []byte) error) DictOption {
	return func(c *DictClient) { c.verify = verify }
}

type GetEntryParams struct {
	Key        string
	PayerID    string // CPF or CNPJ of who is paying
	EndToEndID string // created before the lookup and reused in the pacs.008 (see NewEndToEndID)
	Statistics bool   // ask for the anti-fraud counters too
}

// ErrBookTransfer means the wallet holds the key itself.
func (c *DictClient) GetEntry(ctx context.Context, p GetEntryParams) (Entry, error) {
	if p.Key == "" {
		return Entry{}, fmt.Errorf("%w: key required", ErrBadRequest)
	}
	h := http.Header{}
	h.Set("PI-RequestingParticipant", c.ispb)
	h.Set("PI-PayerId", p.PayerID)
	h.Set("PI-EndToEndId", p.EndToEndID)

	path := "/entries/" + escapeKey(p.Key)
	if p.Statistics {
		path += "?IncludeStatistics=true"
	}
	var out entryResponseXML
	if err := c.do(ctx, http.MethodGet, path, h, nil, http.StatusOK, &out); err != nil {
		return Entry{}, err
	}
	entry := out.Entry.toEntry()
	entry.OwnerStatistics, entry.KeyStatistics = out.OwnerStatistics.toStatistics(), out.KeyStatistics.toStatistics()
	return entry, nil
}

// For KeyEVP leave Entry.Key empty and the DICT generates it.
func (c *DictClient) CreateEntry(ctx context.Context, e Entry, requestID string) (Entry, error) {
	if requestID == "" {
		return Entry{}, fmt.Errorf("%w: request id required", ErrBadRequest)
	}
	body := createEntryRequestXML{
		Entry:     entryXML{Key: e.Key, KeyType: string(e.KeyType), Account: e.Account.toXML(), Owner: e.Owner.toXML()},
		Reason:    string(ReasonUserRequested),
		RequestID: requestID,
	}
	var out entryResponseXML
	if err := c.do(ctx, http.MethodPost, "/entries", nil, body, http.StatusCreated, &out); err != nil {
		return Entry{}, err
	}
	return out.Entry.toEntry(), nil
}

type UpdateEntryParams struct {
	Key     string
	Account *Account
	Owner   *Owner
	Reason  EntryReason
}

func (c *DictClient) UpdateEntry(ctx context.Context, p UpdateEntryParams) (Entry, error) {
	if p.Key == "" {
		return Entry{}, fmt.Errorf("%w: key required", ErrBadRequest)
	}
	body := updateEntryRequestXML{Key: p.Key, Reason: string(orDefault(p.Reason))}
	if p.Account != nil {
		a := p.Account.toXML()
		body.Account = &a
	}
	if p.Owner != nil {
		o := p.Owner.toXML()
		body.Owner = &o
	}
	var out entryResponseXML
	if err := c.do(ctx, http.MethodPut, "/entries/"+escapeKey(p.Key), nil, body, http.StatusOK, &out); err != nil {
		return Entry{}, err
	}
	return out.Entry.toEntry(), nil
}

// DeleteEntry removes a key. The reason defaults to USER_REQUESTED.
func (c *DictClient) DeleteEntry(ctx context.Context, key string, reason EntryReason) error {
	if key == "" {
		return fmt.Errorf("%w: key required", ErrBadRequest)
	}
	body := deleteEntryRequestXML{Key: key, Participant: c.ispb, Reason: string(orDefault(reason))}
	var out deleteEntryResponseXML
	return c.do(ctx, http.MethodPost, "/entries/"+escapeKey(key)+"/delete", nil, body, http.StatusOK, &out)
}

func (c *DictClient) CheckKeys(ctx context.Context, keys []string) ([]KeyStatus, error) {
	if len(keys) < 1 || len(keys) > 200 {
		return nil, fmt.Errorf("%w: check takes 1..200 keys, got %d", ErrBadRequest, len(keys))
	}
	var body checkKeysRequestXML
	body.Keys.Key = keys
	var out checkKeysResponseXML
	if err := c.do(ctx, http.MethodPost, "/keys/check", nil, body, http.StatusOK, &out); err != nil {
		return nil, err
	}
	res := make([]KeyStatus, 0, len(out.Keys.Key))
	for _, k := range out.Keys.Key {
		res = append(res, KeyStatus{Key: k.Key, HasEntry: k.HasEntry})
	}
	return res, nil
}

func orDefault(r EntryReason) EntryReason {
	if r == "" {
		return ReasonUserRequested
	}
	return r
}

// writes "+" as %2B
func escapeKey(key string) string {
	return strings.ReplaceAll(url.PathEscape(key), "+", "%2B")
}

func (c *DictClient) do(ctx context.Context, method, path string, extra http.Header, body any, wantStatus int, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := xml.Marshal(body)
		if err != nil {
			return fmt.Errorf("dict: encode request: %w", err)
		}
		if c.sign != nil && method != http.MethodGet && path != "/keys/check" {
			if raw, err = c.sign(raw); err != nil {
				return fmt.Errorf("dict: sign request: %w", err)
			}
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("dict: build request: %w", err)
	}
	req.Header.Set("Accept", "application/xml")
	req.Header.Set("X-Participant-ISPB", c.ispb)
	if body != nil {
		req.Header.Set("Content-Type", "application/xml")
	}
	for k, v := range extra {
		req.Header[k] = v
	}

	resp, err := c.http.Do(req)
	if err != nil {
		// the DICT may or may not have processed the call
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return fmt.Errorf("%w: reading answer: %w", ErrUnavailable, err)
	}

	// An answer that cannot be trusted says nothing about what the DICT did.
	if c.verify != nil {
		if err := c.verify(ctx, raw); err != nil {
			return fmt.Errorf("%w: answer %d not signed by the Bacen: %w", ErrUnavailable, resp.StatusCode, err)
		}
	}

	if resp.StatusCode != wantStatus {
		return decodeProblem(resp, raw)
	}
	if err := xml.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("dict: decode answer: %w", err)
	}
	return nil
}

func decodeProblem(resp *http.Response, raw []byte) error {
	e := &APIError{Status: resp.StatusCode, Kind: "Unknown", RetryAfter: retryAfter(resp.Header)}
	var p problemXML
	if err := xml.Unmarshal(raw, &p); err != nil || p.Type == "" {
		return e
	}
	e.Kind = p.Type[strings.LastIndex(p.Type, "/")+1:]
	e.Title, e.Detail, e.CorrelationID = p.Title, p.Detail, p.CorrelationID
	for _, v := range p.Violations.Violation {
		e.Violations = append(e.Violations, Violation{Reason: v.Reason, Value: v.Value, Property: v.Property})
	}
	return e
}

func retryAfter(h http.Header) time.Duration {
	if secs, err := strconv.Atoi(h.Get("Retry-After")); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	return 0
}
