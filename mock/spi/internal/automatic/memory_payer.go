package automatic

import (
	"context"
	"sort"
)

func (m *Memory) CreateAuthorization(_ context.Context, a Authorization) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.authorizations[a.ID]; ok {
		return ErrExists
	}
	m.authorizations[a.ID] = a
	return nil
}

func (m *Memory) Authorization(_ context.Context, id string) (Authorization, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.authorizations[id]
	if !ok {
		return Authorization{}, ErrNotFound
	}
	return a, nil
}

func (m *Memory) UpdateAuthorization(_ context.Context, id string, change func(*Authorization) bool) (Authorization, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.authorizations[id]
	if !ok {
		return Authorization{}, ErrNotFound
	}
	if change(&a) {
		m.authorizations[id] = a
	}
	return m.authorizations[id], nil
}

func (m *Memory) CreatePayerCharge(_ context.Context, c Charge) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.charges[c.EndToEndID]; ok {
		return ErrExists
	}
	m.charges[c.EndToEndID] = c
	return nil
}

func (m *Memory) PayerCharge(_ context.Context, endToEndID string) (Charge, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.charges[endToEndID]
	if !ok {
		return Charge{}, ErrNotFound
	}
	return c, nil
}

func (m *Memory) UpdatePayerCharge(_ context.Context, endToEndID string, change func(*Charge) bool) (Charge, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.charges[endToEndID]
	if !ok {
		return Charge{}, ErrNotFound
	}
	if change(&c) {
		m.charges[endToEndID] = c
	}
	return m.charges[endToEndID], nil
}

func (m *Memory) PayerCharges(_ context.Context, mandateID string) ([]Charge, error) {
	return m.chargesWhere(func(c Charge) bool { return c.MandateID == mandateID }, 0), nil
}

func (m *Memory) DuePayerCharges(_ context.Context, date string, limit int) ([]Charge, error) {
	return m.chargesWhere(func(c Charge) bool { return c.Status == ChargeScheduled && c.Date <= date }, limit), nil
}

func (m *Memory) chargesWhere(keep func(Charge) bool, limit int) []Charge {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := []Charge{}
	for _, c := range m.charges {
		if keep(c) {
			list = append(list, c)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].CreatedAt.Before(list[j].CreatedAt)
		}
		return list[i].EndToEndID < list[j].EndToEndID
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list
}
