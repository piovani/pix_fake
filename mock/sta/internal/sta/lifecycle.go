package sta

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
)

type SweepResult struct {
	Activated   int `json:"activated"`
	Deactivated int `json:"deactivated"`
}

func (s *Service) Sweep(ctx context.Context) (SweepResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	revoked, crlErr := s.revoked(ctx)
	certs, err := s.store.ListCertificates(ctx)
	if err != nil {
		return SweepResult{}, err
	}
	var res SweepResult
	for _, c := range certs {
		if c.Status == StatusInactive {
			continue
		}
		reason := ""
		switch {
		case revoked[c.CA][c.Serial]:
			reason = "revoked"
		case !now.Before(c.NotAfter.Add(-s.cfg.DeactivateBefore)):
			reason = "expiry"
		}
		switch {
		case reason != "":
			if err := s.deactivate(ctx, c, reason, "system"); err != nil {
				return res, err
			}
			res.Deactivated++
		case c.Status == StatusAccepted && !now.Before(c.ActivateAt):
			c.Status, c.ActivatedAt, c.ChangedAt = StatusActive, &now, now
			if err := s.store.UpdateCertificate(ctx, c); err != nil {
				return res, err
			}
			if err := s.audit(ctx, AuditCertificate, "activated", "system", c.ISPB, c.Serial, ""); err != nil {
				return res, err
			}
			res.Activated++
		}
	}
	return res, crlErr
}

func (s *Service) deactivate(ctx context.Context, c Certificate, reason, actor string) error {
	now := s.now()
	c.Status, c.DeactivatedAt, c.DeactivationReason, c.ChangedAt = StatusInactive, &now, reason, now
	if err := s.store.UpdateCertificate(ctx, c); err != nil {
		return err
	}
	return s.audit(ctx, AuditCertificate, "deactivated", actor, c.ISPB, c.Serial, reason)
}

func (s *Service) LoadCRL(ctx context.Context, data []byte) error {
	if _, err := s.parseCRL(data); err != nil {
		return failf(KindInvalid, "%v", err)
	}
	return s.store.SetCRL(ctx, data)
}

func (s *Service) parseCRL(data []byte) (*x509.RevocationList, error) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "X509 CRL" {
		return nil, errors.New("the CRL must be a PEM block of type X509 CRL")
	}
	crl, err := x509.ParseRevocationList(block.Bytes)
	if err != nil {
		return nil, err
	}
	for _, ca := range s.cfg.CAs {
		if string(ca.RawSubject) == string(crl.RawIssuer) && crl.CheckSignatureFrom(ca) == nil {
			return crl, nil
		}
	}
	return nil, errors.New("the CRL is not signed by a configured authority")
}

func (s *Service) revoked(ctx context.Context) (map[string]map[string]bool, error) {
	var sources [][]byte
	var errs []error
	stored, err := s.store.GetCRL(ctx)
	switch {
	case errors.Is(err, ErrNotFound):
	case err != nil:
		errs = append(errs, err)
	default:
		sources = append(sources, stored)
	}
	if s.cfg.CRLPath != "" {
		switch data, err := os.ReadFile(s.cfg.CRLPath); {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			errs = append(errs, err)
		default:
			sources = append(sources, data)
		}
	}
	out := map[string]map[string]bool{}
	for _, data := range sources {
		crl, err := s.parseCRL(data)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		issuer := crl.Issuer.String()
		if out[issuer] == nil {
			out[issuer] = map[string]bool{}
		}
		for _, e := range crl.RevokedCertificateEntries {
			out[issuer][e.SerialNumber.Text(16)] = true
		}
	}
	return out, errors.Join(errs...)
}

func (s *Service) Certificates(ctx context.Context, ispb string, status Status) ([]Certificate, error) {
	all, err := s.store.ListCertificates(ctx)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, c := range all {
		if (ispb == "" || c.ISPB == ispb) && (status == "" || c.Status == status) {
			out = append(out, c)
		}
	}
	return out, nil
}
