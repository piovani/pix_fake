package customer

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"pixfake/wallet/internal/ledger"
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
	Holder(ctx context.Context, accountID string) (Customer, bool, error)
	SetHolder(ctx context.Context, accountID, customerID string) error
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

// Holder is the customer an account is named after to the world: the owner of its keys in the DICT, the name on its QR codes
// and statements. It is the first OWNER the account got, until SetHolder says otherwise, and it passes to another OWNER
// when the holder leaves or is demoted. ErrNotFound when the account has no owner.
func (s *Service) Holder(ctx context.Context, accountID string) (Customer, error) {
	c, found, err := s.store.Holder(ctx, accountID)
	if err != nil {
		return Customer{}, err
	}
	if !found {
		return Customer{}, ErrNotFound
	}
	return c, nil
}

// SetHolder makes an OWNER of the account its holder: ErrInvalid for a customer that is not an owner, ErrNotFound for one
// with no access at all.
func (s *Service) SetHolder(ctx context.Context, accountID, customerID string) error {
	if accountID == "" || customerID == "" {
		return fmt.Errorf("%w: account and customer required", ErrInvalid)
	}
	return s.store.SetHolder(ctx, accountID, customerID)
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

// LedgerHolders is the Service as the ledger reads holders from it: ledger.New(pool).WithHolders(customer.LedgerHolders(svc)).
func LedgerHolders(s *Service) ledger.Holders { return holders{s} }

type holders struct{ s *Service }

func (h holders) HolderOf(ctx context.Context, accountID string) (string, string, bool, error) {
	c, err := h.s.Holder(ctx, accountID)
	if errors.Is(err, ErrNotFound) {
		return "", "", false, nil
	}
	return c.Name, c.TaxID, err == nil, err
}

// Ledger is the ledger on pool whose accounts carry the holder the customer module names, which is how every binary
// should open it.
func Ledger(pool *pgxpool.Pool) *ledger.Ledger {
	return ledger.New(pool).WithHolders(LedgerHolders(New(NewPostgres(pool))))
}

func (h holders) OpenHolder(ctx context.Context, accountID, holderID, name, taxID string) error {
	return h.s.openHolder(ctx, accountID, holderID, name, taxID)
}

// openHolder is what ledger.Open asks for a new account: without a holder it makes the customer from the account's own
// data (the same id, as the migration of phase 27 did) and, either way, makes it the account's first owner, so it is the
// holder. The data is the account's and is not validated again here.
func (s *Service) openHolder(ctx context.Context, accountID, holderID, name, taxID string) error {
	if holderID == "" {
		holderID = accountID
		kind := Person
		if cnpj.MatchString(taxID) {
			kind = Company
		}
		if _, err := s.store.Insert(ctx, Customer{ID: holderID, Kind: kind, Name: strings.TrimSpace(name), TaxID: taxID}); err != nil && !errors.Is(err, ErrInvalid) {
			return err
		}
	}
	if _, err := s.Get(ctx, holderID); err != nil {
		return err
	}
	return s.Grant(ctx, Access{AccountID: accountID, CustomerID: holderID, Role: Owner})
}
