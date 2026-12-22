// Package contact keeps the keys a customer saved to pay again. It stores the key, never the holder's name or tax id,
// which go stale: paying a contact resolves its key like any other.
package contact

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"pixfake/wallet/internal/pix"
)

const (
	DefaultMax  = 200
	maxNickname = 60
)

var (
	ErrInvalid  = errors.New("contact: invalid request")
	ErrExists   = errors.New("contact: the key is already a contact")
	ErrFull     = errors.New("contact: the account has as many contacts as it may")
	ErrNotFound = errors.New("contact: not found")
)

type Contact struct {
	ID        string
	AccountID string
	Nickname  string
	Key       string
	KeyType   pix.KeyType
	CreatedAt time.Time
}

type Store interface {
	// Insert returns ErrExists for a key the account has, and ErrFull when it already has max contacts.
	Insert(ctx context.Context, c Contact, max int) (Contact, error)
	ByAccount(ctx context.Context, accountID string) ([]Contact, error)
	// Delete removes a contact of the account, if it is there.
	Delete(ctx context.Context, accountID, id string) error
}

type Service struct {
	store Store
	max   int
}

// New makes the service; max 0 is DefaultMax.
func New(store Store, max int) *Service {
	if max <= 0 {
		max = DefaultMax
	}
	return &Service{store: store, max: max}
}

var formats = map[pix.KeyType]*regexp.Regexp{
	pix.KeyCPF:   regexp.MustCompile(`^[0-9]{11}$`),
	pix.KeyCNPJ:  regexp.MustCompile(`^[0-9]{14}$`),
	pix.KeyPhone: regexp.MustCompile(`^\+[1-9][0-9]{1,14}$`),
	pix.KeyEmail: regexp.MustCompile(`^[^@\s]{1,64}@[^@\s]{1,200}$`),
	pix.KeyEVP:   regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`),
}

func (s *Service) Add(ctx context.Context, c Contact) (Contact, error) {
	c.Nickname = strings.TrimSpace(c.Nickname)
	format := formats[c.KeyType]
	switch {
	case c.AccountID == "":
		return Contact{}, fmt.Errorf("%w: account required", ErrInvalid)
	case c.Nickname == "" || utf8.RuneCountInString(c.Nickname) > maxNickname:
		return Contact{}, fmt.Errorf("%w: nickname must have 1 to %d characters", ErrInvalid, maxNickname)
	case format == nil || !format.MatchString(c.Key):
		return Contact{}, fmt.Errorf("%w: the key is not of its type", ErrInvalid)
	}
	return s.store.Insert(ctx, c, s.max)
}

func (s *Service) List(ctx context.Context, accountID string) ([]Contact, error) {
	if accountID == "" {
		return nil, fmt.Errorf("%w: account required", ErrInvalid)
	}
	return s.store.ByAccount(ctx, accountID)
}

// Remove is not an error for a contact that is already gone.
func (s *Service) Remove(ctx context.Context, accountID, id string) error {
	if accountID == "" || id == "" {
		return fmt.Errorf("%w: account and contact required", ErrInvalid)
	}
	return s.store.Delete(ctx, accountID, id)
}
