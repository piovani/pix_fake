package identity

import (
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"time"
)

// ErrRefused is the one answer for every certificate the wallet does not accept, so a refusal tells nothing about why.
var ErrRefused = errors.New("identity: client certificate refused")

const organization = "SIMULATED - NOT ICP-BRASIL"

var (
	policyOID  = mustOID("2.16.76.1.2.1.1")
	envPattern = regexp.MustCompile(` ([PT])\d{3}$`)
)

func mustOID(s string) x509.OID {
	o, err := x509.ParseOID(s)
	if err != nil {
		panic(err)
	}
	return o
}

// Config is what a Verifier needs.
type Config struct {
	RootsFile string // the simulated root, the only trust anchor
	CertFile  string // the wallet's server certificate, with the intermediate behind it
	KeyFile   string
	Env       string           // "t" or "p": the environment letter a client certificate must carry
	Now       func() time.Time // time.Now when nil
}

// Verifier judges client certificates and serves the wallet's own certificate.
type Verifier struct {
	roots  *x509.CertPool
	server tls.Certificate
	env    string
	now    func() time.Time
}

// NewVerifier loads the files of cfg.
func NewVerifier(cfg Config) (*Verifier, error) {
	env := strings.ToUpper(cfg.Env)
	if env != "P" && env != "T" {
		return nil, fmt.Errorf("identity: environment %q is p or t", cfg.Env)
	}
	raw, err := os.ReadFile(cfg.RootsFile)
	if err != nil {
		return nil, fmt.Errorf("identity: roots: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		return nil, fmt.Errorf("identity: %s holds no certificate", cfg.RootsFile)
	}
	server, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("identity: server certificate: %w", err)
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Verifier{roots: roots, server: server, env: env, now: now}, nil
}

// TLSConfig serves the wallet's certificate and requires a client certificate that Principal accepts.
func (v *Verifier) TLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{v.server},
		CipherSuites: []uint16{
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
		},
		ClientAuth: tls.RequireAnyClientCert,
		VerifyConnection: func(cs tls.ConnectionState) error {
			_, err := v.Principal(cs)
			return err
		},
	}
}

// Principal is who the client certificate of cs names, or ErrRefused. The reason is logged, never returned.
func (v *Verifier) Principal(cs tls.ConnectionState) (Principal, error) {
	p, err := v.check(cs)
	if err != nil {
		slog.Debug("client certificate refused", "reason", err)
		return Principal{}, ErrRefused
	}
	return p, nil
}

func (v *Verifier) check(cs tls.ConnectionState) (Principal, error) {
	if len(cs.PeerCertificates) == 0 {
		return Principal{}, errors.New("no client certificate")
	}
	leaf := cs.PeerCertificates[0]
	inters := x509.NewCertPool()
	for _, c := range cs.PeerCertificates[1:] {
		inters.AddCert(c)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: v.roots, Intermediates: inters, CurrentTime: v.now(),
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return Principal{}, fmt.Errorf("chain: %w", err)
	}
	if err := v.shape(leaf); err != nil {
		return Principal{}, err
	}
	return ParsePrincipal(leaf.URIs[0])
}

// shape is the CERTCLI profile of docs/security/pki-profile.md.
func (v *Verifier) shape(c *x509.Certificate) error {
	switch {
	case c.IsCA || c.KeyUsage&(x509.KeyUsageDataEncipherment|x509.KeyUsageCertSign|x509.KeyUsageCRLSign) != 0:
		return errors.New("key usage allows more than a client")
	case c.KeyUsage&x509.KeyUsageDigitalSignature == 0 || c.KeyUsage&x509.KeyUsageKeyEncipherment == 0:
		return errors.New("key usage is not digital signature and key encipherment")
	case len(c.ExtKeyUsage) != 1 || c.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth:
		return errors.New("extended key usage is not client authentication alone")
	case len(c.Subject.Organization) != 1 || c.Subject.Organization[0] != organization:
		return errors.New("organisation")
	case !hasPolicy(c):
		return errors.New("policy")
	case len(c.URIs) != 1:
		return errors.New("a client certificate names exactly one URI")
	}
	for _, ou := range c.Subject.OrganizationalUnit {
		if strings.HasPrefix(ou, "SISBACEN-") {
			return errors.New("a participant certificate is not a client certificate")
		}
	}
	if k, ok := c.PublicKey.(*rsa.PublicKey); !ok || k.N.BitLen() != 2048 || k.E != 65537 {
		return errors.New("key is not RSA 2048 with exponent 65537")
	}
	if m := envPattern.FindStringSubmatch(c.Subject.CommonName); m == nil || m[1] != v.env {
		return errors.New("environment")
	}
	return nil
}

func hasPolicy(c *x509.Certificate) bool {
	for _, p := range c.Policies {
		if p.Equal(policyOID) {
			return true
		}
	}
	return false
}
