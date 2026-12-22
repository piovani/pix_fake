package pki

import (
	"errors"
	"strings"
	"testing"

	"pixfake/mock/spi/internal/xmldsig"
)

const unsigned = `<?xml version="1.0" encoding="UTF-8"?><Envelope xmlns="https://www.bcb.gov.br/pi/pacs.008/1.14"><AppHdr><BizMsgIdr>M1</BizMsgIdr><Sgntr></Sgntr></AppHdr><Document><Amt>10.00</Amt></Document></Envelope>`

func signed(t *testing.T, i issued) []byte {
	t.Helper()
	out, err := xmldsig.Sign([]byte(unsigned), xmldsig.SPI, i.key, i.cert)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestVerifyMessageAcceptsAnActiveSigningCertificateOfTheSender(t *testing.T) {
	f := newFixture(t, "t")
	c := f.inter.signer(t, "99000001")
	f.sta.setActive(c)

	if err := f.guard.VerifyMessage("99000001", signed(t, c)); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyMessageRefuses(t *testing.T) {
	f := newFixture(t, "t")
	mine := f.inter.signer(t, "99000001")
	other := f.inter.signer(t, "99000002")
	channel := f.inter.client(t, "99000001", "T")
	inactive := f.inter.signer(t, "99000001")
	outsider := newRoot(t, "Other Root").signer(t, "99000001")
	f.sta.setActive(mine, other, channel, outsider)

	tampered := []byte(strings.Replace(string(signed(t, mine)), "10.00", "99.00", 1))
	for _, c := range []struct {
		name string
		doc  []byte
		want error
	}{
		{"no signature", []byte(unsigned), xmldsig.ErrNoSignature},
		{"content changed after signing", tampered, xmldsig.ErrDigest},
		{"signer is another participant", signed(t, other), xmldsig.ErrSigner},
		{"channel certificate", signed(t, channel), xmldsig.ErrSigner},
		{"certificate not active in the STA", signed(t, inactive), xmldsig.ErrSigner},
		{"certificate of another authority", signed(t, outsider), xmldsig.ErrSigner},
	} {
		if err := f.guard.VerifyMessage("99000001", c.doc); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}
