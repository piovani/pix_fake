package sta_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"pixfake/mock/sta/internal/memstore"
	"pixfake/mock/sta/internal/sta"
	"pixfake/mock/sta/internal/testpki"
)

func writePEM(t *testing.T, name string, data ...[]byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, joinBytes(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func joinBytes(parts [][]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func TestLoadCAsFromTwoFilesAndFromABundle(t *testing.T) {
	p := testpki.New(t)
	root := writePEM(t, "root.pem", testpki.PEMOf(p.Root))
	inter := writePEM(t, "intermediate.pem", testpki.PEMOf(p.Inter))
	bundle := writePEM(t, "bundle.pem", testpki.PEMOf(p.Root), testpki.PEMOf(p.Inter))

	for name, paths := range map[string][]string{"two files": {root, inter}, "one bundle": {bundle}, "empty path skipped": {bundle, ""}} {
		t.Run(name, func(t *testing.T) {
			cas, err := sta.LoadCAs(paths...)
			if err != nil || len(cas) != 2 {
				t.Fatalf("cas = %d, %v", len(cas), err)
			}
			svc, err := sta.New(memstore.New(), sta.Config{Env: "t", CAs: cas}, func() time.Time { return testpki.T0 })
			if err != nil {
				t.Fatal(err)
			}
			res, err := svc.Upload(ctx, sta.CodeChannel, p.Issue(testpki.Spec{Kind: testpki.Channel}).PEM)
			if err != nil || res.Message != sta.MessageActivated {
				t.Fatalf("upload against the loaded authorities = %+v, %v", res, err)
			}
		})
	}
}

func TestLoadCAsErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := sta.LoadCAs(filepath.Join(dir, "missing.pem")); err == nil {
		t.Fatal("a missing file was accepted")
	}
	if _, err := sta.LoadCAs(writePEM(t, "empty.pem", []byte("not a certificate"))); err == nil {
		t.Fatal("a file without certificates was accepted")
	}
	broken := writePEM(t, "broken.pem", []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"))
	if _, err := sta.LoadCAs(broken); err == nil {
		t.Fatal("a corrupt certificate was accepted")
	}
}
