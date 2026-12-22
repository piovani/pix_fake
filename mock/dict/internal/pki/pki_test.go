package pki

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func clientCert(t *testing.T, f *fixture, ispb, env string) issued {
	t.Helper()
	c := f.inter.client(t, ispb, env)
	f.sta.setActive(c)
	f.sta.setIPs(ispb, "127.0.0.1")
	return c
}

func TestHappyPath(t *testing.T) {
	f := newFixture(t, "t")
	c := clientCert(t, f, "99000001", "T")
	srv := f.start(t)

	status, body, err := f.get(srv, []tls.Certificate{c.tls()})
	if err != nil || status != http.StatusOK || body != "99000001" {
		t.Fatalf("got %d %q %v", status, body, err)
	}
}

func TestProductionEnvironmentInstance(t *testing.T) {
	f := newFixture(t, "p")
	c := clientCert(t, f, "99000001", "P")
	srv := f.start(t)

	if status, _, err := f.get(srv, []tls.Certificate{c.tls()}); err != nil || status != http.StatusOK {
		t.Fatalf("got %d %v", status, err)
	}
}

func TestTLSConfigIsTLS12WithTheRequiredSuite(t *testing.T) {
	f := newFixture(t, "t")
	cfg := f.guard.TLSConfig()

	if cfg.MinVersion != tls.VersionTLS12 || cfg.ClientAuth != tls.RequireAnyClientCert {
		t.Fatalf("min version %x client auth %v", cfg.MinVersion, cfg.ClientAuth)
	}
	found := false
	for _, s := range cfg.CipherSuites {
		found = found || s == tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256
	}
	if !found {
		t.Fatal("TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256 is missing")
	}
}

func TestTLS12IsAcceptedAndOlderVersionsAreNot(t *testing.T) {
	f := newFixture(t, "t")
	c := clientCert(t, f, "99000001", "T")
	srv := f.start(t)
	pool := x509.NewCertPool()
	pool.AddCert(f.root.cert)

	for _, tc := range []struct {
		name    string
		max     uint16
		refused bool
	}{
		{"TLS 1.2", tls.VersionTLS12, false},
		{"TLS 1.1", tls.VersionTLS11, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{
				RootCAs: pool, ServerName: "dict-h", Certificates: []tls.Certificate{c.tls()}, MinVersion: tls.VersionTLS10, MaxVersion: tc.max}}}
			resp, err := client.Get(srv.URL)
			if (err != nil) != tc.refused {
				t.Fatalf("error %v, refused expected %v", err, tc.refused)
			}
			if err == nil {
				resp.Body.Close()
			}
		})
	}
}

func TestRefusedHandshakes(t *testing.T) {
	f := newFixture(t, "t")
	good := clientCert(t, f, "99000001", "T")
	srv := f.start(t)

	otherInter := newRoot(t, "Another Root").intermediate(t, "AC Exemplo")
	clientUse := x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
	clientEKU := []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	piaSigner := f.inter.signer(t, "99000001")
	serverAuthOnly := f.inter.issue(t, leafSpec{ispb: "99000001", cn: "Banco T001", eku: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, usage: clientUse})
	noKeyEncipherment := f.inter.issue(t, leafSpec{ispb: "99000001", cn: "Banco T001", eku: clientEKU, usage: x509.KeyUsageDigitalSignature})
	expired := f.inter.issue(t, leafSpec{ispb: "99000001", cn: "Banco T001", eku: clientEKU, usage: clientUse,
		notBefore: testNow.Add(-72 * time.Hour), notAfter: testNow.Add(-time.Hour)})
	notYet := f.inter.issue(t, leafSpec{ispb: "99000001", cn: "Banco T001", eku: clientEKU, usage: clientUse,
		notBefore: testNow.Add(time.Hour), notAfter: testNow.Add(72 * time.Hour)})
	wrongEnv := f.inter.client(t, "99000001", "P")
	noEnv := f.inter.issue(t, leafSpec{ispb: "99000001", cn: "Banco", eku: clientEKU, usage: clientUse})
	noISPB := f.inter.issue(t, leafSpec{cn: "Banco T001", ous: []string{"SISBACEN-1"}, eku: clientEKU, usage: clientUse})
	twoISPBs := f.inter.issue(t, leafSpec{cn: "Banco T001", ous: []string{"ISPB-99000001", "ISPB-99000002"}, eku: clientEKU, usage: clientUse})
	wrongChain := otherInter.client(t, "99000001", "T")
	unknown := f.inter.client(t, "99000001", "T")
	f.sta.setActive(good, piaSigner, serverAuthOnly, noKeyEncipherment, expired, notYet, wrongEnv, noEnv, noISPB, twoISPBs, wrongChain)

	cases := []struct {
		name  string
		chain []tls.Certificate
	}{
		{"no certificate", nil},
		{"another root", []tls.Certificate{wrongChain.tls()}},
		{"a CERTPIA used as the client", []tls.Certificate{piaSigner.tls()}},
		{"server authentication only", []tls.Certificate{serverAuthOnly.tls()}},
		{"without key encipherment", []tls.Certificate{noKeyEncipherment.tls()}},
		{"expired", []tls.Certificate{expired.tls()}},
		{"not yet valid", []tls.Certificate{notYet.tls()}},
		{"wrong environment letter", []tls.Certificate{wrongEnv.tls()}},
		{"no environment letter", []tls.Certificate{noEnv.tls()}},
		{"no ISPB", []tls.Certificate{noISPB.tls()}},
		{"two ISPBs", []tls.Certificate{twoISPBs.tls()}},
		{"not in the STA list", []tls.Certificate{unknown.tls()}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f.clock.advance(time.Minute)
			if status, body, err := f.get(srv, tc.chain); err == nil {
				t.Fatalf("expected a refused handshake, got %d %q", status, body)
			}
		})
	}
}

func TestDeactivatedInTheSTAAfterTheRefreshInterval(t *testing.T) {
	f := newFixture(t, "t")
	c := clientCert(t, f, "99000001", "T")
	srv := f.start(t)
	if status, _, err := f.get(srv, []tls.Certificate{c.tls()}); err != nil || status != http.StatusOK {
		t.Fatalf("before: %d %v", status, err)
	}

	f.sta.setActive()
	f.clock.advance(time.Minute)

	if status, body, err := f.get(srv, []tls.Certificate{c.tls()}); err == nil {
		t.Fatalf("a deactivated certificate got %d %q", status, body)
	}
}

func TestListsAreCachedUntilTheRefreshInterval(t *testing.T) {
	f := newFixture(t, "t")
	c := clientCert(t, f, "99000001", "T")
	srv := f.start(t)

	for range 3 {
		if _, _, err := f.get(srv, []tls.Certificate{c.tls()}); err != nil {
			t.Fatal(err)
		}
	}
	if zip, ip := f.sta.hits(); zip != 1 || ip != 1 {
		t.Fatalf("expected one fetch of each, got %d and %d", zip, ip)
	}

	f.clock.advance(time.Minute)
	if _, _, err := f.get(srv, []tls.Certificate{c.tls()}); err != nil {
		t.Fatal(err)
	}
	if zip, ip := f.sta.hits(); zip != 2 || ip != 2 {
		t.Fatalf("expected a refresh of each, got %d and %d", zip, ip)
	}
}

func TestUnknownCertificateForcesARefreshOnlyAfterTheFloor(t *testing.T) {
	f := newFixture(t, "t")
	first := clientCert(t, f, "99000001", "T")
	srv := f.start(t)
	if _, _, err := f.get(srv, []tls.Certificate{first.tls()}); err != nil {
		t.Fatal(err)
	}

	second := f.inter.client(t, "99000001", "T")
	f.sta.setActive(first, second)
	if _, _, err := f.get(srv, []tls.Certificate{second.tls()}); err == nil {
		t.Fatal("a new certificate inside the floor must not trigger a fetch")
	}
	if zip, _ := f.sta.hits(); zip != 1 {
		t.Fatalf("fetched %d times inside the floor", zip)
	}

	f.clock.advance(6 * time.Second)
	if status, _, err := f.get(srv, []tls.Certificate{second.tls()}); err != nil || status != http.StatusOK {
		t.Fatalf("after the floor: %d %v", status, err)
	}
	if zip, _ := f.sta.hits(); zip != 2 {
		t.Fatalf("expected one forced refresh, got %d fetches", zip)
	}
}

func TestSTADownKeepsTheLastListAndDeniesWithoutOne(t *testing.T) {
	f := newFixture(t, "t")
	c := clientCert(t, f, "99000001", "T")
	srv := f.start(t)
	f.sta.fail(true, false)
	if _, _, err := f.get(srv, []tls.Certificate{c.tls()}); err == nil {
		t.Fatal("no list was ever loaded, the certificate must be refused")
	}

	f.sta.fail(false, false)
	f.clock.advance(time.Minute)
	if status, _, err := f.get(srv, []tls.Certificate{c.tls()}); err != nil || status != http.StatusOK {
		t.Fatalf("after recovery: %d %v", status, err)
	}

	f.sta.fail(true, false)
	f.clock.advance(time.Minute)
	if status, _, err := f.get(srv, []tls.Certificate{c.tls()}); err != nil || status != http.StatusOK {
		t.Fatalf("a stale list must still be used: %d %v", status, err)
	}
}

func TestSourceIP(t *testing.T) {
	cases := []struct {
		name string
		ips  []string
		want int
	}{
		{"the address is listed", []string{"127.0.0.1"}, http.StatusOK},
		{"a range holds the address", []string{"10.0.0.0/8", "127.0.0.0/8"}, http.StatusOK},
		{"another address", []string{"10.1.1.1"}, http.StatusForbidden},
		{"another range", []string{"10.0.0.0/8"}, http.StatusForbidden},
		{"no list at all", nil, http.StatusForbidden},
		{"an unparsable entry is ignored", []string{"nonsense"}, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, "t")
			c := f.inter.client(t, "99000001", "T")
			f.sta.setActive(c)
			f.sta.setIPs("99000001", tc.ips...)
			srv := f.start(t)

			status, _, err := f.get(srv, []tls.Certificate{c.tls()})
			if err != nil || status != tc.want {
				t.Fatalf("got %d %v, want %d", status, err, tc.want)
			}
		})
	}
}

func TestIPListIsPerParticipantAndSentWithTheToken(t *testing.T) {
	f := newFixture(t, "t")
	c := f.inter.client(t, "99000001", "T")
	f.sta.setActive(c)
	f.sta.setIPs("99000002", "127.0.0.1")
	srv := f.start(t)

	if status, _, _ := f.get(srv, []tls.Certificate{c.tls()}); status != http.StatusForbidden {
		t.Fatalf("another participant's list must not apply, got %d", status)
	}
	if got := f.sta.auth(); got != "Bearer tok" {
		t.Fatalf("authorization %q", got)
	}
}

func TestIPListRefreshedWhenAddressIsNotAllowedAfterTheFloor(t *testing.T) {
	f := newFixture(t, "t")
	c := f.inter.client(t, "99000001", "T")
	f.sta.setActive(c)
	srv := f.start(t)
	if status, _, _ := f.get(srv, []tls.Certificate{c.tls()}); status != http.StatusForbidden {
		t.Fatalf("got %d", status)
	}

	f.sta.setIPs("99000001", "127.0.0.1")
	if status, _, _ := f.get(srv, []tls.Certificate{c.tls()}); status != http.StatusForbidden {
		t.Fatalf("inside the floor the list must not be fetched again, got %d", status)
	}
	f.clock.advance(6 * time.Second)
	if status, _, _ := f.get(srv, []tls.Certificate{c.tls()}); status != http.StatusOK {
		t.Fatalf("after the floor got %d", status)
	}
}

func TestIPListUnavailableDenies(t *testing.T) {
	f := newFixture(t, "t")
	c := clientCert(t, f, "99000001", "T")
	f.sta.fail(false, true)
	srv := f.start(t)

	if status, _, _ := f.get(srv, []tls.Certificate{c.tls()}); status != http.StatusForbidden {
		t.Fatalf("got %d", status)
	}
}

func TestAuthorizeWithoutTLS(t *testing.T) {
	f := newFixture(t, "t")
	r := httptest.NewRequest(http.MethodGet, "/", nil)

	if _, err := f.guard.Authorize(r); err != ErrNoCertificate {
		t.Fatalf("got %v", err)
	}
}

func TestAuthorizeWithACertificateWithoutISPB(t *testing.T) {
	f := newFixture(t, "t")
	c := f.inter.issue(t, leafSpec{cn: "x", ous: []string{"SISBACEN-1"}})
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{c.cert}}

	if _, err := f.guard.Authorize(r); err == nil {
		t.Fatal("expected an error")
	}
}

func TestAuthorizeRejectsABadRemoteAddress(t *testing.T) {
	f := newFixture(t, "t")
	c := clientCert(t, f, "99000001", "T")
	for _, addr := range []string{"nonsense", "not-an-ip:1"} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = addr
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{c.cert}}
		if _, err := f.guard.Authorize(r); err != ErrIPNotAllowed {
			t.Fatalf("%q: got %v", addr, err)
		}
	}
}

func TestAuthorizeMapsIPv4InIPv6(t *testing.T) {
	f := newFixture(t, "t")
	c := clientCert(t, f, "99000001", "T")
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "[::ffff:127.0.0.1]:5555"
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{c.cert}}

	ispb, err := f.guard.Authorize(r)
	if err != nil || ispb != "99000001" {
		t.Fatalf("got %q %v", ispb, err)
	}
}

func TestISPB(t *testing.T) {
	root := newRoot(t, "r")
	cases := []struct {
		name string
		ous  []string
		want string
		fail bool
	}{
		{"one", []string{"ISPB-99000001", "SISBACEN-5"}, "99000001", false},
		{"none", []string{"SISBACEN-5"}, "", true},
		{"too short", []string{"ISPB-123"}, "", true},
		{"two", []string{"ISPB-99000001", "ISPB-99000002"}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := root.issue(t, leafSpec{cn: "x", ous: tc.ous})
			got, err := ISPB(c.cert)
			if got != tc.want || (err != nil) != tc.fail {
				t.Fatalf("got %q %v", got, err)
			}
		})
	}
}

func TestNewValidatesItsInput(t *testing.T) {
	f := newFixture(t, "t")
	base := Config{Root: filepath.Join(f.dir, "root.pem"), Intermediate: filepath.Join(f.dir, "intermediate.pem"),
		ServerCert: filepath.Join(f.dir, "server.pem"), ServerKey: filepath.Join(f.dir, "server.key"), STAURL: f.sta.URL, Env: "t"}
	garbage := filepath.Join(f.dir, "garbage.pem")
	badCert := filepath.Join(f.dir, "bad.pem")
	if err := os.WriteFile(garbage, []byte("not pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badCert, []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		change func(*Config)
		want   string
	}{
		{"environment", func(c *Config) { c.Env = "x" }, "environment"},
		{"STA URL", func(c *Config) { c.STAURL = "" }, "STA URL"},
		{"missing root", func(c *Config) { c.Root = filepath.Join(f.dir, "none.pem") }, "no such file"},
		{"garbage root", func(c *Config) { c.Root = garbage }, "no certificate"},
		{"unparsable root", func(c *Config) { c.Root = badCert }, "pki:"},
		{"only an intermediate", func(c *Config) { c.Root = c.Intermediate }, "no root"},
		{"no root path", func(c *Config) { c.Root, c.Intermediate = "", "" }, "no root"},
		{"missing server key", func(c *Config) { c.ServerKey = filepath.Join(f.dir, "none.key") }, "server certificate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			tc.change(&cfg)
			_, err := New(cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestNewAcceptsABundleAndDefaultsTheClockAndClient(t *testing.T) {
	f := newFixture(t, "t")
	bundle := filepath.Join(f.dir, "bundle.pem")
	writePEM(t, bundle, pemOf(f.root.cert), pemOf(f.inter.cert))
	g, err := New(Config{Root: bundle, ServerCert: filepath.Join(f.dir, "server.pem"), ServerKey: filepath.Join(f.dir, "server.key"),
		STAURL: f.sta.URL, STAToken: "tok", Env: "t", Refresh: time.Minute,
		SignCert: filepath.Join(f.dir, "bc-sign.pem"), SignKey: filepath.Join(f.dir, "bc-sign.key")})
	if err != nil {
		t.Fatal(err)
	}
	if g.now == nil || g.client == nil {
		t.Fatal("the clock and the client must have defaults")
	}
	c := f.inter.client(t, "99000001", "T")
	f.sta.setActive(c)
	f.sta.setIPs("99000001", "127.0.0.1")
	f.guard = g
	g.now = func() time.Time { return testNow }
	srv := f.start(t)

	if status, _, err := f.get(srv, []tls.Certificate{c.tls()}); err != nil || status != http.StatusOK {
		t.Fatalf("got %d %v", status, err)
	}
}
