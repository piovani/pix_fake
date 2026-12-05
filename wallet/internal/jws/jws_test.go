package jws

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type site struct {
	srv    *httptest.Server
	host   string
	signer *Signer
	jwks   []byte
	status int
}

func newSite(t *testing.T) *site {
	t.Helper()
	s := &site{status: http.StatusOK}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(s.status)
		_, _ = w.Write(s.jwks)
	}))
	t.Cleanup(s.srv.Close)
	s.host = strings.TrimPrefix(s.srv.URL, "http://")
	var err error
	if s.signer, err = NewSigner(s.srv.URL + "/jwks"); err != nil {
		t.Fatal(err)
	}
	s.jwks = s.signer.JWKS()
	return s
}

var verifier = Verifier{Scheme: "http"}

func TestSignAndVerify(t *testing.T) {
	s := newSite(t)
	token, err := s.signer.Sign([]byte(`{"txid":"abc"}`))
	if err != nil {
		t.Fatal(err)
	}
	payload, err := verifier.Verify(context.Background(), token+"\n", s.host)
	if err != nil || string(payload) != `{"txid":"abc"}` {
		t.Fatalf("Verify = %s, %v", payload, err)
	}
}

func TestVerifyRefuses(t *testing.T) {
	s := newSite(t)
	other := newSite(t)
	ctx := context.Background()
	token, _ := s.signer.Sign([]byte(`{"txid":"abc"}`))
	parts := strings.Split(token, ".")
	forged := parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"txid":"xyz"}`)) + "." + parts[2]
	foreignHeader := signHeader(t, s, `{"alg":"RS256","kid":"`+s.signer.kid+`","jku":"`+other.srv.URL+`/jwks"}`, []byte(`{"txid":"abc"}`))
	head := func(h string) string {
		return base64.RawURLEncoding.EncodeToString([]byte(h)) + "." + parts[1] + "." + parts[2]
	}

	tests := map[string]struct {
		token, host string
		verifier    Verifier
	}{
		"two parts":            {parts[0] + "." + parts[1], s.host, verifier},
		"header not JSON":      {head("nope"), s.host, verifier},
		"another alg":          {signHeader(t, s, `{"alg":"HS256","kid":"`+s.signer.kid+`","jku":"`+s.srv.URL+`/jwks"}`, []byte(`{"txid":"abc"}`)), s.host, verifier},
		"no kid":               {signHeader(t, s, `{"alg":"RS256","jku":"`+s.srv.URL+`/jwks"}`, []byte(`{"txid":"abc"}`)), s.host, verifier},
		"jku on another host":  {foreignHeader, s.host, verifier},
		"jku not https":        {token, s.host, Verifier{Scheme: "https"}},
		"payload changed":      {forged, s.host, verifier},
		"kid not in the JWKS":  {signHeader(t, s, `{"alg":"RS256","kid":"nope","jku":"`+s.srv.URL+`/jwks"}`, []byte(`{"txid":"abc"}`)), s.host, verifier},
		"signature not base64": {parts[0] + "." + parts[1] + ".%%%", s.host, verifier},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := tt.verifier.Verify(ctx, tt.token, tt.host); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v; want ErrInvalid", err)
			}
		})
	}

	s.jwks = []byte("not json")
	if _, err := verifier.Verify(ctx, token, s.host); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad JWKS: %v", err)
	}
	s.jwks = []byte(`{"keys":[{"kty":"RSA","kid":"` + s.signer.kid + `","n":"%%","e":"AQAB"}]}`)
	if _, err := verifier.Verify(ctx, token, s.host); !errors.Is(err, ErrInvalid) {
		t.Fatalf("malformed key: %v", err)
	}
	s.status = http.StatusServiceUnavailable
	if _, err := verifier.Verify(ctx, token, s.host); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("JWKS down: %v", err)
	}
	s.srv.Close()
	if _, err := verifier.Verify(ctx, token, s.host); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("site gone: %v", err)
	}
}

// signHeader signs a raw header, so tests can put members the Signer never writes in it.
func signHeader(t *testing.T, s *site, header string, payload []byte) string {
	t.Helper()
	input := b64([]byte(header)) + "." + b64(payload)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(nil, s.signer.key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + b64(sig)
}

func TestVerifyRefusesCrit(t *testing.T) {
	s := newSite(t)
	payload := []byte(`{"txid":"abc"}`)
	header := `{"alg":"RS256","kid":"` + s.signer.kid + `","jku":"` + s.srv.URL + `/jwks"`

	plain := signHeader(t, s, header+`}`, payload)
	if _, err := verifier.Verify(context.Background(), plain, s.host); err != nil {
		t.Fatalf("same header without crit: %v", err)
	}
	for _, crit := range []string{`["exp"]`, `[]`, `null`} {
		token := signHeader(t, s, header+`,"crit":`+crit+`}`, payload)
		if _, err := verifier.Verify(context.Background(), token, s.host); !errors.Is(err, ErrInvalid) {
			t.Fatalf("crit %s: err = %v; want ErrInvalid", crit, err)
		}
	}
}

func TestVerifyIgnoresJWKForOtherUse(t *testing.T) {
	s := newSite(t)
	token, _ := s.signer.Sign([]byte(`{"txid":"abc"}`))
	pub := s.signer.key.PublicKey
	jwksWith := func(use, alg string) []byte {
		b, _ := json.Marshal(map[string][]jwk{"keys": {{
			Kty: "RSA", Use: use, Alg: alg, Kid: s.signer.kid, N: b64(pub.N.Bytes()), E: b64(big.NewInt(int64(pub.E)).Bytes()),
		}}})
		return b
	}
	for _, tt := range []struct {
		name, use, alg string
		ok             bool
	}{
		{"sig and RS256", "sig", "RS256", true},
		{"no use or alg", "", "", true},
		{"use enc", "enc", "", false},
		{"alg RS384", "", "RS384", false},
		{"alg RSA-OAEP", "sig", "RSA-OAEP", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s.jwks = jwksWith(tt.use, tt.alg)
			_, err := verifier.Verify(context.Background(), token, s.host)
			if tt.ok && err != nil {
				t.Fatalf("err = %v; want the key used", err)
			}
			if !tt.ok && !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v; want ErrInvalid, the key is not for signatures", err)
			}
		})
	}
}

func TestVerifierWithoutClientDoesNotFollowRedirects(t *testing.T) {
	s := newSite(t)
	keys := newSite(t)
	keys.signer = s.signer
	keys.jwks = s.signer.JWKS()
	s.srv.Config.Handler = http.RedirectHandler(keys.srv.URL+"/jwks", http.StatusFound)
	token, _ := s.signer.Sign([]byte(`{"txid":"abc"}`))
	if _, err := (Verifier{Scheme: "http"}).Verify(context.Background(), token, s.host); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v; want ErrUnavailable", err)
	}
}

func TestNewSignerFromPEM(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, _ := x509.MarshalPKCS8PrivateKey(key)
	pkcs1PEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	pkcs8PEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})

	a, err := NewSignerFromPEM(pkcs1PEM, "http://x/jwks")
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewSignerFromPEM(pkcs1PEM, "http://x/jwks")
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewSignerFromPEM(pkcs8PEM, "http://x/jwks")
	if err != nil {
		t.Fatal(err)
	}
	if a.kid != b.kid || a.kid != c.kid || a.kid != thumbprint(&key.PublicKey) {
		t.Fatalf("kids differ: %s %s %s", a.kid, b.kid, c.kid)
	}
	other, _ := NewSigner("http://x/jwks")
	if other.kid == a.kid {
		t.Fatal("another key has the same kid")
	}
}

func TestThumbprintRFC7638Example(t *testing.T) {
	// RFC 7638 §3.1.
	n, _ := base64.RawURLEncoding.DecodeString("0vx7agoebGcQSuuPiLJXZptN9nndrQmbXEps2aiAFbWhM78LhWx4cbbfAAtVT86zwu1RK7aPFFxuhDR1L6tSoc_BJECPebWKRXjBZCiFV4n3oknjhMstn64tZ_2W-5JsGY4Hc5n9yBXArwl93lqt7_RN5w6Cf0h4QyQ5v-65YGjQR0_FDW2QvzqY368QQMicAtaSqzs8KJZgnYb9c7d0zgdAZHzu6qMQvRL5hajrn1n91CbOpbISD08qNLyrdkt-bFTWhAI4vMQFh6WeZu0fM4lFd2NcRwr3XPksINHaQ-G_xBniIqbw0Ls1jF44-csFCur-kEgU8awapJzKnqDKgw")
	pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: 65537}
	if got := thumbprint(pub); got != "NzbLsXh8uDCcd-6MNwXF4W_7noWXFZAfHkxZsRGC9Xs" {
		t.Fatalf("thumbprint = %s", got)
	}
}

func TestNewSignerFromPEMRefuses(t *testing.T) {
	small, _ := rsa.GenerateKey(rand.Reader, 1024)
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ecDER, _ := x509.MarshalPKCS8PrivateKey(ec)
	tests := map[string][]byte{
		"not PEM":          []byte("nope"),
		"public key block": pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte{1}}),
		"bad PKCS#1":       pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte{1}}),
		"bad PKCS#8":       pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte{1}}),
		"EC key":           pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecDER}),
		"1024 bits":        pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(small)}),
	}
	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := NewSignerFromPEM(data, "http://x/jwks"); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

func TestVerifierCache(t *testing.T) {
	s := newSite(t)
	var fetches atomic.Int32
	s.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		_, _ = w.Write(s.jwks)
	})
	cache := NewKeyCache(time.Minute)
	now := time.Now()
	cache.now = func() time.Time { return now }
	v := Verifier{Scheme: "http", Cache: cache}
	ctx := context.Background()
	token, _ := s.signer.Sign([]byte(`{"txid":"abc"}`))

	verify := func(token string, wantFetches int32) {
		t.Helper()
		if _, err := v.Verify(ctx, token, s.host); err != nil {
			t.Fatal(err)
		}
		if got := fetches.Load(); got != wantFetches {
			t.Fatalf("fetches = %d; want %d", got, wantFetches)
		}
	}
	verify(token, 1)
	verify(token, 1)

	// A rotated key has a kid the cache does not know: the JWKS is read again.
	rotated, _ := NewSigner(s.srv.URL + "/jwks")
	s.jwks = rotated.JWKS()
	newToken, _ := rotated.Sign([]byte(`{"txid":"abc"}`))
	verify(newToken, 2)
	verify(token, 2) // the old key is still cached

	now = now.Add(time.Minute)
	if _, err := v.Verify(ctx, token, s.host); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expired entry: err = %v; want ErrInvalid", err)
	}
	if fetches.Load() != 3 {
		t.Fatalf("fetches = %d; want 3", fetches.Load())
	}

	// A failed fetch is not cached.
	s.jwks = []byte("not json")
	if _, err := v.Verify(ctx, token, s.host); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	s.jwks = s.signer.JWKS()
	verify(token, 5)
}
