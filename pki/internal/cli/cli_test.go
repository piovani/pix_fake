package cli

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pixfake/pki/internal/pki"
)

var clock = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

type tool struct {
	t   *testing.T
	dir string
	out bytes.Buffer
}

func newTool(t *testing.T) *tool {
	t.Helper()
	return &tool{t: t, dir: filepath.Join(t.TempDir(), ".pki")}
}

func (c *tool) run(args ...string) error {
	c.t.Helper()
	c.out.Reset()
	return Run(append(args, "--dir", c.dir), &c.out, func() time.Time { return clock })
}

func (c *tool) must(args ...string) string {
	c.t.Helper()
	if err := c.run(args...); err != nil {
		c.t.Fatalf("pki %s: %v", strings.Join(args, " "), err)
	}
	return c.out.String()
}

func (c *tool) cert(name string) *x509.Certificate {
	c.t.Helper()
	raw, err := os.ReadFile(filepath.Join(c.dir, "certs", name+".pem"))
	if err != nil {
		c.t.Fatal(err)
	}
	block, _ := pem.Decode(raw)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		c.t.Fatal(err)
	}
	return cert
}

func (c *tool) pools() (*x509.CertPool, *x509.CertPool) {
	c.t.Helper()
	load := func(name string) *x509.Certificate {
		raw, err := os.ReadFile(filepath.Join(c.dir, name+".pem"))
		if err != nil {
			c.t.Fatal(err)
		}
		block, _ := pem.Decode(raw)
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			c.t.Fatal(err)
		}
		return cert
	}
	roots, inters := x509.NewCertPool(), x509.NewCertPool()
	roots.AddCert(load("root"))
	inters.AddCert(load("intermediate"))
	return roots, inters
}

var pia = []string{"--type", "pia", "--ispb", "99000001", "--sisbacen", "1234", "--legal-name", "Banco Alfa"}

func TestInitMakesTheRootAndTheIntermediate(t *testing.T) {
	c := newTool(t)

	c.must("init")

	for _, f := range []string{"root.pem", "root.key", "intermediate.pem", "intermediate.key", "registry.json"} {
		if _, err := os.Stat(filepath.Join(c.dir, f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	for _, f := range []string{"root.key", "intermediate.key"} {
		info, _ := os.Stat(filepath.Join(c.dir, f))
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v", f, info.Mode().Perm())
		}
	}
}

func TestInitDoesNotOverwriteWithoutForce(t *testing.T) {
	c := newTool(t)
	c.must("init")
	before, _ := os.ReadFile(filepath.Join(c.dir, "root.pem"))

	if err := c.run("init"); err == nil {
		t.Fatal("init over an existing authority")
	}
	if after, _ := os.ReadFile(filepath.Join(c.dir, "root.pem")); !bytes.Equal(before, after) {
		t.Fatal("the root changed")
	}
	c.must("init", "--force")
	if after, _ := os.ReadFile(filepath.Join(c.dir, "root.pem")); bytes.Equal(before, after) {
		t.Fatal("--force kept the old root")
	}
}

func TestIssueWritesAKeyAndACertificateThatChainsToTheRoot(t *testing.T) {
	c := newTool(t)
	c.must("init")

	c.must(append([]string{"issue", "--name", "alfa-pia"}, pia...)...)

	roots, inters := c.pools()
	if err := pki.Check(c.cert("alfa-pia"), pki.PIA, roots, inters, clock); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(c.dir, "keys", "alfa-pia.key"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key: %v, %v", info, err)
	}
	raw, _ := os.ReadFile(filepath.Join(c.dir, "certs", "alfa-pia.pem"))
	if strings.Contains(string(raw), "PRIVATE KEY") {
		t.Fatal("the certificate file carries the private key")
	}
}

func TestEveryTypeCanBeIssuedThroughTheTool(t *testing.T) {
	c := newTool(t)
	c.must("init")
	roots, inters := c.pools()
	for name, args := range map[string][]string{
		"pic":        {"--type", "pic", "--ispb", "99000001", "--sisbacen", "1", "--legal-name", "Banco Alfa"},
		"pia":        pia,
		"qrc":        {"--type", "qrc", "--ispb", "99000001", "--host", "wallet-h.example.com"},
		"jws":        {"--type", "jws", "--ispb", "99000001", "--sisbacen", "1", "--legal-name", "Banco Alfa"},
		"bc-channel": {"--type", "bc-channel", "--ispb", "00038166", "--host", "spi-h.example.com"},
		"bc-sign":    {"--type", "bc-sign", "--ispb", "00038166", "--legal-name", "Bacen"},
		"cli":        {"--type", "cli", "--ispb", "99000001", "--legal-name", "Ana Souza", "--principal", "urn:pixfake:customer:0a1b2c3d-0001-4000-8000-000000000001"},
	} {
		c.must(append([]string{"issue", "--name", name}, args...)...)

		if err := pki.Check(c.cert(name), pki.Purpose(name), roots, inters, clock); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCSRThenSignKeepsTheKeyWithTheParticipant(t *testing.T) {
	c := newTool(t)
	c.must("init")

	c.must("csr", "--name", "alfa")
	c.must(append([]string{"sign", "--name", "alfa"}, pia...)...)

	roots, inters := c.pools()
	if err := pki.Check(c.cert("alfa"), pki.PIA, roots, inters, clock); err != nil {
		t.Fatal(err)
	}
}

func TestSigningTheSameRequestTwiceIsRefused(t *testing.T) {
	c := newTool(t)
	c.must("init")
	c.must("csr", "--name", "alfa")
	c.must(append([]string{"sign", "--name", "alfa"}, pia...)...)

	err := c.run(append([]string{"sign", "--name", "alfa"}, pia...)...)

	if !errors.Is(err, pki.ErrCSRReused) {
		t.Fatalf("second signature: %v", err)
	}
}

func TestANewKeyNeverReplacesAnExistingOne(t *testing.T) {
	c := newTool(t)
	c.must("init")
	c.must("csr", "--name", "alfa")
	before, _ := os.ReadFile(filepath.Join(c.dir, "keys", "alfa.key"))

	if err := c.run("csr", "--name", "alfa"); err == nil {
		t.Fatal("csr over an existing key")
	}
	if err := c.run(append([]string{"issue", "--name", "alfa"}, pia...)...); err == nil {
		t.Fatal("issue over an existing key")
	}
	if after, _ := os.ReadFile(filepath.Join(c.dir, "keys", "alfa.key")); !bytes.Equal(before, after) {
		t.Fatal("the key changed")
	}
}

func TestAFailedIssueLeavesNoKeyBehindSoTheNameCanBeUsedAgain(t *testing.T) {
	c := newTool(t)
	c.must("init")

	if err := c.run("issue", "--name", "alfa", "--type", "pia", "--ispb", "bad", "--sisbacen", "1", "--legal-name", "A"); !errors.Is(err, pki.ErrInvalid) {
		t.Fatalf("bad ISPB: %v", err)
	}

	if _, err := os.Stat(filepath.Join(c.dir, "keys", "alfa.key")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a key was left behind: %v", err)
	}
	c.must(append([]string{"issue", "--name", "alfa"}, pia...)...)
}

func TestTheValidityFlagsSetTheCertificateDates(t *testing.T) {
	c := newTool(t)
	c.must("init")

	c.must(append([]string{"issue", "--name", "a", "--not-before", "2026-12-15T10:00:00Z", "--not-after", "2026-12-20"}, pia...)...)
	c.must(append([]string{"issue", "--name", "b"}, pia...)...)

	a, b := c.cert("a"), c.cert("b")
	if !a.NotBefore.Equal(time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)) || !a.NotAfter.Equal(time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("a: %v to %v", a.NotBefore, a.NotAfter)
	}
	if !b.NotBefore.Equal(clock) || !b.NotAfter.Equal(clock.AddDate(1, 0, 0)) {
		t.Errorf("default validity: %v to %v", b.NotBefore, b.NotAfter)
	}
}

func TestRevokeThenCRLListsTheSerial(t *testing.T) {
	c := newTool(t)
	c.must("init")
	c.must(append([]string{"issue", "--name", "alfa"}, pia...)...)
	serial := c.cert("alfa").SerialNumber.Text(16)

	c.must("revoke", "--serial", strings.ToUpper(serial))
	out := c.must("crl")

	if !strings.Contains(out, "number 1 with 1 revoked") {
		t.Fatalf("output = %q", out)
	}
	raw, _ := os.ReadFile(filepath.Join(c.dir, "crl.pem"))
	block, _ := pem.Decode(raw)
	crl, err := x509.ParseRevocationList(block.Bytes)
	if err != nil || len(crl.RevokedCertificateEntries) != 1 || crl.RevokedCertificateEntries[0].SerialNumber.Text(16) != serial {
		t.Fatalf("crl = %+v, %v", crl, err)
	}
	if !strings.Contains(c.must("crl"), "number 2") {
		t.Fatal("the CRL number did not advance")
	}
	if !strings.Contains(c.must("list"), "revoked") {
		t.Fatal("list does not show the revocation")
	}
}

func TestRevokingAnUnknownSerialIsRefused(t *testing.T) {
	c := newTool(t)
	c.must("init")

	if err := c.run("revoke", "--serial", "deadbeef"); !errors.Is(err, pki.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestListShowsTheStateOfEachCertificate(t *testing.T) {
	c := newTool(t)
	c.must("init")
	c.must(append([]string{"issue", "--name", "ok"}, pia...)...)
	c.must(append([]string{"issue", "--name", "old", "--not-before", "2020-01-01", "--not-after", "2021-01-01"}, pia...)...)
	c.must(append([]string{"issue", "--name", "soon", "--not-before", "2027-01-01", "--not-after", "2028-01-01"}, pia...)...)

	out := c.must("list")

	for _, want := range []string{"valid", "expired", "not yet valid", "pia", "Banco Alfa T001"} {
		if !strings.Contains(out, want) {
			t.Errorf("list lacks %q:\n%s", want, out)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	c := newTool(t)
	c.must("init")
	for name, args := range map[string][]string{
		"no command":            nil,
		"unknown command":       {"frobnicate"},
		"csr without name":      {"csr"},
		"csr with a path name":  {"csr", "--name", "../x"},
		"csr with a dot":        {"csr", "--name", "a.b"},
		"revoke without serial": {"revoke"},
		"sign with a bad time":  {"issue", "--name", "x", "--type", "pia", "--not-after", "tomorrow"},
		"unknown flag":          {"list", "--nope"},
	} {
		var err error
		if args == nil {
			err = Run(nil, &c.out, func() time.Time { return clock })
		} else {
			err = c.run(args...)
		}
		if !errors.Is(err, ErrUsage) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCommandsBeforeInitSayToRunInit(t *testing.T) {
	c := newTool(t)

	for _, args := range [][]string{{"list"}, {"crl"}, {"revoke", "--serial", "1"}, append([]string{"issue", "--name", "x"}, pia...)} {
		if err := c.run(args...); err == nil {
			t.Errorf("%v worked with no authority", args)
		}
	}
}

func TestHelpPrintsTheUsage(t *testing.T) {
	var out bytes.Buffer

	if err := Run([]string{"help"}, &out, time.Now); err != nil || !strings.Contains(out.String(), "pki <command>") {
		t.Fatalf("%v, %q", err, out.String())
	}
}
