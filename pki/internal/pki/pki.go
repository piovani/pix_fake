package pki

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type Purpose string

const (
	PIC       Purpose = "pic"
	PIA       Purpose = "pia"
	QRC       Purpose = "qrc"
	JWS       Purpose = "jws"
	BCChannel Purpose = "bc-channel"
	BCSign    Purpose = "bc-sign"
	// CLI is the client certificate of a customer or an operator of the wallet (ours, not an SPB type): its URI SAN names
	// the principal.
	CLI Purpose = "cli"
)

var Purposes = []Purpose{PIC, PIA, QRC, JWS, BCChannel, BCSign, CLI}

var FileCodes = map[Purpose]string{PIC: "CPIC", PIA: "CPIA", QRC: "CQRC"}

type Env string

const (
	Production   Env = "p"
	Homologation Env = "t"
)

const (
	Organization = "SIMULATED - NOT ICP-BRASIL"
	BacenISPB    = "00038166"
	KeyBits      = 2048
)

var policyOID = mustOID("2.16.76.1.2.1.1")

var (
	ErrInvalid      = errors.New("pki: invalid")
	ErrKeyReused    = errors.New("pki: public key already certified")
	ErrCSRReused    = errors.New("pki: request already used")
	ErrBadKey       = errors.New("pki: key is not RSA 2048 with exponent 65537")
	ErrExpired      = errors.New("pki: certificate expired")
	ErrNotYetValid  = errors.New("pki: certificate not yet valid")
	ErrWrongPurpose = errors.New("pki: certificate is not for this purpose")
	ErrWrongChain   = errors.New("pki: certificate does not chain to the simulated root")
	ErrWrongEnv     = errors.New("pki: certificate is for the other environment")
)

func mustOID(s string) x509.OID {
	oid, err := x509.ParseOID(s)
	if err != nil {
		panic(err)
	}
	return oid
}

type Authority struct {
	Cert *x509.Certificate
	Key  *rsa.PrivateKey
}

type Options struct {
	Purpose   Purpose
	ISPB      string
	Sisbacen  string
	Env       Env
	Name      string
	Control   int
	Host      string
	Principal string // CLI only: urn:pixfake:customer:<uuid> or urn:pixfake:operator:<name>
	NotBefore time.Time
	NotAfter  time.Time
}

type Registry struct {
	Keys    map[string]string `json:"keys"`
	CSRs    map[string]string `json:"csrs"`
	Issued  []Record          `json:"issued"`
	Revoked []string          `json:"revoked"`

	CRLNumber int64 `json:"crl_number"`
}

type Record struct {
	Serial    string    `json:"serial"`
	Purpose   Purpose   `json:"purpose"`
	Subject   string    `json:"subject"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
}

func NewRegistry() *Registry {
	return &Registry{Keys: map[string]string{}, CSRs: map[string]string{}}
}

func NewKey() (*rsa.PrivateKey, error) {
	return rsa.GenerateKey(rand.Reader, KeyBits)
}

func serial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
}

func NewRoot(now time.Time) (*Authority, error) {
	key, err := NewKey()
	if err != nil {
		return nil, err
	}
	n, err := serial()
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          n,
		Subject:               pkix.Name{Country: []string{"BR"}, Organization: []string{Organization}, CommonName: "Simulated Root CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(20, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            1,
		SignatureAlgorithm:    x509.SHA256WithRSA,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	return &Authority{Cert: cert, Key: key}, err
}

func NewIntermediate(root *Authority, now time.Time) (*Authority, error) {
	key, err := NewKey()
	if err != nil {
		return nil, err
	}
	n, err := serial()
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: n,
		Subject: pkix.Name{Country: []string{"BR"}, Organization: []string{Organization},
			OrganizationalUnit: []string{"CSPB-0"}, CommonName: "AC Exemplo"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		SignatureAlgorithm:    x509.SHA256WithRSA,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, root.Cert, &key.PublicKey, root.Key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	return &Authority{Cert: cert, Key: key}, err
}

func NewCSR(key *rsa.PrivateKey, commonName string) ([]byte, error) {
	return x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: commonName}, SignatureAlgorithm: x509.SHA256WithRSA,
	}, key)
}

func checkKey(pub crypto.PublicKey) error {
	k, ok := pub.(*rsa.PublicKey)
	if !ok || k.N.BitLen() != KeyBits || k.E != 65537 {
		return ErrBadKey
	}
	return nil
}

func fingerprint(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

var (
	ispbPattern = regexp.MustCompile(`^\d{8}$`)
	codePattern = regexp.MustCompile(`^\d+$`)
	// principalPattern is the grammar of the URI SAN of a CLI certificate.
	principalPattern = regexp.MustCompile(`^urn:pixfake:(customer:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|operator:[a-z][a-z0-9-]{1,30})$`)
)

func validate(o Options) error {
	if o.Env != Production && o.Env != Homologation {
		return fmt.Errorf("%w: environment %q is p or t", ErrInvalid, o.Env)
	}
	if !o.NotAfter.After(o.NotBefore) {
		return fmt.Errorf("%w: not-after must be after not-before", ErrInvalid)
	}
	if !ispbPattern.MatchString(o.ISPB) {
		return fmt.Errorf("%w: ISPB has 8 digits", ErrInvalid)
	}
	if o.Purpose != BCChannel && o.Purpose != BCSign && o.Purpose != QRC && o.Purpose != CLI && !codePattern.MatchString(o.Sisbacen) {
		return fmt.Errorf("%w: SISBACEN code is numeric", ErrInvalid)
	}
	if strings.TrimSpace(o.Name) == "" && o.Purpose != QRC && o.Purpose != BCChannel {
		return fmt.Errorf("%w: name required", ErrInvalid)
	}
	if o.Control < 0 || o.Control > 999 {
		return fmt.Errorf("%w: control number is 0 to 999", ErrInvalid)
	}
	if o.Purpose != CLI && o.Principal != "" {
		return fmt.Errorf("%w: only a %s certificate names a principal", ErrInvalid, CLI)
	}
	switch o.Purpose {
	case QRC, BCChannel:
		return validateHost(o)
	case CLI:
		if !principalPattern.MatchString(o.Principal) {
			return fmt.Errorf("%w: principal %q is urn:pixfake:customer:<uuid> or urn:pixfake:operator:<name>", ErrInvalid, o.Principal)
		}
		return nil
	case PIC, PIA, JWS, BCSign:
		return nil
	}
	return fmt.Errorf("%w: purpose %q", ErrInvalid, o.Purpose)
}

func validateHost(o Options) error {
	host := o.Host
	if host == "" || strings.Contains(host, "*") || strings.ContainsAny(host, " /:@") {
		return fmt.Errorf("%w: host %q must be a plain name, no wildcard", ErrInvalid, host)
	}
	first := strings.SplitN(host, ".", 2)[0]
	switch {
	case o.Env == Homologation && !strings.HasSuffix(first, "-h"):
		return fmt.Errorf("%w: in homologation the host %q ends in -h", ErrInvalid, host)
	case o.Env == Production && strings.HasSuffix(first, "-h"):
		return fmt.Errorf("%w: in production the host %q does not end in -h", ErrInvalid, host)
	}
	return nil
}

func subjectOf(o Options) pkix.Name {
	name := pkix.Name{Country: []string{"BR"}, Organization: []string{Organization}}
	name.OrganizationalUnit = []string{"ISPB-" + o.ISPB}
	if o.Purpose != BCChannel && o.Purpose != BCSign && o.Purpose != QRC && o.Purpose != CLI {
		name.OrganizationalUnit = append(name.OrganizationalUnit, "SISBACEN-"+o.Sisbacen)
	}
	switch o.Purpose {
	case QRC, BCChannel:
		name.CommonName = o.Host
	default:
		name.CommonName = fmt.Sprintf("%s %s%03d", o.Name, strings.ToUpper(string(o.Env)), o.Control)
	}
	return name
}

func Issue(ca *Authority, reg *Registry, csrDER []byte, o Options) ([]byte, error) {
	if err := validate(o); err != nil {
		return nil, err
	}
	csr, err := x509.ParseCertificateRequest(csrDER)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, fmt.Errorf("%w: request signature: %v", ErrInvalid, err)
	}
	if err := checkKey(csr.PublicKey); err != nil {
		return nil, err
	}
	keyID, csrID := fingerprint(csr.RawSubjectPublicKeyInfo), fingerprint(csrDER)
	if _, used := reg.CSRs[csrID]; used {
		return nil, ErrCSRReused
	}
	if _, used := reg.Keys[keyID]; used {
		return nil, ErrKeyReused
	}
	n, err := serial()
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          n,
		Subject:               subjectOf(o),
		NotBefore:             o.NotBefore,
		NotAfter:              o.NotAfter,
		BasicConstraintsValid: true,
		SignatureAlgorithm:    x509.SHA256WithRSA,
		Policies:              []x509.OID{policyOID},
	}
	switch o.Purpose {
	case PIC, CLI:
		tmpl.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		if o.Purpose == CLI {
			u, err := url.Parse(o.Principal)
			if err != nil {
				return nil, fmt.Errorf("%w: principal: %v", ErrInvalid, err)
			}
			tmpl.URIs = []*url.URL{u}
		}
	case QRC, BCChannel:
		tmpl.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		tmpl.DNSNames = []string{o.Host}
	case PIA, JWS, BCSign:
		tmpl.KeyUsage = x509.KeyUsageDigitalSignature
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, csr.PublicKey, ca.Key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	reg.Keys[keyID], reg.CSRs[csrID] = cert.SerialNumber.Text(16), cert.SerialNumber.Text(16)
	reg.Issued = append(reg.Issued, Record{Serial: cert.SerialNumber.Text(16), Purpose: o.Purpose, Subject: cert.Subject.String(),
		NotBefore: cert.NotBefore, NotAfter: cert.NotAfter})
	return der, nil
}

func Revoke(reg *Registry, serialHex string) error {
	for _, r := range reg.Issued {
		if r.Serial == serialHex {
			for _, done := range reg.Revoked {
				if done == serialHex {
					return nil
				}
			}
			reg.Revoked = append(reg.Revoked, serialHex)
			return nil
		}
	}
	return fmt.Errorf("%w: serial %s was not issued here", ErrInvalid, serialHex)
}

func NewCRL(ca *Authority, reg *Registry, now time.Time, number int64) ([]byte, error) {
	var entries []x509.RevocationListEntry
	for _, s := range reg.Revoked {
		n, ok := new(big.Int).SetString(s, 16)
		if !ok {
			return nil, fmt.Errorf("%w: serial %q", ErrInvalid, s)
		}
		entries = append(entries, x509.RevocationListEntry{SerialNumber: n, RevocationTime: now})
	}
	return x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
		Number: big.NewInt(number), ThisUpdate: now, NextUpdate: now.Add(time.Hour), RevokedCertificateEntries: entries,
		SignatureAlgorithm: x509.SHA256WithRSA,
	}, ca.Cert, ca.Key)
}

func EnvOf(cert *x509.Certificate) (Env, bool) {
	if len(cert.DNSNames) > 0 {
		if strings.HasSuffix(strings.SplitN(cert.DNSNames[0], ".", 2)[0], "-h") {
			return Homologation, true
		}
		return Production, true
	}
	fields := strings.Fields(cert.Subject.CommonName)
	if len(fields) == 0 {
		return "", false
	}
	last := fields[len(fields)-1]
	if len(last) != 4 {
		return "", false
	}
	switch last[0] {
	case 'P':
		return Production, true
	case 'T':
		return Homologation, true
	}
	return "", false
}

func Check(cert *x509.Certificate, purpose Purpose, roots, intermediates *x509.CertPool, now time.Time) error {
	switch {
	case now.Before(cert.NotBefore):
		return ErrNotYetValid
	case now.After(cert.NotAfter):
		return ErrExpired
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates, CurrentTime: now,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
		return fmt.Errorf("%w: %v", ErrWrongChain, err)
	}
	return checkPurpose(cert, purpose)
}

func checkPurpose(cert *x509.Certificate, purpose Purpose) error {
	if err := checkKey(cert.PublicKey); err != nil {
		return err
	}
	if cert.IsCA || cert.KeyUsage&(x509.KeyUsageDataEncipherment|x509.KeyUsageCertSign|x509.KeyUsageCRLSign) != 0 {
		return fmt.Errorf("%w: key usage", ErrWrongPurpose)
	}
	var eku []x509.ExtKeyUsage
	var encipherment bool
	switch purpose {
	case PIC, CLI:
		eku, encipherment = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, true
	case QRC, BCChannel:
		eku, encipherment = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, true
	case PIA, JWS, BCSign:
		eku, encipherment = nil, false
	default:
		return fmt.Errorf("%w: purpose %q", ErrInvalid, purpose)
	}
	principal, named := PrincipalOf(cert)
	if (purpose == CLI) != named || (purpose == CLI && principal == "") || (!named && len(cert.URIs) != 0) {
		return fmt.Errorf("%w: principal", ErrWrongPurpose)
	}
	if len(cert.ExtKeyUsage) != len(eku) || (len(eku) == 1 && cert.ExtKeyUsage[0] != eku[0]) {
		return fmt.Errorf("%w: extended key usage", ErrWrongPurpose)
	}
	if cert.KeyUsage&x509.KeyUsageDigitalSignature == 0 || (cert.KeyUsage&x509.KeyUsageKeyEncipherment != 0) != encipherment {
		return fmt.Errorf("%w: key usage", ErrWrongPurpose)
	}
	if len(cert.Subject.Organization) != 1 || cert.Subject.Organization[0] != Organization {
		return fmt.Errorf("%w: organisation", ErrWrongPurpose)
	}
	if !hasPolicy(cert) {
		return fmt.Errorf("%w: policy", ErrWrongPurpose)
	}
	if _, ok := EnvOf(cert); !ok {
		return fmt.Errorf("%w: environment letter", ErrWrongPurpose)
	}
	return nil
}

// PrincipalOf is the principal a CLI certificate names: its only URI SAN, when that follows the grammar.
func PrincipalOf(cert *x509.Certificate) (string, bool) {
	if len(cert.URIs) != 1 || !principalPattern.MatchString(cert.URIs[0].String()) {
		return "", false
	}
	return cert.URIs[0].String(), true
}

func hasPolicy(cert *x509.Certificate) bool {
	for _, p := range cert.Policies {
		if p.Equal(policyOID) {
			return true
		}
	}
	return false
}

func ISPBOf(cert *x509.Certificate) (string, bool) {
	for _, ou := range cert.Subject.OrganizationalUnit {
		if v, ok := strings.CutPrefix(ou, "ISPB-"); ok && ispbPattern.MatchString(v) {
			return v, true
		}
	}
	return "", false
}
