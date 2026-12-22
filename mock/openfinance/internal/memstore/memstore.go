// Package memstore keeps the consents and payments in memory.
package memstore

import (
	"context"
	"encoding/json"
	"slices"
	"sync"

	"pixfake/mock/openfinance/internal/openfinance"
)

type Store struct {
	mu       sync.Mutex
	consents []openfinance.Consent
	payments []openfinance.Payment
}

func New() *Store { return &Store{} }

// clone keeps a caller from reaching what is stored through a pointer in the record.
func clone[T any](v T) (out T) {
	raw, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	if err != nil {
		panic(err) // the records are plain data
	}
	return out
}

func (s *Store) consent(match func(openfinance.Consent) bool) int {
	return slices.IndexFunc(s.consents, match)
}

func (s *Store) payment(match func(openfinance.Payment) bool) int {
	return slices.IndexFunc(s.payments, match)
}

func (s *Store) CreateConsent(_ context.Context, c openfinance.Consent) (openfinance.Consent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.consent(func(o openfinance.Consent) bool { return o.Request.Key == c.Request.Key }); i >= 0 {
		return clone(s.consents[i]), openfinance.ErrExists
	}
	s.consents = append(s.consents, clone(c))
	return c, nil
}

func (s *Store) Consent(_ context.Context, id string) (openfinance.Consent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.consent(func(o openfinance.Consent) bool { return o.ID == id })
	if i < 0 {
		return openfinance.Consent{}, openfinance.ErrNotFound
	}
	return clone(s.consents[i]), nil
}

func (s *Store) UpdateConsent(_ context.Context, id string, change func(*openfinance.Consent) error) (openfinance.Consent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.consent(func(o openfinance.Consent) bool { return o.ID == id })
	if i < 0 {
		return openfinance.Consent{}, openfinance.ErrNotFound
	}
	c := clone(s.consents[i])
	if err := change(&c); err != nil {
		return openfinance.Consent{}, err
	}
	s.consents[i] = clone(c)
	return c, nil
}

func (s *Store) Consume(_ context.Context, consentID string, pay func(*openfinance.Consent) (openfinance.Payment, error)) (openfinance.Payment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.consent(func(o openfinance.Consent) bool { return o.ID == consentID })
	if i < 0 {
		return openfinance.Payment{}, openfinance.ErrNotFound
	}
	c := clone(s.consents[i])
	p, err := pay(&c)
	if err != nil {
		return openfinance.Payment{}, err
	}
	if s.payment(func(o openfinance.Payment) bool { return o.Request.Key == p.Request.Key }) >= 0 {
		return openfinance.Payment{}, openfinance.ErrExists
	}
	s.consents[i], s.payments = clone(c), append(s.payments, clone(p))
	return p, nil
}

func (s *Store) find(match func(openfinance.Payment) bool) (openfinance.Payment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.payment(match)
	if i < 0 {
		return openfinance.Payment{}, openfinance.ErrNotFound
	}
	return clone(s.payments[i]), nil
}

func (s *Store) Payment(_ context.Context, id string) (openfinance.Payment, error) {
	return s.find(func(o openfinance.Payment) bool { return o.ID == id })
}

func (s *Store) PaymentByKey(_ context.Context, key string) (openfinance.Payment, error) {
	return s.find(func(o openfinance.Payment) bool { return o.Request.Key == key })
}

func (s *Store) UpdatePayment(_ context.Context, id string, change func(*openfinance.Payment) error) (openfinance.Payment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.payment(func(o openfinance.Payment) bool { return o.ID == id })
	if i < 0 {
		return openfinance.Payment{}, openfinance.ErrNotFound
	}
	p := clone(s.payments[i])
	if err := change(&p); err != nil {
		return openfinance.Payment{}, err
	}
	s.payments[i] = clone(p)
	return p, nil
}

func (s *Store) Consents(context.Context) ([]openfinance.Consent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clone(s.consents), nil
}

func (s *Store) Payments(context.Context) ([]openfinance.Payment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clone(s.payments), nil
}

func (s *Store) Reset(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.consents, s.payments = nil, nil
	return nil
}
