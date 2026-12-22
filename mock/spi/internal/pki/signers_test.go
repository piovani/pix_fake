package pki

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

func TestSignersSignWhatTheGuardAccepts(t *testing.T) {
	f := newFixture(t, "t")
	c := f.inter.signer(t, "99000002")
	f.sta.setActive(c)
	dir := t.TempDir()
	for _, d := range []string{"certs", "keys"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	der, err := x509.MarshalPKCS8PrivateKey(c.key)
	if err != nil {
		t.Fatal(err)
	}
	writePEM(t, filepath.Join(dir, "certs", "alfa-pia.pem"), c.pem())
	writePEM(t, filepath.Join(dir, "keys", "alfa-pia.key"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	sign := Signers(dir, map[string]string{"99000002": "alfa-pia"}, nil, nil, "")
	out, err := sign("99000002", []byte(unsigned))
	if err != nil {
		t.Fatal(err)
	}

	if err := f.guard.VerifyMessage("99000002", out); err != nil {
		t.Fatal(err)
	}
	if _, err := sign("99000003", []byte(unsigned)); err == nil {
		t.Fatal("signed for a participant it has no key for")
	}
}
