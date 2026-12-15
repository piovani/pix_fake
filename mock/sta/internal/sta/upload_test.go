package sta_test

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"testing"
	"time"

	"pixfake/mock/sta/internal/sta"
	"pixfake/mock/sta/internal/testpki"
)

func TestUploadAccepted(t *testing.T) {
	cases := []struct {
		name string
		code string
		spec testpki.Spec
	}{
		{"CPIC", sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000002", CN: "Banco Beta T007"}},
		{"CPIA", sta.CodeSigning, testpki.Spec{Kind: testpki.Signing, ISPB: "99000003", CN: "Banco Gama T012"}},
		{"CQRC", sta.CodeQRCode, testpki.Spec{Kind: testpki.QRCode, ISPB: "99000004", Host: "pix-h.banco.example"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			issued := e.pki.Issue(tc.spec)
			res, err := e.upload(tc.code, issued.PEM)
			if err != nil {
				t.Fatal(err)
			}
			if res.Message != sta.MessageActivated {
				t.Fatalf("message = %q", res.Message)
			}
			c := e.get(issued.Cert.SerialNumber.Text(16))
			hash := sha256.Sum256(issued.Cert.RawSubjectPublicKeyInfo)
			if c.Serial != issued.Cert.SerialNumber.Text(16) || c.CA != issued.Cert.Issuer.String() || c.ISPB != tc.spec.ISPB ||
				c.FileCode != tc.code || c.Subject != issued.Cert.Subject.String() ||
				!c.NotBefore.Equal(issued.Cert.NotBefore) || !c.NotAfter.Equal(issued.Cert.NotAfter) ||
				c.Status != sta.StatusActive || !bytes.Equal(c.PublicKey, issued.Cert.RawSubjectPublicKeyInfo) ||
				c.KeyHash != hex.EncodeToString(hash[:]) || c.ActivatedAt == nil || !c.ActivatedAt.Equal(testpki.T0) ||
				!c.AcceptedAt.Equal(testpki.T0) || c.DeactivatedAt != nil {
				t.Fatalf("stored = %+v", c)
			}
			block, _ := pem.Decode([]byte(c.PEM))
			if block == nil || !bytes.Equal(block.Bytes, issued.Cert.Raw) {
				t.Fatalf("stored PEM does not hold the certificate")
			}
			if res.Certificate.Serial != c.Serial {
				t.Fatalf("result certificate = %+v", res.Certificate)
			}
		})
	}
}

func TestUploadWithActivationDelayIsOnlyAccepted(t *testing.T) {
	e := newEnv(t, func(c *sta.Config) { c.ActivationDelay = 7 * 24 * time.Hour })
	res, err := e.upload(sta.CodeChannel, e.pki.Issue(testpki.Spec{Kind: testpki.Channel}).PEM)
	if err != nil {
		t.Fatal(err)
	}
	c := res.Certificate
	if res.Message != sta.MessageAccepted || c.Status != sta.StatusAccepted || c.ActivatedAt != nil ||
		!c.ActivateAt.Equal(testpki.T0.Add(7*24*time.Hour)) {
		t.Fatalf("message %q, stored %+v", res.Message, c)
	}
}

func TestUploadEnvironmentProduction(t *testing.T) {
	e := newEnv(t, func(c *sta.Config) { c.Env = "p" })
	e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, CN: "Banco Alfa P001"})
	e.mustUpload(sta.CodeQRCode, testpki.Spec{Kind: testpki.QRCode, Host: "pix.banco.example"})
}

func TestUploadRejections(t *testing.T) {
	type build func(e *env) []byte
	spec := func(s testpki.Spec) build {
		return func(e *env) []byte { return e.pki.Issue(s).PEM }
	}
	chan1 := testpki.Spec{Kind: testpki.Channel}
	sign := testpki.Spec{Kind: testpki.Signing}
	qrc := testpki.Spec{Kind: testpki.QRCode}
	cases := []struct {
		name  string
		code  string
		build build
		rule  string
	}{
		{"empty file", sta.CodeChannel, func(*env) []byte { return nil }, sta.RulePEM},
		{"not PEM", sta.CodeChannel, func(*env) []byte { return []byte("hello") }, sta.RulePEM},
		{"DER instead of PEM", sta.CodeChannel, func(e *env) []byte { return e.pki.Issue(chan1).Cert.Raw }, sta.RulePEM},
		{"text before the block", sta.CodeChannel, func(e *env) []byte { return append([]byte("note\n"), e.pki.Issue(chan1).PEM...) }, sta.RulePEM},
		{"truncated PEM", sta.CodeChannel, func(e *env) []byte {
			p := e.pki.Issue(chan1).PEM
			return p[:len(p)/2]
		}, sta.RulePEM},
		{"not a certificate block", sta.CodeChannel, func(*env) []byte {
			return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: []byte{1}})
		}, sta.RulePEM},
		{"garbage certificate bytes", sta.CodeChannel, func(*env) []byte {
			return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte{1, 2, 3}})
		}, sta.RulePEM},
		{"private key alone", sta.CodeChannel, func(e *env) []byte { return testpki.KeyPEM(e.pki.NewKey()) }, sta.RulePrivateKey},
		{"certificate and its private key", sta.CodeChannel, func(e *env) []byte {
			i := e.pki.Issue(chan1)
			return append(i.PEM, testpki.KeyPEM(i.Key)...)
		}, sta.RulePrivateKey},
		{"PKCS8 private key", sta.CodeChannel, func(e *env) []byte {
			der, _ := x509.MarshalPKCS8PrivateKey(e.pki.NewKey())
			return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
		}, sta.RulePrivateKey},
		{"two certificates", sta.CodeChannel, func(e *env) []byte {
			return append(e.pki.Issue(chan1).PEM, e.pki.Issue(chan1).PEM...)
		}, sta.RuleSingle},
		{"certificate with its chain", sta.CodeChannel, func(e *env) []byte {
			return append(e.pki.Issue(chan1).PEM, testpki.PEMOf(e.pki.Inter)...)
		}, sta.RuleSingle},
		{"RSA 1024", sta.CodeChannel, func(e *env) []byte {
			return e.pki.Issue(testpki.Spec{Kind: testpki.Channel, Key: testpki.WeakKey(e.t)}).PEM
		}, sta.RuleKey},
		{"public exponent 3", sta.CodeChannel, func(e *env) []byte {
			k := e.pki.NewKey()
			return e.pki.Issue(testpki.Spec{Kind: testpki.Channel, Key: &rsa.PublicKey{N: k.N, E: 3}}).PEM
		}, sta.RuleKey},
		{"elliptic curve key", sta.CodeChannel, func(e *env) []byte {
			return e.pki.Issue(testpki.Spec{Kind: testpki.Channel, Key: testpki.ECKey(e.t)}).PEM
		}, sta.RuleKey},
		{"issued by another authority", sta.CodeChannel, func(e *env) []byte {
			return e.pki.Issue(testpki.Spec{Kind: testpki.Channel, SignWith: testpki.NewOther(e.t)}).PEM
		}, sta.RuleChain},
		{"expired", sta.CodeChannel, spec(testpki.Spec{Kind: testpki.Channel, NotBefore: testpki.T0.AddDate(-2, 0, 0), NotAfter: testpki.T0.Add(-time.Second)}), sta.RuleChain},
		{"not yet valid", sta.CodeChannel, spec(testpki.Spec{Kind: testpki.Channel, NotBefore: testpki.T0.Add(time.Second)}), sta.RuleChain},
		{"CPIC sent as CPIA", sta.CodeSigning, spec(chan1), sta.RuleUsage},
		{"CPIA sent as CPIC", sta.CodeChannel, spec(sign), sta.RuleUsage},
		{"CPIC sent as CQRC", sta.CodeQRCode, spec(chan1), sta.RuleUsage},
		{"CQRC sent as CPIC", sta.CodeChannel, spec(qrc), sta.RuleUsage},
		{"CPIA sent as CQRC", sta.CodeQRCode, spec(sign), sta.RuleUsage},
		{"CPIC with data encipherment", sta.CodeChannel, spec(testpki.Spec{Kind: testpki.Channel, Mutate: func(c *x509.Certificate) {
			c.KeyUsage |= x509.KeyUsageDataEncipherment
		}}), sta.RuleUsage},
		{"CPIC without key encipherment", sta.CodeChannel, spec(testpki.Spec{Kind: testpki.Channel, Mutate: func(c *x509.Certificate) {
			c.KeyUsage = x509.KeyUsageDigitalSignature
		}}), sta.RuleUsage},
		{"CPIC with server authentication too", sta.CodeChannel, spec(testpki.Spec{Kind: testpki.Channel, Mutate: func(c *x509.Certificate) {
			c.ExtKeyUsage = append(c.ExtKeyUsage, x509.ExtKeyUsageServerAuth)
		}}), sta.RuleUsage},
		{"CPIA with data encipherment", sta.CodeSigning, spec(testpki.Spec{Kind: testpki.Signing, Mutate: func(c *x509.Certificate) {
			c.KeyUsage |= x509.KeyUsageDataEncipherment
		}}), sta.RuleUsage},
		{"CPIA with key encipherment", sta.CodeSigning, spec(testpki.Spec{Kind: testpki.Signing, Mutate: func(c *x509.Certificate) {
			c.KeyUsage |= x509.KeyUsageKeyEncipherment
		}}), sta.RuleUsage},
		{"CPIA with an extended key usage", sta.CodeSigning, spec(testpki.Spec{Kind: testpki.Signing, Mutate: func(c *x509.Certificate) {
			c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection}
		}}), sta.RuleUsage},
		{"CPIA without digital signature", sta.CodeSigning, spec(testpki.Spec{Kind: testpki.Signing, Mutate: func(c *x509.Certificate) {
			c.KeyUsage = x509.KeyUsageContentCommitment
		}}), sta.RuleUsage},
		{"CQRC with client authentication", sta.CodeQRCode, spec(testpki.Spec{Kind: testpki.QRCode, Mutate: func(c *x509.Certificate) {
			c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		}}), sta.RuleUsage},
		{"a CA certificate", sta.CodeChannel, spec(testpki.Spec{Kind: testpki.Channel, Mutate: func(c *x509.Certificate) {
			c.IsCA = true
		}}), sta.RuleUsage},
		{"no ISPB", sta.CodeChannel, spec(testpki.Spec{Kind: testpki.Channel, OmitISPB: true}), sta.RuleSubject},
		{"ISPB with 7 digits", sta.CodeChannel, spec(testpki.Spec{Kind: testpki.Channel, ISPB: "9900000"}), sta.RuleSubject},
		{"two ISPBs", sta.CodeChannel, spec(testpki.Spec{Kind: testpki.Channel, ExtraISPBs: []string{"99000002"}}), sta.RuleSubject},
		{"CN without environment and number", sta.CodeChannel, spec(testpki.Spec{Kind: testpki.Channel, CN: "Banco Alfa"}), sta.RuleSubject},
		{"CN with a two digit number", sta.CodeSigning, spec(testpki.Spec{Kind: testpki.Signing, CN: "Banco Alfa T01"}), sta.RuleSubject},
		{"CN with another environment letter", sta.CodeChannel, spec(testpki.Spec{Kind: testpki.Channel, CN: "Banco Alfa X001"}), sta.RuleSubject},
		{"QR code without SAN", sta.CodeQRCode, spec(testpki.Spec{Kind: testpki.QRCode, Mutate: func(c *x509.Certificate) {
			c.DNSNames = nil
		}}), sta.RuleSubject},
		{"QR code wildcard host", sta.CodeQRCode, spec(testpki.Spec{Kind: testpki.QRCode, Host: "*-h.example.com"}), sta.RuleSubject},
		{"QR code CN differs from the SAN", sta.CodeQRCode, spec(testpki.Spec{Kind: testpki.QRCode, CN: "other-h.example.com"}), sta.RuleSubject},
		{"CPIC for production on a homologation instance", sta.CodeChannel, spec(testpki.Spec{Kind: testpki.Channel, CN: "Banco Alfa P001"}), sta.RuleEnvironment},
		{"CPIA for production on a homologation instance", sta.CodeSigning, spec(testpki.Spec{Kind: testpki.Signing, CN: "Banco Alfa P001"}), sta.RuleEnvironment},
		{"QR code host without -h in homologation", sta.CodeQRCode, spec(testpki.Spec{Kind: testpki.QRCode, Host: "pix.example.com"}), sta.RuleEnvironment},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			_, err := e.upload(tc.code, tc.build(e))
			wantRule(t, err, tc.rule)
			if list, _ := e.store.ListCertificates(context.Background()); len(list) != 0 {
				t.Fatalf("a rejected file was stored: %+v", list)
			}
		})
	}
}

func TestUploadRejectionsInProduction(t *testing.T) {
	e := newEnv(t, func(c *sta.Config) { c.Env = "p" })
	_, err := e.upload(sta.CodeChannel, e.pki.Issue(testpki.Spec{Kind: testpki.Channel, CN: "Banco Alfa T001"}).PEM)
	wantRule(t, err, sta.RuleEnvironment)
	_, err = e.upload(sta.CodeQRCode, e.pki.Issue(testpki.Spec{Kind: testpki.QRCode, Host: "pix-h.example.com"}).PEM)
	wantRule(t, err, sta.RuleEnvironment)
}

func TestUploadChainIsCheckedAtNow(t *testing.T) {
	e := newEnv(t)
	issued := e.pki.Issue(testpki.Spec{Kind: testpki.Channel, NotAfter: testpki.T0.Add(time.Hour)})
	e.clk.Advance(2 * time.Hour)
	_, err := e.upload(sta.CodeChannel, issued.PEM)
	wantRule(t, err, sta.RuleChain)
}

func TestUploadRejectsDuplicates(t *testing.T) {
	e := newEnv(t)
	first := e.pki.Issue(testpki.Spec{Kind: testpki.Channel})
	if _, err := e.upload(sta.CodeChannel, first.PEM); err != nil {
		t.Fatal(err)
	}
	_, err := e.upload(sta.CodeChannel, first.PEM)
	wantRule(t, err, sta.RuleDuplicateKey)

	reused := e.pki.Issue(testpki.Spec{Kind: testpki.Signing, Key: first.Key, ISPB: "99000002"})
	_, err = e.upload(sta.CodeSigning, reused.PEM)
	wantRule(t, err, sta.RuleDuplicateKey)

	sameSerial := e.pki.Issue(testpki.Spec{Kind: testpki.Channel, Mutate: func(c *x509.Certificate) {
		c.SerialNumber = first.Cert.SerialNumber
	}})
	_, err = e.upload(sta.CodeChannel, sameSerial.PEM)
	wantRule(t, err, sta.RuleDuplicateSerial)

	list, _ := e.store.ListCertificates(context.Background())
	if len(list) != 1 {
		t.Fatalf("stored %d certificates, want 1", len(list))
	}
}

func TestUploadUnknownFileCode(t *testing.T) {
	e := newEnv(t)
	_, err := e.upload("CXXX", e.pki.Issue(testpki.Spec{Kind: testpki.Channel}).PEM)
	wantKind(t, err, sta.KindInvalid)
}

func TestUploadIsAudited(t *testing.T) {
	e := newEnv(t)
	c := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	log, err := e.svc.Audit(context.Background(), sta.AuditCertificate)
	if err != nil || len(log) != 1 || log[0].Action != "uploaded" || log[0].ISPB != "99000002" || log[0].Subject != c.Serial || !log[0].At.Equal(testpki.T0) {
		t.Fatalf("audit = %+v, %v", log, err)
	}
}

func TestNewValidatesConfig(t *testing.T) {
	e := newEnv(t)
	if _, err := sta.New(e.store, sta.Config{Env: "x", CAs: e.pki.CAs()}, e.clk.Now); err == nil {
		t.Fatal("accepted environment x")
	}
	if _, err := sta.New(e.store, sta.Config{Env: "t", CAs: []*x509.Certificate{e.pki.Inter}}, e.clk.Now); err == nil {
		t.Fatal("accepted a configuration without a root")
	}
}
