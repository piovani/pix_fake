// Package openfinance makes the wallet a payment initiator (PISP): it asks the institution that holds a customer's
// account elsewhere for a consent and, once the customer authorised it there, for the Pix payment (Open Finance Brasil,
// Payments API 4.0.0, kept in mock/openfinance/docs). The wallet's ledger is not involved.
package openfinance

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/clock"
)

var (
	ErrDisabled = errors.New("openfinance: no account holder is configured")
	ErrInvalid  = errors.New("openfinance: invalid request")
	ErrNotFound = errors.New("openfinance: not found")
	ErrConflict = errors.New("openfinance: the request id was used for another payment")
	ErrState    = errors.New("openfinance: not possible now")
	ErrHolder   = errors.New("openfinance: the account holder did not answer")
)

// Creditor is who the Pix key belongs to.
type Creditor struct {
	Name        string `json:"name"`
	TaxID       string `json:"taxId"`
	ISPB        string `json:"ispb"`
	Branch      string `json:"branch"`
	Number      string `json:"number"`
	AccountType string `json:"accountType"`
}

type Initiation struct {
	ID            string
	AccountID     string
	RequestID     string
	Key           string
	Creditor      Creditor
	PayerTaxID    string
	AmountCents   int64
	Description   string
	Date          string // the payment date of the consent, in Brasília
	EndToEndID    string
	ConsentID     string
	ConsentStatus string
	PaymentID     string
	PaymentStatus string
	RejectionCode string
	CreatedAt     time.Time
}

type Accounts interface {
	Account(ctx context.Context, accountID string) (ledger.Account, error)
}

type Keys interface {
	AccountOf(ctx context.Context, key string) (accountID string, found bool, err error)
}

type Directory interface {
	GetEntry(ctx context.Context, p pix.GetEntryParams) (pix.Entry, error)
}

type Store interface {
	// Insert stores a new initiation, or answers the one the account already made with its request id.
	Insert(ctx context.Context, i Initiation) (Initiation, error)
	Get(ctx context.Context, accountID, id string) (Initiation, error)
	ByRequest(ctx context.Context, accountID, requestID string) (Initiation, error)
	ByAccount(ctx context.Context, accountID string) ([]Initiation, error)
	// Save writes what the holder said: consent, payment and rejection.
	Save(ctx context.Context, i Initiation) error
}

// Holder is the account holder's Payments API.
type Holder interface {
	CreateConsent(ctx context.Context, i Initiation) (Consent, error)
	Consent(ctx context.Context, consentID string) (Consent, error)
	CreatePayment(ctx context.Context, i Initiation) (Payment, error)
	Payment(ctx context.Context, paymentID string) (Payment, error)
}

type Service struct {
	accounts Accounts
	keys     Keys
	dict     Directory
	holder   Holder // nil: Open Finance is off
	store    Store
	ispb     string
}

func New(accounts Accounts, keys Keys, dict Directory, holder Holder, store Store, ispb string) *Service {
	return &Service{accounts: accounts, keys: keys, dict: dict, holder: holder, store: store, ispb: ispb}
}

type CreateInput struct {
	AccountID   string
	RequestID   string
	Key         string
	AmountCents int64
	Description string
}

var (
	requestIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	cpfRe       = regexp.MustCompile(`^\d{11}$`)
)

const maxAmountCents = 1_000_000_000_00

var brasilia = time.FixedZone("BRT", -3*60*60)

// Create asks the holder for the consent. The initiation is stored first, so a repeat after a lost answer sends the
// holder the same request with the same idempotency key.
func (s *Service) Create(ctx context.Context, in CreateInput) (Initiation, error) {
	if s.holder == nil {
		return Initiation{}, ErrDisabled
	}
	in.Key = strings.TrimSpace(in.Key)
	switch {
	case in.AccountID == "" || in.Key == "" || len(in.Key) > 77:
		return Initiation{}, fmt.Errorf("%w: account and key required", ErrInvalid)
	case !requestIDRe.MatchString(in.RequestID):
		return Initiation{}, fmt.Errorf("%w: request_id is 1 to 64 letters, digits, dots, dashes or underscores", ErrInvalid)
	case in.AmountCents <= 0 || in.AmountCents > maxAmountCents:
		return Initiation{}, fmt.Errorf("%w: amount out of range", ErrInvalid)
	case utf8.RuneCountInString(in.Description) > 140:
		return Initiation{}, fmt.Errorf("%w: the description has up to 140 characters", ErrInvalid)
	}

	i, err := s.store.ByRequest(ctx, in.AccountID, in.RequestID)
	if errors.Is(err, ErrNotFound) {
		if i, err = s.prepare(ctx, in); err == nil {
			i, err = s.store.Insert(ctx, i)
		}
	}
	if err != nil {
		return Initiation{}, err
	}
	if i.Key != in.Key || i.AmountCents != in.AmountCents || i.Description != in.Description {
		return Initiation{}, ErrConflict
	}
	if i.ConsentID != "" {
		return i, nil
	}
	if stale(i) {
		return Initiation{}, errStale
	}
	c, err := s.holder.CreateConsent(ctx, i)
	if err != nil {
		return Initiation{}, err
	}
	i.ConsentID, i.ConsentStatus, i.RejectionCode = c.ID, c.Status, c.RejectionCode
	return i, s.store.Save(ctx, i)
}

// The holder takes a payment date only on that day and an EndToEndId for 12 hours, and the customer still has to
// authorise and pay (up to 65 minutes) after the consent is made.
const maxConsentAge = 10 * time.Hour

var errStale = fmt.Errorf("%w: this initiation is too old to get a consent; create it with a new request_id", ErrState)

func stale(i Initiation) bool {
	now := clock.Now()
	return i.Date != now.In(brasilia).Format(time.DateOnly) || now.Sub(i.CreatedAt) > maxConsentAge
}

// refused is a payment the holder turned down on receipt, spending the consent (spec section 2.3).
func refused(i Initiation) bool {
	return i.ConsentStatus == Consumed && i.PaymentID == "" && i.RejectionCode != ""
}

// pay sends the payment request, which is the same every time for an initiation.
func (s *Service) pay(ctx context.Context, i Initiation) (Initiation, error) {
	p, err := s.holder.CreatePayment(ctx, i)
	var no *HolderError
	switch {
	case err == nil:
		i.ConsentStatus, i.PaymentID, i.PaymentStatus, i.RejectionCode = Consumed, p.ID, p.Status, p.RejectionCode
		return i, s.store.Save(ctx, i)
	// ERRO_IDEMPOTENCIA says the key was used, so a payment may exist
	case errors.As(err, &no) && no.Code != "ERRO_IDEMPOTENCIA":
		if i.ConsentStatus != Consumed {
			// spent after it was read: maybe by a concurrent request that paid, so the next replay finds out
			if no.Code == "CONSENTIMENTO_INVALIDO" {
				return i, err
			}
			c, readErr := s.holder.Consent(ctx, i.ConsentID)
			if readErr != nil || c.Status != Consumed {
				return i, err
			}
		}
		i.ConsentStatus, i.RejectionCode = Consumed, no.Code
		if saveErr := s.store.Save(ctx, i); saveErr != nil {
			return i, saveErr
		}
	}
	return i, err
}

// prepare finds who pays and who is paid. The EndToEndId is made before the DICT lookup and is the payment's.
func (s *Service) prepare(ctx context.Context, in CreateInput) (Initiation, error) {
	payer, err := s.accounts.Account(ctx, in.AccountID)
	if err != nil {
		return Initiation{}, err
	}
	if payer.Status != ledger.Active {
		return Initiation{}, fmt.Errorf("%w: the account is not active", ErrState)
	}
	// loggedUser is a natural person; the wallet does not know who acts for a company
	if !cpfRe.MatchString(payer.TaxID) {
		return Initiation{}, fmt.Errorf("%w: only accounts held with a CPF can initiate", ErrState)
	}
	now := clock.Now()
	e2e, err := pix.NewEndToEndID(s.ispb, now)
	if err != nil {
		return Initiation{}, err
	}
	creditor, err := s.creditor(ctx, payer, in.Key, e2e)
	if err != nil {
		return Initiation{}, err
	}
	return Initiation{AccountID: payer.ID, RequestID: in.RequestID, Key: in.Key, Creditor: creditor, PayerTaxID: payer.TaxID,
		AmountCents: in.AmountCents, Description: in.Description, Date: now.In(brasilia).Format(time.DateOnly), EndToEndID: e2e,
		CreatedAt: now}, nil
}

// creditor resolves the key. A key of the wallet, the payer's own included, is money coming into it.
func (s *Service) creditor(ctx context.Context, payer ledger.Account, key, e2e string) (Creditor, error) {
	owner, own, err := s.keys.AccountOf(ctx, key)
	if err != nil {
		return Creditor{}, err
	}
	var c Creditor
	if own {
		a, err := s.accounts.Account(ctx, owner)
		if err != nil {
			return Creditor{}, err
		}
		kind := a.Type
		if kind == "" {
			kind = string(pix.AccountChecking)
		}
		c = Creditor{Name: a.HolderName, TaxID: a.TaxID, ISPB: s.ispb, Branch: a.Branch, Number: a.Number, AccountType: kind}
	} else {
		entry, err := s.dict.GetEntry(ctx, pix.GetEntryParams{Key: key, PayerID: payer.TaxID, EndToEndID: e2e})
		switch {
		case errors.Is(err, pix.ErrNotFound):
			return Creditor{}, fmt.Errorf("%w: key", ErrNotFound)
		case errors.Is(err, pix.ErrBadRequest):
			return Creditor{}, fmt.Errorf("%w: %v", ErrInvalid, err)
		case err != nil:
			return Creditor{}, err
		}
		c = Creditor{Name: entry.Owner.Name, TaxID: entry.Owner.TaxIDNumber, ISPB: entry.Account.Participant,
			Branch: entry.Account.Branch, Number: entry.Account.AccountNumber, AccountType: string(entry.Account.AccountType)}
	}
	switch c.AccountType {
	case "CACC", "SVGS", "TRAN":
		return c, nil
	}
	return Creditor{}, fmt.Errorf("%w: Open Finance does not pay into a %s account", ErrState, c.AccountType)
}

// Submit makes the payment. Repeating it finishes a submission whose answer was lost.
func (s *Service) Submit(ctx context.Context, accountID, id string, amountCents int64) (Initiation, error) {
	if s.holder == nil {
		return Initiation{}, ErrDisabled
	}
	i, err := s.store.Get(ctx, accountID, id)
	if err != nil {
		return Initiation{}, err
	}
	if amountCents != i.AmountCents {
		return Initiation{}, fmt.Errorf("%w: the amount is not the initiation's", ErrInvalid)
	}
	if i.PaymentID != "" {
		return s.refresh(ctx, i)
	}
	if refused(i) {
		return Initiation{}, &HolderError{Status: http.StatusUnprocessableEntity, Code: i.RejectionCode}
	}
	if i.ConsentID == "" {
		if stale(i) {
			return Initiation{}, errStale
		}
		return Initiation{}, fmt.Errorf("%w: there is no consent; create it again with the same request_id", ErrState)
	}
	c, err := s.holder.Consent(ctx, i.ConsentID)
	if err != nil {
		return Initiation{}, err
	}
	i.ConsentStatus, i.RejectionCode = c.Status, c.RejectionCode
	// CONSUMED without a payment here is an answer that was lost: the same request gets it again
	if c.Status != Authorised && c.Status != Consumed {
		if err := s.store.Save(ctx, i); err != nil {
			return Initiation{}, err
		}
		return Initiation{}, fmt.Errorf("%w: the consent is %s", ErrState, c.Status)
	}
	if c.Status == Authorised {
		payer, err := s.accounts.Account(ctx, i.AccountID)
		if err != nil {
			return Initiation{}, err
		}
		if payer.Status != ledger.Active {
			return Initiation{}, fmt.Errorf("%w: the account is not active", ErrState)
		}
	}
	if i, err = s.pay(ctx, i); err != nil {
		return Initiation{}, err
	}
	return i, nil
}

// Get reads the initiation, asking the holder what became of it.
func (s *Service) Get(ctx context.Context, accountID, id string) (Initiation, error) {
	i, err := s.store.Get(ctx, accountID, id)
	if err != nil || s.holder == nil {
		return i, err
	}
	return s.refresh(ctx, i)
}

// refresh keeps what is stored when the holder does not answer.
func (s *Service) refresh(ctx context.Context, i Initiation) (Initiation, error) {
	was := i
	switch {
	case i.PaymentStatus == "ACSC" || i.PaymentStatus == "RJCT" || i.PaymentStatus == "CANC" || refused(i):
		return i, nil
	case i.PaymentID != "":
		p, err := s.holder.Payment(ctx, i.PaymentID)
		if err != nil {
			slog.WarnContext(ctx, "openfinance: payment not read", "initiation", i.ID, "err", err)
			return i, nil
		}
		i.PaymentStatus, i.RejectionCode = p.Status, p.RejectionCode
	case i.ConsentID != "" && i.ConsentStatus != Rejected:
		c, err := s.holder.Consent(ctx, i.ConsentID)
		if err != nil {
			slog.WarnContext(ctx, "openfinance: consent not read", "initiation", i.ID, "err", err)
			return i, nil
		}
		i.ConsentStatus, i.RejectionCode = c.Status, c.RejectionCode
		// a payment was requested and its answer lost
		if c.Status == Consumed {
			got, err := s.pay(ctx, i)
			if err == nil || refused(got) {
				return got, nil
			}
			slog.WarnContext(ctx, "openfinance: payment not recovered", "initiation", i.ID, "err", err)
		}
	}
	if i == was {
		return i, nil
	}
	return i, s.store.Save(ctx, i)
}

// List answers what is stored: GetInitiation is what asks the holder.
func (s *Service) List(ctx context.Context, accountID string) ([]Initiation, error) {
	if accountID == "" {
		return nil, fmt.Errorf("%w: account required", ErrInvalid)
	}
	return s.store.ByAccount(ctx, accountID)
}
