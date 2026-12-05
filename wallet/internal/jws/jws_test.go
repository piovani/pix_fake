package jws

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
	otherKey, _ := other.signer.Sign([]byte(`{}`))
	foreignHeader := strings.Split(otherKey, ".")[0] + "." + parts[1] + "." + parts[2]
	head := func(h string) string {
		return base64.RawURLEncoding.EncodeToString([]byte(h)) + "." + parts[1] + "." + parts[2]
	}

	tests := map[string]struct {
		token, host string
		verifier    Verifier
	}{
		"two parts":            {parts[0] + "." + parts[1], s.host, verifier},
		"header not JSON":      {head("nope"), s.host, verifier},
		"another alg":          {head(`{"alg":"HS256","kid":"k","jku":"` + s.srv.URL + `/jwks"}`), s.host, verifier},
		"no kid":               {head(`{"alg":"RS256","jku":"` + s.srv.URL + `/jwks"}`), s.host, verifier},
		"jku on another host":  {foreignHeader, s.host, verifier},
		"jku not https":        {token, s.host, Verifier{Scheme: "https"}},
		"payload changed":      {forged, s.host, verifier},
		"kid not in the JWKS":  {head(`{"alg":"RS256","kid":"nope","jku":"` + s.srv.URL + `/jwks"}`), s.host, verifier},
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
