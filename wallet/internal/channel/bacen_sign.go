package channel

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"math/big"
	"time"

	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/xmldsig"
)

// minRefresh is how soon the list may be read again because of an unknown signer.
const minRefresh = 5 * time.Second

// VerifyMessage checks that the SPI signed doc with a certificate of the Bacen's published list. A refused message is
// dropped, so an unknown signer is one only against a list just read; otherwise the answer is pix.ErrUnavailable and
// the message is delivered again.
func (b *Bacen) VerifyMessage(ctx context.Context, doc []byte) error {
	return b.verifyLayout(ctx, doc, xmldsig.SPI)
}

// VerifyDictMessage is VerifyMessage for an answer of the DICT.
func (b *Bacen) VerifyDictMessage(ctx context.Context, doc []byte) error {
	return b.verifyLayout(ctx, doc, xmldsig.DICT)
}

func (b *Bacen) verifyLayout(ctx context.Context, doc []byte, layout xmldsig.Layout) error {
	certs, fetched := b.signers()
	read := false
	var fetchErr error
	if len(certs) == 0 || b.now().Sub(fetched) >= b.every {
		fetchErr = b.Refresh(ctx)
		read = fetchErr == nil
		certs, fetched = b.signers()
	}
	if len(certs) == 0 {
		return fmt.Errorf("%w: no certificate of the Bacen to check against: %w", pix.ErrUnavailable, errors.Join(fetchErr, b.LastError()))
	}
	err := b.verify(doc, layout, certs)
	if !errors.Is(err, xmldsig.ErrSigner) || read {
		return err
	}
	if fetchErr == nil && b.now().Sub(fetched) >= min(minRefresh, b.every) {
		if fetchErr = b.Refresh(ctx); fetchErr == nil {
			certs, _ = b.signers()
			return b.verify(doc, layout, certs)
		}
	}
	return fmt.Errorf("%w: signer not in the list read before: %w", pix.ErrUnavailable, err)
}

func (b *Bacen) signers() ([]*x509.Certificate, time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.signing, b.fetched
}

func (b *Bacen) verify(doc []byte, layout xmldsig.Layout, certs []*x509.Certificate) error {
	_, err := xmldsig.Verify(doc, layout, func(issuer string, serial *big.Int) (*x509.Certificate, bool) {
		now := b.now()
		for _, c := range certs {
			if xmldsig.IssuerName(c) == issuer && c.SerialNumber.Cmp(serial) == 0 && !now.Before(c.NotBefore) && !now.After(c.NotAfter) {
				return c, true
			}
		}
		return nil, false
	})
	return err
}

func signsMessages(c *x509.Certificate) bool {
	return len(c.ExtKeyUsage) == 0 && c.KeyUsage&x509.KeyUsageDigitalSignature != 0 && c.KeyUsage&x509.KeyUsageKeyEncipherment == 0
}
