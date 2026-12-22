package channel

import (
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"

	"pixfake/wallet/internal/xmldsig"
)

// NewSigner signs SPI or DICT messages, according to the layout, with the wallet's CERTPIA. The files are read at each signature, so a renewed pair
// takes effect without a restart.
func NewSigner(certFile, keyFile string, layout xmldsig.Layout) (func([]byte) ([]byte, error), error) {
	load := func() (*rsa.PrivateKey, *x509.Certificate, error) {
		pair, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, nil, fmt.Errorf("channel: signing certificate: %w", err)
		}
		key, ok := pair.PrivateKey.(*rsa.PrivateKey)
		if !ok {
			return nil, nil, errors.New("channel: the signing key is not RSA")
		}
		cert, err := x509.ParseCertificate(pair.Certificate[0])
		return key, cert, err
	}
	if _, _, err := load(); err != nil {
		return nil, err
	}
	return func(doc []byte) ([]byte, error) {
		key, cert, err := load()
		if err != nil {
			return nil, err
		}
		return xmldsig.Sign(doc, layout, key, cert)
	}, nil
}
