package identity

import (
	"crypto/tls"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/identity/identitytest"
)

const (
	ana = "0a1b2c3d-0001-4000-8000-000000000001"
)

var (
	customer = identitytest.Principal{Kind: "customer", ID: ana}
	operator = identitytest.Principal{Kind: "operator", ID: "simulator"}
)

type result struct {
	p   Principal
	err error
}

// connect runs one handshake against a server that uses v and returns what the server concluded: that is where the
// client certificate is judged (with TLS 1.3 the client may see success first).
func connect(t *testing.T, v *Verifier, chain *identitytest.Chain, client *tls.Config) result {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	done := make(chan result, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			done <- result{err: err}
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		tc := tls.Server(conn, v.TLSConfig())
		if err := tc.Handshake(); err != nil {
			done <- result{err: err}
			return
		}
		p, err := v.Principal(tc.ConnectionState())
		done <- result{p: p, err: err}
	}()
	client.RootCAs, client.ServerName = chain.RootPool(), "wallet-h"
	raw, err := net.DialTimeout("tcp", ln.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	raw.SetDeadline(time.Now().Add(5 * time.Second))
	tc := tls.Client(raw, client)
	if tc.Handshake() == nil {
		tc.Read(make([]byte, 1)) // the alert of a refused certificate arrives here
	}
	return <-done
}

func newVerifier(t *testing.T, chain *identitytest.Chain, env string) *Verifier {
	t.Helper()
	cert, key := chain.ServerPair()
	v, err := NewVerifier(Config{RootsFile: chain.Roots(), CertFile: cert, KeyFile: key, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestAValidCertificateGivesItsPrincipal(t *testing.T) {
	chain := identitytest.New(t)
	v := newVerifier(t, chain, "t")
	for want, p := range map[Principal]identitytest.Principal{
		{Customer, ana}:         customer,
		{Operator, "simulator"}: operator,
	} {
		got := connect(t, v, chain, &tls.Config{Certificates: []tls.Certificate{chain.Client(p)}})

		if got.err != nil || got.p != want {
			t.Errorf("%v: principal = %v, error = %v; want %v", p, got.p, got.err, want)
		}
	}
}

func TestACertificateTheWalletShouldNotTrustIsRefusedAtTheHandshake(t *testing.T) {
	chain := identitytest.New(t)
	other := identitytest.New(t)
	v := newVerifier(t, chain, "t")
	for name, cfg := range map[string]*tls.Config{
		"no certificate":                      {},
		"a certificate of another CA":         {Certificates: []tls.Certificate{other.Client(customer)}},
		"an expired certificate":              {Certificates: []tls.Certificate{chain.Client(customer, identitytest.Expired())}},
		"the other environment":               {Certificates: []tls.Certificate{chain.Client(customer, identitytest.Production())}},
		"a participant's channel certificate": {Certificates: []tls.Certificate{chain.Client(customer, identitytest.AsParticipant())}},
		"a server certificate":                {Certificates: []tls.Certificate{chain.Client(customer, identitytest.AsServer())}},
		"a bad SAN grammar":                   {Certificates: []tls.Certificate{chain.Client(customer, identitytest.WithURI("urn:pixfake:customer:not-a-uuid"))}},
		"a SAN that is not a URN":             {Certificates: []tls.Certificate{chain.Client(customer, identitytest.WithURI("https://example.com/x"))}},
		"TLS 1.1":                             {Certificates: []tls.Certificate{chain.Client(customer)}, MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11},
	} {
		got := connect(t, v, chain, cfg)

		if got.err == nil || got.p != (Principal{}) {
			t.Errorf("%s: principal = %v, error = %v; want a refusal and no principal", name, got.p, got.err)
		}
	}
}

func TestAPlainTextClientNeverGetsAPrincipal(t *testing.T) {
	chain := identitytest.New(t)
	v := newVerifier(t, chain, "t")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	done := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		done <- tls.Server(conn, v.TLSConfig()).Handshake()
	}()
	raw, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	raw.Write([]byte("GET / HTTP/1.1\r\nHost: wallet-h\r\n\r\n"))

	if err := <-done; err == nil {
		t.Fatal("a plain-text request completed a TLS handshake")
	}
}

func TestAProductionWalletRefusesAHomologationCertificate(t *testing.T) {
	chain := identitytest.New(t)
	v := newVerifier(t, chain, "p")

	got := connect(t, v, chain, &tls.Config{Certificates: []tls.Certificate{chain.Client(customer)}})

	if got.err == nil {
		t.Fatalf("principal = %v; want a refusal", got.p)
	}
}

func TestAVerifierNeedsItsFilesAndAKnownEnvironment(t *testing.T) {
	chain := identitytest.New(t)
	cert, key := chain.ServerPair()
	good := Config{RootsFile: chain.Roots(), CertFile: cert, KeyFile: key, Env: "t"}
	for name, mutate := range map[string]func(*Config){
		"no roots file":  func(c *Config) { c.RootsFile = "/no/such/root.pem" },
		"no certificate": func(c *Config) { c.CertFile = "/no/such/cert.pem" },
		"no key":         func(c *Config) { c.KeyFile = "/no/such/key.pem" },
		"an unknown env": func(c *Config) { c.Env = "x" },
		"roots with no cert": func(c *Config) {
			f := t.TempDir() + "/empty.pem"
			os.WriteFile(f, []byte("not a pem"), 0o600)
			c.RootsFile = f
		},
	} {
		cfg := good
		mutate(&cfg)
		if _, err := NewVerifier(cfg); err == nil {
			t.Errorf("%s: NewVerifier accepted %+v", name, cfg)
		}
	}
	if _, err := NewVerifier(good); err != nil {
		t.Fatalf("the good config: %v", err)
	}
}

func TestEveryRefusalReadsTheSame(t *testing.T) {
	chain := identitytest.New(t)
	v := newVerifier(t, chain, "t")
	_, err1 := v.Principal(tls.ConnectionState{})
	other := identitytest.New(t)
	got := connect(t, v, chain, &tls.Config{Certificates: []tls.Certificate{other.Client(customer)}})

	if err1 == nil || got.err == nil {
		t.Fatalf("errors: %v, %v", err1, got.err)
	}
	if strings.Contains(got.err.Error(), ana) {
		t.Errorf("the refusal %q names the customer", got.err)
	}
}
