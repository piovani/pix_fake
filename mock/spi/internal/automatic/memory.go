package automatic

import (
	"context"
	"sort"
	"sync"
)

// Memory is a Store in memory, for tests.
type Memory struct {
	mu           sync.Mutex
	recurrences  map[string]Recurrence
	instructions map[string]Instruction
	// of the simulated banks as payers
	authorizations map[string]Authorization
	charges        map[string]Charge
}

func NewMemory() *Memory {
	return &Memory{recurrences: map[string]Recurrence{}, instructions: map[string]Instruction{},
		authorizations: map[string]Authorization{}, charges: map[string]Charge{}}
}

var _ Store = (*Memory)(nil)

func (m *Memory) CreateRecurrence(_ context.Context, r Recurrence) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.recurrences[r.ID]; ok {
		return ErrExists
	}
	m.recurrences[r.ID] = r
	return nil
}

func (m *Memory) Recurrence(_ context.Context, id string) (Recurrence, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.recurrences[id]
	if !ok {
		return Recurrence{}, ErrNotFound
	}
	return r, nil
}

func (m *Memory) RecurrenceByToken(_ context.Context, token string) (Recurrence, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.recurrences {
		if token != "" && r.Token == token {
			return r, nil
		}
	}
	return Recurrence{}, ErrNotFound
}

func (m *Memory) UpdateRecurrence(_ context.Context, id string, change func(*Recurrence) bool) (Recurrence, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.recurrences[id]
	if !ok {
		return Recurrence{}, ErrNotFound
	}
	if change(&r) {
		m.recurrences[id] = r
	}
	return m.recurrences[id], nil
}

func (m *Memory) CreateInstruction(_ context.Context, in Instruction) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.instructions[in.EndToEndID]; ok {
		return ErrExists
	}
	m.instructions[in.EndToEndID] = in
	return nil
}

func (m *Memory) Instruction(_ context.Context, endToEndID string) (Instruction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, ok := m.instructions[endToEndID]
	if !ok {
		return Instruction{}, ErrNotFound
	}
	return in, nil
}

func (m *Memory) UpdateInstruction(_ context.Context, endToEndID string, change func(*Instruction) bool) (Instruction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, ok := m.instructions[endToEndID]
	if !ok {
		return Instruction{}, ErrNotFound
	}
	if change(&in) {
		m.instructions[endToEndID] = in
	}
	return m.instructions[endToEndID], nil
}

func (m *Memory) Instructions(_ context.Context, mandateID string) ([]Instruction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var list []Instruction
	for _, in := range m.instructions {
		if in.MandateID == mandateID {
			list = append(list, in)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].CreatedAt.Before(list[j].CreatedAt)
		}
		return list[i].EndToEndID < list[j].EndToEndID
	})
	return list, nil
}

// Reset forgets everything.
func (m *Memory) Reset(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recurrences, m.instructions = map[string]Recurrence{}, map[string]Instruction{}
	m.authorizations, m.charges = map[string]Authorization{}, map[string]Charge{}
	return nil
}
