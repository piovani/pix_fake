package e2e

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"pixfake/e2e/internal/xmldsig"
)

// With E2E_PKI_DIR set the mocks run with PKI on. Every plain request the tests make to them then goes out as the
// participant it names: over mTLS with its certificate and, where the Bacen asks for it, signed. The control API and
// the health check are on the admin listeners.
func init() {
	dir := os.Getenv("E2E_PKI_DIR")
	if dir == "" {
		return
	}
	plain := http.DefaultTransport.(*http.Transport).Clone()
	root, err := os.ReadFile(filepath.Join(dir, "root.pem"))
	if err != nil {
		panic(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(root)
	http.DefaultTransport = &pkiTransport{dir: dir, roots: pool, plain: plain, mtls: map[string]*http.Transport{},
		dict: hostOf("DICT"), spi: hostOf("SPI")}
}

type mockHost struct{ api, admin string }

func hostOf(name string) mockHost {
	host := func(env string) string {
		u, err := url.Parse(os.Getenv(env))
		if err != nil || u.Host == "" {
			panic(env + " is not a URL")
		}
		return u.Host
	}
	return mockHost{api: host(name + "_URL"), admin: host(name + "_ADMIN_URL")}
}

type pkiTransport struct {
	dir       string
	roots     *x509.CertPool
	plain     *http.Transport
	dict, spi mockHost

	mu   sync.Mutex
	mtls map[string]*http.Transport
}

var certNames = map[string]string{"99000001": "wallet", "99000002": "alfa", "99000003": "beta"}

func (t *pkiTransport) pair(name string) (tls.Certificate, error) {
	return tls.LoadX509KeyPair(filepath.Join(t.dir, "certs", name+".pem"), filepath.Join(t.dir, "keys", name+".key"))
}

// channel keeps one mTLS transport per participant and server name: e2e.sh serves both mocks as e2e-h, the compose
// environment as dict-h and spi-h.
func (t *pkiTransport) channel(name, mock string) (*http.Transport, error) {
	server := os.Getenv("E2E_" + mock + "_SERVER_NAME")
	if server == "" {
		server = "e2e-h"
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if tr, ok := t.mtls[name+" "+server]; ok {
		return tr, nil
	}
	pair, err := t.pair(name + "-pic")
	if err != nil {
		return nil, err
	}
	tr := t.plain.Clone()
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: server, RootCAs: t.roots, Certificates: []tls.Certificate{pair}}
	t.mtls[name+" "+server] = tr
	return tr, nil
}

func participant(r *http.Request) string {
	if ispb := r.Header.Get("X-Participant-ISPB"); ispb != "" {
		return ispb
	}
	parts := strings.Split(r.URL.Path, "/")
	for i, p := range parts[:len(parts)-1] {
		if p == "in" || p == "out" {
			return parts[i+1]
		}
	}
	return "99000001"
}

func (t *pkiTransport) sign(name string, layout xmldsig.Layout, body []byte) ([]byte, error) {
	pair, err := t.pair(name + "-pia")
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, err
	}
	return xmldsig.Sign(body, layout, pair.PrivateKey.(*rsa.PrivateKey), cert)
}

// site reaches a QR code site under its host name, which only the certificate knows, on this machine.
func (t *pkiTransport) site(r *http.Request) (*http.Response, error) {
	t.mu.Lock()
	tr, ok := t.mtls["qr-sites"]
	if !ok {
		tr = t.plain.Clone()
		tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: t.roots}
		tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
		}
		t.mtls["qr-sites"] = tr
	}
	t.mu.Unlock()
	return tr.RoundTrip(r)
}

func (t *pkiTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if h := r.URL.Hostname(); h == "spi-h" || h == "wallet-h" {
		if r.URL.Scheme == "https" {
			return t.site(r)
		}
	}
	var host mockHost
	var layout *xmldsig.Layout
	switch r.URL.Host {
	case t.dict.api:
		host = t.dict
		if r.Method != http.MethodGet && !strings.HasSuffix(r.URL.Path, "/keys/check") {
			layout = &xmldsig.DICT
		}
	case t.spi.api:
		host = t.spi
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/msgs") {
			layout = &xmldsig.SPI
		}
	default:
		return t.plain.RoundTrip(r)
	}
	out := r.Clone(r.Context())
	if p := r.URL.Path; p == "/healthz" || strings.HasPrefix(p, "/mock/") {
		out.URL.Scheme, out.URL.Host, out.Host = "http", host.admin, ""
		return t.plain.RoundTrip(out)
	}
	name, ok := certNames[participant(r)]
	if !ok {
		name = "e2e-" + participant(r)
	}
	mock := "DICT"
	if host == t.spi {
		mock = "SPI"
	}
	tr, err := t.channel(name, mock)
	if err != nil {
		return nil, err
	}
	out.URL.Scheme = "https"
	// a message the test signed itself, maybe wrong on purpose, goes as it is
	if out.Header.Get("X-E2E-Presigned") != "" {
		out.Header.Del("X-E2E-Presigned")
		layout = nil
	}
	if layout != nil && r.Body != nil {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		// a body that cannot be signed goes as it is, for the mock to refuse
		if signed, err := t.sign(name, *layout, body); err == nil {
			body = signed
		}
		out.Body, out.ContentLength, out.GetBody = io.NopCloser(bytes.NewReader(body)), int64(len(body)), nil
	}
	return tr.RoundTrip(out)
}
