package channel

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"

	"pixfake/wallet/internal/xmldsig"
)

const unsigned = `<Envelope xmlns="urn:x"><AppHdr><Sgntr></Sgntr></AppHdr><Document><A>1</A></Document></Envelope>`

func writeSigningPair(t *testing.T, certFile, keyFile string) *x509.Certificate {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial.Add(1)), Subject: pkix.Name{CommonName: "Wallet T001"},
		NotBefore: epoch, NotAfter: epoch.AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for path, block := range map[string]*pem.Block{certFile: {Type: "CERTIFICATE", Bytes: der}, keyFile: {Type: "PRIVATE KEY", Bytes: pkcs8}} {
		if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestSignerUsesThePairThatIsOnDiskNow(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "pia.pem"), filepath.Join(dir, "pia.key")
	writeSigningPair(t, certFile, keyFile)
	sign, err := NewSigner(certFile, keyFile, xmldsig.SPI)
	if err != nil {
		t.Fatal(err)
	}
	renewed := writeSigningPair(t, certFile, keyFile)

	out, err := sign([]byte(unsigned))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := xmldsig.Verify(out, xmldsig.SPI, func(_ string, n *big.Int) (*x509.Certificate, bool) {
		return renewed, n.Cmp(renewed.SerialNumber) == 0
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSignerRefusesToStartWithoutAUsablePair(t *testing.T) {
	w := newWorld(t)
	for name, files := range map[string][2]string{
		"missing":  {filepath.Join(w.dir, "nope.pem"), filepath.Join(w.dir, "nope.key")},
		"not RSA":  {w.certFile, w.keyFile},
		"no paths": {"", ""},
	} {
		if _, err := NewSigner(files[0], files[1], xmldsig.SPI); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
