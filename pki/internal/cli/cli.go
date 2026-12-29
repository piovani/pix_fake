package cli

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"pixfake/pki/internal/pki"
)

var ErrUsage = errors.New("usage")

const usage = `pki <command> [flags]

  init     make the simulated root and the "AC Exemplo" intermediate
  csr      make a new RSA 2048 key and a PKCS#10 request (the key stays in keys/)
  sign     the authority issues a certificate from the request made by "csr --name"
  issue    csr and sign in one step
  revoke   mark a serial as revoked
  crl      write the list of revoked serials, signed by the intermediate
  list     show what was issued

Every command takes --dir (default .pki). sign and issue take --name and --type (pic, pia, qrc, jws, bc-channel, bc-sign, cli),
--ispb, --sisbacen, --env (p or t, default t), --legal-name, --control, --host (qrc, bc-channel), --principal (cli), --not-before and
--not-after (RFC 3339 or YYYY-MM-DD).`

type app struct {
	dir string
	out io.Writer
	now func() time.Time
}

func Run(args []string, out io.Writer, now func() time.Time) error {
	if len(args) == 0 {
		return fmt.Errorf("%w\n%s", ErrUsage, usage)
	}
	a := &app{out: out, now: now}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "init":
		return a.init(rest)
	case "csr":
		return a.csr(rest)
	case "sign":
		return a.sign(rest, false)
	case "issue":
		return a.sign(rest, true)
	case "revoke":
		return a.revoke(rest)
	case "crl":
		return a.crl(rest)
	case "list":
		return a.list(rest)
	case "-h", "--help", "help":
		fmt.Fprintln(out, usage)
		return nil
	}
	return fmt.Errorf("%w: unknown command %q\n%s", ErrUsage, cmd, usage)
}

func (a *app) flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&a.dir, "dir", ".pki", "")
	return fs
}

func (a *app) path(parts ...string) string {
	return filepath.Join(append([]string{a.dir}, parts...)...)
}

func writePEM(path, kind string, der []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), mode)
}

func readPEM(path, kind string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != kind {
		return nil, fmt.Errorf("%s: no %s block", path, kind)
	}
	return block.Bytes, nil
}

func (a *app) writeKey(path string, key *rsa.PrivateKey) error {
	return writePEM(path, "PRIVATE KEY", mustPKCS8(key), 0o600)
}

func mustPKCS8(key *rsa.PrivateKey) []byte {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		panic(err)
	}
	return der
}

func (a *app) loadAuthority(name string) (*pki.Authority, error) {
	certDER, err := readPEM(a.path(name+".pem"), "CERTIFICATE")
	if err != nil {
		return nil, err
	}
	keyDER, err := readPEM(a.path(name+".key"), "PRIVATE KEY")
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, err
	}
	k, err := x509.ParsePKCS8PrivateKey(keyDER)
	if err != nil {
		return nil, err
	}
	key, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("%s: not an RSA key", name)
	}
	return &pki.Authority{Cert: cert, Key: key}, nil
}

func (a *app) loadRegistry() (*pki.Registry, error) {
	raw, err := os.ReadFile(a.path("registry.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s has no registry: run `pki init` first", a.dir)
	}
	if err != nil {
		return nil, err
	}
	reg := pki.NewRegistry()
	if err := json.Unmarshal(raw, reg); err != nil {
		return nil, err
	}
	return reg, nil
}

func (a *app) saveRegistry(reg *pki.Registry) error {
	raw, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(a.path("registry.json"), raw, 0o644)
}

func (a *app) init(args []string) error {
	fs := a.flags("init")
	force := fs.Bool("force", false, "")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", ErrUsage, err)
	}
	if _, err := os.Stat(a.path("root.pem")); err == nil && !*force {
		return fmt.Errorf("%s already has an authority; --force starts over", a.dir)
	}
	if *force {
		if err := os.RemoveAll(a.dir); err != nil {
			return err
		}
	}
	now := a.now()
	root, err := pki.NewRoot(now)
	if err != nil {
		return err
	}
	ca, err := pki.NewIntermediate(root, now)
	if err != nil {
		return err
	}
	for name, auth := range map[string]*pki.Authority{"root": root, "intermediate": ca} {
		if err := writePEM(a.path(name+".pem"), "CERTIFICATE", auth.Cert.Raw, 0o644); err != nil {
			return err
		}
		if err := a.writeKey(a.path(name+".key"), auth.Key); err != nil {
			return err
		}
	}
	if err := a.saveRegistry(pki.NewRegistry()); err != nil {
		return err
	}
	fmt.Fprintf(a.out, "root %s, intermediate %s written to %s\n", root.Cert.Subject.CommonName, ca.Cert.Subject.CommonName, a.dir)
	return nil
}

func (a *app) newRequest(name string) (*rsa.PrivateKey, []byte, error) {
	if _, err := os.Stat(a.path("keys", name+".key")); err == nil {
		return nil, nil, fmt.Errorf("a key named %s exists: a new key goes with each certificate, pick another name", name)
	}
	key, err := pki.NewKey()
	if err != nil {
		return nil, nil, err
	}
	der, err := pki.NewCSR(key, name)
	return key, der, err
}

func (a *app) storeRequest(name string, key *rsa.PrivateKey, der []byte) error {
	if err := a.writeKey(a.path("keys", name+".key"), key); err != nil {
		return err
	}
	return writePEM(a.path("csr", name+".csr"), "CERTIFICATE REQUEST", der, 0o644)
}

func (a *app) csr(args []string) error {
	fs := a.flags("csr")
	name := fs.String("name", "", "")
	if err := fs.Parse(args); err != nil || *name == "" {
		return fmt.Errorf("%w: csr needs --name", ErrUsage)
	}
	if err := safeName(*name); err != nil {
		return err
	}
	key, der, err := a.newRequest(*name)
	if err != nil {
		return err
	}
	if err := a.storeRequest(*name, key, der); err != nil {
		return err
	}
	fmt.Fprintf(a.out, "key keys/%s.key and request csr/%s.csr written\n", *name, *name)
	return nil
}

func safeName(name string) error {
	if name == "" || strings.ContainsAny(name, `/\.`) {
		return fmt.Errorf("%w: a name has no slash or dot: %q", ErrUsage, name)
	}
	return nil
}

func parseTime(s string, fallback time.Time) (time.Time, error) {
	if s == "" {
		return fallback, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%w: time %q is RFC 3339 or YYYY-MM-DD", ErrUsage, s)
}

func (a *app) sign(args []string, makeCSR bool) error {
	cmd := "sign"
	if makeCSR {
		cmd = "issue"
	}
	fs := a.flags(cmd)
	var o pki.Options
	var typ, env, nb, na string
	name := fs.String("name", "", "")
	fs.StringVar(&typ, "type", "", "")
	fs.StringVar(&o.ISPB, "ispb", "", "")
	fs.StringVar(&o.Sisbacen, "sisbacen", "", "")
	fs.StringVar(&env, "env", "t", "")
	fs.StringVar(&o.Name, "legal-name", "", "")
	fs.IntVar(&o.Control, "control", 1, "")
	fs.StringVar(&o.Host, "host", "", "")
	fs.StringVar(&o.Principal, "principal", "", "")
	fs.StringVar(&nb, "not-before", "", "")
	fs.StringVar(&na, "not-after", "", "")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", ErrUsage, err)
	}
	if err := safeName(*name); err != nil {
		return err
	}
	now := a.now()
	var err error
	if o.NotBefore, err = parseTime(nb, now); err != nil {
		return err
	}
	if o.NotAfter, err = parseTime(na, o.NotBefore.AddDate(1, 0, 0)); err != nil {
		return err
	}
	o.Purpose, o.Env = pki.Purpose(typ), pki.Env(env)

	ca, err := a.loadAuthority("intermediate")
	if err != nil {
		return err
	}
	reg, err := a.loadRegistry()
	if err != nil {
		return err
	}
	var key *rsa.PrivateKey
	var csr []byte
	if makeCSR {
		if key, csr, err = a.newRequest(*name); err != nil {
			return err
		}
	} else if csr, err = readPEM(a.path("csr", *name+".csr"), "CERTIFICATE REQUEST"); err != nil {
		return err
	}
	der, err := pki.Issue(ca, reg, csr, o)
	if err != nil {
		return err
	}
	if makeCSR {
		if err := a.storeRequest(*name, key, csr); err != nil {
			return err
		}
	}
	if err := writePEM(a.path("certs", *name+".pem"), "CERTIFICATE", der, 0o644); err != nil {
		return err
	}
	if err := a.saveRegistry(reg); err != nil {
		return err
	}
	cert, _ := x509.ParseCertificate(der)
	fmt.Fprintf(a.out, "certs/%s.pem serial %s %s\n", *name, cert.SerialNumber.Text(16), cert.Subject)
	return nil
}

func (a *app) revoke(args []string) error {
	fs := a.flags("revoke")
	serial := fs.String("serial", "", "")
	if err := fs.Parse(args); err != nil || *serial == "" {
		return fmt.Errorf("%w: revoke needs --serial (hex)", ErrUsage)
	}
	reg, err := a.loadRegistry()
	if err != nil {
		return err
	}
	if err := pki.Revoke(reg, strings.ToLower(*serial)); err != nil {
		return err
	}
	return a.saveRegistry(reg)
}

func (a *app) crl(args []string) error {
	fs := a.flags("crl")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", ErrUsage, err)
	}
	ca, err := a.loadAuthority("intermediate")
	if err != nil {
		return err
	}
	reg, err := a.loadRegistry()
	if err != nil {
		return err
	}
	reg.CRLNumber++
	der, err := pki.NewCRL(ca, reg, a.now(), reg.CRLNumber)
	if err != nil {
		return err
	}
	if err := writePEM(a.path("crl.pem"), "X509 CRL", der, 0o644); err != nil {
		return err
	}
	if err := a.saveRegistry(reg); err != nil {
		return err
	}
	fmt.Fprintf(a.out, "crl.pem number %d with %d revoked\n", reg.CRLNumber, len(reg.Revoked))
	return nil
}

func (a *app) list(args []string) error {
	fs := a.flags("list")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", ErrUsage, err)
	}
	reg, err := a.loadRegistry()
	if err != nil {
		return err
	}
	revoked := map[string]bool{}
	for _, s := range reg.Revoked {
		revoked[s] = true
	}
	now := a.now()
	w := tabwriter.NewWriter(a.out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "SERIAL\tTYPE\tSTATE\tNOT AFTER\tSUBJECT")
	for _, r := range reg.Issued {
		state := "valid"
		switch {
		case revoked[r.Serial]:
			state = "revoked"
		case now.After(r.NotAfter):
			state = "expired"
		case now.Before(r.NotBefore):
			state = "not yet valid"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Serial, r.Purpose, state, r.NotAfter.Format("2006-01-02"), r.Subject)
	}
	return w.Flush()
}
