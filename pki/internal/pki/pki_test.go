package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"errors"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

type world struct {
	root, ca *Authority
	roots    *x509.CertPool
	inters   *x509.CertPool
	reg      *Registry
}

var shared *world

func newWorld(t *testing.T) *world {
	t.Helper()
	if shared == nil {
		root, err := NewRoot(now)
		if err != nil {
			t.Fatal(err)
		}
		ca, err := NewIntermediate(root, now)
		if err != nil {
			t.Fatal(err)
		}
		w := &world{root: root, ca: ca, roots: x509.NewCertPool(), inters: x509.NewCertPool()}
		w.roots.AddCert(root.Cert)
		w.inters.AddCert(ca.Cert)
		shared = w
	}
	w := *shared
	w.reg = NewRegistry()
	return &w
}

func opts(p Purpose) Options {
	o := Options{Purpose: p, ISPB: "99000001", Sisbacen: "1234", Env: Homologation, Name: "Banco Alfa", Control: 1,
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0)}
	if p == QRC || p == BCChannel {
		o.Host = "wallet-h.example.com"
	}
	if p == BCChannel || p == BCSign {
		o.ISPB, o.Sisbacen = BacenISPB, ""
	}
	if p == CLI {
		o.Sisbacen, o.Principal = "", "urn:pixfake:customer:0a1b2c3d-0001-4000-8000-000000000001"
	}
	return o
}

func (w *world) issue(t *testing.T, o Options) (*x509.Certificate, error) {
	t.Helper()
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	csr, err := NewCSR(key, "ignored")
	if err != nil {
		t.Fatal(err)
	}
	der, err := Issue(w.ca, w.reg, csr, o)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, nil
}

func (w *world) must(t *testing.T, o Options) *x509.Certificate {
	t.Helper()
	cert, err := w.issue(t, o)
	if err != nil {
		t.Fatalf("issue %s: %v", o.Purpose, err)
	}
	return cert
}

var groups = [][]Purpose{{PIC}, {QRC, BCChannel}, {PIA, JWS, BCSign}}

func TestEveryTypeChainsToTheSimulatedRootAndHasItsPurpose(t *testing.T) {
	w := newWorld(t)
	for _, p := range Purposes {
		cert := w.must(t, opts(p))

		if err := Check(cert, p, w.roots, w.inters, now); err != nil {
			t.Errorf("%s: %v", p, err)
		}
		if _, err := cert.Verify(x509.VerifyOptions{Roots: w.roots, Intermediates: w.inters, CurrentTime: now,
			KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
			t.Errorf("%s does not verify against its chain: %v", p, err)
		}
	}
}

func TestACertificateOfOnePurposeCannotBeUsedForAnother(t *testing.T) {
	w := newWorld(t)
	for _, group := range groups {
		cert := w.must(t, opts(group[0]))
		for _, other := range groups {
			if other[0] == group[0] {
				continue
			}
			for _, as := range other {
				if err := Check(cert, as, w.roots, w.inters, now); !errors.Is(err, ErrWrongPurpose) {
					t.Errorf("%s used as %s: %v", group[0], as, err)
				}
			}
		}
	}
}

func TestSigningCertificatesNeverAllowDataEnciphermentOrCertificateSigning(t *testing.T) {
	w := newWorld(t)
	for _, p := range Purposes {
		cert := w.must(t, opts(p))
		if cert.KeyUsage&(x509.KeyUsageDataEncipherment|x509.KeyUsageCertSign|x509.KeyUsageCRLSign) != 0 || cert.IsCA {
			t.Errorf("%s key usage %b, CA %v", p, cert.KeyUsage, cert.IsCA)
		}
	}
}

func TestTheSubjectFollowsTheSPBStandard(t *testing.T) {
	w := newWorld(t)

	cert := w.must(t, opts(PIA))

	s := cert.Subject
	if len(s.Country) != 1 || s.Country[0] != "BR" || s.Organization[0] != Organization ||
		len(s.OrganizationalUnit) != 2 || s.OrganizationalUnit[0] != "ISPB-99000001" || s.OrganizationalUnit[1] != "SISBACEN-1234" ||
		s.CommonName != "Banco Alfa T001" {
		t.Fatalf("subject = %v", s)
	}
	if env, ok := EnvOf(cert); !ok || env != Homologation {
		t.Fatalf("env = %q, %v", env, ok)
	}
	if ispb, ok := ISPBOf(cert); !ok || ispb != "99000001" {
		t.Fatalf("ispb = %q, %v", ispb, ok)
	}
	if !hasPolicy(cert) {
		t.Fatal("no policy OID")
	}
	if w.ca.Cert.Subject.CommonName != "AC Exemplo" || w.ca.Cert.Subject.OrganizationalUnit[0] != "CSPB-0" {
		t.Fatalf("intermediate = %v", w.ca.Cert.Subject)
	}
	if cert.Issuer.String() != w.ca.Cert.Subject.String() {
		t.Fatalf("issuer = %v", cert.Issuer)
	}
}

func TestProductionCertificatesCarryThePLetter(t *testing.T) {
	w := newWorld(t)
	o := opts(PIC)
	o.Env, o.Control = Production, 42

	cert := w.must(t, o)

	if cert.Subject.CommonName != "Banco Alfa P042" {
		t.Fatalf("CN = %q", cert.Subject.CommonName)
	}
	if env, _ := EnvOf(cert); env != Production {
		t.Fatalf("env = %q", env)
	}
}

func TestEverySimulatedCertificateSaysItIsNotICPBrasil(t *testing.T) {
	w := newWorld(t)
	for _, c := range []*x509.Certificate{w.root.Cert, w.ca.Cert, w.must(t, opts(PIC)), w.must(t, opts(QRC))} {
		if len(c.Subject.Organization) != 1 || c.Subject.Organization[0] != "SIMULATED - NOT ICP-BRASIL" {
			t.Errorf("%v", c.Subject)
		}
	}
}

func TestEveryKeyIsRSA2048WithExponent65537AndItsTopBitSet(t *testing.T) {
	w := newWorld(t)
	cert := w.must(t, opts(PIC))
	k := cert.PublicKey.(*rsa.PublicKey)

	if k.N.BitLen() != 2048 || k.E != 65537 || k.N.Bit(2047) != 1 {
		t.Fatalf("bits %d, exponent %d", k.N.BitLen(), k.E)
	}
}

func TestAWeakOrForeignKeyIsRefused(t *testing.T) {
	w := newWorld(t)
	weak, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for name, key := range map[string]any{"rsa 1024": weak, "ecdsa": ec} {
		csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := Issue(w.ca, w.reg, csr, opts(PIC)); !errors.Is(err, ErrBadKey) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAKeyIsCertifiedOnceAcrossPurposesAndEnvironments(t *testing.T) {
	w := newWorld(t)
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	first, err := NewCSR(key, "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Issue(w.ca, w.reg, first, opts(PIC)); err != nil {
		t.Fatal(err)
	}

	again, _ := NewCSR(key, "b")
	prod := opts(PIA)
	prod.Env = Production

	if _, err := Issue(w.ca, w.reg, again, opts(PIA)); !errors.Is(err, ErrKeyReused) {
		t.Errorf("a new request on the same key: %v", err)
	}
	if _, err := Issue(w.ca, w.reg, again, prod); !errors.Is(err, ErrKeyReused) {
		t.Errorf("the same key in production: %v", err)
	}
	if _, err := Issue(w.ca, w.reg, first, opts(PIC)); !errors.Is(err, ErrCSRReused) {
		t.Errorf("the same request again: %v", err)
	}
}

func TestARefusedRequestDoesNotUseUpItsKey(t *testing.T) {
	w := newWorld(t)
	key, _ := NewKey()
	csr, _ := NewCSR(key, "a")
	bad := opts(PIC)
	bad.ISPB = "123"
	if _, err := Issue(w.ca, w.reg, csr, bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad options: %v", err)
	}

	if _, err := Issue(w.ca, w.reg, csr, opts(PIC)); err != nil {
		t.Fatalf("the corrected request: %v", err)
	}
}

func TestADamagedRequestIsRefused(t *testing.T) {
	w := newWorld(t)
	key, _ := NewKey()
	csr, _ := NewCSR(key, "a")
	damaged := append([]byte{}, csr...)
	damaged[len(damaged)-3] ^= 0xff

	for name, in := range map[string][]byte{"empty": nil, "garbage": []byte("not a request"), "bad signature": damaged} {
		if _, err := Issue(w.ca, w.reg, in, opts(PIC)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTheBadOnesFailForTheStatedReason(t *testing.T) {
	w := newWorld(t)
	expired, future := opts(PIC), opts(PIC)
	expired.NotBefore, expired.NotAfter = now.AddDate(-2, 0, 0), now.AddDate(-1, 0, 0)
	future.NotBefore, future.NotAfter = now.AddDate(0, 1, 0), now.AddDate(1, 0, 0)
	otherRoot, err := NewRoot(now)
	if err != nil {
		t.Fatal(err)
	}
	otherCA, err := NewIntermediate(otherRoot, now)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := NewKey()
	csr, _ := NewCSR(key, "x")
	der, err := Issue(otherCA, NewRegistry(), csr, opts(PIC))
	if err != nil {
		t.Fatal(err)
	}
	foreign, _ := x509.ParseCertificate(der)

	for name, tt := range map[string]struct {
		cert *x509.Certificate
		as   Purpose
		want error
	}{
		"expired":                  {w.must(t, expired), PIC, ErrExpired},
		"not yet valid":            {w.must(t, future), PIC, ErrNotYetValid},
		"wrong usage":              {w.must(t, opts(PIC)), PIA, ErrWrongPurpose},
		"wrong chain":              {foreign, PIC, ErrWrongChain},
		"the intermediate as leaf": {w.ca.Cert, PIC, ErrWrongPurpose},
	} {
		if err := Check(tt.cert, tt.as, w.roots, w.inters, now); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", name, err, tt.want)
		}
	}
}

func TestAnExpiredCertificateIsValidAtAnEarlierInstant(t *testing.T) {
	w := newWorld(t)
	o := opts(PIC)

	cert := w.must(t, o)

	if err := Check(cert, PIC, w.roots, w.inters, o.NotAfter.Add(time.Second)); !errors.Is(err, ErrExpired) {
		t.Errorf("after: %v", err)
	}
	if err := Check(cert, PIC, w.roots, w.inters, o.NotBefore.Add(-time.Second)); !errors.Is(err, ErrNotYetValid) {
		t.Errorf("before: %v", err)
	}
	if err := Check(cert, PIC, w.roots, w.inters, o.NotAfter); err != nil {
		t.Errorf("at the last instant: %v", err)
	}
}

func TestTheSiteHostFollowsTheEnvironmentRule(t *testing.T) {
	w := newWorld(t)
	for name, tt := range map[string]struct {
		env  Env
		host string
		ok   bool
	}{
		"homologation with -h":     {Homologation, "wallet-h.example.com", true},
		"homologation without -h":  {Homologation, "wallet.example.com", false},
		"production without -h":    {Production, "wallet.example.com", true},
		"production with -h":       {Production, "wallet-h.example.com", false},
		"wildcard":                 {Homologation, "*.example.com", false},
		"wildcard in production":   {Production, "*.example.com", false},
		"empty":                    {Homologation, "", false},
		"with a port":              {Homologation, "wallet-h.example.com:443", false},
		"with a path":              {Homologation, "wallet-h.example.com/x", false},
		"-h on a later label only": {Homologation, "wallet.example-h.com", false},
	} {
		for _, p := range []Purpose{QRC, BCChannel} {
			o := opts(p)
			o.Env, o.Host = tt.env, tt.host

			_, err := w.issue(t, o)

			if (err == nil) != tt.ok || (err != nil && !errors.Is(err, ErrInvalid)) {
				t.Errorf("%s as %s: %v", name, p, err)
			}
		}
	}
}

func TestTheSiteCertificateNamesTheHostInTheSANAndTheCN(t *testing.T) {
	w := newWorld(t)

	cert := w.must(t, opts(QRC))

	if cert.Subject.CommonName != "wallet-h.example.com" || len(cert.DNSNames) != 1 || cert.DNSNames[0] != "wallet-h.example.com" {
		t.Fatalf("CN %q, SAN %v", cert.Subject.CommonName, cert.DNSNames)
	}
	if err := cert.VerifyHostname("wallet-h.example.com"); err != nil {
		t.Fatal(err)
	}
	if env, _ := EnvOf(cert); env != Homologation {
		t.Fatalf("env = %q", env)
	}
}

func TestTheOptionsAreValidated(t *testing.T) {
	w := newWorld(t)
	for name, change := range map[string]func(*Options){
		"unknown environment":  func(o *Options) { o.Env = "x" },
		"no environment":       func(o *Options) { o.Env = "" },
		"short ISPB":           func(o *Options) { o.ISPB = "9900000" },
		"ISPB with letters":    func(o *Options) { o.ISPB = "9900000a" },
		"SISBACEN with letter": func(o *Options) { o.Sisbacen = "12a" },
		"no SISBACEN":          func(o *Options) { o.Sisbacen = "" },
		"blank name":           func(o *Options) { o.Name = "  " },
		"control over 999":     func(o *Options) { o.Control = 1000 },
		"negative control":     func(o *Options) { o.Control = -1 },
		"not-after before":     func(o *Options) { o.NotAfter = o.NotBefore.Add(-time.Hour) },
		"not-after equal":      func(o *Options) { o.NotAfter = o.NotBefore },
		"unknown purpose":      func(o *Options) { o.Purpose = "pib" },
	} {
		o := opts(PIC)
		change(&o)

		if _, err := w.issue(t, o); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTheBacenCertificatesCarryTheBacenISPB(t *testing.T) {
	w := newWorld(t)
	for _, p := range []Purpose{BCChannel, BCSign} {
		cert := w.must(t, opts(p))
		if ispb, _ := ISPBOf(cert); ispb != BacenISPB {
			t.Errorf("%s ISPB = %q", p, ispb)
		}
	}
}

func TestACRLListsTheRevokedSerialsAndIsSignedByTheIntermediate(t *testing.T) {
	w := newWorld(t)
	revoked, kept := w.must(t, opts(PIC)), w.must(t, opts(PIA))

	if err := Revoke(w.reg, revoked.SerialNumber.Text(16)); err != nil {
		t.Fatal(err)
	}
	if err := Revoke(w.reg, revoked.SerialNumber.Text(16)); err != nil {
		t.Fatalf("revoking twice: %v", err)
	}
	der, err := NewCRL(w.ca, w.reg, now, 7)
	if err != nil {
		t.Fatal(err)
	}

	crl, err := x509.ParseRevocationList(der)
	if err != nil {
		t.Fatal(err)
	}
	if err := crl.CheckSignatureFrom(w.ca.Cert); err != nil {
		t.Fatal(err)
	}
	if len(crl.RevokedCertificateEntries) != 1 || crl.RevokedCertificateEntries[0].SerialNumber.Cmp(revoked.SerialNumber) != 0 {
		t.Fatalf("entries = %+v", crl.RevokedCertificateEntries)
	}
	for _, e := range crl.RevokedCertificateEntries {
		if e.SerialNumber.Cmp(kept.SerialNumber) == 0 {
			t.Fatal("a certificate that was not revoked is in the list")
		}
	}
	if crl.Number.Int64() != 7 || !crl.NextUpdate.Equal(now.Add(time.Hour)) {
		t.Fatalf("number %v, next update %v", crl.Number, crl.NextUpdate)
	}
}

func TestRevokingWhatWasNotIssuedIsRefused(t *testing.T) {
	w := newWorld(t)

	if err := Revoke(w.reg, "abc123"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestACRLWithNoRevocationsIsValid(t *testing.T) {
	w := newWorld(t)

	der, err := NewCRL(w.ca, w.reg, now, 1)
	if err != nil {
		t.Fatal(err)
	}

	if crl, err := x509.ParseRevocationList(der); err != nil || len(crl.RevokedCertificateEntries) != 0 {
		t.Fatalf("%v, %v", crl, err)
	}
}

func TestTheFileCodesAreTheSTAOnes(t *testing.T) {
	if FileCodes[PIC] != "CPIC" || FileCodes[PIA] != "CPIA" || FileCodes[QRC] != "CQRC" || len(FileCodes) != 3 {
		t.Fatalf("%v", FileCodes)
	}
}

func TestEnvOfAndISPBOfRefuseWhatIsNotOurs(t *testing.T) {
	foreign := &x509.Certificate{}
	if _, ok := EnvOf(foreign); ok {
		t.Error("EnvOf accepted an empty subject")
	}
	if _, ok := ISPBOf(foreign); ok {
		t.Error("ISPBOf accepted an empty subject")
	}
}

func TestASiteCertificateNeedsNoLegalName(t *testing.T) {
	w := newWorld(t)
	for _, p := range []Purpose{QRC, BCChannel} {
		o := opts(p)
		o.Name = ""

		if _, err := w.issue(t, o); err != nil {
			t.Errorf("%s without a name: %v", p, err)
		}
	}
	o := opts(PIC)
	o.Name = ""
	if _, err := w.issue(t, o); !errors.Is(err, ErrInvalid) {
		t.Errorf("a channel certificate without a name: %v", err)
	}
}
