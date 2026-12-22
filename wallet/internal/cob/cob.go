// Package cob is the wallet as the receiver's PSP of dynamic QR codes: immediate charges (cob), charges with a due date
// (cobv) and their locations, as the API Pix 2.10.0 defines them, and the signed payload a payer reads at a location. A charge is concluded by a
// settled payment received with its txid; that is read from the payment module, never kept here.
package cob

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"pixfake/wallet/internal/brcode"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/clock"
)

var (
	ErrInvalid          = errors.New("cob: invalid")
	ErrNotFound         = errors.New("cob: charge not found")
	ErrLocationNotFound = errors.New("cob: location not found")
	// ErrPaymentDate is a location of a cobv asked for a payment date (DPP) or municipality (codMun) it refuses.
	ErrPaymentDate = errors.New("cob: payment date refused")
)

// The kinds of charge (tipoCob of the API Pix).
const (
	KindCob  = "cob"
	KindCobV = "cobv"
)

const (
	maxInfo      = 50
	maxInfoName  = 50
	maxInfoValue = 200
	maxRequest   = 140
	maxKey       = 77

	locationPath    = "/qr/v2/cob/"
	dueLocationPath = "/qr/v2/cobv/"
	tokenLen        = 32
)

var (
	txIDPattern = regexp.MustCompile(`^[a-zA-Z0-9]{26,35}$`)
	cpfPattern  = regexp.MustCompile(`^[0-9]{11}$`)
	cnpjPattern = regexp.MustCompile(`^[0-9A-Z]{12}[0-9]{2}$`)
)

type Location struct {
	ID        int64
	Token     string // the pixUrlAccessToken
	AccountID string
	TxID      string // of the charge it is bound to; empty while free
	CreatedAt time.Time
	Kind      string // KindCob or KindCobV; a location takes charges of its kind only
}

type Charge struct {
	Kind         string // KindCob or KindCobV
	AccountID    string
	TxID         string
	Revision     int
	Status       string   // ATIVA, REMOVIDA_PELO_USUARIO_RECEBEDOR or REMOVIDA_PELO_PSP as stored; Get gives CONCLUIDA when paid
	Location     Location // ID 0 when the charge was unbound from its location
	Key          string
	AmountCents  int64
	Editable     bool // modalidadeAlteracao 1
	Expiration   int  // seconds from CreatedAt; 0 for a cobv
	PayerRequest string
	Info         []pix.InfoAdicional
	Debtor       *pix.Devedor
	CreatedAt    time.Time

	// Of a cobv only.
	DueDate          time.Time // a civil date (midnight UTC)
	ValidityAfterDue int       // calendar days it can still be paid after DueDate
	Terms            pix.DueTerms

	// Of a Pix Saque or Troco (valor.retirada), an immediate charge only.
	Withdrawal *pix.Retirada

	Paid []payment.Payment // settled payments received with the txid, filled on read
}

type Accounts interface {
	Account(ctx context.Context, id string) (ledger.Account, error)
}

type Keys interface {
	AccountOf(ctx context.Context, key string) (accountID string, found bool, err error)
}

type Payments interface {
	ReceivedPix(ctx context.Context, q payment.ReceivedQuery) ([]payment.Payment, int, error)
}

type Signer interface {
	Sign(payload []byte) (string, error)
}

type Store interface {
	CreateLocation(ctx context.Context, l Location) (Location, error)
	Location(ctx context.Context, accountID string, id int64) (Location, bool, error)
	LocationByToken(ctx context.Context, token string) (Location, bool, error)
	// CreateCharge stores c bound to c.Location.ID; false when the account has the txid already or the location is taken.
	CreateCharge(ctx context.Context, c Charge) (bool, error)
	// CreateChargeWithLocation stores c.Location and c bound to it at once; false, with nothing stored, when the account
	// has the txid already.
	CreateChargeWithLocation(ctx context.Context, c Charge) (Location, bool, error)
	// TxIDTaken tells whether an account of the same holder (tax ID) as accountID, itself included, has a charge with txID.
	TxIDTaken(ctx context.Context, accountID, txID string) (bool, error)
	Charge(ctx context.Context, accountID, txID string) (Charge, bool, error)
	// UpdateCharge stores c if its revision is still c.Revision-1.
	UpdateCharge(ctx context.Context, c Charge) (bool, error)
	// SetStatus changes the status of an ATIVA charge, keeping its revision; false when it is not ATIVA anymore.
	SetStatus(ctx context.Context, accountID, txID, status string) (bool, error)
	// ChargeRevision is the charge as the given revision left it.
	ChargeRevision(ctx context.Context, accountID, txID string, revision int) (Charge, bool, error)
	// Charges lists the charges of an account, oldest first, with the total that match.
	Charges(ctx context.Context, q ListQuery) ([]Charge, int, error)
	Locations(ctx context.Context, q LocationQuery) ([]Location, int, error)
	// Unbind frees the location from its charge, if it has one; false when the account has no such location.
	Unbind(ctx context.Context, accountID string, id int64) (Location, bool, error)
}

type Service struct {
	accounts Accounts
	keys     Keys
	payments Payments
	store    Store
	signer   Signer
	host     string // where locations are served, without the scheme
	city     string // written in the BR Code
	now      func() time.Time
	pastDue  bool   // a cobv may be due before the day it is made: only for tests
	ispb     string // the wallet's, the facilitator of its customers' Pix Saque and Troco
}

// New serves locations at host ("pix.wallet.example" or "localhost:9091"), signed by signer.
func New(accounts Accounts, keys Keys, payments Payments, store Store, signer Signer, host, city string) *Service {
	return &Service{
		accounts: accounts, keys: keys, payments: payments, store: store, signer: signer, host: host, city: city, now: clock.Now,
	}
}

// BRCode is the dynamic QR code of c ("pixCopiaECola"): its location, the holder's name, and one payment only. A charge
// without a location has none: "".
func (s *Service) BRCode(ctx context.Context, c Charge) (string, error) {
	if c.Location.ID == 0 {
		return "", nil
	}
	a, err := s.accounts.Account(ctx, c.AccountID)
	if err != nil {
		return "", err
	}
	return brcode.Encode(brcode.Code{URL: s.URL(c.Location), Name: brcode.Name(a.HolderName), City: s.city, OneUse: true})
}

// WithPastDue lets a cobv be made with a due date already gone, which the API Pix refuses: only for tests, to see the
// fines and interest of a late payment.
func (s *Service) WithPastDue(allow bool) *Service {
	s.pastDue = allow
	return s
}

// CheckHost tells whether locations served at host fit in a BR Code: no scheme, and up to brcode.MaxURL characters
// with the path (the longer one, of a cobv) and the token.
func CheckHost(host string) error {
	switch {
	case host == "" || strings.Contains(host, "://"):
		return fmt.Errorf("%w: public host %q must come without the scheme", ErrInvalid, host)
	case len(host)+len(dueLocationPath)+tokenLen > brcode.MaxURL:
		return fmt.Errorf("%w: public host %q over %d characters: a location must fit in %d", ErrInvalid, host,
			brcode.MaxURL-len(dueLocationPath)-tokenLen, brcode.MaxURL)
	}
	return nil
}

// URL is the location as the BR Code and the API Pix write it: without the scheme.
func (s *Service) URL(l Location) string {
	if l.Kind == KindCobV {
		return s.host + dueLocationPath + l.Token
	}
	return s.host + locationPath + l.Token
}

// NewLocation makes a location for an immediate charge (POST /loc with tipoCob cob).
func (s *Service) NewLocation(ctx context.Context, accountID string) (Location, error) {
	return s.newLocation(ctx, accountID, KindCob)
}

// NewDueLocation makes a location for a charge with a due date (POST /loc with tipoCob cobv).
func (s *Service) NewDueLocation(ctx context.Context, accountID string) (Location, error) {
	return s.newLocation(ctx, accountID, KindCobV)
}

func (s *Service) newLocation(ctx context.Context, accountID, kind string) (Location, error) {
	if _, err := s.activeAccount(ctx, accountID); err != nil {
		return Location{}, err
	}
	return s.store.CreateLocation(ctx, Location{Token: newToken(), AccountID: accountID, CreatedAt: s.now(), Kind: kind})
}

func (s *Service) GetLocation(ctx context.Context, accountID string, id int64) (Location, error) {
	l, found, err := s.store.Location(ctx, accountID, id)
	if err != nil {
		return Location{}, err
	}
	if !found {
		return Location{}, ErrLocationNotFound
	}
	return l, nil
}

// Input is a charge as the receiver asks for it (CobSolicitada). LocationID 0 makes a new location.
type Input struct {
	Key          string
	AmountCents  int64
	Editable     bool
	Expiration   int // 0 means 86400
	PayerRequest string
	Info         []pix.InfoAdicional
	Debtor       *pix.Devedor
	LocationID   int64
	Withdrawal   *pix.Retirada
}

// Create makes a charge; an empty txID has the wallet make one (POST /cob).
func (s *Service) Create(ctx context.Context, accountID, txID string, in Input) (Charge, error) {
	if txID == "" {
		txID = newToken()
	}
	if !txIDPattern.MatchString(txID) {
		return Charge{}, fmt.Errorf("%w: txid has 26 to 35 letters and digits", ErrInvalid)
	}
	if in.Expiration == 0 {
		in.Expiration = pix.DefaultExpiration
	}
	c := Charge{
		Kind: KindCob, AccountID: accountID, TxID: txID, Status: pix.CobActive, Key: in.Key, AmountCents: in.AmountCents,
		Editable: in.Editable, Expiration: in.Expiration, PayerRequest: in.PayerRequest, Info: in.Info, Debtor: in.Debtor,
		CreatedAt: s.now().UTC().Truncate(time.Millisecond), Withdrawal: in.Withdrawal,
	}
	return s.insert(ctx, c, in.LocationID)
}

// insert stores a new charge c, with a new location or bound to the free one of locationID, after checking it.
func (s *Service) insert(ctx context.Context, c Charge, locationID int64) (Charge, error) {
	accountID, txID := c.AccountID, c.TxID
	if err := s.check(ctx, c); err != nil {
		return Charge{}, err
	}
	// Before anything is stored: a charge whose BR Code cannot be made is of no use, and would hold the txid.
	if err := CheckHost(s.host); err != nil {
		return Charge{}, err
	}
	// The manual makes the txid unique per receiver's CPF/CNPJ, not per account.
	if taken, err := s.store.TxIDTaken(ctx, accountID, txID); err != nil {
		return Charge{}, err
	} else if taken {
		return Charge{}, fmt.Errorf("%w: txid already used by a charge of the holder", ErrInvalid)
	}

	var created bool
	var err error
	if locationID == 0 {
		c.Location = Location{Token: newToken(), AccountID: accountID, CreatedAt: c.CreatedAt, Kind: c.Kind}
		c.Location, created, err = s.store.CreateChargeWithLocation(ctx, c)
	} else {
		c.Location, err = s.freeLocation(ctx, c, locationID)
		if err == nil {
			created, err = s.store.CreateCharge(ctx, c)
		}
	}
	if err != nil {
		return Charge{}, err
	}
	if !created {
		return Charge{}, fmt.Errorf("%w: txid or location taken meanwhile", ErrInvalid)
	}
	c.Location.TxID = txID
	return c, nil
}

// Revision is what PATCH /cob/{txid} changes; nil leaves a field as it is.
type Revision struct {
	Remove       bool
	Key          *string
	AmountCents  *int64
	Editable     *bool
	Expiration   *int
	PayerRequest *string
	Info         *[]pix.InfoAdicional
	Debtor       **pix.Devedor
	LocationID   *int64
	Withdrawal   **pix.Retirada
}

// Revise changes an active charge that was not paid, and counts a revision.
func (s *Service) Revise(ctx context.Context, accountID, txID string, r Revision) (Charge, error) {
	c, err := s.Get(ctx, accountID, txID)
	if err != nil {
		return Charge{}, err
	}
	if c.Status != pix.CobActive {
		return Charge{}, fmt.Errorf("%w: the charge is %s", ErrInvalid, c.Status)
	}
	set(&c.Key, r.Key)
	set(&c.AmountCents, r.AmountCents)
	set(&c.Editable, r.Editable)
	set(&c.Expiration, r.Expiration)
	set(&c.PayerRequest, r.PayerRequest)
	set(&c.Info, r.Info)
	set(&c.Debtor, r.Debtor)
	set(&c.Withdrawal, r.Withdrawal)
	return s.update(ctx, c, r.Remove, r.LocationID)
}

// update stores a revision of c, removed or bound to the location of locationID when asked, after checking it.
func (s *Service) update(ctx context.Context, c Charge, remove bool, locationID *int64) (Charge, error) {
	if remove {
		c.Status = pix.CobRemovedByUser
	}
	if locationID != nil && *locationID != c.Location.ID {
		l, err := s.freeLocation(ctx, c, *locationID)
		if err != nil {
			return Charge{}, err
		}
		l.TxID = c.TxID
		c.Location = l
	}
	if err := s.check(ctx, c); err != nil {
		return Charge{}, err
	}
	c.Revision++
	updated, err := s.store.UpdateCharge(ctx, c)
	if err != nil {
		return Charge{}, err
	}
	if !updated {
		return Charge{}, fmt.Errorf("%w: the charge or its location changed meanwhile, read it again", ErrInvalid)
	}
	return c, nil
}

// freeLocation reads the location of id for c: of c's account and kind, and bound to no charge.
func (s *Service) freeLocation(ctx context.Context, c Charge, id int64) (Location, error) {
	l, err := s.GetLocation(ctx, c.AccountID, id)
	switch {
	case err != nil:
		return Location{}, err
	case l.TxID != "":
		return Location{}, fmt.Errorf("%w: location %d is bound to another charge", ErrInvalid, id)
	case l.Kind != c.Kind:
		return Location{}, fmt.Errorf("%w: location %d is of tipoCob %s, not %s", ErrInvalid, id, l.Kind, c.Kind)
	}
	return l, nil
}

func set[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

// Get reads an immediate charge with the payments received for it; one settled payment concludes it.
func (s *Service) Get(ctx context.Context, accountID, txID string) (Charge, error) {
	return s.get(ctx, KindCob, accountID, txID)
}

// get reads a charge of kind: one of the other kind is ErrNotFound, as the API Pix keeps /cob and /cobv apart.
func (s *Service) get(ctx context.Context, kind, accountID, txID string) (Charge, error) {
	c, found, err := s.store.Charge(ctx, accountID, txID)
	if err != nil {
		return Charge{}, err
	}
	if !found || c.Kind != kind {
		return Charge{}, ErrNotFound
	}
	return s.complete(ctx, c)
}

// complete reads the payments received for a stored charge, and gives its status as of now.
func (s *Service) complete(ctx context.Context, c Charge) (Charge, error) {
	var err error
	c.Paid, _, err = s.payments.ReceivedPix(ctx, payment.ReceivedQuery{AccountID: c.AccountID, TxID: c.TxID})
	if err != nil {
		return Charge{}, err
	}
	if c.Status != pix.CobActive {
		return c, nil
	}
	if len(c.Paid) > 0 {
		c.Status = pix.CobConcluded
		return c, nil
	}
	return s.removeIfOrphan(ctx, c)
}

// GetRevision reads a charge as the given revision left it (GET /cob/{txid}?revisao=N); the current one is read as Get
// does, an earlier one as it was stored, without payments.
func (s *Service) GetRevision(ctx context.Context, accountID, txID string, revision int) (Charge, error) {
	return s.getRevision(ctx, KindCob, accountID, txID, revision)
}

func (s *Service) getRevision(ctx context.Context, kind, accountID, txID string, revision int) (Charge, error) {
	c, err := s.get(ctx, kind, accountID, txID)
	if err != nil || revision == c.Revision {
		return c, err
	}
	if revision < 0 || revision > c.Revision {
		return Charge{}, fmt.Errorf("%w: revision %d", ErrNotFound, revision)
	}
	old, found, err := s.store.ChargeRevision(ctx, accountID, txID, revision)
	if err != nil {
		return Charge{}, err
	}
	if !found { // made before revisions were kept
		return Charge{}, fmt.Errorf("%w: revision %d", ErrNotFound, revision)
	}
	return old, nil
}

const maxListPage = 1000

// ListQuery selects the charges of a kind (KindCob when empty) of an account created in [From, To) (GET /cob and GET
// /cobv). Status is as Get gives it.
type ListQuery struct {
	Kind            string
	AccountID       string
	From, To        time.Time
	CPF, CNPJ       string // of the devedor
	LocationPresent *bool
	Status          string
	Limit, Offset   int
}

// List reads the charges of an account as Get does, oldest first, with the total that match.
//
// The status filter reads what is stored, with CONCLUIDA for a paid charge: a charge found orphan while listing (see
// removeIfOrphan) is listed as REMOVIDA_PELO_PSP even under status ATIVA.
func (s *Service) List(ctx context.Context, q ListQuery) ([]Charge, int, error) {
	switch q.Status {
	case "", pix.CobActive, pix.CobConcluded, pix.CobRemovedByUser, pix.CobRemovedByPSP:
	default:
		return nil, 0, fmt.Errorf("%w: status %q", ErrInvalid, q.Status)
	}
	if err := checkPage(q.AccountID, q.From, q.To, q.Limit, q.Offset); err != nil {
		return nil, 0, err
	}
	if q.CPF != "" && q.CNPJ != "" {
		return nil, 0, fmt.Errorf("%w: cpf or cnpj, not both", ErrInvalid)
	}
	if q.Kind == "" {
		q.Kind = KindCob
	}
	list, total, err := s.store.Charges(ctx, q)
	if err != nil {
		return nil, 0, err
	}
	for i, c := range list {
		if list[i], err = s.complete(ctx, c); err != nil {
			return nil, 0, err
		}
	}
	return list, total, nil
}

// LocationQuery selects the locations of an account created in [From, To) (GET /loc), of one kind or, when Kind is
// empty, of both.
type LocationQuery struct {
	Kind          string
	AccountID     string
	From, To      time.Time
	TxIDPresent   *bool
	Limit, Offset int
}

func (s *Service) Locations(ctx context.Context, q LocationQuery) ([]Location, int, error) {
	if err := checkPage(q.AccountID, q.From, q.To, q.Limit, q.Offset); err != nil {
		return nil, 0, err
	}
	return s.store.Locations(ctx, q)
}

func checkPage(accountID string, from, to time.Time, limit, offset int) error {
	switch {
	case accountID == "":
		return fmt.Errorf("%w: account required", ErrInvalid)
	case !from.Before(to):
		return fmt.Errorf("%w: inicio before fim", ErrInvalid)
	case limit < 1 || limit > maxListPage || offset < 0:
		return fmt.Errorf("%w: page out of range", ErrInvalid)
	}
	return nil
}

// Unbind frees a location from its charge (DELETE /loc/{id}/txid); the charge stays, with no location, until a PATCH
// gives it one. Repeating it changes nothing.
func (s *Service) Unbind(ctx context.Context, accountID string, id int64) (Location, error) {
	l, found, err := s.store.Unbind(ctx, accountID, id)
	if err != nil {
		return Location{}, err
	}
	if !found {
		return Location{}, ErrLocationNotFound
	}
	return l, nil
}

// removeIfOrphan removes an active charge whose chave left the account, or whose account is not active anymore: a payer
// would pay the chave's new owner, or be refused. The API Pix counts a revision only on PUT and PATCH.
func (s *Service) removeIfOrphan(ctx context.Context, c Charge) (Charge, error) {
	owner, found, err := s.keys.AccountOf(ctx, c.Key)
	if err != nil {
		return Charge{}, err
	}
	if found && owner == c.AccountID {
		a, err := s.accounts.Account(ctx, c.AccountID)
		if err != nil {
			return Charge{}, err
		}
		if a.Status == ledger.Active {
			return c, nil
		}
	}
	updated, err := s.store.SetStatus(ctx, c.AccountID, c.TxID, pix.CobRemovedByPSP)
	if err != nil {
		return Charge{}, err
	}
	if !updated {
		// Changed meanwhile, by a PATCH or another read: what is stored wins.
		return s.get(ctx, c.Kind, c.AccountID, c.TxID)
	}
	c.Status = pix.CobRemovedByPSP
	return c, nil
}

// PaymentReason tells whether a payment of amountCents, with the Pix Saque or Troco w (nil for none), may pay the
// charge, for payment.OwnCharges: BE17 when the charge does not exist, was removed or expired; DUPL when a payment of it
// was already received, pending included, since the credit waits for the settlement; INDT when the amount differs from a
// fixed one, or the saque or troco from the charge's; "" accepts it.
func (s *Service) PaymentReason(ctx context.Context, accountID, txID string, amountCents int64, w *pix.Withdrawal) (string, error) {
	c, found, err := s.store.Charge(ctx, accountID, txID)
	if err != nil {
		return "", err
	}
	if !found || c.Status != pix.CobActive || !s.payable(c) {
		return "BE17", nil
	}
	_, n, err := s.payments.ReceivedPix(ctx, payment.ReceivedQuery{
		AccountID: accountID, TxID: txID, Statuses: []payment.Status{payment.Pending, payment.Settled}, Limit: 1,
	})
	if err != nil {
		return "", err
	}
	if n > 0 {
		return "DUPL", nil
	}
	if reason := withdrawalReason(c, amountCents, w); reason != "" || c.Withdrawal != nil {
		return reason, nil
	}
	if c.Kind == KindCobV && amountCents != c.Terms.Amount(c.AmountCents, c.DueDate, pix.Today(s.now())).Final {
		return "INDT", nil
	}
	if c.Kind == KindCob && !c.Editable && amountCents != c.AmountCents {
		return "INDT", nil
	}
	return "", nil
}

// payable tells whether c can be paid now: before its expiration, or up to its last day in Brasília for a cobv.
func (s *Service) payable(c Charge) bool {
	if c.Kind == KindCobV {
		return !pix.Today(s.now()).After(pix.LastPayableDay(c.DueDate, c.ValidityAfterDue))
	}
	return s.now().Before(c.CreatedAt.Add(time.Duration(c.Expiration) * time.Second))
}

// Payload is the signed payload of the charge at the location with token (GET /qr/v2/cob/{token}).
func (s *Service) Payload(ctx context.Context, token string) (string, error) {
	l, found, err := s.store.LocationByToken(ctx, token)
	if err != nil {
		return "", err
	}
	if !found || l.TxID == "" || l.Kind != KindCob {
		return "", ErrLocationNotFound
	}
	c, err := s.Get(ctx, l.AccountID, l.TxID)
	if err != nil {
		return "", err
	}
	body, err := jsonOf(s.payloadOf(c))
	if err != nil {
		return "", err
	}
	return s.signer.Sign(body)
}

func (s *Service) payloadOf(c Charge) pix.CobPayload {
	var p pix.CobPayload
	p.Revisao = c.Revision
	p.Calendario.Criacao, p.Calendario.Apresentacao, p.Calendario.Expiracao = c.CreatedAt, s.now().UTC(), c.Expiration
	p.Devedor = c.Debtor
	p.Valor.Original = Amount(c.AmountCents)
	if c.Editable {
		p.Valor.ModalidadeAlteracao = 1
	}
	p.Valor.Retirada = c.Withdrawal
	p.Chave, p.TxID, p.SolicitacaoPagador, p.InfoAdicionais, p.Status = c.Key, c.TxID, c.PayerRequest, c.Info, c.Status
	return p
}

// check applies the rules of CobSolicitada to c.
func (s *Service) check(ctx context.Context, c Charge) error {
	if _, err := s.activeAccount(ctx, c.AccountID); err != nil {
		return err
	}
	if c.Kind == KindCobV {
		if err := s.checkDue(c); err != nil {
			return err
		}
	}
	saque := false
	if c.Withdrawal != nil {
		if err := s.checkWithdrawal(c); err != nil {
			return err
		}
		saque = c.Withdrawal.Saque != nil
	}
	switch {
	case c.Key == "" || len(c.Key) > maxKey:
		return fmt.Errorf("%w: chave required, up to %d characters", ErrInvalid, maxKey)
	case c.AmountCents < 0 || c.AmountCents > 999_999_999_999 || (c.AmountCents == 0 && !c.Editable && !saque):
		return fmt.Errorf("%w: valor.original must be above zero unless modalidadeAlteracao is 1", ErrInvalid)
	case c.Kind == KindCob && c.Expiration <= 0:
		return fmt.Errorf("%w: calendario.expiracao in seconds, above zero", ErrInvalid)
	case utf8.RuneCountInString(c.PayerRequest) > maxRequest:
		return fmt.Errorf("%w: solicitacaoPagador up to %d characters", ErrInvalid, maxRequest)
	case len(c.Info) > maxInfo:
		return fmt.Errorf("%w: up to %d infoAdicionais", ErrInvalid, maxInfo)
	}
	for _, i := range c.Info {
		if i.Nome == "" || utf8.RuneCountInString(i.Nome) > maxInfoName || i.Valor == "" || utf8.RuneCountInString(i.Valor) > maxInfoValue {
			return fmt.Errorf("%w: infoAdicionais need nome (up to %d) and valor (up to %d)", ErrInvalid, maxInfoName, maxInfoValue)
		}
	}
	if d := c.Debtor; d != nil {
		switch {
		case d.CPF != "" && d.CNPJ != "":
			return fmt.Errorf("%w: devedor has cpf or cnpj, not both", ErrInvalid)
		case (d.CPF != "" || d.CNPJ != "") != (d.Nome != ""):
			return fmt.Errorf("%w: devedor.nome goes with a cpf or a cnpj", ErrInvalid)
		case d.CPF != "" && !cpfPattern.MatchString(d.CPF), d.CNPJ != "" && !cnpjPattern.MatchString(d.CNPJ):
			return fmt.Errorf("%w: devedor's cpf or cnpj", ErrInvalid)
		case utf8.RuneCountInString(d.Nome) > 200 || utf8.RuneCountInString(d.Logradouro) > 200 ||
			utf8.RuneCountInString(d.Cidade) > 200 || len(d.UF) > 2 || len(d.CEP) > 8:
			return fmt.Errorf("%w: devedor's nome, logradouro, cidade, uf or cep too long", ErrInvalid)
		}
	}
	owner, found, err := s.keys.AccountOf(ctx, c.Key)
	if err != nil {
		return err
	}
	if !found || owner != c.AccountID {
		return fmt.Errorf("%w: the chave is not of the account", ErrInvalid)
	}
	return nil
}

func (s *Service) activeAccount(ctx context.Context, id string) (ledger.Account, error) {
	if id == "" {
		return ledger.Account{}, fmt.Errorf("%w: account required", ErrInvalid)
	}
	a, err := s.accounts.Account(ctx, id)
	if err != nil {
		return ledger.Account{}, err
	}
	if a.Status != ledger.Active {
		return ledger.Account{}, ledger.ErrAccountNotActive
	}
	return a, nil
}

// Amount writes cents as the API Pix does: "10.50".
func Amount(cents int64) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }

func newToken() string {
	b := make([]byte, tokenLen/2)
	_, _ = rand.Read(b)
	return strings.ToLower(hex.EncodeToString(b))
}
