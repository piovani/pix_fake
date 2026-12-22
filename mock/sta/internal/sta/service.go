package sta

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

type Config struct {
	Env              string
	ActivationDelay  time.Duration
	DeactivateBefore time.Duration
	CAs              []*x509.Certificate
	CRLPath          string
	Operators        []Operator
	// NoticeLead is how far ahead a change of a certificate of the Bacen is announced.
	NoticeLead time.Duration
}

type Service struct {
	store         Store
	cfg           Config
	now           func() time.Time
	roots         *x509.CertPool
	intermediates *x509.CertPool
	mu            sync.Mutex
	notices       []Notice
}

func New(store Store, cfg Config, now func() time.Time) (*Service, error) {
	if cfg.Env != "p" && cfg.Env != "t" {
		return nil, fmt.Errorf("environment must be p or t, got %q", cfg.Env)
	}
	if cfg.DeactivateBefore == 0 {
		cfg.DeactivateBefore = 24 * time.Hour
	}
	if cfg.NoticeLead == 0 {
		cfg.NoticeLead = 7 * 24 * time.Hour
	}
	s := &Service{store: store, cfg: cfg, now: now, roots: x509.NewCertPool(), intermediates: x509.NewCertPool()}
	hasRoot := false
	for _, ca := range cfg.CAs {
		if bytes.Equal(ca.RawSubject, ca.RawIssuer) {
			s.roots.AddCert(ca)
			hasRoot = true
		} else {
			s.intermediates.AddCert(ca)
		}
	}
	if !hasRoot {
		return nil, errors.New("no root certificate configured")
	}
	return s, nil
}

func LoadCAs(paths ...string) ([]*x509.Certificate, error) {
	var out []*x509.Certificate
	for _, p := range paths {
		if p == "" {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		found := 0
		for {
			var b *pem.Block
			b, data = pem.Decode(data)
			if b == nil {
				break
			}
			if b.Type != "CERTIFICATE" {
				continue
			}
			c, err := x509.ParseCertificate(b.Bytes)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
			out = append(out, c)
			found++
		}
		if found == 0 {
			return nil, fmt.Errorf("%s: no certificate found", p)
		}
	}
	return out, nil
}

func (s *Service) Env() string { return s.cfg.Env }

func (s *Service) audit(ctx context.Context, kind, action, actor, ispb, subject, detail string) error {
	return s.store.AppendAudit(ctx, AuditEntry{At: s.now(), Kind: kind, Action: action, Actor: actor, ISPB: ispb, Subject: subject, Detail: detail})
}
