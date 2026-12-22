package pki

import (
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"

	"pixfake/mock/dict/internal/xmldsig"
)

const participantPath = "/api/v1/download/pub/cert/participants/%s"

// VerifyMessage checks that doc is signed with an active CERTPIA of the participant that sent it.
func (g *Guard) VerifyMessage(ispb string, doc []byte) error {
	certs := g.certSnapshot(ispb)
	_, err := xmldsig.Verify(doc, xmldsig.DICT, func(issuer string, serial *big.Int) (*x509.Certificate, bool) {
		var found *x509.Certificate
		certs.contains(g.now(), g.cfg.Refresh, g.cfg.MinRefresh, func(list []*x509.Certificate) bool {
			for _, c := range list {
				if xmldsig.IssuerName(c) == issuer && c.SerialNumber.Cmp(serial) == 0 && g.signs(c, ispb) {
					found = c
					return true
				}
			}
			return false
		})
		return found, found != nil
	})
	return err
}

// SignResponse signs with the files read at each call, so a renewed pair takes effect without a restart.
func (g *Guard) SignResponse(doc []byte) ([]byte, error) {
	certFile, keyFile := g.cfg.SignCert, g.cfg.SignKey
	if g.cfg.Rotation.UseNext() {
		certFile, keyFile = g.cfg.NextSignCert, g.cfg.NextSignKey
	}
	key, cert, err := loadPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	return g.cfg.Faults.Sign(doc, xmldsig.DICT, key, cert)
}

func loadPair(certFile, keyFile string) (*rsa.PrivateKey, *x509.Certificate, error) {
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, nil, fmt.Errorf("pki: signing certificate: %w", err)
	}
	key, ok := pair.PrivateKey.(*rsa.PrivateKey)
	if !ok {
		return nil, nil, errors.New("pki: the signing key is not RSA")
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	return key, cert, err
}

func (g *Guard) signs(c *x509.Certificate, ispb string) bool {
	owner, err := ISPB(c)
	if err != nil || owner != ispb {
		return false
	}
	if c.KeyUsage&x509.KeyUsageDigitalSignature == 0 || c.KeyUsage&(x509.KeyUsageKeyEncipherment|x509.KeyUsageDataEncipherment) != 0 || len(c.ExtKeyUsage) != 0 {
		return false
	}
	_, err = c.Verify(x509.VerifyOptions{Roots: g.roots, Intermediates: g.inters, CurrentTime: g.now(),
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}})
	return err == nil
}

func (g *Guard) certSnapshot(ispb string) *snapshot[[]*x509.Certificate] {
	g.mu.Lock()
	defer g.mu.Unlock()
	s, ok := g.certs[ispb]
	if !ok {
		s = &snapshot[[]*x509.Certificate]{fetch: func() ([]*x509.Certificate, error) { return g.fetchCerts(ispb) }}
		g.certs[ispb] = s
	}
	return s
}

func (g *Guard) fetchCerts(ispb string) ([]*x509.Certificate, error) {
	raw, err := g.get(fmt.Sprintf(participantPath, ispb), false)
	if err != nil {
		return nil, err
	}
	var list []*x509.Certificate
	for block, rest := pem.Decode(raw); block != nil; block, rest = pem.Decode(rest) {
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		list = append(list, cert)
	}
	return list, nil
}
