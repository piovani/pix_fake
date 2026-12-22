package memstore

import (
	"context"
	"slices"
	"time"

	"pixfake/mock/spi/internal/pix"
)

// SetPIBalance makes cents the participant's balance now.
func (s *Store) SetPIBalance(_ context.Context, ispb string, members []string, cents int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pi == nil {
		s.pi = map[string]int64{}
	}
	in, out, _ := s.piSums(members, time.Time{})
	s.pi[ispb] = cents - in + out
	return nil
}

// PIPosition sums the settlements up to until.
func (s *Store) PIPosition(_ context.Context, ispb string, members []string, until time.Time) (pix.PIPosition, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pos := pix.PIPosition{BaseCents: pix.DefaultPICents}
	if base, ok := s.pi[ispb]; ok {
		pos.Set, pos.BaseCents = true, base
	}
	pos.InCents, pos.OutCents, pos.BlockedCents = s.piSums(members, until)
	return pos, nil
}

func (s *Store) piSums(members []string, until time.Time) (in, out, blocked int64) {
	for _, p := range s.payments {
		switch {
		case p.Status == pix.StatusPending && slices.Contains(members, p.PayerISPB) && !slices.Contains(members, p.PayeeISPB):
			blocked += p.AmountCents
		case p.Status != pix.StatusSettled || (!until.IsZero() && !p.SettledAt.Before(until)):
		default:
			if slices.Contains(members, p.PayeeISPB) {
				in += p.AmountCents
			}
			if slices.Contains(members, p.PayerISPB) {
				out += p.AmountCents
			}
		}
	}
	return in, out, blocked
}
