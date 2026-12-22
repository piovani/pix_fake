package channel

import (
	"context"
	"encoding/pem"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/xmldsig"
)

func signedByBacen(t *testing.T) (doc, bacenPEM []byte) {
	t.Helper()
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "bc.pem"), filepath.Join(dir, "bc.key")
	cert := writeSigningPair(t, certFile, keyFile)
	sign, err := NewSigner(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if doc, err = sign([]byte(unsigned)); err != nil {
		t.Fatal(err)
	}
	return doc, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
}

func TestBacenVerifiesAMessageSignedByAPublishedCertificate(t *testing.T) {
	doc, published := signedByBacen(t)
	sta := newFakeSTA(t, published)
	b := NewBacen(sta.URL, nil, time.Hour, func() time.Time { return epoch.Add(time.Hour) })

	if err := b.VerifyMessage(context.Background(), doc); err != nil {
		t.Fatal(err)
	}
}

func TestBacenRefusesWhatItDidNotPublish(t *testing.T) {
	doc, _ := signedByBacen(t)
	_, other := signedByBacen(t)
	sta := newFakeSTA(t, other)
	b := NewBacen(sta.URL, nil, time.Hour, func() time.Time { return epoch.Add(time.Hour) })

	for name, message := range map[string][]byte{"another signer": doc, "no signature": []byte(unsigned)} {
		err := b.VerifyMessage(context.Background(), message)

		if err == nil || errors.Is(err, pix.ErrUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestBacenRefusesAnExpiredSigner(t *testing.T) {
	doc, published := signedByBacen(t)
	sta := newFakeSTA(t, published)
	b := NewBacen(sta.URL, nil, time.Hour, func() time.Time { return epoch.AddDate(2, 0, 0) })

	if err := b.VerifyMessage(context.Background(), doc); !errors.Is(err, xmldsig.ErrSigner) {
		t.Fatal(err)
	}
}

func TestBacenThatCannotBeReadIsUnavailableNotARefusal(t *testing.T) {
	doc, published := signedByBacen(t)
	sta := newFakeSTA(t, published)
	sta.status.Store(500)
	now := epoch.Add(time.Hour)
	b := NewBacen(sta.URL, nil, time.Hour, func() time.Time { return now })

	if err := b.VerifyMessage(context.Background(), doc); !errors.Is(err, pix.ErrUnavailable) {
		t.Fatal(err)
	}

	sta.status.Store(200)
	if err := b.VerifyMessage(context.Background(), doc); err != nil {
		t.Fatalf("after the STA came back: %v", err)
	}
}
