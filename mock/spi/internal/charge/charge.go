// Package charge plays the receiving side of a dynamic QR code for the simulated banks: immediate charges (cob of the
// API Pix 2.10.0), their BR Code, and the location a payer reads the signed payload from (Manual de Padrões para
// Iniciação do Pix 2.10.0, section 2.7). It is not part of the SPI: in the real world each bank serves its own charges.
package charge

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"pixfake/mock/spi/internal/pix"
)

var (
	ErrNotFound = errors.New("charge: not found")
	ErrExists   = errors.New("charge: txid already used")
	ErrInvalid  = errors.New("charge: invalid")
	// ErrInProgress is an active charge held by a payment in flight: it cannot be removed until that payment ends.
	ErrInProgress = errors.New("charge: has a payment in progress")
	// ErrUnavailable is the DICT not answering whether the key is the account's.
	ErrUnavailable = errors.New("charge: DICT unavailable")
)

const (
	Active    = "ATIVA"
	Concluded = "CONCLUIDA"
	Removed   = "REMOVIDA_PELO_USUARIO_RECEBEDOR"

	DefaultExpiration = 86400
)

const (
	maxLocation = 77 // the URL of a BR Code (Manual de Padrões para Iniciação do Pix 2.10.0, section 2.5.2)
	tokenLen    = 32
	ispbLen     = 8
)

var txIDPattern = regexp.MustCompile(`^[a-zA-Z0-9]{26,35}$`)

// Charge is an immediate charge of a customer of a simulated bank.
type Charge struct {
	Participant  string // ISPB of the simulated bank
	TxID         string
	Token        string // the location's pixUrlAccessToken
	Account      string
	Name         string // the account holder, written in the BR Code
	Key          string
	AmountCents  int64
	Editable     bool // modalidadeAlteracao 1: the payer may change the amount
	Expiration   int  // seconds from CreatedAt
	PayerRequest string
	Status       string
	EndToEndID   string // of the payment that concluded it
	ReservedBy   string // EndToEndId of the payment in flight that holds the charge; empty when none
	CreatedAt    time.Time
	ConcludedAt  time.Time
}

type Store interface {
	CreateCharge(ctx context.Context, c Charge) error // ErrExists when the participant already has the txid
	ChargeByToken(ctx context.Context, token string) (Charge, error)
	Charge(ctx context.Context, participant, txID string) (Charge, error)
	// ReserveCharge holds an active charge for the payment endToEndID, atomically: false when the charge is not active,
	// is unknown, or is held by another payment. Holding it again for the same payment is true.
	ReserveCharge(ctx context.Context, participant, txID, endToEndID string) (bool, error)
	// ReleaseCharge lets go of a charge held by endToEndID; it does nothing when another payment, or none, holds it.
	ReleaseCharge(ctx context.Context, participant, txID, endToEndID string) error
	// ConcludeCharge concludes an active charge held by endToEndID; false otherwise.
	ConcludeCharge(ctx context.Context, participant, txID, endToEndID string, at time.Time) (bool, error)
	// RemoveCharge removes an active charge; false when it is not active (or unknown), ErrInProgress when a payment
	// holds it.
	RemoveCharge(ctx context.Context, participant, txID string) (bool, error)
}

type Service struct {
	store        Store
	accounts     pix.AccountStore
	participants pix.Participants
	base         string   // scheme and host the locations are served at, e.g. http://localhost:8081
	owners       KeyOwner // nil: any key is taken
	now          func() time.Time

	mu   sync.Mutex
	keys map[string]*signer // one signing key per simulated bank, made on first use
}

// New serves charges at base, the mock's public URL ("http://localhost:8081"). The BR Code carries it without the
// scheme, as the manual asks.
func New(store Store, accounts pix.AccountStore, participants pix.Participants, base string) *Service {
	return &Service{
		store: store, accounts: accounts, participants: participants, base: strings.TrimSuffix(base, "/"), now: time.Now,
		keys: map[string]*signer{},
	}
}

// WithKeys has Create refuse a key that owners does not place at the charge's account: a payer resolves the key in the
// DICT and would pay that account instead, leaving the charge active.
func (s *Service) WithKeys(owners KeyOwner) *Service {
	s.owners = owners
	return s
}

// CheckBase tells whether locations served at base ("http://localhost:8081") fit in a BR Code once the scheme is cut.
func CheckBase(base string) error {
	_, host, found := strings.Cut(strings.TrimSuffix(base, "/"), "://")
	if !found || host == "" {
		return fmt.Errorf("%w: public URL %q needs a scheme and a host", ErrInvalid, base)
	}
	if room := maxLocation - len("/qr/v2/") - ispbLen - len("/cob/") - tokenLen; len(host) > room {
		return fmt.Errorf("%w: host of the public URL %q over %d characters: a location must fit in %d", ErrInvalid, base,
			room, maxLocation)
	}
	return nil
}

type Input struct {
	Participant  string
	Account      string
	Key          string
	AmountCents  int64
	Editable     bool
	TxID         string // empty: the bank makes one
	Expiration   int
	PayerRequest string
}

// Create makes a charge and returns it with its BR Code.
func (s *Service) Create(ctx context.Context, in Input) (Charge, string, error) {
	switch {
	case !s.participants.Simulated(in.Participant):
		return Charge{}, "", fmt.Errorf("%w: participant must be a simulated bank", ErrInvalid)
	case in.Key == "" || len(in.Key) > 77:
		return Charge{}, "", fmt.Errorf("%w: key required, up to 77 characters", ErrInvalid)
	case in.AmountCents < 0 || (in.AmountCents == 0 && !in.Editable):
		return Charge{}, "", fmt.Errorf("%w: amount must be positive unless the payer may change it", ErrInvalid)
	case in.TxID != "" && !txIDPattern.MatchString(in.TxID):
		return Charge{}, "", fmt.Errorf("%w: txid has 26 to 35 letters and digits", ErrInvalid)
	case in.Expiration < 0:
		return Charge{}, "", fmt.Errorf("%w: expiration in seconds", ErrInvalid)
	case len([]rune(in.PayerRequest)) > 140:
		return Charge{}, "", fmt.Errorf("%w: payer request up to 140 characters", ErrInvalid)
	}
	acct, err := s.accounts.GetAccount(ctx, in.Participant, in.Account)
	if errors.Is(err, pix.ErrAccountNotFound) {
		return Charge{}, "", fmt.Errorf("%w: account not in the seed of the bank", ErrInvalid)
	}
	if err != nil {
		return Charge{}, "", err
	}
	if s.owners != nil {
		owns, err := s.owners.Owns(ctx, in.Participant, acct.Number, in.Key)
		if err != nil {
			return Charge{}, "", fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		if !owns {
			return Charge{}, "", fmt.Errorf("%w: key %s is not registered in the DICT for the account", ErrInvalid, in.Key)
		}
	}
	c := Charge{
		Participant: in.Participant, TxID: in.TxID, Token: randomText(tokenLen), Account: acct.Number, Name: acct.HolderName,
		Key: in.Key, AmountCents: in.AmountCents, Editable: in.Editable, Expiration: in.Expiration,
		PayerRequest: in.PayerRequest, Status: Active, CreatedAt: s.now().UTC().Truncate(time.Millisecond),
	}
	if c.TxID == "" {
		c.TxID = randomText(32)
	}
	if c.Expiration == 0 {
		c.Expiration = DefaultExpiration
	}
	// Before storing: a charge whose BR Code cannot be made would only hold the txid.
	if loc := s.Location(c); len(loc) > maxLocation {
		return Charge{}, "", fmt.Errorf("%w: location over %d characters: %s", ErrInvalid, maxLocation, loc)
	}
	if err := s.store.CreateCharge(ctx, c); err != nil {
		return Charge{}, "", err
	}
	code, err := s.BRCode(c)
	return c, code, err
}

func (s *Service) Get(ctx context.Context, participant, txID string) (Charge, string, error) {
	c, err := s.store.Charge(ctx, participant, txID)
	if err != nil {
		return Charge{}, "", err
	}
	code, err := s.BRCode(c)
	return c, code, err
}

func (s *Service) Remove(ctx context.Context, participant, txID string) (bool, error) {
	return s.store.RemoveCharge(ctx, participant, txID)
}

// Location is where the payload of c is read, without the scheme.
func (s *Service) Location(c Charge) string {
	return s.host() + "/qr/v2/" + c.Participant + "/cob/" + c.Token
}

func (s *Service) jku(participant string) string { return s.base + "/qr/v2/" + participant + "/jwks" }

func (s *Service) host() string {
	_, host, found := strings.Cut(s.base, "://")
	if !found {
		return s.base
	}
	return host
}

// OnSettled concludes the charge a settled payment of a dynamic QR code paid. Meant for pix.Processor.OnSettled.
func (s *Service) OnSettled(ctx context.Context, p pix.Payment) error {
	if !s.paysCharge(p) {
		return nil
	}
	_, err := s.store.ConcludeCharge(ctx, p.PayeeISPB, p.TxID, p.EndToEndID, p.SettledAt)
	return err
}

// OnRejected releases the charge a rejected (or timed out) payment of a dynamic QR code held, so it can be paid again.
// Meant for pix.Processor.OnRejected.
func (s *Service) OnRejected(ctx context.Context, p pix.Payment) error {
	if !s.paysCharge(p) {
		return nil
	}
	return s.store.ReleaseCharge(ctx, p.PayeeISPB, p.TxID, p.EndToEndID)
}

func (s *Service) paysCharge(p pix.Payment) bool {
	return p.Kind == pix.KindPayment && p.Initiation == "QRDN" && p.TxID != "" && s.participants.Simulated(p.PayeeISPB)
}

func randomText(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = letters[int(b[i])%len(letters)]
	}
	return string(b)
}
