package channel

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var epoch = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

var serial atomic.Int64

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func newRoot(t *testing.T) authority {
	t.Helper()
	k := newKey(t)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial.Add(1)), Subject: pkix.Name{CommonName: "Simulated Root", Organization: []string{"SIMULATED - NOT ICP-BRASIL"}},
		NotBefore: epoch.Add(-24 * time.Hour), NotAfter: epoch.AddDate(10, 0, 0), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return authority{c, k}
}

func (a authority) intermediate(t *testing.T) authority {
	t.Helper()
	k := newKey(t)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial.Add(1)), Subject: pkix.Name{CommonName: "AC Exemplo", OrganizationalUnit: []string{"CSPB-0"}},
		NotBefore: epoch.Add(-24 * time.Hour), NotAfter: epoch.AddDate(5, 0, 0), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.cert, &k.PublicKey, a.key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return authority{c, k}
}

type leafOptions struct {
	host      string
	client    bool
	notBefore time.Time
	notAfter  time.Time
}

func (a authority) leaf(t *testing.T, o leafOptions) (tls.Certificate, *x509.Certificate) {
	t.Helper()
	if o.notBefore.IsZero() {
		o.notBefore = epoch.Add(-time.Hour)
	}
	if o.notAfter.IsZero() {
		o.notAfter = epoch.AddDate(1, 0, 0)
	}
	k := newKey(t)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial.Add(1)), Subject: pkix.Name{CommonName: "leaf", OrganizationalUnit: []string{"ISPB-99000001"}},
		NotBefore: o.notBefore, NotAfter: o.notAfter, KeyUsage: x509.KeyUsageDigitalSignature}
	if o.client {
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	} else {
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	}
	if o.host != "" {
		tmpl.DNSNames = []string{o.host}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.cert, &k.PublicKey, a.key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return tls.Certificate{Certificate: [][]byte{der, a.cert.Raw}, PrivateKey: k, Leaf: c}, c
}

func writePair(t *testing.T, dir string, pair tls.Certificate) (certPath, keyPath string) {
	t.Helper()
	certPath, keyPath = filepath.Join(dir, "client.pem"), filepath.Join(dir, "client.key")
	var chain []byte
	for _, der := range pair.Certificate {
		chain = append(chain, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certPath, chain, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func writeRoots(t *testing.T, path string, certs ...*x509.Certificate) {
	t.Helper()
	var b []byte
	for _, c := range certs {
		b = append(b, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})...)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

type world struct {
	t        *testing.T
	root     authority
	ca       authority
	dir      string
	roots    string
	clientC  tls.Certificate
	certFile string
	keyFile  string
	clock    *clock
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, root: newRoot(t), dir: t.TempDir(), clock: &clock{t: epoch}}
	w.ca = w.root.intermediate(t)
	w.roots = filepath.Join(w.dir, "roots.pem")
	writeRoots(t, w.roots, w.root.cert, w.ca.cert)
	w.clientC, _ = w.ca.leaf(t, leafOptions{client: true})
	w.certFile, w.keyFile = writePair(t, w.dir, w.clientC)
	return w
}

func (w *world) channel(active func() [][]byte) *Channel {
	w.t.Helper()
	c, err := New(Config{CertFile: w.certFile, KeyFile: w.keyFile, RootsFile: w.roots, Now: w.clock.Now, MinReload: time.Minute, Active: active})
	if err != nil {
		w.t.Fatal(err)
	}
	return c
}

type server struct {
	*httptest.Server
	seen chan *x509.Certificate
}

func startServer(t *testing.T, pair tls.Certificate) *server {
	t.Helper()
	s := &server{seen: make(chan *x509.Certificate, 16)}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TLS.PeerCertificates) > 0 {
			s.seen <- r.TLS.PeerCertificates[0]
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	s.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAnyClientCert, MinVersion: tls.VersionTLS12}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func get(c *Channel, host, url string) error {
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: c.TLSConfig(host)}, Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func TestTheClientPresentsItsCertificateAndAcceptsAServerOfTheChain(t *testing.T) {
	w := newWorld(t)
	pair, _ := w.ca.leaf(t, leafOptions{host: "dict"})
	s := startServer(t, pair)

	if err := get(w.channel(nil), "dict", s.URL); err != nil {
		t.Fatal(err)
	}

	if got := <-s.seen; got.SerialNumber.Cmp(w.clientC.Leaf.SerialNumber) != 0 {
		t.Fatalf("the server saw serial %v, want %v", got.SerialNumber, w.clientC.Leaf.SerialNumber)
	}
}

func TestTheConfiguredServerNameWinsOverTheHostOfTheURL(t *testing.T) {
	w := newWorld(t)
	pair, _ := w.ca.leaf(t, leafOptions{host: "bacen.example"})
	s := startServer(t, pair)
	c, err := New(Config{CertFile: w.certFile, KeyFile: w.keyFile, RootsFile: w.roots, ServerName: "bacen.example", Now: w.clock.Now})
	if err != nil {
		t.Fatal(err)
	}

	if err := get(c, "somewhere-else", s.URL); err != nil {
		t.Fatal(err)
	}
}

func TestAServerThatIsNotTheExpectedHostIsRefused(t *testing.T) {
	w := newWorld(t)
	pair, _ := w.ca.leaf(t, leafOptions{host: "spi"})
	s := startServer(t, pair)

	if err := get(w.channel(nil), "dict", s.URL); err == nil || !strings.Contains(err.Error(), "dict") && !strings.Contains(err.Error(), "valid for") {
		t.Fatalf("a certificate of another host: %v", err)
	}
}

func TestAServerOfAnotherChainIsRefused(t *testing.T) {
	w := newWorld(t)
	other := newRoot(t)
	pair, _ := other.leaf(t, leafOptions{host: "dict"})
	s := startServer(t, pair)

	if err := get(w.channel(nil), "dict", s.URL); err == nil {
		t.Fatal("a server certificate from another root was accepted")
	}
}

func TestAnExpiredAndANotYetValidServerAreRefused(t *testing.T) {
	w := newWorld(t)
	expired, _ := w.ca.leaf(t, leafOptions{host: "dict", notBefore: epoch.Add(-48 * time.Hour), notAfter: epoch.Add(-time.Hour)})
	future, _ := w.ca.leaf(t, leafOptions{host: "dict", notBefore: epoch.Add(time.Hour), notAfter: epoch.AddDate(1, 0, 0)})
	for name, pair := range map[string]tls.Certificate{"expired": expired, "not yet valid": future} {
		s := startServer(t, pair)

		if err := get(w.channel(nil), "dict", s.URL); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestTheClockOfTheChannelDecidesWhatExpired(t *testing.T) {
	w := newWorld(t)
	pair, _ := w.ca.leaf(t, leafOptions{host: "dict", notAfter: epoch.Add(2 * time.Hour)})
	s := startServer(t, pair)
	c := w.channel(nil)

	if err := get(c, "dict", s.URL); err != nil {
		t.Fatalf("before expiry: %v", err)
	}
	w.clock.Advance(3 * time.Hour)
	if err := get(c, "dict", s.URL); err == nil {
		t.Fatal("after expiry on the channel's clock: accepted")
	}
}

func TestAServerCertificateForClientsOnlyIsRefused(t *testing.T) {
	w := newWorld(t)
	pair, _ := w.ca.leaf(t, leafOptions{host: "dict", client: true})
	s := startServer(t, pair)

	if err := get(w.channel(nil), "dict", s.URL); err == nil {
		t.Fatal("a client-auth certificate was accepted as a server")
	}
}

func TestMoreThanOneActiveBacenCertificateIsAccepted(t *testing.T) {
	w := newWorld(t)
	first, firstCert := w.ca.leaf(t, leafOptions{host: "dict"})
	second, secondCert := w.ca.leaf(t, leafOptions{host: "dict"})
	stranger, _ := w.ca.leaf(t, leafOptions{host: "dict"})
	active := func() [][]byte { return [][]byte{firstCert.Raw, secondCert.Raw} }
	c := w.channel(active)

	for name, pair := range map[string]tls.Certificate{"first": first, "second": second} {
		if err := get(c, "dict", startServer(t, pair).URL); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	err := get(c, "dict", startServer(t, stranger).URL)
	if err == nil || !strings.Contains(err.Error(), ErrNotActive.Error()) {
		t.Fatalf("a certificate that is not on the list: %v", err)
	}
}

func TestAnEmptyListOfActiveCertificatesChecksTheChainOnly(t *testing.T) {
	w := newWorld(t)
	pair, _ := w.ca.leaf(t, leafOptions{host: "dict"})
	s := startServer(t, pair)

	for name, active := range map[string]func() [][]byte{"nil": nil, "empty": func() [][]byte { return nil }} {
		if err := get(w.channel(active), "dict", s.URL); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNoServerCertificateIsRefusedByTheVerifier(t *testing.T) {
	w := newWorld(t)

	err := w.channel(nil).TLSConfig("dict").VerifyConnection(tls.ConnectionState{})

	if !errors.Is(err, ErrNoCertificate) {
		t.Fatal(err)
	}
}

func TestTheConfigRequiresTLS12AndHasNoInsecureDefaultsLeftUnchecked(t *testing.T) {
	w := newWorld(t)

	cfg := w.channel(nil).TLSConfig("dict")

	if cfg.MinVersion != tls.VersionTLS12 || cfg.ServerName != "dict" || cfg.VerifyConnection == nil || cfg.GetClientCertificate == nil {
		t.Fatalf("%+v", cfg)
	}
}

func TestTheClientCertificateIsReloadedWhenItsFilesChange(t *testing.T) {
	w := newWorld(t)
	pair, _ := w.ca.leaf(t, leafOptions{host: "dict"})
	s := startServer(t, pair)
	c := w.channel(nil)
	if err := get(c, "dict", s.URL); err != nil {
		t.Fatal(err)
	}
	first := <-s.seen

	next, nextCert := w.ca.leaf(t, leafOptions{client: true})
	writePair(t, w.dir, next)
	later := time.Now().Add(time.Hour)
	os.Chtimes(w.certFile, later, later)
	os.Chtimes(w.keyFile, later, later)
	w.clock.Advance(2 * time.Minute)
	if err := get(c, "dict", s.URL); err != nil {
		t.Fatal(err)
	}

	second := <-s.seen
	if second.SerialNumber.Cmp(nextCert.SerialNumber) != 0 || second.SerialNumber.Cmp(first.SerialNumber) == 0 {
		t.Fatalf("serial %v then %v; want the new one %v", first.SerialNumber, second.SerialNumber, nextCert.SerialNumber)
	}
	if c.Reloads() != 2 || c.Certificate().SerialNumber.Cmp(nextCert.SerialNumber) != 0 {
		t.Fatalf("reloads = %d", c.Reloads())
	}
}

func TestUnchangedFilesAreNotReloadedAndChangesWaitForTheMinimumInterval(t *testing.T) {
	w := newWorld(t)
	c := w.channel(nil)

	w.clock.Advance(2 * time.Minute)
	c.Certificate()
	if c.Reloads() != 1 {
		t.Fatalf("reloaded %d times with the files unchanged", c.Reloads())
	}

	next, nextCert := w.ca.leaf(t, leafOptions{client: true})
	writePair(t, w.dir, next)
	w.clock.Advance(10 * time.Second)
	if c.Certificate().SerialNumber.Cmp(nextCert.SerialNumber) == 0 {
		t.Fatal("reloaded inside the minimum interval")
	}
	w.clock.Advance(2 * time.Minute)
	if c.Certificate().SerialNumber.Cmp(nextCert.SerialNumber) != 0 {
		t.Fatal("did not reload after the minimum interval")
	}
}

func TestABrokenReplacementKeepsTheWorkingCertificateAndRecovers(t *testing.T) {
	w := newWorld(t)
	pair, _ := w.ca.leaf(t, leafOptions{host: "dict"})
	s := startServer(t, pair)
	c := w.channel(nil)
	original := c.Certificate().SerialNumber

	if err := os.WriteFile(w.certFile, []byte("not a certificate"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.clock.Advance(2 * time.Minute)
	if got := c.Certificate().SerialNumber; got.Cmp(original) != 0 {
		t.Fatalf("a broken file replaced the certificate: %v", got)
	}
	if c.LastError() == nil {
		t.Fatal("the failed reload left no error")
	}
	if err := get(c, "dict", s.URL); err != nil {
		t.Fatalf("a handshake after the broken replacement: %v", err)
	}
	if got := <-s.seen; got.SerialNumber.Cmp(original) != 0 {
		t.Fatalf("the server saw %v after the broken replacement; want the working %v", got.SerialNumber, original)
	}

	fixed, fixedCert := w.ca.leaf(t, leafOptions{client: true})
	writePair(t, w.dir, fixed)
	w.clock.Advance(2 * time.Minute)
	if c.Certificate().SerialNumber.Cmp(fixedCert.SerialNumber) != 0 || c.LastError() != nil {
		t.Fatalf("after the fix: error %v", c.LastError())
	}
}

func TestAMissingFileAfterStartKeepsTheCertificate(t *testing.T) {
	w := newWorld(t)
	c := w.channel(nil)
	original := c.Certificate().SerialNumber

	os.Remove(w.keyFile)
	w.clock.Advance(2 * time.Minute)

	if c.Certificate().SerialNumber.Cmp(original) != 0 || c.LastError() == nil {
		t.Fatalf("serial changed or no error: %v", c.LastError())
	}
}

func TestNewRefusesWhatCannotWork(t *testing.T) {
	w := newWorld(t)
	empty := filepath.Join(w.dir, "empty.pem")
	os.WriteFile(empty, nil, 0o644)
	good := Config{CertFile: w.certFile, KeyFile: w.keyFile, RootsFile: w.roots}
	for name, mutate := range map[string]func(*Config){
		"no certificate file": func(c *Config) { c.CertFile = filepath.Join(w.dir, "nope.pem") },
		"no key file":         func(c *Config) { c.KeyFile = filepath.Join(w.dir, "nope.key") },
		"no roots file":       func(c *Config) { c.RootsFile = filepath.Join(w.dir, "nope.pem") },
		"empty roots":         func(c *Config) { c.RootsFile = empty },
		"key of another pair": func(c *Config) { c.KeyFile = writeOtherKey(t, w) },
	} {
		cfg := good
		mutate(&cfg)
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func writeOtherKey(t *testing.T, w *world) string {
	t.Helper()
	other, _ := w.ca.leaf(t, leafOptions{client: true})
	dir := t.TempDir()
	_, key := writePair(t, dir, other)
	return key
}

func TestRootsMayBeJustTheRootWhenTheServerSendsItsChain(t *testing.T) {
	w := newWorld(t)
	only := filepath.Join(w.dir, "root-only.pem")
	writeRoots(t, only, w.root.cert)
	pair, _ := w.ca.leaf(t, leafOptions{host: "dict"})
	s := startServer(t, pair)
	c, err := New(Config{CertFile: w.certFile, KeyFile: w.keyFile, RootsFile: only, Now: w.clock.Now})
	if err != nil {
		t.Fatal(err)
	}

	if err := get(c, "dict", s.URL); err != nil {
		t.Fatalf("the server's chain carries the intermediate: %v", err)
	}
}

func bundle(certs ...*x509.Certificate) []byte {
	var b []byte
	for _, c := range certs {
		b = append(b, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})...)
	}
	return b
}

type fakeSTA struct {
	*httptest.Server
	body    atomic.Value
	status  atomic.Int64
	etag    atomic.Value
	hits    atomic.Int64
	matched atomic.Int64
}

func newFakeSTA(t *testing.T, body []byte) *fakeSTA {
	t.Helper()
	f := &fakeSTA{}
	f.body.Store(body)
	f.etag.Store(`"v1"`)
	f.status.Store(200)
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		if r.URL.Path != "/api/v1/download/pub/cert/bacen" {
			http.NotFound(w, r)
			return
		}
		if s := int(f.status.Load()); s != 200 {
			w.WriteHeader(s)
			return
		}
		tag := f.etag.Load().(string)
		if r.Header.Get("If-None-Match") == tag {
			f.matched.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", tag)
		w.Write(f.body.Load().([]byte))
	}))
	t.Cleanup(f.Close)
	return f
}

func TestTheBacenListKeepsOnlyServerCertificates(t *testing.T) {
	w := newWorld(t)
	_, channelCert := w.ca.leaf(t, leafOptions{host: "dict"})
	_, signingCert := w.ca.leaf(t, leafOptions{client: true})
	signingCert.ExtKeyUsage = nil
	sta := newFakeSTA(t, bundle(channelCert, signingCert))
	b := NewBacen(sta.URL, nil, time.Hour, w.clock.Now)

	if err := b.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	list := b.Active()
	if len(list) != 1 || string(list[0]) != string(channelCert.Raw) {
		t.Fatalf("list = %d certificates", len(list))
	}
}

func TestTheBacenListIsFetchedAgainOnlyAfterTheIntervalAndWithTheETag(t *testing.T) {
	w := newWorld(t)
	_, cert := w.ca.leaf(t, leafOptions{host: "dict"})
	sta := newFakeSTA(t, bundle(cert))
	b := NewBacen(sta.URL, nil, time.Hour, w.clock.Now)

	b.Active()
	b.Active()
	if sta.hits.Load() != 1 {
		t.Fatalf("%d requests inside the interval", sta.hits.Load())
	}
	w.clock.Advance(2 * time.Hour)
	b.Active()
	if sta.hits.Load() != 2 || sta.matched.Load() != 1 {
		t.Fatalf("requests %d, conditional hits %d", sta.hits.Load(), sta.matched.Load())
	}
	if len(b.Active()) != 1 {
		t.Fatal("the list was lost on a 304")
	}
}

func TestTheBacenListFollowsARotation(t *testing.T) {
	w := newWorld(t)
	_, old := w.ca.leaf(t, leafOptions{host: "dict"})
	_, fresh := w.ca.leaf(t, leafOptions{host: "dict"})
	sta := newFakeSTA(t, bundle(old))
	b := NewBacen(sta.URL, nil, time.Hour, w.clock.Now)
	b.Active()

	sta.body.Store(bundle(old, fresh))
	sta.etag.Store(`"v2"`)
	w.clock.Advance(2 * time.Hour)

	if got := b.Active(); len(got) != 2 {
		t.Fatalf("after the rotation: %d certificates", len(got))
	}
}

func TestTheBacenListSurvivesAnOutageAndForgetsWhatTheSTAWithdrew(t *testing.T) {
	w := newWorld(t)
	_, cert := w.ca.leaf(t, leafOptions{host: "dict"})
	sta := newFakeSTA(t, bundle(cert))
	b := NewBacen(sta.URL, nil, time.Hour, w.clock.Now)
	b.Active()

	sta.status.Store(503)
	w.clock.Advance(2 * time.Hour)
	if got := b.Active(); len(got) != 1 {
		t.Fatalf("an outage emptied the list: %d", len(got))
	}
	if b.LastError() == nil {
		t.Fatal("the outage left no error")
	}
	hits := sta.hits.Load()
	b.Active()
	if sta.hits.Load() != hits {
		t.Fatal("a failing STA is asked again inside the interval")
	}

	sta.status.Store(404)
	w.clock.Advance(2 * time.Hour)
	if got := b.Active(); len(got) != 0 || b.LastError() != nil {
		t.Fatalf("after a 404: %d certificates, error %v", len(got), b.LastError())
	}
}

func TestAnUnreachableOrGarbledSTAIsAnError(t *testing.T) {
	w := newWorld(t)
	sta := newFakeSTA(t, []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"))
	garbled := NewBacen(sta.URL, nil, time.Hour, w.clock.Now)
	unreachable := NewBacen("http://127.0.0.1:1", &http.Client{Timeout: time.Second}, time.Hour, w.clock.Now)

	if err := garbled.Refresh(context.Background()); err == nil {
		t.Error("a garbled certificate was accepted")
	}
	if err := unreachable.Refresh(context.Background()); err == nil {
		t.Error("an unreachable STA was not an error")
	}
}

func TestTheBacenListFeedsTheVerifierOverARealHandshake(t *testing.T) {
	w := newWorld(t)
	pair, cert := w.ca.leaf(t, leafOptions{host: "dict"})
	other, _ := w.ca.leaf(t, leafOptions{host: "dict"})
	sta := newFakeSTA(t, bundle(cert))
	c := w.channel(NewBacen(sta.URL, nil, time.Hour, w.clock.Now).Active)

	if err := get(c, "dict", startServer(t, pair).URL); err != nil {
		t.Fatalf("the listed certificate: %v", err)
	}
	if err := get(c, "dict", startServer(t, other).URL); err == nil {
		t.Fatal("a certificate the STA does not list was accepted")
	}
}
