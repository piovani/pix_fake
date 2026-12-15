package sta

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/netip"
	"regexp"
	"unicode/utf8"
)

var ispbRE = regexp.MustCompile(`^\d{8}$`)

func ValidISPB(s string) bool { return ispbRE.MatchString(s) }

func (s *Service) Authenticate(token string) (Operator, bool) {
	found := Operator{}
	ok := false
	for _, op := range s.cfg.Operators {
		if subtle.ConstantTimeCompare([]byte(op.Token), []byte(token)) == 1 && token != "" {
			found, ok = op, true
		}
	}
	return found, ok
}

func normalizeIP(ip string) (string, error) {
	if p, err := netip.ParsePrefix(ip); err == nil {
		return p.Masked().String(), nil
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return "", failf(KindInvalid, "%q is not an IP address or a CIDR range", ip)
	}
	return a.String(), nil
}

func (s *Service) AddIP(ctx context.Context, op Operator, ispb, ip string) (string, error) {
	if !ValidISPB(ispb) {
		return "", failf(KindInvalid, "ISPB must have 8 digits")
	}
	norm, err := normalizeIP(ip)
	if err != nil {
		return "", err
	}
	added, err := s.store.AddIP(ctx, ispb, norm)
	if err != nil {
		return "", err
	}
	if !added {
		return "", failf(KindConflict, "%s is already allowed for %s", norm, ispb)
	}
	return norm, s.audit(ctx, AuditConnection, "ip-added", op.Name, ispb, norm, "")
}

func (s *Service) RemoveIP(ctx context.Context, op Operator, ispb, ip string) error {
	norm, err := normalizeIP(ip)
	if err != nil {
		return err
	}
	removed, err := s.store.RemoveIP(ctx, ispb, norm)
	if err != nil {
		return err
	}
	if !removed {
		return failf(KindNotFound, "%s is not allowed for %s", norm, ispb)
	}
	return s.audit(ctx, AuditConnection, "ip-removed", op.Name, ispb, norm, "")
}

func (s *Service) IPs(ctx context.Context, ispb string) ([]string, error) {
	if !ValidISPB(ispb) {
		return nil, failf(KindInvalid, "ISPB must have 8 digits")
	}
	return s.store.ListIPs(ctx, ispb)
}

func (s *Service) Propose(ctx context.Context, op Operator, serial, justification string) (Proposal, error) {
	if utf8.RuneCountInString(justification) > MaxJustification {
		return Proposal{}, failf(KindInvalid, "the justification has at most %d characters", MaxJustification)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.store.GetCertificate(ctx, serial)
	if errors.Is(err, ErrNotFound) {
		return Proposal{}, failf(KindNotFound, "no certificate with serial %s", serial)
	}
	if err != nil {
		return Proposal{}, err
	}
	if c.Status == StatusInactive {
		return Proposal{}, failf(KindConflict, "certificate %s is already inactive", serial)
	}
	all, err := s.store.ListProposals(ctx)
	if err != nil {
		return Proposal{}, err
	}
	for _, p := range all {
		if p.Serial == serial && p.Status == ProposalPending {
			return Proposal{}, failf(KindConflict, "proposal %d for certificate %s is still pending", p.ID, serial)
		}
	}
	p, err := s.store.InsertProposal(ctx, Proposal{
		Serial: serial, ISPB: c.ISPB, Proponent: op.Name, Justification: justification,
		Status: ProposalPending, CreatedAt: s.now(),
	})
	if err != nil {
		return Proposal{}, err
	}
	return p, s.audit(ctx, AuditCertificate, "deactivation-proposed", op.Name, c.ISPB, serial, justification)
}

func (s *Service) Decide(ctx context.Context, op Operator, id int64, approve bool) (Proposal, error) {
	if op.Role != RoleConfirmation {
		return Proposal{}, failf(KindForbidden, "only an operator with the %s role can decide a proposal", RoleConfirmation)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.store.GetProposal(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return Proposal{}, failf(KindNotFound, "no proposal %d", id)
	}
	if err != nil {
		return Proposal{}, err
	}
	if p.Proponent == op.Name {
		return Proposal{}, failf(KindForbidden, "the proponent cannot confirm their own proposal")
	}
	if p.Status != ProposalPending {
		return Proposal{}, failf(KindConflict, "proposal %d is already %s", id, p.Status)
	}
	now := s.now()
	p.Status, p.DecidedBy, p.DecidedAt = ProposalRejected, op.Name, &now
	action := "deactivation-rejected"
	if approve {
		p.Status, action = ProposalApproved, "deactivation-approved"
	}
	if err := s.store.UpdateProposal(ctx, p); err != nil {
		return Proposal{}, err
	}
	if err := s.audit(ctx, AuditCertificate, action, op.Name, p.ISPB, p.Serial, ""); err != nil {
		return Proposal{}, err
	}
	if !approve {
		return p, nil
	}
	c, err := s.store.GetCertificate(ctx, p.Serial)
	if err != nil {
		return Proposal{}, err
	}
	if c.Status == StatusInactive {
		return p, nil
	}
	return p, s.deactivate(ctx, c, "proposal approved", op.Name)
}

func (s *Service) Proposals(ctx context.Context, status string) ([]Proposal, error) {
	all, err := s.store.ListProposals(ctx)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, p := range all {
		if status == "" || p.Status == status {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *Service) Audit(ctx context.Context, kind string) ([]AuditEntry, error) {
	all, err := s.store.ListAudit(ctx)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, e := range all {
		if kind == "" || e.Kind == kind {
			out = append(out, e)
		}
	}
	return out, nil
}
