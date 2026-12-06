package jws

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type jwksTransport struct{ body []byte }

func (tr jwksTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(string(tr.body))),
	}, nil
}

func FuzzVerify(f *testing.F) {
	const host = "pix.example.test"
	signer, err := NewSigner("https://" + host + "/jwks")
	if err != nil {
		f.Fatal(err)
	}
	valid, err := signer.Sign([]byte(`{"txid":"ABC123"}`))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(valid)
	f.Add("")
	f.Add("a.b.c")
	f.Add("eyJhbGciOiJSUzI1NiJ9..")
	f.Add("e30.e30.e30")

	v := Verifier{Client: &http.Client{Transport: jwksTransport{signer.JWKS()}}, Scheme: "https"}
	f.Fuzz(func(t *testing.T, token string) {
		_, err := v.Verify(context.Background(), token, host)
		if err != nil && !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrUnavailable) {
			t.Fatalf("Verify(%q) returned an error outside the package's kinds: %v", token, err)
		}
	})
}
