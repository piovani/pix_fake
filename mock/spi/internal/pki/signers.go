package pki

import (
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"path/filepath"

	"pixfake/mock/spi/internal/xmldsig"
)

// Signers signs for the simulated participants and the Bacen, with keys read from the pki tool's folder.
// names maps an ISPB to the name its certificate and key have there.
func Signers(dir string, names map[string]string, rotation *Rotation, faults *Faults, bacen string) func(ispb string, doc []byte) ([]byte, error) {
	return func(ispb string, doc []byte) ([]byte, error) {
		name, ok := names[ispb]
		if !ok {
			return nil, fmt.Errorf("pki: no signing certificate for %s", ispb)
		}
		if ispb == bacen && rotation.UseNext() {
			name += "-next"
		}
		pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "certs", name+".pem"), filepath.Join(dir, "keys", name+".key"))
		if err != nil {
			return nil, fmt.Errorf("pki: signing certificate of %s: %w", ispb, err)
		}
		key, ok := pair.PrivateKey.(*rsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("pki: the signing key of %s is not RSA", ispb)
		}
		cert, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return nil, err
		}
		if ispb == bacen {
			return faults.Sign(doc, xmldsig.SPI, key, cert)
		}
		return xmldsig.Sign(doc, xmldsig.SPI, key, cert)
	}
}

// Chains reads, for each ISPB of names, the key and the certificate chain "<name>-chain.pem" of the pki tool's folder.
func Chains(dir string, names map[string]string) func(ispb string) (*rsa.PrivateKey, [][]byte, error) {
	return func(ispb string) (*rsa.PrivateKey, [][]byte, error) {
		name, ok := names[ispb]
		if !ok {
			return nil, nil, fmt.Errorf("pki: no certificate for %s", ispb)
		}
		pair, err := tls.LoadX509KeyPair(filepath.Join(dir, name+"-chain.pem"), filepath.Join(dir, "keys", name+".key"))
		if err != nil {
			return nil, nil, err
		}
		key, ok := pair.PrivateKey.(*rsa.PrivateKey)
		if !ok {
			return nil, nil, fmt.Errorf("pki: the key of %s is not RSA", ispb)
		}
		return key, pair.Certificate, nil
	}
}
