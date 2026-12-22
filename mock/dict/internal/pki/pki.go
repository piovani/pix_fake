package pki

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	activePath = "/api/v1/download/pub/cert/ativados.zip?code=CPIC"
	ipsPath    = "/spbweb/api/v1/participants/%s/ips"
	maxBody    = 8 << 20
)

var (
	ErrNoCertificate = errors.New("no client certificate")
	ErrIPNotAllowed  = errors.New("source IP not allowed")

	ispbPattern = regexp.MustCompile(`^ISPB-(\d{8})$`)
	envPattern  = regexp.MustCompile(`\s([PT])\d{3}$`)
)

type Config struct {
	Root         string
	Intermediate string
	ServerCert   string
	ServerKey    string
	STAURL       string
	STAToken     string
	Env          string
	// SignCert and SignKey are the pair of the Bacen that signs the answers.
	SignCert string
	SignKey  string
	// NextSignCert and NextSignKey are the pair the Bacen is changing to, used for the share Rotation says.
	NextSignCert string
	NextSignKey  string
	Rotation     *Rotation
	Faults       *Faults
	Refresh      time.Duration
	MinRefresh   time.Duration
	Now          func() time.Time
	Client       *http.Client
}

type Guard struct {
	cfg     Config
	roots   *x509.CertPool
	hasRoot bool
	inters  *x509.CertPool
	server  tls.Certificate
	now     func() time.Time
	client  *http.Client
	active  snapshot[map[string]bool]
	mu      sync.Mutex
	ips     map[string]*snapshot[[]netip.Prefix]
	certs   map[string]*snapshot[[]*x509.Certificate]
}

func New(cfg Config) (*Guard, error) {
	if cfg.Env != "p" && cfg.Env != "t" {
		return nil, fmt.Errorf("pki: environment %q is p or t", cfg.Env)
	}
	if cfg.STAURL == "" {
		return nil, errors.New("pki: the STA URL is required")
	}
	g := &Guard{cfg: cfg, roots: x509.NewCertPool(), inters: x509.NewCertPool(), now: cfg.Now, client: cfg.Client,
		ips:   map[string]*snapshot[[]netip.Prefix]{},
		certs: map[string]*snapshot[[]*x509.Certificate]{}}
	if g.now == nil {
		g.now = time.Now
	}
	if g.client == nil {
		g.client = &http.Client{Timeout: 5 * time.Second}
	}
	for _, path := range []string{cfg.Root, cfg.Intermediate} {
		if path == "" {
			continue
		}
		if err := g.load(path); err != nil {
			return nil, err
		}
	}
	if !g.hasRoot {
		return nil, errors.New("pki: no root certificate")
	}
	var err error
	if g.server, err = tls.LoadX509KeyPair(cfg.ServerCert, cfg.ServerKey); err != nil {
		return nil, fmt.Errorf("pki: server certificate: %w", err)
	}
	if _, _, err := loadPair(cfg.SignCert, cfg.SignKey); err != nil {
		return nil, err
	}
	g.active.fetch = g.fetchActive
	return g, nil
}

func (g *Guard) load(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("pki: %w", err)
	}
	found := false
	for block, rest := pem.Decode(raw); block != nil; block, rest = pem.Decode(rest) {
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return fmt.Errorf("pki: %s: %w", path, err)
		}
		found = true
		if bytes.Equal(cert.RawSubject, cert.RawIssuer) {
			g.roots.AddCert(cert)
			g.hasRoot = true
		} else {
			g.inters.AddCert(cert)
		}
	}
	if !found {
		return fmt.Errorf("pki: %s has no certificate", path)
	}
	return nil
}

func (g *Guard) TLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{g.server},
		CipherSuites: []uint16{
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
		},
		ClientAuth:       tls.RequireAnyClientCert,
		VerifyConnection: func(cs tls.ConnectionState) error { return g.verify(cs) },
	}
}

func (g *Guard) verify(cs tls.ConnectionState) error {
	if len(cs.PeerCertificates) == 0 {
		return ErrNoCertificate
	}
	leaf := cs.PeerCertificates[0]
	opts := x509.VerifyOptions{Roots: g.roots, Intermediates: g.inters, CurrentTime: g.now(),
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	if _, err := leaf.Verify(opts); err != nil {
		return fmt.Errorf("chain: %w", err)
	}
	if !hasClientAuth(leaf) || leaf.KeyUsage&x509.KeyUsageDigitalSignature == 0 || leaf.KeyUsage&x509.KeyUsageKeyEncipherment == 0 {
		return errors.New("the certificate is not a CERTPIC")
	}
	if _, err := ISPB(leaf); err != nil {
		return err
	}
	m := envPattern.FindStringSubmatch(leaf.Subject.CommonName)
	if m == nil || !strings.EqualFold(m[1], g.cfg.Env) {
		return fmt.Errorf("the certificate environment is not %q", g.cfg.Env)
	}
	if !g.active.contains(g.now(), g.cfg.Refresh, g.cfg.MinRefresh, func(set map[string]bool) bool { return set[fingerprint(leaf.Raw)] }) {
		return errors.New("the certificate is not active in the STA")
	}
	return nil
}

func (g *Guard) Authorize(r *http.Request) (string, error) {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return "", ErrNoCertificate
	}
	ispb, err := ISPB(r.TLS.PeerCertificates[0])
	if err != nil {
		return "", err
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return "", ErrIPNotAllowed
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return "", ErrIPNotAllowed
	}
	if !g.ipSnapshot(ispb).contains(g.now(), g.cfg.Refresh, g.cfg.MinRefresh, func(list []netip.Prefix) bool {
		for _, p := range list {
			if p.Contains(addr.Unmap()) {
				return true
			}
		}
		return false
	}) {
		return "", ErrIPNotAllowed
	}
	return ispb, nil
}

func (g *Guard) ipSnapshot(ispb string) *snapshot[[]netip.Prefix] {
	g.mu.Lock()
	defer g.mu.Unlock()
	s, ok := g.ips[ispb]
	if !ok {
		s = &snapshot[[]netip.Prefix]{fetch: func() ([]netip.Prefix, error) { return g.fetchIPs(ispb) }}
		g.ips[ispb] = s
	}
	return s
}

func ISPB(cert *x509.Certificate) (string, error) {
	var found string
	for _, ou := range cert.Subject.OrganizationalUnit {
		if m := ispbPattern.FindStringSubmatch(ou); m != nil {
			if found != "" {
				return "", errors.New("the certificate names more than one ISPB")
			}
			found = m[1]
		}
	}
	if found == "" {
		return "", errors.New("the certificate has no OU=ISPB-nnnnnnnn")
	}
	return found, nil
}

func hasClientAuth(c *x509.Certificate) bool {
	for _, u := range c.ExtKeyUsage {
		if u == x509.ExtKeyUsageClientAuth {
			return true
		}
	}
	return false
}

func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

func (g *Guard) get(path string, auth bool) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, g.cfg.STAURL+path, nil)
	if err != nil {
		return nil, err
	}
	if auth {
		req.Header.Set("Authorization", "Bearer "+g.cfg.STAToken)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the STA answered %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBody))
}

func (g *Guard) fetchActive() (map[string]bool, error) {
	raw, err := g.get(activePath, false)
	if err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(io.LimitReader(rc, maxBody))
		rc.Close()
		if err != nil {
			return nil, err
		}
		if block, _ := pem.Decode(body); block != nil {
			set[fingerprint(block.Bytes)] = true
		}
	}
	return set, nil
}

func (g *Guard) fetchIPs(ispb string) ([]netip.Prefix, error) {
	raw, err := g.get(fmt.Sprintf(ipsPath, ispb), true)
	if err != nil {
		return nil, err
	}
	var body struct {
		IPs []string `json:"ips"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	var list []netip.Prefix
	for _, s := range body.IPs {
		if p, err := netip.ParsePrefix(s); err == nil {
			list = append(list, p)
		} else if a, err := netip.ParseAddr(s); err == nil {
			list = append(list, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	return list, nil
}

type snapshot[T any] struct {
	mu     sync.Mutex
	fetch  func() (T, error)
	value  T
	loaded bool
	at     time.Time
}

func (s *snapshot[T]) reload(now time.Time) {
	if v, err := s.fetch(); err == nil {
		s.value, s.loaded = v, true
	}
	s.at = now
}

func (s *snapshot[T]) contains(now time.Time, refresh, floor time.Duration, hit func(T) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	reloaded := false
	if !s.loaded || now.Sub(s.at) >= refresh {
		s.reload(now)
		reloaded = true
	}
	if s.loaded && hit(s.value) {
		return true
	}
	if !reloaded && now.Sub(s.at) >= floor {
		s.reload(now)
		return s.loaded && hit(s.value)
	}
	return false
}
