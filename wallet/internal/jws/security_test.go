package jws

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var forgedPayload = []byte(`{"txid":"forged","valor":{"original":"999.99"}}`)

func headerOf(s *site, alg string) string {
	return `{"alg":"` + alg + `","kid":"` + s.signer.kid + `","jku":"` + s.srv.URL + `/jwks"}`
}

func wantInvalid(t *testing.T, v Verifier, token, host string) {
	t.Helper()
	payload, err := v.Verify(context.Background(), token, host)
	if !errors.Is(err, ErrInvalid) || payload != nil {
		t.Fatalf("Verify = %q, %v; want nil and ErrInvalid", payload, err)
	}
}

func TestBDefense_JkuOnAnotherHostRefused(t *testing.T) {
	a, b := newSite(t), newSite(t)
	toB := signHeader(t, a, `{"alg":"RS256","kid":"`+a.signer.kid+`","jku":"`+b.srv.URL+`/jwks"}`, forgedPayload)
	toA := signHeader(t, b, `{"alg":"RS256","kid":"`+b.signer.kid+`","jku":"`+a.srv.URL+`/jwks"}`, forgedPayload)
	otherScheme := signHeader(t, a, `{"alg":"RS256","kid":"`+a.signer.kid+`","jku":"https://`+a.host+`/jwks"}`, forgedPayload)

	attackerOwnKey := signHeader(t, b, `{"alg":"RS256","kid":"`+b.signer.kid+`","jku":"`+b.srv.URL+`/jwks"}`, forgedPayload)

	wantInvalid(t, verifier, attackerOwnKey, a.host)
	wantInvalid(t, verifier, toB, a.host)
	wantInvalid(t, verifier, toA, a.host)
	wantInvalid(t, verifier, otherScheme, a.host)
}

func TestBDefense_AlgVariantsRefused(t *testing.T) {
	s := newSite(t)
	for _, alg := range []string{"none", "None", "NONE", "rs256", "RS384", "RS512", "PS256", "ES256", "HS256", ""} {
		t.Run("alg_"+alg, func(t *testing.T) {
			wantInvalid(t, verifier, signHeader(t, s, headerOf(s, alg), forgedPayload), s.host)
		})
	}
}

func TestBDefense_UnsignedTokenRefused(t *testing.T) {
	s := newSite(t)
	for _, alg := range []string{"none", "RS256"} {
		input := b64([]byte(headerOf(s, alg))) + "." + b64(forgedPayload)
		wantInvalid(t, verifier, input+".", s.host)
	}
}

func TestBDefense_HS256WithThePublicKeyAsSecretRefused(t *testing.T) {
	s := newSite(t)
	der, err := x509.MarshalPKIXPublicKey(&s.signer.key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string][]byte{
		"jwks":    s.jwks,
		"modulus": s.signer.key.PublicKey.N.Bytes(),
		"pem":     pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}),
	}
	for name, secret := range secrets {
		t.Run(name, func(t *testing.T) {
			input := b64([]byte(headerOf(s, "HS256"))) + "." + b64(forgedPayload)
			mac := hmac.New(sha256.New, secret)
			mac.Write([]byte(input))
			wantInvalid(t, verifier, input+"."+b64(mac.Sum(nil)), s.host)
		})
	}
}

func TestBDefense_TamperedPayloadRefused(t *testing.T) {
	s := newSite(t)
	token, err := s.signer.Sign([]byte(`{"txid":"real"}`))
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(token, ".")

	wantInvalid(t, verifier, parts[0]+"."+b64(forgedPayload)+"."+parts[2], s.host)
}

func TestBDefense_UnknownKidDoesNotLeaveTheHost(t *testing.T) {
	s := newSite(t)
	var hits atomic.Int32
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write(s.jwks)
	}))
	t.Cleanup(attacker.Close)

	unknownKidOnAttacker := signHeader(t, s, `{"alg":"RS256","kid":"unknown","jku":"`+attacker.URL+`/jwks"}`, forgedPayload)
	unknownKidOnOwnHost := signHeader(t, s, `{"alg":"RS256","kid":"unknown","jku":"`+s.srv.URL+`/jwks"}`, forgedPayload)

	wantInvalid(t, verifier, unknownKidOnAttacker, s.host)
	wantInvalid(t, verifier, unknownKidOnOwnHost, s.host)
	if got := hits.Load(); got != 0 {
		t.Fatalf("the attacker's server received %d requests; want 0", got)
	}
}

func TestBDefense_CacheIsKeyedByJkuAndKid(t *testing.T) {
	s := newSite(t)
	attacker, err := NewSigner(s.srv.URL + "/evil")
	if err != nil {
		t.Fatal(err)
	}
	attacker.kid = s.signer.kid
	paths := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/evil" {
			_, _ = w.Write(attacker.JWKS())
			return
		}
		_, _ = w.Write(s.jwks)
	}))
	t.Cleanup(paths.Close)
	host := strings.TrimPrefix(paths.URL, "http://")
	cached := Verifier{Scheme: "http", Cache: NewKeyCache(time.Minute)}
	forgedHeader := func(path string) string {
		return `{"alg":"RS256","kid":"` + s.signer.kid + `","jku":"` + paths.URL + path + `"}`
	}
	good := signHeader(t, s, forgedHeader("/jwks"), []byte(`{"txid":"real"}`))
	viaEvil := signHeader(t, &site{signer: attacker}, forgedHeader("/evil"), forgedPayload)
	viaJwks := signHeader(t, &site{signer: attacker}, forgedHeader("/jwks"), forgedPayload)

	if _, err := cached.Verify(context.Background(), viaEvil, host); err != nil {
		t.Fatalf("the token on the attacker's own path should verify, which puts the attacker's key in the cache: %v", err)
	}
	wantInvalid(t, cached, viaJwks, host)
	if _, err := cached.Verify(context.Background(), good, host); err != nil {
		t.Fatalf("the good token stopped verifying after the poisoning attempt: %v", err)
	}
}

func TestBDefense_MalformedTokensRefusedWithoutPanic(t *testing.T) {
	s := newSite(t)
	good, err := s.signer.Sign([]byte(`{"txid":"real"}`))
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(good, ".")
	hugeKid := signHeader(t, s, `{"alg":"RS256","kid":"`+strings.Repeat("A", 1<<20)+`","jku":"`+s.srv.URL+`/jwks"}`, forgedPayload)

	tests := map[string]string{
		"empty":             "",
		"spaces":            "   ",
		"two segments":      "a.b",
		"four segments":     good + ".extra",
		"three empty":       "..",
		"empty signature":   parts[0] + "." + parts[1] + ".",
		"empty header":      "." + parts[1] + "." + parts[2],
		"empty payload":     parts[0] + ".." + parts[2],
		"not base64":        "%%%.%%%.%%%",
		"huge header":       strings.Repeat("A", 1<<20) + "." + parts[1] + "." + parts[2],
		"huge kid":          hugeKid,
		"short signature":   parts[0] + "." + parts[1] + ".AAAA",
		"signature of zero": parts[0] + "." + parts[1] + "." + b64(make([]byte, 256)),
	}
	for name, token := range tests {
		t.Run(name, func(t *testing.T) { wantInvalid(t, verifier, token, s.host) })
	}
}

func TestBDefense_SignatureOfAnotherKeyRefused(t *testing.T) {
	s := newSite(t)
	attacker, err := NewSigner(s.srv.URL + "/jwks")
	if err != nil {
		t.Fatal(err)
	}
	attacker.kid = s.signer.kid
	forged, err := attacker.Sign(forgedPayload)
	if err != nil {
		t.Fatal(err)
	}

	wantInvalid(t, verifier, forged, s.host)
}
