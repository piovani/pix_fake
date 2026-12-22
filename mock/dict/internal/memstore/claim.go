package memstore

import (
	"context"
	"maps"
	"slices"

	"pixfake/mock/dict/internal/dict"
)

// claimTx works on the store while InClaimTx holds its lock, and is undone when the work fails.
type claimTx struct{ s *Store }

func (s *Store) InClaimTx(_ context.Context, fn func(dict.ClaimTx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	claims, entries, requests := maps.Clone(s.claims), maps.Clone(s.entries), maps.Clone(s.requestID)
	err := fn(claimTx{s})
	if err != nil {
		s.claims, s.entries, s.requestID = claims, entries, requests
	}
	return err
}

func (t claimTx) Claim(_ context.Context, id string) (dict.Claim, error) {
	c, ok := t.s.claims[id]
	if !ok {
		return dict.Claim{}, dict.ErrNotFound
	}
	return c, nil
}

func (t claimTx) OpenClaim(_ context.Context, key string) (dict.Claim, bool, error) {
	for _, c := range t.s.claims {
		if c.Key == key && !c.Status.Over() {
			return c, true, nil
		}
	}
	return dict.Claim{}, false, nil
}

func (t claimTx) SaveClaim(ctx context.Context, c dict.Claim) error {
	if other, open, _ := t.OpenClaim(ctx, c.Key); open && other.ID != c.ID && !c.Status.Over() {
		return dict.ErrClaimExists
	}
	if t.s.claims == nil {
		t.s.claims = map[string]dict.Claim{}
	}
	t.s.claims[c.ID] = c
	return nil
}

func (t claimTx) Entry(_ context.Context, key string) (dict.Entry, error) {
	e, ok := t.s.entries[key]
	if !ok {
		return dict.Entry{}, dict.ErrNotFound
	}
	return e, nil
}

func (t claimTx) AddEntry(_ context.Context, e dict.Entry, requestID string) error {
	if _, ok := t.s.requestID[rid(e.Account.Participant, requestID)]; ok {
		return dict.ErrRequestIDUsed
	}
	if _, ok := t.s.entries[e.Key]; ok {
		return dict.ErrKeyExists
	}
	t.s.entries[e.Key] = e
	t.s.requestID[rid(e.Account.Participant, requestID)] = e.Key
	t.s.event(e, dict.CIDAdded)
	return nil
}

func (t claimTx) RemoveEntry(_ context.Context, key string) error {
	e, ok := t.s.entries[key]
	if !ok {
		return dict.ErrNotFound
	}
	delete(t.s.entries, key)
	t.s.event(e, dict.CIDRemoved)
	return nil
}

func (s *Store) Claims(_ context.Context, f dict.ClaimFilter) ([]dict.Claim, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []dict.Claim
	for _, c := range s.claims {
		side := f.Donor && c.DonorParticipant == f.Participant || f.Claimer && c.ClaimerAccount.Participant == f.Participant
		if side && (len(f.Status) == 0 || slices.Contains(f.Status, c.Status)) && (f.Type == "" || c.Type == f.Type) &&
			(f.ModifiedAfter.IsZero() || !c.LastModified.Before(f.ModifiedAfter)) &&
			(f.ModifiedBefore.IsZero() || !c.LastModified.After(f.ModifiedBefore)) {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b dict.Claim) int { return a.LastModified.Compare(b.LastModified) })
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}
