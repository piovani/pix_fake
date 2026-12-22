// Package notification is what the mock keeps: the notifications it was asked to send. It stands in for a provider of
// push, SMS or e-mail; nothing leaves it.
package notification

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

var Channels = []string{"push", "sms", "email"}

// Notification is one message to a user. ID is the caller's, and makes sending it again harmless.
type Notification struct {
	ID         string         `json:"id"`
	AccountID  string         `json:"accountId"`
	Event      string         `json:"event"`
	Channel    string         `json:"channel"`
	Data       map[string]any `json:"data,omitempty"`
	ReceivedAt time.Time      `json:"receivedAt"`
}

var ErrInvalid = errors.New("notification: invalid")

func (n Notification) Validate() error {
	switch {
	case n.ID == "" || n.AccountID == "" || n.Event == "":
		return fmt.Errorf("%w: id, accountId and event are needed", ErrInvalid)
	case !slices.Contains(Channels, n.Channel):
		return fmt.Errorf("%w: channel is one of %v", ErrInvalid, Channels)
	}
	return nil
}

type Store interface {
	// Add keeps n unless one with its id is there, and reports whether it was added.
	Add(ctx context.Context, n Notification) (bool, error)
	// List returns those of the account, or all when it is empty, oldest first.
	List(ctx context.Context, accountID string) ([]Notification, error)
	Reset(ctx context.Context) error
}

type Memory struct {
	mu   sync.Mutex
	list []Notification
}

func (m *Memory) Add(_ context.Context, n Notification) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.ContainsFunc(m.list, func(o Notification) bool { return o.ID == n.ID }) {
		return false, nil
	}
	m.list = append(m.list, n)
	return true, nil
}

func (m *Memory) List(_ context.Context, accountID string) ([]Notification, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Notification{}
	for _, n := range m.list {
		if accountID == "" || n.AccountID == accountID {
			out = append(out, n)
		}
	}
	return out, nil
}

func (m *Memory) Reset(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.list = nil
	return nil
}
