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
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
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
	// X5c is the signing certificate and its chain, each in standard base64 DER (RFC 7515 §4.1.6).
	X5c []string `json:"x5c,omitempty"`
	// Crit lists extensions the verifier must understand (RFC 7515 §4.1.11). None are, so any crit invalidates the token.
	Crit json.RawMessage `json:"crit,omitempty"`
}

type jwk struct {
	Kty string `json:"kty"`
	Use string `json:"use,omitempty"`
	Alg string `json:"alg,omitempty"`
	Kid string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// Signer holds the key the wallet signs its locations' payloads with; payers read it at the jku.
type Signer struct {
	key *rsa.PrivateKey
	kid string
	jku string
	x5c []string
}

// NewSigner makes an ephemeral key: a restart changes it, and instances behind one host do not share it.
func NewSigner(jku string) (*Signer, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return newSigner(key, jku), nil
}

// NewSignerFromPEM reads an RSA private key in PKCS#1 or PKCS#8 PEM. The kid is the key's RFC 7638 thumbprint, so every
// instance that loads the same key publishes the same kid.
func NewSignerFromPEM(data []byte, jku string) (*Signer, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("jws: no PEM block")
	}
	var key *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("jws: PKCS#1 key: %w", err)
		}
		key = k
	case "PRIVATE KEY":
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("jws: PKCS#8 key: %w", err)
		}
		rk, ok := k.(*rsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("jws: PKCS#8 key is %T, not RSA", k)
		}
		key = rk
	default:
		return nil, fmt.Errorf("jws: PEM block %q is not a private key", block.Type)
	}
	if key.N.BitLen() < 2048 {
		return nil, fmt.Errorf("jws: RSA key has %d bits; RS256 needs at least 2048", key.N.BitLen())
	}
	return newSigner(key, jku), nil
}

func newSigner(key *rsa.PrivateKey, jku string) *Signer {
	return &Signer{key: key, kid: thumbprint(&key.PublicKey), jku: jku}
}

// WithChain puts the certificate of the key, followed by its issuers, in the x5c of every token.
func (s *Signer) WithChain(chain []*x509.Certificate) (*Signer, error) {
	if len(chain) == 0 {
		return nil, errors.New("jws: no certificate")
	}
	if pub, ok := chain[0].PublicKey.(*rsa.PublicKey); !ok || !pub.Equal(&s.key.PublicKey) {
		return nil, errors.New("jws: the certificate is not the key's")
	}
	out := *s
	out.x5c = nil
	for _, c := range chain {
		out.x5c = append(out.x5c, base64.StdEncoding.EncodeToString(c.Raw))
	}
	return &out, nil
}

// thumbprint is the RFC 7638 SHA-256 thumbprint: the required members in lexicographic order, no whitespace.
func thumbprint(pub *rsa.PublicKey) string {
	n, e := b64(pub.N.Bytes()), b64(big.NewInt(int64(pub.E)).Bytes())
	sum := sha256.Sum256([]byte(`{"e":"` + e + `","kty":"RSA","n":"` + n + `"}`))
	return b64(sum[:])
}

func (s *Signer) Sign(payload []byte) (string, error) {
	h, err := json.Marshal(header{Alg: Alg, Typ: "JWS", Kid: s.kid, Jku: s.jku, X5c: s.x5c})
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
	Cache  *KeyCache    // optional; nil fetches the JWKS on every Verify
	// Roots, when set, requires an x5c whose chain ends in one of them and whose key is the one at the jku.
	Roots *x509.CertPool
	Now   func() time.Time
}

// KeyCache keeps the keys found at a jku for a while, so each payment does not fetch the JWKS again. Only keys found are
// kept: an unknown kid, as after a rotation, fetches the JWKS again.
type KeyCache struct {
	ttl  time.Duration
	now  func() time.Time
	mu   sync.Mutex
	keys map[cacheKey]cached
}

type cacheKey struct{ jku, kid string }

type cached struct {
	pub     *rsa.PublicKey
	expires time.Time
}

func NewKeyCache(ttl time.Duration) *KeyCache {
	return &KeyCache{ttl: ttl, now: time.Now, keys: map[cacheKey]cached{}}
}

func (c *KeyCache) get(jku, kid string) *rsa.PublicKey {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := cacheKey{jku, kid}
	e, ok := c.keys[k]
	if !ok {
		return nil
	}
	if !c.now().Before(e.expires) {
		delete(c.keys, k)
		return nil
	}
	return e.pub
}

func (c *KeyCache) put(jku, kid string, pub *rsa.PublicKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for k, e := range c.keys {
		if !now.Before(e.expires) {
			delete(c.keys, k)
		}
	}
	c.keys[cacheKey{jku, kid}] = cached{pub: pub, expires: now.Add(c.ttl)}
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
	if h.Crit != nil {
		return nil, fmt.Errorf("%w: header has crit, and no critical extension is known", ErrInvalid)
	}
	jku, err := url.Parse(h.Jku)
	if err != nil || jku.Scheme != v.Scheme || !strings.EqualFold(jku.Host, host) {
		return nil, fmt.Errorf("%w: jku %q is not %s on %s", ErrInvalid, h.Jku, v.Scheme, host)
	}
	pub, err := v.key(ctx, h.Jku, h.Kid)
	if err != nil {
		return nil, err
	}
	// checked on every token, so a cached key does not outlive its certificate
	if v.Roots != nil {
		if err := v.checkChain(h.X5c, pub); err != nil {
			return nil, err
		}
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

func (v Verifier) checkChain(x5c []string, key *rsa.PublicKey) error {
	if len(x5c) == 0 {
		return fmt.Errorf("%w: header has no x5c", ErrInvalid)
	}
	var chain []*x509.Certificate
	for _, entry := range x5c {
		der, err := base64.StdEncoding.DecodeString(entry)
		if err != nil {
			return fmt.Errorf("%w: x5c encoding", ErrInvalid)
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return fmt.Errorf("%w: x5c certificate: %v", ErrInvalid, err)
		}
		chain = append(chain, cert)
	}
	leaf := chain[0]
	opts := x509.VerifyOptions{Roots: v.Roots, Intermediates: x509.NewCertPool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}
	if v.Now != nil {
		opts.CurrentTime = v.Now()
	}
	for _, c := range chain[1:] {
		opts.Intermediates.AddCert(c)
	}
	if _, err := leaf.Verify(opts); err != nil {
		return fmt.Errorf("%w: x5c chain: %v", ErrInvalid, err)
	}
	if leaf.IsCA || leaf.KeyUsage&x509.KeyUsageDigitalSignature == 0 || len(leaf.ExtKeyUsage) != 0 {
		return fmt.Errorf("%w: the x5c certificate is not one that signs messages", ErrInvalid)
	}
	if pub, ok := leaf.PublicKey.(*rsa.PublicKey); !ok || !pub.Equal(key) {
		return fmt.Errorf("%w: the key at the jku is not the certificate's", ErrInvalid)
	}
	return nil
}

func (v Verifier) key(ctx context.Context, jku, kid string) (*rsa.PublicKey, error) {
	if v.Cache != nil {
		if pub := v.Cache.get(jku, kid); pub != nil {
			return pub, nil
		}
	}
	pub, err := v.fetch(ctx, jku, kid)
	if err == nil && v.Cache != nil {
		v.Cache.put(jku, kid, pub)
	}
	return pub, err
}

func (v Verifier) fetch(ctx context.Context, jku, kid string) (*rsa.PublicKey, error) {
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
		if k.Kid != kid || k.Kty != "RSA" || (k.Use != "" && k.Use != "sig") || (k.Alg != "" && k.Alg != Alg) {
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
