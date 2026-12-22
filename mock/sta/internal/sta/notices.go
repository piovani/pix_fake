package sta

import (
	"context"
	"slices"
	"strings"
	"time"
)

// Notice stands for the Comunicado Sisbacen that says the Bacen will start using another certificate. It is kept in
// memory only.
type Notice struct {
	Serial      string    `json:"serial"`
	Message     string    `json:"message"`
	AnnouncedAt time.Time `json:"announcedAt"`
	EffectiveAt time.Time `json:"effectiveAt"`
}

// Announce publishes a notice about a certificate of the Bacen, at least NoticeLead ahead of the change.
func (s *Service) Announce(ctx context.Context, serial, message string, effectiveAt time.Time) (Notice, error) {
	serial = strings.ToLower(serial)
	list, err := s.Certificates(ctx, BacenISPB, "")
	if err != nil {
		return Notice{}, err
	}
	if !slices.ContainsFunc(list, func(c Certificate) bool { return c.Serial == serial }) {
		return Notice{}, failf(KindInvalid, "the Bacen has no certificate with the serial %q", serial)
	}
	now := s.now()
	if effectiveAt.Before(now.Add(s.cfg.NoticeLead)) {
		return Notice{}, failf(KindInvalid, "a change is announced at least %s ahead", s.cfg.NoticeLead)
	}
	n := Notice{Serial: serial, Message: message, AnnouncedAt: now, EffectiveAt: effectiveAt}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notices = append(s.notices, n)
	return n, nil
}

func (s *Service) Notices() []Notice {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Notice{}, s.notices...)
}

func (s *Service) ClearNotices() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notices = nil
}
