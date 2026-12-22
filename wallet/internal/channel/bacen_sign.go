package channel

import (
	"context"
	"crypto/x509"
	"fmt"
	"math/big"

	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/xmldsig"
)

// VerifyMessage checks that the SPI signed doc with a certificate of the Bacen's published list, read again when it
// is older than the refresh interval. A list that cannot be read is pix.ErrUnavailable, not a refusal.
func (b *Bacen) VerifyMessage(ctx context.Context, doc []byte) error {
	b.mu.Lock()
	// an empty list is never cached: the certificate may not have been published yet
	stale := len(b.signing) == 0 || b.now().Sub(b.fetched) >= b.every
	b.mu.Unlock()
	var fetchErr error
	if stale {
		fetchErr = b.Refresh(ctx)
	}
	b.mu.Lock()
	certs := b.signing
	b.mu.Unlock()
	if len(certs) == 0 && fetchErr != nil {
		return fmt.Errorf("%w: the Bacen's certificates: %w", pix.ErrUnavailable, fetchErr)
	}
	_, err := xmldsig.Verify(doc, xmldsig.SPI, func(issuer string, serial *big.Int) (*x509.Certificate, bool) {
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
