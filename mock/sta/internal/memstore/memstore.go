package memstore

import (
	"context"
	"slices"
	"strings"
	"sync"

	"pixfake/mock/sta/internal/sta"
)

type Store struct {
	mu        sync.Mutex
	certs     map[string]sta.Certificate
	ips       map[string][]string
	proposals []sta.Proposal
	audit     []sta.AuditEntry
	crl       []byte
}

func New() *Store {
	s := &Store{}
	s.clear()
	return s
}

func (s *Store) clear() {
	s.certs = map[string]sta.Certificate{}
	s.ips = map[string][]string{}
	s.proposals, s.audit, s.crl = nil, nil, nil
}

func clone(c sta.Certificate) sta.Certificate {
	c.PublicKey = slices.Clone(c.PublicKey)
	if c.ActivatedAt != nil {
		t := *c.ActivatedAt
		c.ActivatedAt = &t
	}
	if c.DeactivatedAt != nil {
		t := *c.DeactivatedAt
		c.DeactivatedAt = &t
	}
	return c
}

func cloneProposal(p sta.Proposal) sta.Proposal {
	if p.DecidedAt != nil {
		t := *p.DecidedAt
		p.DecidedAt = &t
	}
	return p
}

func (s *Store) InsertCertificate(_ context.Context, c sta.Certificate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, other := range s.certs {
		if other.KeyHash == c.KeyHash {
			return sta.ErrDuplicateKey
		}
	}
	if _, ok := s.certs[c.Serial]; ok {
		return sta.ErrDuplicateSerial
	}
	s.certs[c.Serial] = clone(c)
	return nil
}

func (s *Store) GetCertificate(_ context.Context, serial string) (sta.Certificate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.certs[serial]
	if !ok {
		return sta.Certificate{}, sta.ErrNotFound
	}
	return clone(c), nil
}

func (s *Store) ListCertificates(_ context.Context) ([]sta.Certificate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]sta.Certificate, 0, len(s.certs))
	for _, c := range s.certs {
		out = append(out, clone(c))
	}
	slices.SortFunc(out, func(a, b sta.Certificate) int {
		if c := a.AcceptedAt.Compare(b.AcceptedAt); c != 0 {
			return c
		}
		return strings.Compare(a.Serial, b.Serial)
	})
	return out, nil
}

func (s *Store) UpdateCertificate(_ context.Context, c sta.Certificate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.certs[c.Serial]; !ok {
		return sta.ErrNotFound
	}
	s.certs[c.Serial] = clone(c)
	return nil
}

func (s *Store) AddIP(_ context.Context, ispb, ip string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.Contains(s.ips[ispb], ip) {
		return false, nil
	}
	s.ips[ispb] = append(s.ips[ispb], ip)
	return true, nil
}

func (s *Store) RemoveIP(_ context.Context, ispb, ip string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.Index(s.ips[ispb], ip)
	if i < 0 {
		return false, nil
	}
	s.ips[ispb] = slices.Delete(s.ips[ispb], i, i+1)
	return true, nil
}

func (s *Store) ListIPs(_ context.Context, ispb string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.ips[ispb])
	slices.Sort(out)
	if out == nil {
		out = []string{}
	}
	return out, nil
}

func (s *Store) InsertProposal(_ context.Context, p sta.Proposal) (sta.Proposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p.ID = int64(len(s.proposals) + 1)
	s.proposals = append(s.proposals, cloneProposal(p))
	return p, nil
}

func (s *Store) GetProposal(_ context.Context, id int64) (sta.Proposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id < 1 || id > int64(len(s.proposals)) {
		return sta.Proposal{}, sta.ErrNotFound
	}
	return cloneProposal(s.proposals[id-1]), nil
}

func (s *Store) UpdateProposal(_ context.Context, p sta.Proposal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.ID < 1 || p.ID > int64(len(s.proposals)) {
		return sta.ErrNotFound
	}
	s.proposals[p.ID-1] = cloneProposal(p)
	return nil
}

func (s *Store) ListProposals(_ context.Context) ([]sta.Proposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]sta.Proposal, len(s.proposals))
	for i, p := range s.proposals {
		out[i] = cloneProposal(p)
	}
	return out, nil
}

func (s *Store) AppendAudit(_ context.Context, e sta.AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e.ID = int64(len(s.audit) + 1)
	s.audit = append(s.audit, e)
	return nil
}

func (s *Store) ListAudit(_ context.Context) ([]sta.AuditEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.audit), nil
}

func (s *Store) SetCRL(_ context.Context, pem []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.crl = slices.Clone(pem)
	return nil
}

func (s *Store) GetCRL(_ context.Context) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.crl == nil {
		return nil, sta.ErrNotFound
	}
	return slices.Clone(s.crl), nil
}

func (s *Store) Reset(_ context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clear()
	return nil
}
