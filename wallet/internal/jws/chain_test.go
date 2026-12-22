package jws

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func issue(t *testing.T, cn string, ca bool, parent *x509.Certificate, parentKey *rsa.PrivateKey) (*x509.Certificate, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	if ca {
		tmpl.IsCA, tmpl.BasicConstraintsValid, tmpl.KeyUsage = true, true, x509.KeyUsageCertSign
	}
	if parent == nil {
		parent, parentKey = tmpl, key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}

func TestVerifyRequiresTheChainOfTheKey(t *testing.T) {
	root, rootKey := issue(t, "root", true, nil, nil)
	leaf, key := issue(t, "signer", false, root, rootKey)
	other, otherKey := issue(t, "other root", true, nil, nil)
	foreign, foreignKey := issue(t, "foreign", false, other, otherKey)
	pool := x509.NewCertPool()
	pool.AddCert(root)

	var served *Signer
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(served.JWKS()) }))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	signer := func(k *rsa.PrivateKey, chain ...*x509.Certificate) *Signer {
		s := newSigner(k, srv.URL+"/jwks")
		if len(chain) > 0 {
			var err error
			if s, err = s.WithChain(chain); err != nil {
				t.Fatal(err)
			}
		}
		return s
	}
	cache := NewKeyCache(time.Hour)
	now := time.Now()
	verify := func(s, jwks *Signer) error {
		served = jwks
		token, err := s.Sign([]byte("{}"))
		if err != nil {
			t.Fatal(err)
		}
		v := Verifier{Scheme: "http", Roots: pool, Cache: cache, Now: func() time.Time { return now }}
		_, err = v.Verify(context.Background(), token, host)
		return err
	}

	good := signer(key, leaf, root)
	if err := verify(good, good); err != nil {
		t.Fatal(err)
	}
	cache = NewKeyCache(time.Hour)
	for name, s := range map[string]*Signer{"no x5c": signer(key), "another root": signer(foreignKey, foreign, other)} {
		if err := verify(s, s); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	cache = NewKeyCache(time.Hour)
	// a token signed by a key at the jku that is not the one of the certificate shown
	mixed := signer(key, leaf, root)
	mixed.key, mixed.kid = foreignKey, thumbprint(&foreignKey.PublicKey)
	if err := verify(mixed, signer(foreignKey)); !errors.Is(err, ErrInvalid) {
		t.Errorf("key of another certificate: %v", err)
	}
	if err := verify(good, good); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Hour)
	if err := verify(good, good); !errors.Is(err, ErrInvalid) {
		t.Errorf("expired certificate with the key cached: %v", err)
	}
}
