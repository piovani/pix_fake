// Package openfinance is the account holder's side of the Open Finance Brasil Payments API 4.0.0 (docs/): consents and
// Pix payments, with the names and codes of the specification. Only what the mock implements is modelled.
package openfinance

import (
	"context"
	"errors"
	"time"
)

// Statuses of a consent.
const (
	AwaitingAuthorisation = "AWAITING_AUTHORISATION"
	Authorised            = "AUTHORISED"
	Rejected              = "REJECTED"
	Consumed              = "CONSUMED"
)

// Statuses of a payment.
const (
	Received          = "RCVD"
	AcceptedProfile   = "ACCP"
	AcceptedProcessed = "ACPD"
	Pending           = "PDNG"
	Settled           = "ACSC"
	Refused           = "RJCT"
)

const (
	awaitingFor   = 5 * time.Minute
	authorisedFor = time.Hour
)

var Brasilia = time.FixedZone("BRT", -3*60*60)

// DateTime is how the specification writes an instant: RFC 3339, UTC, no fraction.
func DateTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

type Document struct {
	Identification string `json:"identification"`
	Rel            string `json:"rel"`
}

type LoggedUser struct {
	Document Document `json:"document"`
}

type Creditor struct {
	PersonType string `json:"personType"`
	CPFCNPJ    string `json:"cpfCnpj"`
	Name       string `json:"name"`
}

type Account struct {
	ISPB        string `json:"ispb"`
	Issuer      string `json:"issuer,omitempty"`
	Number      string `json:"number"`
	AccountType string `json:"accountType"`
}

type Details struct {
	LocalInstrument string   `json:"localInstrument"`
	QRCode          string   `json:"qrCode,omitempty"`
	Proxy           string   `json:"proxy,omitempty"`
	CreditorAccount *Account `json:"creditorAccount"`
}

type ConsentPayment struct {
	Type         string   `json:"type"`
	Schedule     any      `json:"schedule,omitempty"`
	Date         string   `json:"date,omitempty"`
	Currency     string   `json:"currency"`
	Amount       string   `json:"amount"`
	IBGETownCode string   `json:"ibgeTownCode,omitempty"`
	Details      *Details `json:"details"`
}

// ConsentData is the data object of POST /consents.
type ConsentData struct {
	LoggedUser     *LoggedUser     `json:"loggedUser"`
	BusinessEntity *LoggedUser     `json:"businessEntity,omitempty"`
	Creditor       *Creditor       `json:"creditor"`
	Payment        *ConsentPayment `json:"payment"`
	DebtorAccount  *Account        `json:"debtorAccount,omitempty"`
}

type Amount struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

// PaymentData is one item of the data array of POST /pix/payments.
type PaymentData struct {
	EndToEndID                string   `json:"endToEndId"`
	LocalInstrument           string   `json:"localInstrument"`
	Payment                   *Amount  `json:"payment"`
	CreditorAccount           *Account `json:"creditorAccount"`
	RemittanceInformation     string   `json:"remittanceInformation,omitempty"`
	QRCode                    string   `json:"qrCode,omitempty"`
	Proxy                     string   `json:"proxy,omitempty"`
	CNPJInitiator             string   `json:"cnpjInitiator"`
	TransactionIdentification string   `json:"transactionIdentification,omitempty"`
	IBGETownCode              string   `json:"ibgeTownCode,omitempty"`
	AuthorisationFlow         string   `json:"authorisationFlow,omitempty"`
	ConsentID                 string   `json:"consentId,omitempty"`
}

type Reason struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// Request is what makes a creation idempotent: the key, the body it came with and what was answered.
type Request struct {
	Key      string
	Hash     string
	Response []byte
}

type Consent struct {
	ID            string
	Status        string
	Created       time.Time
	StatusUpdated time.Time
	Expires       time.Time
	Data          ConsentData
	DebtorAccount *Account
	Rejection     *Reason
	Request       Request
}

type Payment struct {
	ID            string
	ConsentID     string
	Status        string
	Created       time.Time
	StatusUpdated time.Time
	Data          PaymentData
	DebtorAccount Account
	Rejection     *Reason
	Request       Request
}

// NewConsent is a consent waiting for its user.
func NewConsent(id string, data ConsentData, now time.Time) Consent {
	now = now.UTC().Truncate(time.Second)
	return Consent{ID: id, Status: AwaitingAuthorisation, Created: now, StatusUpdated: now, Expires: now.Add(awaitingFor),
		Data: data, DebtorAccount: data.DebtorAccount}
}

var ErrTransition = errors.New("the status does not allow this")

func (c *Consent) move(status string, now time.Time) {
	c.Status, c.StatusUpdated = status, now.UTC().Truncate(time.Second)
}

// Expire rejects a consent whose time ran out, and says whether it did.
func (c *Consent) Expire(now time.Time) bool {
	var code, detail string
	switch {
	case now.Before(c.Expires):
		return false
	case c.Status == AwaitingAuthorisation:
		code, detail = "TEMPO_EXPIRADO_AUTORIZACAO", "Consentimento expirou antes que o usuário pudesse confirmá-lo."
	case c.Status == Authorised:
		code, detail = "TEMPO_EXPIRADO_CONSUMO", "O usuário não finalizou o fluxo de pagamento e o consentimento expirou."
	default:
		return false
	}
	c.move(Rejected, now)
	c.Rejection = &Reason{Code: code, Detail: detail}
	return true
}

// Authorise is the user's yes in the holder's channel, paying from debtor.
func (c *Consent) Authorise(debtor Account, now time.Time) error {
	c.Expire(now)
	if c.Status != AwaitingAuthorisation {
		return ErrTransition
	}
	c.DebtorAccount = &debtor
	if creditor := c.Data.Payment.Details.CreditorAccount; creditor.ISPB == debtor.ISPB && creditor.Number == debtor.Number &&
		creditor.Issuer == debtor.Issuer {
		c.move(Rejected, now)
		c.Rejection = &Reason{Code: "CONTAS_ORIGEM_DESTINO_IGUAIS", Detail: "A conta selecionada é igual à conta destino."}
		return nil
	}
	c.move(Authorised, now)
	c.Expires = c.StatusUpdated.Add(authorisedFor)
	return nil
}

// Reject is the holder refusing a consent that was not used.
func (c *Consent) Reject(r Reason, now time.Time) error {
	c.Expire(now)
	if c.Status != AwaitingAuthorisation && c.Status != Authorised {
		return ErrTransition
	}
	c.move(Rejected, now)
	c.Rejection = &r
	return nil
}

// Consume spends an authorised consent on a payment.
func (c *Consent) Consume(now time.Time) error {
	if c.Status != Authorised || !now.Before(c.Expires) {
		return ErrTransition
	}
	c.move(Consumed, now)
	return nil
}

// Advance moves a payment that is not final yet, as the holder processes it.
func (p *Payment) Advance(status string, r *Reason, now time.Time) error {
	if p.Status == Settled || p.Status == Refused {
		return ErrTransition
	}
	p.Status, p.StatusUpdated, p.Rejection = status, now.UTC().Truncate(time.Second), r
	return nil
}

var (
	ErrNotFound = errors.New("not found")
	ErrExists   = errors.New("the idempotency key was used")
)

// Store keeps consents and payments. The functions given to it run with the record locked, and nothing is written when
// they fail.
type Store interface {
	// CreateConsent answers ErrExists, and the consent that has the key, when the key was used.
	CreateConsent(ctx context.Context, c Consent) (Consent, error)
	Consent(ctx context.Context, id string) (Consent, error)
	UpdateConsent(ctx context.Context, id string, change func(*Consent) error) (Consent, error)
	// Consume changes the consent and stores the payment made with it, both or neither. It answers ErrExists when the
	// payment's idempotency key was used.
	Consume(ctx context.Context, consentID string, pay func(*Consent) (Payment, error)) (Payment, error)
	Payment(ctx context.Context, id string) (Payment, error)
	PaymentByKey(ctx context.Context, key string) (Payment, error)
	UpdatePayment(ctx context.Context, id string, change func(*Payment) error) (Payment, error)
	Consents(ctx context.Context) ([]Consent, error)
	Payments(ctx context.Context) ([]Payment, error)
	Reset(ctx context.Context) error
}
