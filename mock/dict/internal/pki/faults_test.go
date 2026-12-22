package pki

import (
	"crypto/x509"
	"errors"
	"math/big"
	"testing"

	"pixfake/mock/dict/internal/xmldsig"
)

func TestEachFaultIsCaughtByItsCheck(t *testing.T) {
	f := newFixture(t, "t")
	bacen := f.inter.signer(t, "00038166")
	doc := []byte(unsigned)
	if xmldsig.DICT.SPI {
		t.Fatal("the DICT layout is expected")
	}
	for fault, want := range map[string]error{
		FaultUnsigned: xmldsig.ErrNoSignature, FaultDigest: xmldsig.ErrDigest, FaultContent: xmldsig.ErrDigest,
		FaultSigner: xmldsig.ErrSigner, FaultExpired: xmldsig.ErrSigner,
	} {
		faults := &Faults{}
		if err := faults.Set(fault, 1); err != nil {
			t.Fatal(err)
		}
		verify := func() error {
			out, err := faults.Sign(doc, xmldsig.DICT, bacen.key, bacen.cert)
			if err != nil {
				t.Fatal(err)
			}
			_, err = xmldsig.Verify(out, xmldsig.DICT, func(issuer string, serial *big.Int) (*x509.Certificate, bool) {
				return bacen.cert, serial.Cmp(bacen.cert.SerialNumber) == 0 && issuer == xmldsig.IssuerName(bacen.cert)
			})
			return err
		}
		if err := verify(); !errors.Is(err, want) {
			t.Errorf("%s: got %v, want %v", fault, err, want)
		}
		if err := verify(); err != nil {
			t.Errorf("%s: the fault was for one signature only: %v", fault, err)
		}
	}
	if err := (&Faults{}).Set("other", 1); err == nil {
		t.Error("an unknown fault was accepted")
	}
}
