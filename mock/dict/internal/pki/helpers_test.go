package pki

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

type authority struct {
	cert *x509.Certificate
	key  *rsa.PrivateKey
}

type issued struct {
	cert *x509.Certificate
	key  *rsa.PrivateKey
}

func (i issued) tls() tls.Certificate {
	return tls.Certificate{Certificate: [][]byte{i.cert.Raw}, PrivateKey: i.key}
}

func (i issued) pem() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: i.cert.Raw})
}

type leafSpec struct {
	ispb      string
	cn        string
	eku       []x509.ExtKeyUsage
	usage     x509.KeyUsage
	notBefore time.Time
	notAfter  time.Time
	ous       []string
	dns       []string
}

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func serialNumber(t *testing.T) *big.Int {
	t.Helper()
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 100))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func newRoot(t *testing.T, name string) authority {
	t.Helper()
	key := newKey(t)
	tmpl := &x509.Certificate{
		SerialNumber:          serialNumber(t),
		Subject:               pkix.Name{Organization: []string{"SIMULATED - NOT ICP-BRASIL"}, CommonName: name},
		NotBefore:             testNow.Add(-48 * time.Hour),
		NotAfter:              testNow.Add(10 * 365 * 24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return authority{cert, key}
}

func (a authority) intermediate(t *testing.T, name string) authority {
	t.Helper()
	key := newKey(t)
	tmpl := &x509.Certificate{
		SerialNumber:          serialNumber(t),
		Subject:               pkix.Name{Organization: []string{"SIMULATED - NOT ICP-BRASIL"}, CommonName: name},
		NotBefore:             testNow.Add(-48 * time.Hour),
		NotAfter:              testNow.Add(5 * 365 * 24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.cert, &key.PublicKey, a.key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return authority{cert, key}
}

func (a authority) issue(t *testing.T, s leafSpec) issued {
	t.Helper()
	key := newKey(t)
	if s.notBefore.IsZero() {
		s.notBefore = testNow.Add(-time.Hour)
	}
	if s.notAfter.IsZero() {
		s.notAfter = testNow.Add(24 * time.Hour * 30)
	}
	ous := s.ous
	if ous == nil {
		ous = []string{"ISPB-" + s.ispb, "SISBACEN-1"}
	}
	tmpl := &x509.Certificate{
		SerialNumber: serialNumber(t),
		Subject:      pkix.Name{Country: []string{"BR"}, Organization: []string{"SIMULATED - NOT ICP-BRASIL"}, OrganizationalUnit: ous, CommonName: s.cn},
		NotBefore:    s.notBefore,
		NotAfter:     s.notAfter,
		KeyUsage:     s.usage,
		ExtKeyUsage:  s.eku,
		DNSNames:     s.dns,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.cert, &key.PublicKey, a.key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return issued{cert, key}
}

func (a authority) client(t *testing.T, ispb, env string) issued {
	return a.issue(t, leafSpec{ispb: ispb, cn: "Banco " + ispb + " " + env + "001",
		eku: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, usage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment})
}

func (a authority) signer(t *testing.T, ispb string) issued {
	return a.issue(t, leafSpec{ispb: ispb, cn: "Banco " + ispb + " T001", usage: x509.KeyUsageDigitalSignature})
}

func (a authority) server(t *testing.T) issued {
	return a.issue(t, leafSpec{ispb: "00038166", cn: "dict-h", dns: []string{"dict-h", "localhost"},
		eku: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, usage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment})
}

func writePEM(t *testing.T, path string, blocks ...[]byte) {
	t.Helper()
	var out []byte
	for _, b := range blocks {
		out = append(out, b...)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
}

type fakeSTA struct {
	*httptest.Server
	mu       sync.Mutex
	active   []issued
	ips      map[string][]string
	token    string
	zipHits  int
	ipHits   map[string]int
	failZip  bool
	failIPs  bool
	lastAuth string
}

func newFakeSTA(t *testing.T) *fakeSTA {
	t.Helper()
	f := &fakeSTA{ips: map[string][]string{}, token: "tok", ipHits: map[string]int{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/download/pub/cert/ativados.zip", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.zipHits++
		if f.failZip || r.URL.Query().Get("code") != "CPIC" {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, c := range f.active {
			w, _ := zw.Create(fmt.Sprintf("00000001-CPIC-%s.pem", c.cert.SerialNumber.Text(16)))
			_, _ = w.Write(c.pem())
		}
		_ = zw.Close()
		_, _ = w.Write(buf.Bytes())
	})
	mux.HandleFunc("GET /spbweb/api/v1/participants/{ispb}/ips", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.ipHits[r.PathValue("ispb")]++
		f.lastAuth = r.Header.Get("Authorization")
		if f.failIPs || f.lastAuth != "Bearer "+f.token {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ispb": r.PathValue("ispb"), "ips": f.ips[r.PathValue("ispb")]})
	})
	mux.HandleFunc("GET /api/v1/download/pub/cert/participants/{ispb}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, c := range f.active {
			if owner, err := ISPB(c.cert); err == nil && owner == r.PathValue("ispb") {
				_, _ = w.Write(c.pem())
			}
		}
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeSTA) setActive(c ...issued) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.active = c
}

func (f *fakeSTA) setIPs(ispb string, ips ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ips[ispb] = ips
}

func (f *fakeSTA) fail(zip, ips bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failZip, f.failIPs = zip, ips
}

func (f *fakeSTA) auth() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastAuth
}

func (f *fakeSTA) hits() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.zipHits, f.ipHits["99000001"]
}

type fixture struct {
	root, inter authority
	sta         *fakeSTA
	guard       *Guard
	clock       *testClock
	dir         string
	serverCert  issued
	bacen       issued
}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newFixture(t *testing.T, env string) *fixture {
	t.Helper()
	root := newRoot(t, "Simulated Root CA")
	inter := root.intermediate(t, "AC Exemplo")
	f := &fixture{root: root, inter: inter, sta: newFakeSTA(t), clock: &testClock{t: testNow}, dir: t.TempDir()}
	f.serverCert = inter.server(t)
	rootPath, interPath := filepath.Join(f.dir, "root.pem"), filepath.Join(f.dir, "intermediate.pem")
	writePEM(t, rootPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: root.cert.Raw}))
	writePEM(t, interPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: inter.cert.Raw}))
	certPath, keyPath := filepath.Join(f.dir, "server.pem"), filepath.Join(f.dir, "server.key")
	writePEM(t, certPath, f.serverCert.pem(), pemOf(inter.cert))
	writePEM(t, keyPath, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(f.serverCert.key)}))
	bacen := inter.signer(t, "00038166")
	signCert, signKey := filepath.Join(f.dir, "bc-sign.pem"), filepath.Join(f.dir, "bc-sign.key")
	writePEM(t, signCert, bacen.pem())
	writePEM(t, signKey, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(bacen.key)}))
	f.bacen = bacen
	g, err := New(Config{Root: rootPath, Intermediate: interPath, ServerCert: certPath, ServerKey: keyPath,
		SignCert: signCert, SignKey: signKey,
		STAURL: f.sta.URL, STAToken: "tok", Env: env, Refresh: time.Minute, MinRefresh: 5 * time.Second, Now: f.clock.now})
	if err != nil {
		t.Fatal(err)
	}
	f.guard = g
	return f
}

func (f *fixture) start(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ispb, err := f.guard.Authorize(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(ispb))
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = f.guard.TLSConfig()
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func (f *fixture) get(srv *httptest.Server, chain []tls.Certificate) (int, string, error) {
	pool := x509.NewCertPool()
	pool.AddCert(f.root.cert)
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		TLSClientConfig:   &tls.Config{RootCAs: pool, ServerName: "dict-h", Certificates: chain},
		DisableKeepAlives: true,
	}}
	resp, err := c.Get(srv.URL)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(body)), err
}

func pemOf(c *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
}
