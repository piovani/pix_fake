package payment

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
	"unicode/utf8"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/clock"
	"pixfake/wallet/internal/risk"
)

var (
	ErrInvalid            = errors.New("payment: invalid request")
	ErrKeyNotFound        = errors.New("payment: key not found")
	ErrResolutionNotFound = errors.New("payment: resolution not found or expired")
	ErrResolutionConflict = errors.New("payment: resolution reused with other data")
	ErrPaymentNotFound    = errors.New("payment: payment not found")
	ErrNotReturnable      = errors.New("payment: not returnable")
	ErrReturnTooLarge     = errors.New("payment: amount above what is left")
	ErrRequestConflict    = errors.New("payment: request id already used with other data")
	ErrKeyNotRecorded     = errors.New("payment: own key not recorded")
)

type (
	Status    string
	Direction string
	Type      string
)

const (
	Pending  Status = "PENDING"
	Settled  Status = "SETTLED"
	Rejected Status = "REJECTED"

	Outbound Direction = "OUTBOUND"
	Inbound  Direction = "INBOUND"

	TypePix          Type = "PIX"
	TypeBookTransfer Type = "BOOK_TRANSFER"
	TypeReturn       Type = "RETURN"
)

const (
	ResolutionTTL = 5 * time.Minute
	// as in the pacs.008
	MaxMessage = 140
	// older than this before the worker sends an unsent payment, so it does not race with the call that created it
	resubmitAfter = 10 * time.Second
)

type Payee struct {
	Name          string
	TaxID         string
	Participant   string // ISPB of the institution that holds the account
	Branch        string
	AccountNumber string
	AccountType   pix.AccountType
	Key           string
}

// The EndToEndId is made before the lookup and is the one the payment carries.
type Resolution struct {
	ID             string
	AccountID      string
	Key            string
	EndToEndID     string
	Payee          Payee
	ExpiresAt      time.Time
	BookTransfer   bool
	PayeeAccountID string
	Initiation     string // DICT, QRES (static QR code) or QRDN (dynamic QR code)
	TxID           string // the receiver's reconciliation id, from the QR code
	AmountCents    int64  // set by the QR code; 0 lets the payer choose
	// The signed charge read at the location of a dynamic QR code, kept to settle disputes with the receiver's PSP
	// (manual, §2.7.1.1).
	ChargeJWS      string
	ChargeRevision int
	// Of a Pix Saque or Troco: what the charge fixes, with CashCents 0 when CashEditable lets the payer choose it.
	Withdrawal   *pix.Withdrawal
	CashEditable bool
	// What the DICT counted of the payee; nil for a key of the wallet's own.
	Signals *risk.Signals
	Risk    risk.Verdict // at the time of resolving, not stored
}

type Payment struct {
	ID                string
	AccountID         string
	Direction         Direction
	Type              Type
	Status            Status
	AmountCents       int64
	EndToEndID        string
	ResolutionID      string
	ReservationID     string
	OriginalPaymentID string
	RequestID         string
	ReturnReason      string // of a return: MD06, SL02, BE08 or FR01
	ClientID          string // of a return asked through the API Pix: the id the client gave it
	NatureLimitCents  int64  // not stored: what the returns of this reason may add up to, when above zero
	ReturnedCents     int64
	Initiation        string // MANU, DICT, QRES or QRDN; empty for a return
	TxID              string
	ReceivedKey       string          // of an inbound payment: the receiver's key it was sent to; empty when typed by account number
	Withdrawal        *pix.Withdrawal // of a Pix Saque or Troco (purpose OTHR or GSCB); nil for any other
	Counterparty      Payee
	Message           string
	RejectCode        string
	RejectReason      string
	ResourceID        string

	SubmittedAt time.Time
	CreatedAt   time.Time
	FinishedAt  time.Time

	ReportStatus string
	ReportSentAt time.Time
	ReportReason string
}

const (
	ReportSent     = "SENT"
	ReportAccepted = "ACCEPTED"
	ReportRejected = "REJECTED"
)

func (p Payment) Submitted() bool { return !p.SubmittedAt.IsZero() }

type Accounts interface {
	Account(ctx context.Context, id string) (ledger.Account, error)
	Reserve(ctx context.Context, accountID string, cents int64, reference string, spend ...ledger.Spend) (ledger.Reservation, error)
	ReserveFromBlock(ctx context.Context, accountID, blockID string, cents int64, reference string) (ledger.Reservation, error)
	Settle(ctx context.Context, reservationID string) error
	Release(ctx context.Context, reservationID string) error
	Transfer(ctx context.Context, fromAccountID, toAccountID string, cents int64, reference string, spend ...ledger.Spend) error
	Credit(ctx context.Context, accountID string, cents int64, reference string) error
	AccountByNumber(ctx context.Context, branch, number string) (ledger.Account, error)
	Movements(ctx context.Context, accountID string, beforeID int64, limit int, filter ...ledger.MovementFilter) ([]ledger.Movement, error)
	HeldBefore(ctx context.Context, before time.Time, limit int) ([]ledger.Reservation, error)
}

type Keys interface {
	AccountOf(ctx context.Context, key string) (accountID string, found bool, err error)
}

type Directory interface {
	GetEntry(ctx context.Context, p pix.GetEntryParams) (pix.Entry, error)
}

type Bank interface {
	Send(ctx context.Context, bodies ...[]byte) ([]string, error)
}

type Store interface {
	SaveResolution(ctx context.Context, r Resolution) (Resolution, error)
	Resolution(ctx context.Context, id string) (Resolution, bool, error)
	ResolutionByEndToEnd(ctx context.Context, endToEndID string) (Resolution, bool, error)

	Insert(ctx context.Context, p Payment) (stored Payment, created bool, err error)
	Discard(ctx context.Context, id string) error
	ByID(ctx context.Context, id string) (Payment, bool, error)
	// History is what the account sent and settled since then.
	History(ctx context.Context, accountID string, since time.Time) (risk.History, error)
	ByEndToEnd(ctx context.Context, endToEndID string, direction Direction) (Payment, bool, error)
	ByResolution(ctx context.Context, resolutionID string) (Payment, bool, error)
	ByResource(ctx context.Context, resourceID string) (Payment, bool, error)
	ByRequestID(ctx context.Context, requestID string) (Payment, bool, error)
	ByReservation(ctx context.Context, reservationID string) (Payment, bool, error)
	ByReferences(ctx context.Context, accountID string, refs []string) ([]Payment, error)
	InsertReturn(ctx context.Context, p Payment) (stored Payment, created bool, err error)
	// ReturnsOf lists the returns of the payments, the oldest first.
	ReturnsOf(ctx context.Context, originalIDs []string) ([]Payment, error)
	MarkSubmitted(ctx context.Context, id, resourceID string, at time.Time) error
	Close(ctx context.Context, id string, status Status, rejectCode, rejectReason string, at time.Time) (bool, error)
	Unsent(ctx context.Context, before time.Time, limit int) ([]Payment, error)
	List(ctx context.Context, q Query) ([]Payment, error)
	Received(ctx context.Context, q ReceivedQuery) ([]Payment, int, error)

	PendingBookTransfers(ctx context.Context, before time.Time, limit int) ([]Payment, error)
	UnreportedBookTransfers(ctx context.Context, before time.Time, limit int) ([]Payment, error)
	SetReport(ctx context.Context, id, status, reason string, at time.Time) error
	RejectedReports(ctx context.Context, limit int) ([]Payment, error)
	ResetReport(ctx context.Context, id string) (bool, error)
}

// ReceivedQuery selects the payments an account received (Pix and book transfers), oldest first.
type ReceivedQuery struct {
	AccountID string
	From, To  time.Time // To excluded; zero means no bound
	TxID      string
	Statuses  []Status // empty means SETTLED

	PayerTaxID    string // CPF or CNPJ of the payer
	TxIDPresent   *bool
	ReturnPresent *bool // whether a return of the payment was asked for, whatever became of it
	Limit         int
	Offset        int
}

// OwnCharges are the charges of the wallet's customers (API Pix), checked when a payment of one arrives.
type OwnCharges interface {
	// PaymentReason is the code a payment of the charge must be refused with; "" accepts it. w is the payment's Pix
	// Saque or Troco, nil for none.
	PaymentReason(ctx context.Context, accountID, txID string, amountCents int64, w *pix.Withdrawal) (string, error)
}

type Query struct {
	AccountID string
	Statuses  []Status
	After     *Cursor
	Limit     int
}

type Cursor struct {
	CreatedAt time.Time
	ID        string
}

type Service struct {
	accounts Accounts
	keys     Keys
	dict     Directory
	bank     Bank
	store    Store
	ispb     string
	city     string // of the QR codes the wallet makes
	codMun   string // of the wallet's payers, told to the receiver of a cobv
	charges  Charges
	own      OwnCharges
	cobr     RecurringCharges
	others   MessageHandler
	now      func() time.Time

	recurrences Recurrences

	withdrawalDay, withdrawalNight int64 // most cash of a Pix Saque or Troco, in cents
	risk                           risk.Policy
}

func New(accounts Accounts, keys Keys, dict Directory, bank Bank, store Store, ispb string) *Service {
	return &Service{
		accounts: accounts, keys: keys, dict: dict, bank: bank, store: store, ispb: ispb, city: DefaultCity,
		codMun: pix.DefaultMunicipality, now: clock.Now, withdrawalDay: DefaultWithdrawalDayLimit,
		withdrawalNight: DefaultWithdrawalNightLimit,
	}
}

// WithCity sets the city written in the QR codes the wallet makes.
func (s *Service) WithCity(city string) *Service {
	if city != "" {
		s.city = city
	}
	return s
}

// WithOwnCharges has the wallet refuse payments of its customers' charges that cannot be paid (QRDN only).
func (s *Service) WithOwnCharges(c OwnCharges) *Service {
	s.own = c
	return s
}

// A key of another customer of the wallet never goes to the DICT.
func (s *Service) ResolveKey(ctx context.Context, accountID, key string) (Resolution, error) {
	return s.resolve(ctx, Resolution{AccountID: accountID, Key: key, Initiation: "DICT"})
}

// resolve completes res, which carries the account, the key and what a QR code fixes.
func (s *Service) resolve(ctx context.Context, res Resolution) (Resolution, error) {
	if res.AccountID == "" || res.Key == "" {
		return Resolution{}, fmt.Errorf("%w: account and key required", ErrInvalid)
	}
	acct, err := s.accounts.Account(ctx, res.AccountID)
	if err != nil {
		return Resolution{}, err
	}
	now := s.now()
	e2e, err := pix.NewEndToEndID(s.ispb, now)
	if err != nil {
		return Resolution{}, err
	}
	tag(ctx, e2e, "")
	key := res.Key
	res.AccountID, res.EndToEndID, res.ExpiresAt = acct.ID, e2e, now.Add(ResolutionTTL)

	owner, own, err := s.keys.AccountOf(ctx, key)
	if err != nil {
		return Resolution{}, err
	}
	if own {
		if owner == acct.ID {
			return Resolution{}, fmt.Errorf("%w: key belongs to the payer", ErrInvalid)
		}
		payee, err := s.accounts.Account(ctx, owner)
		if err != nil {
			return Resolution{}, err
		}
		res.BookTransfer, res.PayeeAccountID = true, payee.ID
		res.Payee = s.partyOf(payee, key)
		return s.saveResolved(ctx, res)
	}

	entry, err := s.dict.GetEntry(ctx, pix.GetEntryParams{Key: key, PayerID: acct.TaxID, EndToEndID: e2e, Statistics: true})
	switch {
	case errors.Is(err, pix.ErrNotFound):
		return Resolution{}, ErrKeyNotFound
	case errors.Is(err, pix.ErrBookTransfer):
		slog.ErrorContext(ctx, "own key missing locally", "account", acct.ID)
		return Resolution{}, ErrKeyNotRecorded
	case errors.Is(err, pix.ErrBadRequest):
		return Resolution{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	case err != nil:
		return Resolution{}, err
	}
	res.Payee = Payee{
		Name: entry.Owner.Name, TaxID: entry.Owner.TaxIDNumber, Participant: entry.Account.Participant,
		Branch: entry.Account.Branch, AccountNumber: entry.Account.AccountNumber, AccountType: entry.Account.AccountType,
		Key: entry.Key,
	}
	if res.Signals = signalsOf(entry); res.Signals == nil {
		slog.WarnContext(ctx, "the DICT sent no statistics, the payment is not judged by them", "account", acct.ID)
	}
	return s.saveResolved(ctx, res)
}

func (s *Service) partyOf(a ledger.Account, key string) Payee {
	return Payee{
		Name: a.HolderName, TaxID: a.TaxID, Participant: s.ispb, Branch: a.Branch, AccountNumber: a.Number,
		AccountType: pix.AccountType(a.Type), Key: key,
	}
}

type PayInput struct {
	ResolutionID string
	AmountCents  int64
	Message      string
	Unattended   bool // a debit the holder authorised beforehand
	// AcknowledgeRisk is the payer's yes to a payment that asks for confirmation. A refusal stays.
	AcknowledgeRisk bool
}

func spendOf(res Resolution, unattended bool) ledger.Spend {
	return ledger.Spend{ToPerson: len(res.Payee.TaxID) != 14, Unattended: unattended} // 14 digits is a CNPJ
}

// One resolution makes at most one payment; repeating the call finishes it, and another amount or message is a conflict.
func (s *Service) Pay(ctx context.Context, in PayInput) (Payment, error) {
	switch {
	case in.ResolutionID == "":
		return Payment{}, fmt.Errorf("%w: resolution required", ErrInvalid)
	case in.AmountCents <= 0:
		return Payment{}, fmt.Errorf("%w: amount must be positive", ErrInvalid)
	case utf8.RuneCountInString(in.Message) > MaxMessage:
		return Payment{}, fmt.Errorf("%w: message over %d chars", ErrInvalid, MaxMessage)
	}

	res, found, err := s.store.Resolution(ctx, in.ResolutionID)
	if err != nil {
		return Payment{}, err
	}
	if !found {
		return Payment{}, ErrResolutionNotFound
	}
	tag(ctx, res.EndToEndID, "")
	if res.AmountCents > 0 && in.AmountCents != res.AmountCents {
		return Payment{}, fmt.Errorf("%w: the QR code sets the amount to %d cents", ErrInvalid, res.AmountCents)
	}
	if res.Withdrawal, err = s.withdrawalOf(res, in.AmountCents); err != nil {
		return Payment{}, err
	}
	if existing, found, err := s.store.ByResolution(ctx, res.ID); err != nil {
		return Payment{}, err
	} else if found {
		return s.repeat(ctx, existing, in)
	}
	if !s.now().Before(res.ExpiresAt) {
		return Payment{}, ErrResolutionNotFound
	}

	acct, err := s.accounts.Account(ctx, res.AccountID)
	if err != nil {
		return Payment{}, err
	}
	if err := s.checkRisk(ctx, res, in); err != nil {
		return Payment{}, err
	}
	if res.BookTransfer {
		if err := s.checkOwnCharge(ctx, res, in.AmountCents); err != nil {
			return Payment{}, err
		}
		return s.payInside(ctx, res, in)
	}
	// The reference is the EndToEndId, so reserving again for the same payment moves nothing.
	rsv, err := s.accounts.Reserve(ctx, acct.ID, in.AmountCents, res.EndToEndID, spendOf(res, in.Unattended))
	if errors.Is(err, ledger.ErrReferenceConflict) {
		return Payment{}, ErrResolutionConflict // an earlier attempt reserved another amount and stopped halfway
	}
	if err != nil {
		return Payment{}, err
	}
	if rsv.Status != ledger.Held {
		return Payment{}, ErrResolutionNotFound // released by the sweep of orphans: the money is not held
	}

	at := s.now()
	stored, created, err := s.store.Insert(ctx, Payment{
		AccountID: acct.ID, Direction: Outbound, Type: TypePix, Status: Pending, AmountCents: in.AmountCents,
		EndToEndID: res.EndToEndID, ResolutionID: res.ID, ReservationID: rsv.ID, Counterparty: res.Payee,
		Message: in.Message, Initiation: res.Initiation, TxID: res.TxID, CreatedAt: at, Withdrawal: res.Withdrawal,
	})
	if err != nil {
		// Nothing was recorded, so the money must not stay held. If this fails too, repeating the call finishes it.
		if rerr := s.accounts.Release(context.WithoutCancel(ctx), rsv.ID); rerr != nil {
			slog.ErrorContext(ctx, "release after failed insert", "end_to_end_id", res.EndToEndID, "err", rerr)
		}
		return Payment{}, err
	}
	if !created {
		return s.repeat(ctx, stored, in) // another call for the same resolution won
	}
	return s.submit(ctx, stored)
}

// checkOwnCharge refuses a book transfer that pays a charge of the payee which cannot be paid, as the SPI path does.
func (s *Service) checkOwnCharge(ctx context.Context, res Resolution, cents int64) error {
	if s.staticWithdrawalReason(res.Initiation, res.Withdrawal) != "" {
		return fmt.Errorf("%w: the wallet is not the withdrawal service facilitator of this code", ErrInvalid)
	}
	if s.own == nil || res.Initiation != InitiationDynamic {
		return nil
	}
	reason, err := s.own.PaymentReason(ctx, res.PayeeAccountID, res.TxID, cents, res.Withdrawal)
	switch {
	case err != nil:
		return err
	case reason == "":
		return nil
	case reason == "INDT":
		return fmt.Errorf("%w: the payment does not match the charge", ErrInvalid)
	case reason == "DUPL":
		return fmt.Errorf("%w: refused by the receiver (%s)", ErrChargeConcluded, reason)
	case reason == "BE17":
		// The charge was read active moments ago, so the receiver withdrawing it is the likely cause.
		return fmt.Errorf("%w: refused by the receiver (%s)", ErrChargeRemoved, reason)
	}
	return fmt.Errorf("%w: refused by the receiver (%s)", ErrChargeUnavailable, reason)
}

func (s *Service) repeat(ctx context.Context, p Payment, in PayInput) (Payment, error) {
	if p.AmountCents != in.AmountCents || p.Message != in.Message {
		return Payment{}, ErrResolutionConflict
	}
	if p.Type == TypeBookTransfer {
		if p.Status == Pending {
			return s.completeBookTransfer(ctx, p) // an earlier call stopped halfway
		}
		return p, nil
	}
	if p.Status == Pending && !p.Submitted() {
		return s.submit(ctx, p)
	}
	return p, nil
}

// An "unavailable" SPI leaves the payment pending for the worker; a 400 means the SPI never took it, so it is rejected.
func (s *Service) submit(ctx context.Context, p Payment) (Payment, error) {
	body, err := s.orderOf(ctx, p)
	if err != nil {
		return p, err
	}

	ids, err := s.bank.Send(ctx, body)
	switch {
	case errors.Is(err, pix.ErrBadRequest):
		slog.ErrorContext(ctx, "order refused by spi", "payment", p.ID, "type", string(p.Type), "err", err)
		return s.reject(ctx, p, pix.Rejection{Code: "SPI400", Cause: pix.CauseWallet, Message: "The payment could not be processed. It was not made."})
	case err != nil:
		slog.WarnContext(ctx, "spi unavailable, worker will resend", "payment", p.ID, "type", string(p.Type), "err", err)
		return p, nil
	}

	at := s.now()
	resource := ""
	if len(ids) > 0 {
		resource = ids[0]
	}
	if err := s.store.MarkSubmitted(ctx, p.ID, resource, at); err != nil {
		// the SPI has it; the worker sends it once more and gets the same outcome
		slog.WarnContext(ctx, "mark submitted failed", "payment", p.ID, "err", err)
		return p, nil
	}
	p.ResourceID, p.SubmittedAt = resource, at
	return p, nil
}

func (s *Service) orderOf(ctx context.Context, p Payment) ([]byte, error) {
	if p.Type == TypeReturn {
		return s.returnOrderOf(ctx, p)
	}
	acct, err := s.accounts.Account(ctx, p.AccountID)
	if err != nil {
		return nil, err
	}
	_, body, err := pix.NewPacs008(s.ispb, pix.PaymentOrder{
		EndToEndID:  p.EndToEndID,
		AmountCents: p.AmountCents,
		Payer: pix.Party{
			ISPB: s.ispb, Name: acct.HolderName, TaxID: acct.TaxID, Branch: acct.Branch, Account: acct.Number,
			AccountType: pix.AccountType(acct.Type),
		},
		Receiver: pix.Party{
			ISPB: p.Counterparty.Participant, TaxID: p.Counterparty.TaxID, Branch: p.Counterparty.Branch,
			Account: p.Counterparty.AccountNumber, AccountType: p.Counterparty.AccountType,
		},
		Key:        p.Counterparty.Key,
		Initiation: p.Initiation,
		TxID:       p.TxID,
		Message:    p.Message,
		AcceptedAt: p.CreatedAt,
		Withdrawal: p.Withdrawal,
	}, s.now())
	return body, err
}

// ResolutionAccount is the account a resolution was made for, the one that pays with it.
func (s *Service) ResolutionAccount(ctx context.Context, id string) (string, error) {
	if id == "" {
		return "", ErrResolutionNotFound
	}
	res, found, err := s.store.Resolution(ctx, id)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ErrResolutionNotFound
	}
	return res.AccountID, nil
}

func (s *Service) Get(ctx context.Context, id string) (Payment, error) {
	if id == "" {
		return Payment{}, fmt.Errorf("%w: payment required", ErrInvalid)
	}
	p, found, err := s.store.ByID(ctx, id)
	if err != nil {
		return Payment{}, err
	}
	if !found {
		return Payment{}, ErrPaymentNotFound
	}
	return p, nil
}
