package channel

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"path/filepath"
	"strings"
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
	sign, err := NewSigner(certFile, keyFile, xmldsig.SPI)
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
	for name, message := range map[string][]byte{"another signer": doc, "no signature": []byte(unsigned)} {
		// each on a list not read yet, so the order of the cases does not matter
		b := NewBacen(sta.URL, nil, time.Hour, func() time.Time { return epoch.Add(time.Hour) })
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

// A message is refused, and so lost, only against a list just read; anything less certain is delivered again.
func TestBacenDoesNotRefuseAgainstAListThatMayBeOld(t *testing.T) {
	doc, published := signedByBacen(t)
	_, old := signedByBacen(t)

	t.Run("nothing published yet", func(t *testing.T) {
		sta := newFakeSTA(t, nil)
		sta.status.Store(404)
		b := NewBacen(sta.URL, nil, time.Hour, func() time.Time { return epoch.Add(time.Hour) })

		if err := b.VerifyMessage(context.Background(), doc); !errors.Is(err, pix.ErrUnavailable) {
			t.Fatal(err)
		}
	})

	t.Run("a new certificate inside the refresh interval", func(t *testing.T) {
		sta := newFakeSTA(t, old)
		now := epoch.Add(time.Hour)
		b := NewBacen(sta.URL, nil, time.Hour, func() time.Time { return now })
		if err := b.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		sta.body.Store(published)
		sta.etag.Store(`"v2"`)

		if err := b.VerifyMessage(context.Background(), doc); !errors.Is(err, pix.ErrUnavailable) {
			t.Fatalf("just read: %v", err)
		}
		now = now.Add(minRefresh)
		if err := b.VerifyMessage(context.Background(), doc); err != nil {
			t.Fatalf("after the floor: %v", err)
		}
	})

	t.Run("the refresh fails and the signer is not in the old list", func(t *testing.T) {
		sta := newFakeSTA(t, old)
		now := epoch.Add(time.Hour)
		b := NewBacen(sta.URL, nil, time.Hour, func() time.Time { return now })
		if err := b.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		sta.status.Store(500)
		now = now.Add(2 * time.Hour)

		if err := b.VerifyMessage(context.Background(), doc); !errors.Is(err, pix.ErrUnavailable) {
			t.Fatal(err)
		}
	})
}

func TestBacenRefusesChangedContentAndAChannelCertificate(t *testing.T) {
	doc, published := signedByBacen(t)
	sta := newFakeSTA(t, published)
	b := NewBacen(sta.URL, nil, time.Hour, func() time.Time { return epoch.Add(time.Hour) })
	changed := []byte(strings.Replace(string(doc), "<A>1</A>", "<A>9</A>", 1))

	if err := b.VerifyMessage(context.Background(), changed); !errors.Is(err, xmldsig.ErrDigest) {
		t.Fatalf("changed content: %v", err)
	}

	w := newWorld(t)
	_, channelCert := w.ca.leaf(t, leafOptions{host: "dict"})
	if signsMessages(channelCert) {
		t.Fatal("a channel certificate is taken as a signer")
	}
}

func TestVerifyDictMessage(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "bc.pem"), filepath.Join(dir, "bc.key")
	cert := writeSigningPair(t, certFile, keyFile)
	sign, err := NewSigner(certFile, keyFile, xmldsig.DICT)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sign([]byte("<GetEntryResponse><Key>a</Key></GetEntryResponse>"))
	if err != nil {
		t.Fatal(err)
	}
	b := NewBacen("http://unused", nil, time.Hour, nil)
	b.signing, b.fetched = []*x509.Certificate{cert}, time.Now()

	if err := b.VerifyDictMessage(context.Background(), doc); err != nil {
		t.Fatal(err)
	}
	forged := bytes.Replace(doc, []byte("<Key>a</Key>"), []byte("<Key>b</Key>"), 1)
	if err := b.VerifyDictMessage(context.Background(), forged); !errors.Is(err, xmldsig.ErrDigest) {
		t.Fatalf("forged answer: %v", err)
	}
}

// During a rotation the Bacen signs some messages with the new certificate: a participant that has not read the new
// list refuses them, and one that has accepts both.
func TestVerifyDuringARotationOfTheBacenCertificate(t *testing.T) {
	sign := func(name string) ([]byte, *x509.Certificate) {
		dir := t.TempDir()
		certFile, keyFile := filepath.Join(dir, name+".pem"), filepath.Join(dir, name+".key")
		cert := writeSigningPair(t, certFile, keyFile)
		signer, err := NewSigner(certFile, keyFile, xmldsig.DICT)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := signer([]byte("<GetEntryResponse><Key>a</Key></GetEntryResponse>"))
		if err != nil {
			t.Fatal(err)
		}
		return doc, cert
	}
	oldDoc, oldCert := sign("old")
	newDoc, newCert := sign("new")

	b := NewBacen("http://127.0.0.1:1", nil, time.Hour, nil)
	b.signing, b.fetched = []*x509.Certificate{oldCert}, time.Now()
	if err := b.VerifyDictMessage(context.Background(), newDoc); err == nil {
		t.Fatal("the new certificate was accepted without being in the list")
	}
	b.signing, b.fetched = []*x509.Certificate{oldCert, newCert}, time.Now()
	for name, doc := range map[string][]byte{"old": oldDoc, "new": newDoc} {
		if err := b.VerifyDictMessage(context.Background(), doc); err != nil {
			t.Errorf("%s certificate: %v", name, err)
		}
	}
}
