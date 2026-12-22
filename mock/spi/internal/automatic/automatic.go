// Package automatic is the Pix Automático in the SPI mock (catalog spi.5.13.2, Manual de Fluxos 5): the SPI forwards the
// pain.009, pain.011, pain.012, pain.013 and pain.014 between the two participants, and the simulated banks play the
// receiver's PSP: they ask a payer to authorize a recurrence, send its charges, cancel it, answer what the payer's PSP
// sends, and settle the pacs.008 of a charge against the instruction it pays. They play the payer's PSP too (payer.go):
// they take a request for a customer, schedule its charges and pay them on their date.
//
// A recurrence may also be offered by composite QR code instead of asked with a pain.009 (qr.go).
package automatic

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"time"
	_ "time/tzdata" // the dates of the Pix are days in Brasília

	"pixfake/mock/spi/internal/charge"
	"pixfake/mock/spi/internal/clock"
	"pixfake/mock/spi/internal/iso"
	"pixfake/mock/spi/internal/pix"
	"pixfake/mock/spi/internal/spi"
)

var (
	ErrNotFound = errors.New("automatic: not found")
	ErrExists   = errors.New("automatic: already exists")
	ErrInvalid  = errors.New("automatic: invalid")
	ErrConflict = errors.New("automatic: not possible in the current status")
)

// Status of a recurrence at the simulated bank.
const (
	Offered   = "OFFERED"   // by QR code: no payer yet
	Sent      = "SENT"      // pain.009 sent, no answer yet
	Received  = "RECEIVED"  // the payer's PSP answered PDNG: waiting for its user
	Approved  = "APPROVED"  // the payer confirmed (CFDB) and the bank confirmed back
	Rejected  = "REJECTED"  // refused by the payer's PSP or its user
	Cancelled = "CANCELLED" // by either side
)

// Status of an instruction (a pain.013).
const (
	InstructionSent      = "SENT"
	InstructionScheduled = "SCHEDULED" // pain.014 ACSP
	InstructionRefused   = "REFUSED"   // pain.014 RJCT
	InstructionPaid      = "PAID"      // its pacs.008 settled
	InstructionCancelled = "CANCELLED" // the recurrence was cancelled first
)

// Recurrence is a recurrence of a customer of a simulated bank, sent to a payer for authorization (Jornada 1) or offered
// by QR code (Jornadas 2 to 4), when the payer is known only once it confirms.
type Recurrence struct {
	ID            string // idRecorrencia: R + R/N (retries allowed or not) + ISPB + date + 11
	Participant   string // the simulated bank
	RequestID     string // idSolicitacaoRecorrencia of the pain.009
	Account       string
	Branch        string
	AccountType   string
	CreditorName  string
	CreditorTaxID string // a CNPJ
	PayerISPB     string
	PayerBranch   string
	PayerAccount  string
	PayerTaxID    string
	Frequency     string // WEEK, MNTH, QURT, MIAN, YEAR
	FirstDate     string // YYYY-MM-DD
	FinalDate     string // empty: no end
	AmountCents   int64  // fixed amount; 0 when it varies
	FloorCents    int64  // the lowest maximum the payer may set; 0 for none
	Contract      string
	Description   string
	Status        string
	Reason        string // of a rejection or cancellation
	CancelledBy   string // PAYER or RECEIVER
	// the idInformacaoStatus of the payer's confirmation, which the bank's own confirmation refers to
	ConfirmationID string
	PayerCity      string // codMunIBGE the payer's PSP sent
	CreatedAt      time.Time
	ExpiresAt      time.Time // of the pain.009, or of the offer of a QR code
	UpdatedAt      time.Time

	// Of a recurrence offered by QR code only: Journey is 0 otherwise.
	Journey           int
	Token             string // of its location
	ChargeTxID        string // the charge paid along (journeys 3 and 4)
	StaticKey         string // the key of a static code paid along (journey 4)
	StaticAmountCents int64
	DebtorName        string
	DebtorTaxID       string
}

// Retries tells whether the recurrence allows new tries after a due date (its id is RR...).
func (r Recurrence) Retries() bool { return len(r.ID) > 1 && r.ID[1] == 'R' }

// Instruction is a charge of a recurrence, sent as a pain.013 to be paid on Date.
type Instruction struct {
	EndToEndID  string
	Participant string
	TxID        string // idConciliacaoRecebedor, the same in every try of a charge
	MandateID   string
	Date        string // YYYY-MM-DD
	AmountCents int64
	Purpose     string // AGND, NTAG or RIFL
	Message     string
	Status      string
	Reason      string
	CreatedAt   time.Time
	UpdatedAt   time.Time

	// the last cancellation of this charge, empty when none
	CancellationID        string
	CancellationBy        string // PAYER or RECEIVER
	CancellationReason    string
	CancellationStatus    string
	CancellationRejection string // camt.029 code
}

type Store interface {
	CreateRecurrence(ctx context.Context, r Recurrence) error // ErrExists
	Recurrence(ctx context.Context, id string) (Recurrence, error)
	RecurrenceByToken(ctx context.Context, token string) (Recurrence, error)
	// UpdateRecurrence applies change under a lock; it stores the result when change returns true.
	UpdateRecurrence(ctx context.Context, id string, change func(*Recurrence) bool) (Recurrence, error)
	CreateInstruction(ctx context.Context, in Instruction) error // ErrExists
	Instruction(ctx context.Context, endToEndID string) (Instruction, error)
	UpdateInstruction(ctx context.Context, endToEndID string, change func(*Instruction) bool) (Instruction, error)
	Instructions(ctx context.Context, mandateID string) ([]Instruction, error)
	PayerStore
}

// Service routes the Pix Automático messages and plays the simulated banks.
type Service struct {
	svc          *spi.Service
	store        Store
	accounts     pix.AccountStore
	participants pix.Participants
	log          *slog.Logger
	loc          *time.Location
	now          func() time.Time
	charges      *charge.Service // of the QR codes; nil: none
}

func New(svc *spi.Service, store Store, accounts pix.AccountStore, participants pix.Participants, log *slog.Logger) *Service {
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		panic(err) // embedded by time/tzdata
	}
	return &Service{svc: svc, store: store, accounts: accounts, participants: participants, log: log, loc: loc, now: clock.Now}
}

// SetClock replaces the clock, for tests.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

var _ spi.Handler = (*Service)(nil)

// Handle forwards a pain message, or the camt.055 or camt.029 of a charge, a participant sent to the other side. The SPI reads only what it needs to route it:
// the business rules are the participants'.
func (s *Service) Handle(ctx context.Context, sender string, m spi.Message) {
	hdr, err := iso.Header(m.Body)
	if err != nil {
		s.sendError(ctx, sender, m, "XML inválido", "AppHdr", err.Error())
		return
	}
	if hdr.Fr.ISPB() != sender {
		s.sendError(ctx, sender, m, "Remetente inválido", "AppHdr/Fr", "the sender in the header is not the participant that sent the message")
		return
	}
	to, err := destination(hdr.MsgDefIdr, sender, m.Body)
	if err != nil {
		s.sendError(ctx, sender, m, "Mensagem inválida", "Document", err.Error())
		return
	}
	switch {
	case !s.participants.Known(to):
		s.sendError(ctx, sender, m, "Participante inexistente", "Document", "the other participant "+to+" is not registered")
		return
	case to == sender:
		s.sendError(ctx, sender, m, "Participante inválido", "Document", "both sides are the same participant: it handles this inside")
		return
	}
	body, err := iso.Readdress(m.Body, pix.SPIISPB, to)
	if err != nil {
		s.sendError(ctx, sender, m, "XML inválido", "Document", err.Error())
		return
	}
	if s.participants.Simulated(to) {
		s.receive(ctx, to, hdr.MsgDefIdr, body)
		return
	}
	if _, err := s.svc.Deliver(ctx, s.participants.Direct(to), body); err != nil {
		s.log.ErrorContext(ctx, "deliver pain message", "to", to, "type", hdr.MsgDefIdr, "error", err)
	}
}

// destination is the participant a message goes to: the other agent of the recurrence or charge.
func destination(def, sender string, body []byte) (string, error) {
	other := func(creditor, debtor string) (string, error) {
		switch sender {
		case creditor:
			return debtor, nil
		case debtor:
			return creditor, nil
		}
		return "", errors.New("the sender is neither participant of the recurrence")
	}
	switch def {
	case iso.Camt055ID:
		m, err := iso.ParseCamt055(body)
		if err != nil {
			return "", err
		}
		return assigned(sender, m.Assignment())
	case iso.Camt029ID:
		m, err := iso.ParseCamt029(body)
		if err != nil {
			return "", err
		}
		return assigned(sender, m.Assignment())
	case iso.Pain009ID:
		m, err := iso.ParsePain009(body)
		if err != nil || len(m.Mandates()) == 0 {
			return "", errors.Join(errors.New("pain.009 without a recurrence"), err)
		}
		r := m.Mandates()[0]
		if r.CdtrAgt.ISPB() != sender {
			return "", errors.New("a pain.009 is sent by the receiver's participant")
		}
		return r.DbtrAgt.ISPB(), nil
	case iso.Pain011ID:
		m, err := iso.ParsePain011(body)
		if err != nil || len(m.Cancellations()) == 0 {
			return "", errors.Join(errors.New("pain.011 without a recurrence"), err)
		}
		r := m.Cancellations()[0].OrgnlMndt.OrgnlMndt
		return other(r.CdtrAgt.ISPB(), r.DbtrAgt.ISPB())
	case iso.Pain012ID:
		m, err := iso.ParsePain012(body)
		if err != nil || len(m.Reports()) == 0 {
			return "", errors.Join(errors.New("pain.012 without a recurrence"), err)
		}
		r := m.Reports()[0].OrgnlMndt.OrgnlMndt
		return other(r.CdtrAgt.ISPB(), r.DbtrAgt.ISPB())
	case iso.Pain013ID:
		m, err := iso.ParsePain013(body)
		if err != nil || len(m.Instructions()) == 0 {
			return "", errors.Join(errors.New("pain.013 without an instruction"), err)
		}
		p := m.Instructions()[0]
		if p.CdtTrfTx.CdtrAgt.ISPB() != sender {
			return "", errors.New("a pain.013 is sent by the receiver's participant")
		}
		return p.DbtrAgt.ISPB(), nil
	case iso.Pain014ID:
		m, err := iso.ParsePain014(body)
		if err != nil || len(m.Statuses()) == 0 {
			return "", errors.Join(errors.New("pain.014 without a status"), err)
		}
		return m.Statuses()[0].TxInfAndSts.OrgnlTxRef.CdtrAgt.ISPB(), nil
	}
	return "", errors.New(def + " is not a Pix Automático message")
}

func assigned(sender string, a iso.Assignment) (string, error) {
	if a.From() != sender {
		return "", errors.New("the assigner is not the participant that sent the message")
	}
	return a.To(), nil
}

// send has the simulated bank send body to the SPI, as a real participant would: it goes through the normal path.
func (s *Service) send(ctx context.Context, bank string, body []byte, err error) error {
	if err != nil {
		return err
	}
	_, err = s.svc.Originate(ctx, bank, body)
	return err
}

func (s *Service) sendError(ctx context.Context, to string, m spi.Message, reason, location, description string) {
	s.log.WarnContext(ctx, "pain message rejected", "sender", to, "resource_id", m.ResourceID, "reason", reason, "description", description)
	body, err := iso.NewAdmi002(pix.SPIISPB, to, msgID(pix.SPIISPB), iso.FormatTime(s.now()), m.ResourceID, reason, location, description).Marshal()
	if err != nil {
		s.log.ErrorContext(ctx, "encode admi.002", "error", err)
		return
	}
	if s.participants.Simulated(to) {
		return
	}
	if _, err := s.svc.Deliver(ctx, s.participants.Direct(to), body); err != nil {
		s.log.ErrorContext(ctx, "deliver admi.002", "error", err)
	}
}

const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func randomText(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

func msgID(ispb string) string { return "M" + ispb + randomText(23) }

// dated is an id of the Pix Automático: prefix + ISPB + date in Brasília + 11 characters (SC, IS, IC, RR, RN).
func (s *Service) dated(prefix, ispb string) string {
	return prefix + ispb + s.now().In(s.loc).Format("20060102") + randomText(11)
}

func money(cents int64) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }
