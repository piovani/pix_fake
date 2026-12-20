// Package identitytest builds, in memory and with the standard library only, a certificate chain shaped like the one the
// pki tool issues: a root, an intermediate, a server certificate and client certificates of every shape the identity
// package must accept or refuse. It is for tests.
package identitytest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const organization = "SIMULATED - NOT ICP-BRASIL"

var (
	keyOnce   sync.Once
	sharedKey *rsa.PrivateKey
)

// key is one RSA 2048 key shared by every certificate of every chain: generating one per certificate would make a test
// suite slow, and nothing here checks that a key is certified once (the pki tool does).
func key(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	keyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		sharedKey = k
	})
	return sharedKey
}

type authority struct {
	cert *x509.Certificate
	der  []byte
}

// Chain is a root and an intermediate, and the files of a server certificate.
type Chain struct {
	t           *testing.T
	caKey       *rsa.PrivateKey
	root, inter authority
	dir         string
}

var policy = mustOID("2.16.76.1.2.1.1")

func mustOID(s string) x509.OID {
	o, err := x509.ParseOID(s)
	if err != nil {
		panic(err)
	}
	return o
}

func serial(t *testing.T) *big.Int {
	t.Helper()
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func subject(cn string, ou ...string) pkix.Name {
	return pkix.Name{Country: []string{"BR"}, Organization: []string{organization}, OrganizationalUnit: ou, CommonName: cn}
}

// New makes a root and an intermediate that no other chain shares.
func New(t *testing.T) *Chain {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048) // its own key: two chains must not verify each other's certificates
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	rootT := &x509.Certificate{
		SerialNumber: serial(t), Subject: subject("Simulated Root CA"), NotBefore: now.Add(-48 * time.Hour), NotAfter: now.Add(48 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, MaxPathLen: 1, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootT, rootT, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	root, err := x509.ParseCertificate(rootDER)
	if err != nil {
		t.Fatal(err)
	}
	interT := &x509.Certificate{
		SerialNumber: serial(t), Subject: subject("AC Exemplo", "CSPB-0"), NotBefore: now.Add(-48 * time.Hour), NotAfter: now.Add(48 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, MaxPathLen: 0, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	interDER, err := x509.CreateCertificate(rand.Reader, interT, root, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	inter, err := x509.ParseCertificate(interDER)
	if err != nil {
		t.Fatal(err)
	}
	return &Chain{t: t, caKey: k, root: authority{root, rootDER}, inter: authority{inter, interDER}, dir: t.TempDir()}
}

func writePEM(t *testing.T, path, kind string, ders ...[]byte) string {
	t.Helper()
	var out []byte
	for _, d := range ders {
		out = append(out, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: d})...)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Roots writes the root certificate and returns the file.
func (c *Chain) Roots() string {
	return writePEM(c.t, filepath.Join(c.dir, "root.pem"), "CERTIFICATE", c.root.der)
}

// RootPool is the root as a pool, for a client that checks the server.
func (c *Chain) RootPool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(c.root.cert)
	return p
}

// ServerPair writes a server-authentication certificate (with the intermediate behind it) for wallet-h, localhost and
// 127.0.0.1, and its key, and returns the two files.
func (c *Chain) ServerPair() (certFile, keyFile string) {
	c.t.Helper()
	k := key(c.t)
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial(c.t), Subject: subject("wallet-h", "ISPB-00038166"), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: []string{"wallet-h", "localhost"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, Policies: []x509.OID{policy},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.inter.cert, &k.PublicKey, c.caKey)
	if err != nil {
		c.t.Fatal(err)
	}
	certFile = writePEM(c.t, filepath.Join(c.dir, "server.pem"), "CERTIFICATE", der, c.inter.der)
	keyFile = writePEM(c.t, filepath.Join(c.dir, "server.key"), "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(k))
	return certFile, keyFile
}

// Kind and Principal mirror the identity package's, which this one must not import (its tests import this).
type Principal struct{ Kind, ID string }

// URI is the SAN of a principal.
func (p Principal) URI() string { return "urn:pixfake:" + p.Kind + ":" + p.ID }

type shape struct {
	expired, production, participant, server bool
	uri                                      string
}

// Option bends a client certificate away from the valid shape.
type Option func(*shape)

// Expired makes a certificate whose validity ended yesterday.
func Expired() Option { return func(s *shape) { s.expired = true } }

// Production gives it the P environment letter, which a homologation wallet refuses.
func Production() Option { return func(s *shape) { s.production = true } }

// AsParticipant makes it a CERTPIC: the channel certificate of a participant, with no URI SAN and a SISBACEN code.
func AsParticipant() Option { return func(s *shape) { s.participant = true } }

// AsServer makes it a server-authentication certificate that still names the principal.
func AsServer() Option { return func(s *shape) { s.server = true } }

// WithURI replaces the URI SAN, to try a grammar the wallet does not know.
func WithURI(uri string) Option { return func(s *shape) { s.uri = uri } }

// Client issues a client certificate for p, with the intermediate behind it, ready for a tls.Config.
func (c *Chain) Client(p Principal, opts ...Option) tls.Certificate {
	c.t.Helper()
	k := key(c.t)
	var s shape
	for _, o := range opts {
		o(&s)
	}
	now := time.Now()
	nb, na := now.Add(-time.Hour), now.Add(24*time.Hour)
	if s.expired {
		nb, na = now.Add(-48*time.Hour), now.Add(-24*time.Hour)
	}
	env := "T"
	if s.production {
		env = "P"
	}
	ou := []string{"ISPB-99000001"}
	if s.participant {
		ou = append(ou, "SISBACEN-1234")
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial(c.t), Subject: subject(fmt.Sprintf("%s %s001", p.ID, env), ou...), NotBefore: nb, NotAfter: na,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, Policies: []x509.OID{policy},
	}
	if s.server {
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	}
	if !s.participant {
		uri := p.URI()
		if s.uri != "" {
			uri = s.uri
		}
		u, err := url.Parse(uri)
		if err != nil {
			c.t.Fatal(err)
		}
		tmpl.URIs = []*url.URL{u}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.inter.cert, &k.PublicKey, c.caKey)
	if err != nil {
		c.t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der, c.inter.der}, PrivateKey: k}
}
