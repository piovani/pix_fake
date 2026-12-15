package testpki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"sync"
	"testing"
	"time"
)

var T0 = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

const Organization = "SIMULATED - NOT ICP-BRASIL"

type Kind int

const (
	Channel Kind = iota
	Signing
	QRCode
)

type Spec struct {
	Kind       Kind
	ISPB       string
	CN         string
	Host       string
	NotBefore  time.Time
	NotAfter   time.Time
	Key        any
	SignWith   *PKI
	Mutate     func(*x509.Certificate)
	OmitISPB   bool
	ExtraISPBs []string
}

type Issued struct {
	Cert *x509.Certificate
	PEM  []byte
	Key  *rsa.PrivateKey
}

type PKI struct {
	t        *testing.T
	Root     *x509.Certificate
	Inter    *x509.Certificate
	rootKey  *rsa.PrivateKey
	interKey *rsa.PrivateKey
	next     int
	serial   int64
}

var (
	keyMu sync.Mutex
	keys  = map[int]*rsa.PrivateKey{}
)

func cachedKey(t *testing.T, i int) *rsa.PrivateKey {
	t.Helper()
	keyMu.Lock()
	defer keyMu.Unlock()
	if k, ok := keys[i]; ok {
		return k
	}
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keys[i] = k
	return k
}

func New(t *testing.T) *PKI { return build(t, 0) }

func NewOther(t *testing.T) *PKI { return build(t, 1000) }

func build(t *testing.T, base int) *PKI {
	t.Helper()
	p := &PKI{t: t, next: base + 2, rootKey: cachedKey(t, base), interKey: cachedKey(t, base+1)}
	root := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{Country: []string{"BR"}, Organization: []string{Organization}, CommonName: "Simulated Root CA"},
		NotBefore: T0.AddDate(-5, 0, 0), NotAfter: T0.AddDate(20, 0, 0), IsCA: true, BasicConstraintsValid: true,
		MaxPathLen: 1, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	p.Root = p.sign(root, root, &p.rootKey.PublicKey, p.rootKey)
	inter := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{Country: []string{"BR"}, Organization: []string{Organization}, OrganizationalUnit: []string{"CSPB-0"}, CommonName: "AC Exemplo"},
		NotBefore: T0.AddDate(-5, 0, 0), NotAfter: T0.AddDate(10, 0, 0), IsCA: true, BasicConstraintsValid: true,
		MaxPathLen: 0, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	p.Inter = p.sign(inter, p.Root, &p.interKey.PublicKey, p.rootKey)
	p.serial = 100
	return p
}

func (p *PKI) sign(tmpl, parent *x509.Certificate, pub any, key *rsa.PrivateKey) *x509.Certificate {
	p.t.Helper()
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, key)
	if err != nil {
		p.t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		p.t.Fatal(err)
	}
	return c
}

func (p *PKI) CAs() []*x509.Certificate { return []*x509.Certificate{p.Root, p.Inter} }

func (p *PKI) NewKey() *rsa.PrivateKey {
	p.t.Helper()
	k := cachedKey(p.t, p.next)
	p.next++
	return k
}

func PEMOf(c *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
}

func (p *PKI) Issue(s Spec) Issued {
	p.t.Helper()
	var key *rsa.PrivateKey
	var pub any
	switch k := s.Key.(type) {
	case nil:
		key = p.NewKey()
		pub = &key.PublicKey
	case *rsa.PrivateKey:
		key, pub = k, &k.PublicKey
	case *rsa.PublicKey:
		pub = k
	case *ecdsa.PrivateKey:
		pub = &k.PublicKey
	}
	p.serial++
	ispb := s.ISPB
	if ispb == "" {
		ispb = "99000001"
	}
	nb, na := s.NotBefore, s.NotAfter
	if nb.IsZero() {
		nb = T0.Add(-time.Hour)
	}
	if na.IsZero() {
		na = T0.AddDate(1, 0, 0)
	}
	subject := pkix.Name{Country: []string{"BR"}, Organization: []string{Organization}}
	if !s.OmitISPB {
		subject.OrganizationalUnit = append(subject.OrganizationalUnit, "ISPB-"+ispb)
	}
	for _, extra := range s.ExtraISPBs {
		subject.OrganizationalUnit = append(subject.OrganizationalUnit, "ISPB-"+extra)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(p.serial), NotBefore: nb, NotAfter: na, BasicConstraintsValid: true}
	switch s.Kind {
	case Channel:
		subject.CommonName = orDefault(s.CN, "Banco Alfa T001")
		tmpl.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	case Signing:
		subject.CommonName = orDefault(s.CN, "Banco Alfa T001")
		tmpl.KeyUsage = x509.KeyUsageDigitalSignature
	case QRCode:
		host := orDefault(s.Host, "qr-h.example.com")
		subject.CommonName = orDefault(s.CN, host)
		tmpl.DNSNames = []string{host}
		tmpl.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	}
	tmpl.Subject = subject
	if s.Mutate != nil {
		s.Mutate(tmpl)
	}
	issuer := p
	if s.SignWith != nil {
		issuer = s.SignWith
	}
	cert := p.sign(tmpl, issuer.Inter, pub, issuer.interKey)
	return Issued{Cert: cert, PEM: PEMOf(cert), Key: key}
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

func (p *PKI) CRL(thisUpdate time.Time, revoked ...*x509.Certificate) []byte {
	p.t.Helper()
	var entries []x509.RevocationListEntry
	for _, c := range revoked {
		entries = append(entries, x509.RevocationListEntry{SerialNumber: c.SerialNumber, RevocationTime: thisUpdate})
	}
	der, err := x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
		Number: big.NewInt(1), ThisUpdate: thisUpdate, NextUpdate: thisUpdate.Add(time.Hour), RevokedCertificateEntries: entries,
	}, p.Inter, p.interKey)
	if err != nil {
		p.t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: der})
}

func WeakKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func ECKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func KeyPEM(k *rsa.PrivateKey) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
}
