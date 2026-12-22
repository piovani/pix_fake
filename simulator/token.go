package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// tokenTransport gives every request the bearer token of the wallet's OAuth 2.0 (client credentials, the client being the
// operator certificate the base transport presents). It asks for the token when it has none or it is about to expire, and
// forgets it when the wallet refuses it, so the next call asks again (the wallet keeps its tokens in memory).
type tokenTransport struct {
	base     http.RoundTripper
	tokenURL string
	now      func() time.Time

	mu      sync.Mutex
	token   string
	expires time.Time
}

func newTokenTransport(base http.RoundTripper, pixAPI string) *tokenTransport {
	return &tokenTransport{base: base, tokenURL: strings.TrimRight(pixAPI, "/") + "/oauth/token", now: time.Now}
}

func (t *tokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("Authorization") != "" { // a call that carries its own, as those of the STA operators do
		return t.base.RoundTrip(req)
	}
	token, err := t.bearer(req.Context())
	if err != nil {
		return nil, err
	}
	r := req.Clone(req.Context())
	r.Header.Set("Authorization", "Bearer "+token)
	resp, err := t.base.RoundTrip(r)
	if err == nil && resp.StatusCode == http.StatusUnauthorized {
		t.forget(token)
	}
	return resp, err
}

func (t *tokenTransport) forget(token string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.token == token {
		t.token = ""
	}
}

func (t *tokenTransport) bearer(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.token != "" && t.now().Before(t.expires.Add(-30*time.Second)) {
		return t.token, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.tokenURL, strings.NewReader(url.Values{"grant_type": {"client_credentials"}}.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return "", fmt.Errorf("access token: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&out) != nil || out.AccessToken == "" {
		return "", fmt.Errorf("access token: the wallet answered %d", resp.StatusCode)
	}
	t.token, t.expires = out.AccessToken, t.now().Add(time.Duration(out.ExpiresIn)*time.Second)
	return t.token, nil
}
