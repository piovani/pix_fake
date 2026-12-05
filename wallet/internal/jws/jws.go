// Package jws signs and verifies the payload of a dynamic QR code: a JWS in compact serialization (RFC 7515), RS256,
// with kid and jku in the header, as in the example of the API Pix 2.10.0. Without certificates there is no x5t: the
// key comes from the JWKS the jku points to, which must be on the host of the location.
package jws

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	ErrInvalid     = errors.New("jws: invalid")
	ErrUnavailable = errors.New("jws: key set unavailable")
)

const Alg = "RS256"

type header struct {
	Alg string `json:"alg"`
	Typ string `json:"typ,omitempty"`
	Kid string `json:"kid"`
	Jku string `json:"jku"`
}

type jwk struct {
	Kty string `json:"kty"`
	Use string `json:"use,omitempty"`
	Alg string `json:"alg,omitempty"`
	Kid string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// Signer holds a key made when the process starts; payers read it at the jku each time.
type Signer struct {
	key *rsa.PrivateKey
	kid string
	jku string
}

func NewSigner(jku string) (*Signer, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	id := make([]byte, 6)
	_, _ = rand.Read(id)
	return &Signer{key: key, kid: "wallet-" + b64(id), jku: jku}, nil
}

func (s *Signer) Sign(payload []byte) (string, error) {
	h, err := json.Marshal(header{Alg: Alg, Typ: "JWS", Kid: s.kid, Jku: s.jku})
	if err != nil {
		return "", err
	}
	input := b64(h) + "." + b64(payload)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(nil, s.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return input + "." + b64(sig), nil
}

// JWKS is the key set served at the jku.
func (s *Signer) JWKS() []byte {
	pub := s.key.PublicKey
	b, _ := json.Marshal(map[string][]jwk{"keys": {{
		Kty: "RSA", Use: "sig", Alg: Alg, Kid: s.kid, N: b64(pub.N.Bytes()), E: b64(big.NewInt(int64(pub.E)).Bytes()),
	}}})
	return b
}

type Verifier struct {
	Client *http.Client // must not follow redirects, or the jku could send the verifier to a key on another host
	Scheme string       // of the jku the verifier accepts: https in the real world
}

// Verify checks token, read from a location of host, and returns its payload. The key is the one with the header's kid
// in the JWKS at the jku, which must be on the same host.
func (v Verifier) Verify(ctx context.Context, token, host string) ([]byte, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("%w: not a compact JWS", ErrInvalid)
	}
	var h header
	if err := decode(parts[0], &h); err != nil {
		return nil, err
	}
	if h.Alg != Alg || h.Kid == "" {
		return nil, fmt.Errorf("%w: header must have alg %s and kid", ErrInvalid, Alg)
	}
	jku, err := url.Parse(h.Jku)
	if err != nil || jku.Scheme != v.Scheme || !strings.EqualFold(jku.Host, host) {
		return nil, fmt.Errorf("%w: jku %q is not %s on %s", ErrInvalid, h.Jku, v.Scheme, host)
	}
	pub, err := v.key(ctx, h.Jku, h.Kid)
	if err != nil {
		return nil, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("%w: signature encoding", ErrInvalid)
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
		return nil, fmt.Errorf("%w: signature does not match", ErrInvalid)
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("%w: payload encoding", ErrInvalid)
	}
	return payload, nil
}

func (v Verifier) key(ctx context.Context, jku, kid string) (*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jku, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	resp, err := v.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: jku answered %d", ErrUnavailable, resp.StatusCode)
	}
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&set); err != nil {
		return nil, fmt.Errorf("%w: JWKS: %v", ErrInvalid, err)
	}
	for _, k := range set.Keys {
		if k.Kid != kid || k.Kty != "RSA" {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(e) == 0 || len(e) > 4 {
			return nil, fmt.Errorf("%w: key %s is malformed", ErrInvalid, kid)
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}, nil
	}
	return nil, fmt.Errorf("%w: no RSA key %q at the jku", ErrInvalid, kid)
}

var defaultClient = NoRedirectClient(5 * time.Second)

// NoRedirectClient returns a client that hands back a 3xx instead of following it.
func NoRedirectClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (v Verifier) client() *http.Client {
	if v.Client != nil {
		return v.Client
	}
	return defaultClient
}

func decode(part string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil || json.Unmarshal(b, v) != nil {
		return fmt.Errorf("%w: header is not base64url JSON", ErrInvalid)
	}
	return nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
