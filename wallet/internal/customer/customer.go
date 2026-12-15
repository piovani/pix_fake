package customer

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

type Kind string

const (
	Person  Kind = "PERSON"
	Company Kind = "COMPANY"
)

type Role string

const (
	Owner    Role = "OWNER"
	Delegate Role = "DELEGATE"
	ReadOnly Role = "READ_ONLY"
)

type Action string

const (
	Read   Action = "read"
	Pay    Action = "pay"
	Manage Action = "manage"
)

var (
	ErrInvalid   = errors.New("customer: invalid")
	ErrNotFound  = errors.New("customer: not found")
	ErrLastOwner = errors.New("customer: an account keeps at least one owner")
	ErrDenied    = errors.New("customer: access denied")
)

type Customer struct {
	ID        string
	Kind      Kind
	Name      string
	TaxID     string
	CreatedAt time.Time
}

type Access struct {
	AccountID      string
	CustomerID     string
	Role           Role
	MaxAmountCents int64
	CreatedAt      time.Time
}

type Store interface {
	Insert(ctx context.Context, c Customer) (Customer, error)
	Customer(ctx context.Context, id string) (Customer, bool, error)
	Upsert(ctx context.Context, a Access) error
	Remove(ctx context.Context, accountID, customerID string) error
	Access(ctx context.Context, accountID, customerID string) (Access, bool, error)
	OfAccount(ctx context.Context, accountID string) ([]Access, error)
	OfCustomer(ctx context.Context, customerID string) ([]Access, error)
}

type Service struct {
	store Store
}

func New(store Store) *Service {
	return &Service{store: store}
}

var (
	cpf  = regexp.MustCompile(`^\d{11}$`)
	cnpj = regexp.MustCompile(`^\d{14}$`)
)

func (s *Service) Create(ctx context.Context, c Customer) (Customer, error) {
	c.Name = strings.TrimSpace(c.Name)
	switch {
	case c.Name == "":
		return Customer{}, fmt.Errorf("%w: name required", ErrInvalid)
	case c.Kind == Person && !cpf.MatchString(c.TaxID):
		return Customer{}, fmt.Errorf("%w: a person has an 11 digit tax id", ErrInvalid)
	case c.Kind == Company && !cnpj.MatchString(c.TaxID):
		return Customer{}, fmt.Errorf("%w: a company has a 14 digit tax id", ErrInvalid)
	case c.Kind != Person && c.Kind != Company:
		return Customer{}, fmt.Errorf("%w: kind %q", ErrInvalid, c.Kind)
	}
	return s.store.Insert(ctx, c)
}

func (s *Service) Get(ctx context.Context, id string) (Customer, error) {
	c, found, err := s.store.Customer(ctx, id)
	if err != nil {
		return Customer{}, err
	}
	if !found {
		return Customer{}, ErrNotFound
	}
	return c, nil
}

func (s *Service) LinkAccount(ctx context.Context, accountID, customerID string) error {
	return s.Grant(ctx, Access{AccountID: accountID, CustomerID: customerID, Role: Owner})
}

func (s *Service) Grant(ctx context.Context, a Access) error {
	switch {
	case a.AccountID == "" || a.CustomerID == "":
		return fmt.Errorf("%w: account and customer required", ErrInvalid)
	case a.Role != Owner && a.Role != Delegate && a.Role != ReadOnly:
		return fmt.Errorf("%w: role %q", ErrInvalid, a.Role)
	case a.MaxAmountCents < 0:
		return fmt.Errorf("%w: ceiling below zero", ErrInvalid)
	case a.MaxAmountCents > 0 && a.Role != Delegate:
		return fmt.Errorf("%w: only a delegate has a ceiling", ErrInvalid)
	}
	return s.store.Upsert(ctx, a)
}

func (s *Service) Revoke(ctx context.Context, accountID, customerID string) error {
	return s.store.Remove(ctx, accountID, customerID)
}

func (s *Service) AccessOf(ctx context.Context, accountID string) ([]Access, error) {
	return s.store.OfAccount(ctx, accountID)
}

func (s *Service) AccountsOf(ctx context.Context, customerID string) ([]Access, error) {
	return s.store.OfCustomer(ctx, customerID)
}

func (s *Service) Authorize(ctx context.Context, actor, accountID string, action Action, amountCents int64) error {
	if actor == "" || accountID == "" {
		return ErrDenied
	}
	a, found, err := s.store.Access(ctx, accountID, actor)
	if err != nil {
		return err
	}
	if !found || !allows(a.Role, action) {
		return ErrDenied
	}
	if action == Pay && a.Role == Delegate && a.MaxAmountCents > 0 && amountCents > a.MaxAmountCents {
		return ErrDenied
	}
	return nil
}

func allows(role Role, action Action) bool {
	switch role {
	case Owner:
		return action == Read || action == Pay || action == Manage
	case Delegate:
		return action == Read || action == Pay
	case ReadOnly:
		return action == Read
	}
	return false
}
