package channel

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

var (
	ErrNoCertificate = errors.New("channel: the server presented no certificate")
	ErrNotActive     = errors.New("channel: the server certificate is not an active certificate of the Bacen")
)

type Config struct {
	CertFile   string
	KeyFile    string
	RootsFile  string
	ServerName string
	Now        func() time.Time
	MinReload  time.Duration
	Active     func() [][]byte
}

type Channel struct {
	cfg Config

	mu        sync.Mutex
	checked   time.Time
	stamp     stamp
	cert      *tls.Certificate
	leaf      *x509.Certificate
	roots     *x509.CertPool
	inter     *x509.CertPool
	reloads   int
	lastError error
}

type stamp struct {
	modified [3]int64
	size     [3]int64
}

func New(cfg Config) (*Channel, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.MinReload <= 0 {
		cfg.MinReload = time.Second
	}
	c := &Channel{cfg: cfg}
	if err := c.load(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Channel) currentStamp() (stamp, error) {
	var s stamp
	for i, p := range []string{c.cfg.CertFile, c.cfg.KeyFile, c.cfg.RootsFile} {
		info, err := os.Stat(p)
		if err != nil {
			return s, err
		}
		s.modified[i], s.size[i] = info.ModTime().UnixNano(), info.Size()
	}
	return s, nil
}

func (c *Channel) load() error {
	s, err := c.currentStamp()
	if err != nil {
		return err
	}
	pair, err := tls.LoadX509KeyPair(c.cfg.CertFile, c.cfg.KeyFile)
	if err != nil {
		return fmt.Errorf("channel: client certificate: %w", err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return err
	}
	pair.Leaf = leaf
	rootsPEM, err := os.ReadFile(c.cfg.RootsFile)
	if err != nil {
		return err
	}
	roots, inter := x509.NewCertPool(), x509.NewCertPool()
	var found int
	for rest := rootsPEM; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return fmt.Errorf("channel: roots file: %w", err)
		}
		found++
		if bytes.Equal(cert.RawIssuer, cert.RawSubject) {
			roots.AddCert(cert)
		} else {
			inter.AddCert(cert)
		}
	}
	if found == 0 {
		return fmt.Errorf("channel: no certificate in %s", c.cfg.RootsFile)
	}
	c.mu.Lock()
	c.cert, c.leaf, c.roots, c.inter, c.stamp, c.checked = &pair, leaf, roots, inter, s, c.cfg.Now()
	c.reloads++
	c.lastError = nil
	c.mu.Unlock()
	return nil
}

func (c *Channel) refresh() {
	c.mu.Lock()
	due := c.cfg.Now().Sub(c.checked) >= c.cfg.MinReload
	if due {
		c.checked = c.cfg.Now()
	}
	known := c.stamp
	c.mu.Unlock()
	if !due {
		return
	}
	now, err := c.currentStamp()
	if err == nil && now == known {
		return
	}
	if err == nil {
		err = c.load()
	}
	if err != nil {
		c.mu.Lock()
		c.lastError = err
		c.mu.Unlock()
	}
}

func (c *Channel) Reloads() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reloads
}

func (c *Channel) LastError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastError
}

func (c *Channel) Certificate() *x509.Certificate {
	c.refresh()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.leaf
}

func (c *Channel) clientCertificate(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
	c.refresh()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cert, nil
}

func (c *Channel) verify(serverName string) func(tls.ConnectionState) error {
	return func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return ErrNoCertificate
		}
		c.refresh()
		c.mu.Lock()
		roots, inter := c.roots, c.inter
		c.mu.Unlock()
		leaf := cs.PeerCertificates[0]
		pool := inter.Clone()
		for _, extra := range cs.PeerCertificates[1:] {
			pool.AddCert(extra)
		}
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: pool, DNSName: serverName,
			CurrentTime: c.cfg.Now(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
			return fmt.Errorf("channel: server certificate: %w", err)
		}
		if c.cfg.Active == nil {
			return nil
		}
		active := c.cfg.Active()
		if len(active) == 0 {
			return nil
		}
		for _, der := range active {
			if bytes.Equal(der, leaf.Raw) {
				return nil
			}
		}
		return ErrNotActive
	}
}

func (c *Channel) TLSConfig(host string) *tls.Config {
	name := c.cfg.ServerName
	if name == "" {
		name = host
	}
	return &tls.Config{
		MinVersion:           tls.VersionTLS12,
		ServerName:           name,
		InsecureSkipVerify:   true,
		GetClientCertificate: c.clientCertificate,
		VerifyConnection:     c.verify(name),
	}
}
