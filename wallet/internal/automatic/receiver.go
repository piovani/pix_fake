package automatic

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"time"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/clock"
	"pixfake/wallet/internal/schedule"
)

// The wallet as the receiver's PSP of the Pix Automático (Manual de Fluxos 5.1.1 and 5.2.1; /rec, /solicrec and /cobr
// of the API Pix). A customer, a company, makes a recurrence and asks the payer to confirm it through the payer's PSP
// (a request: pain.009). The payer's PSP acknowledges it (pain.012 PDNG) and, once its user accepts, confirms it
// (pain.012 CFDB), which the wallet confirms back: Jornada 1. Each charge of the recurrence then goes as a pain.013 the
// payer's PSP schedules or refuses (pain.014), and is paid on its date with a pacs.008 AUTO the wallet checks against
// the charge. Either side cancels the recurrence with a pain.011.

var (
	ErrRecurrenceNotFound = errors.New("automatic: recurrence not found")
	ErrRequestNotFound    = errors.New("automatic: recurrence request not found")
	ErrUnavailable        = errors.New("automatic: the SPI did not take the message")
)

// Status of a recurrence (RecStatus of the API Pix).
const (
	RecCreated   = "CRIADA"
	RecApproved  = "APROVADA"
	RecRejected  = "REJEITADA"
	RecCancelled = "CANCELADA"
)

// Status of a request (SolicRecStatus).
const (
	ReqCreated   = "CRIADA"
	ReqSent      = "ENVIADA"
	ReqReceived  = "RECEBIDA"
	ReqRejected  = "REJEITADA"
	ReqAccepted  = "ACEITA"
	ReqExpired   = "EXPIRADA" // computed when read
	ReqCancelled = "CANCELADA"
)

// Status of a charge (CobRStatus) and of each of its tries.
const (
	ChargeCreated   = "CRIADA"
	ChargeActive    = "ATIVA"
	ChargeConcluded = "CONCLUIDA"
	ChargeExpired   = "EXPIRADA" // computed when read
	ChargeRejected  = "REJEITADA"
	ChargeCancelled = "CANCELADA"

	TryRequested = "SOLICITADA"
	TryScheduled = "AGENDADA"
	TryPaid      = "PAGA"
	TryCancelled = "CANCELADA"
	TryRejected  = "REJEITADA"
	TryExpired   = "EXPIRADA" // computed when read
)

// Journeys of a recurrence (ativacao.tipoJornada).
const (
	JourneyUndefined = "AGUARDANDO_DEFINICAO"
	Journey1         = "JORNADA_1"
	Journey2         = "JORNADA_2"
	Journey3         = "JORNADA_3"
	Journey4         = "JORNADA_4"
)

// Who ended a recurrence or a charge (encerramento.cancelamento.solicitante).
const (
	ByPayerPSP    = "PSP_PAGADOR"
	ByPayer       = "USUARIO_PAGADOR"
	ByReceiverPSP = "PSP_RECEBEDOR"
	ByReceiver    = "USUARIO_RECEBEDOR"
)

// Retry policies (politicaRetentativa).
const (
	NoRetries     = "NAO_PERMITE"
	ThreeRetries7 = "PERMITE_3R_7D"
)

// Frequencies maps the periodicidade of the API Pix to the frequency of the pain.009.
var Frequencies = map[string]string{"SEMANAL": "WEEK", "MENSAL": "MNTH", "TRIMESTRAL": "QURT", "SEMESTRAL": "MIAN", "ANUAL": "YEAR"}

// Update is an entry of atualizacao: a status and when it was reached.
type Update struct {
	Status string
	At     time.Time
}

// Closing is how a recurrence, a request or a charge ended: refused (Rejection) or cancelled by By, with a code.
type Closing struct {
	Rejection bool
	By        string
	Code      string
	Detail    string
}

// Recurrence is a recurrence a customer of the wallet, the receiver, made (rec).
type Recurrence struct {
	ID            string // idRec: RR or RN + ISPB + date + 11
	AccountID     string
	Status        string
	DebtorTaxID   string // vinculo.devedor
	DebtorName    string
	Contract      string
	Object        string
	Frequency     string // periodicidade: SEMANAL, MENSAL...
	FirstDate     string // YYYY-MM-DD
	FinalDate     string
	AmountCents   int64 // valorRec; 0 when the amount varies
	FloorCents    int64 // valorMinimoRecebedor
	RetryPolicy   string
	Agreement     string // recebedor.convenio
	CreditorName  string
	CreditorTaxID string
	// the payer, as the request or the confirmation names it
	PayerISPB       string
	PayerTaxID      string
	PayerBranch     string
	PayerAccount    string
	PayerCity       string // codMun the payer's PSP sent with the confirmation
	Journey         string
	JourneyTxID     string
	ConfirmationRef string // the IS... of the payer's confirmation, which the wallet's own confirmation refers to
	Closing         *Closing
	History         []Update
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// RecurrenceRequest is a request for the payer to confirm a recurrence (solicrec), sent as a pain.009.
type RecurrenceRequest struct {
	ID           string // idSolicRec: SC + ISPB + date + 11
	RecurrenceID string
	AccountID    string
	Status       string
	ExpiresAt    time.Time
	PayerISPB    string
	PayerBranch  string
	PayerAccount string
	PayerTaxID   string
	Reason       string // the code the payer's PSP refused it with
	History      []Update
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// RecurringCharge is a charge of a recurrence (cobr), sent as a pain.013.
type RecurringCharge struct {
	TxID              string
	RecurrenceID      string
	AccountID         string
	Status            string
	DueDate           string // dataDeVencimento
	AmountCents       int64
	Info              string // infoAdicional, the message of the pain.013 and the pacs.008
	BusinessDayAdjust bool   // ajusteDiaUtil: a due date on a weekend or holiday is settled the next business day
	Debtor            ChargeDebtor
	Receiver          pix.Party // the account the money goes to
	RetryPolicy       string
	DebtorTaxID       string // of the recurrence, for the lists
	Agreement         string
	Closing           *Closing
	Attempts          []Attempt
	History           []Update
	CreatedAt         time.Time
	UpdatedAt         time.Time

	Paid []payment.Payment `json:"-"` // the settled payment of a try, filled on read
}

// ChargeDebtor is the devedor of a charge: contact details only, the payer being the recurrence's.
type ChargeDebtor struct {
	Email  string
	Street string
	City   string
	State  string
	ZIP    string
}

// Attempt is a try of a charge (tentativa): one pain.013, paid with its EndToEndId on Date.
type Attempt struct {
	EndToEndID string
	Date       string // dataLiquidacao
	Kind       string // AGND, NTAG or RIFL
	Status     string
	Reason     string // the pain.014 code that refused it
	History    []Update
}

type RecurrenceQuery struct {
	AccountID   string
	From, To    time.Time // To excluded
	DebtorTaxID string
	Status      string
	Agreement   string
	Limit       int
	Offset      int
}

type ChargeQuery struct {
	AccountID    string
	RecurrenceID string
	From, To     time.Time // To excluded; zero for no bound
	DebtorTaxID  string
	Status       string
	Agreement    string
	Limit        int // 0 for all
	Offset       int
}

type ReceiverStore interface {
	// CreateRecurrence stores r; false when its id is taken.
	CreateRecurrence(ctx context.Context, r Recurrence) (bool, error)
	Recurrence(ctx context.Context, id string) (Recurrence, bool, error)
	// UpdateRecurrence applies change under a lock and stores the result when it returns true.
	UpdateRecurrence(ctx context.Context, id string, change func(*Recurrence) bool) (Recurrence, error)
	Recurrences(ctx context.Context, q RecurrenceQuery) ([]Recurrence, int, error)

	CreateRequest(ctx context.Context, r RecurrenceRequest) error
	Request(ctx context.Context, id string) (RecurrenceRequest, bool, error)
	UpdateRequest(ctx context.Context, id string, change func(*RecurrenceRequest) bool) (RecurrenceRequest, error)
	// Requests lists the requests of a recurrence, oldest first.
	Requests(ctx context.Context, recurrenceID string) ([]RecurrenceRequest, error)

	// CreateCharge stores c and its tries; false when its txid is taken.
	CreateCharge(ctx context.Context, c RecurringCharge) (bool, error)
	Charge(ctx context.Context, txID string) (RecurringCharge, bool, error)
	ChargeByEndToEnd(ctx context.Context, endToEndID string) (RecurringCharge, bool, error)
	UpdateCharge(ctx context.Context, txID string, change func(*RecurringCharge) bool) (RecurringCharge, error)
	Charges(ctx context.Context, q ChargeQuery) ([]RecurringCharge, int, error)
}

type ReceivedPayments interface {
	// ReceivedByEndToEnd is a settled payment the account received, or payment.ErrPaymentNotFound.
	ReceivedByEndToEnd(ctx context.Context, accountID, endToEndID string) (payment.Payment, error)
}

// Journeys confirms the recurrences the payer's PSP confirms without a request of the wallet: the journeys of a QR code
// (2 to 4). It returns the journey (ativacao.tipoJornada) and the txid of its charge, if any; ok false refuses the
// confirmation (AP07).
type Journeys interface {
	Journey(ctx context.Context, r Recurrence, confirmation pix.Mandate) (journey, txID string, ok bool, err error)
}

type Receiver struct {
	accounts   Accounts
	payments   ReceivedPayments
	bank       Bank
	store      ReceiverStore
	ispb       string
	allowToday bool
	journeys   Journeys
	cancels    *Service // sends the camt.055; set by Service.WithReceiver
	loc        *time.Location
	now        func() time.Time
}

func NewReceiver(accounts Accounts, payments ReceivedPayments, bank Bank, store ReceiverStore, ispb string) *Receiver {
	loc, err := time.LoadLocation(schedule.Zone)
	if err != nil {
		panic(err) // embedded by time/tzdata
	}
	return &Receiver{accounts: accounts, payments: payments, bank: bank, store: store, ispb: ispb, loc: loc, now: clock.Now}
}

// WithAllowToday accepts charges due today or tomorrow, for tests and demos; the payer's PSP asks for two days (FCD2).
func (s *Receiver) WithAllowToday(allow bool) *Receiver {
	s.allowToday = allow
	return s
}

// WithJourneys has j decide the confirmations that come without a request (the journeys of a QR code).
func (s *Receiver) WithJourneys(j Journeys) *Receiver {
	s.journeys = j
	return s
}

// SetClock replaces the clock, for tests.
func (s *Receiver) SetClock(now func() time.Time) { s.now = now }

func (s *Receiver) today() time.Time {
	y, m, d := s.now().In(s.loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func (s *Receiver) stamp() time.Time { return s.now().UTC().Truncate(time.Millisecond) }

func (s *Receiver) send(ctx context.Context, kind string, body []byte, err error) error {
	if err != nil {
		return err
	}
	if _, err := s.bank.Send(ctx, body); err != nil {
		slog.WarnContext(ctx, "send pain message", "kind", kind, "err", err)
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}

var (
	cpfRe     = regexp.MustCompile(`^[0-9]{11}$`)
	cnpjRe    = regexp.MustCompile(`^[0-9A-Z]{12}[0-9]{2}$`)
	ispbRe    = regexp.MustCompile(`^[0-9A-Z]{8}$`)
	branchRe  = regexp.MustCompile(`^[0-9]{1,4}$`)
	accountRe = regexp.MustCompile(`^[0-9A-Za-z]{1,20}$`)
	txIDRe    = regexp.MustCompile(`^[a-zA-Z0-9]{26,35}$`)
)

func validTaxID(s string) bool { return cpfRe.MatchString(s) || cnpjRe.MatchString(s) }

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
}

// holder is the account of a customer that receives: active, and a company's.
func (s *Receiver) holder(ctx context.Context, accountID string) (ledger.Account, error) {
	acct, err := s.accounts.Account(ctx, accountID)
	switch {
	case errors.Is(err, ledger.ErrAccountNotFound):
		return acct, invalid("unknown account")
	case err != nil:
		return acct, err
	case acct.Status != ledger.Active:
		return acct, invalid("the account is not active")
	case !cnpjRe.MatchString(acct.TaxID):
		return acct, invalid("the receiver of a Pix Automático is a company (CNPJ)")
	}
	return acct, nil
}

// RecurrenceInput is what a customer gives to make a recurrence.
type RecurrenceInput struct {
	DebtorTaxID string
	DebtorName  string
	Contract    string
	Object      string
	Frequency   string // SEMANAL, MENSAL, TRIMESTRAL, SEMESTRAL or ANUAL
	FirstDate   string
	FinalDate   string
	AmountCents int64 // a fixed amount, or
	FloorCents  int64 // the lowest maximum the payer may set; both zero: the amount varies freely
	RetryPolicy string
	Agreement   string
}

// CreateRecurrence makes a recurrence of the account, CRIADA until the payer confirms it.
func (s *Receiver) CreateRecurrence(ctx context.Context, accountID string, in RecurrenceInput) (Recurrence, error) {
	first, errFirst := time.Parse(time.DateOnly, in.FirstDate)
	var final time.Time
	var errFinal error
	if in.FinalDate != "" {
		final, errFinal = time.Parse(time.DateOnly, in.FinalDate)
	}
	switch {
	case !validTaxID(in.DebtorTaxID) || in.DebtorName == "" || len([]rune(in.DebtorName)) > 140:
		return Recurrence{}, invalid("vinculo.devedor needs a cpf or cnpj and a nome of up to 140 characters")
	case in.Contract == "" || len(in.Contract) > 35 || len(in.Object) > 35:
		return Recurrence{}, invalid("vinculo.contrato is required; contrato and objeto up to 35 characters")
	case Frequencies[in.Frequency] == "":
		return Recurrence{}, invalid("calendario.periodicidade is SEMANAL, MENSAL, TRIMESTRAL, SEMESTRAL or ANUAL")
	case errFirst != nil || errFinal != nil:
		return Recurrence{}, invalid("calendario dates are YYYY-MM-DD")
	case first.Before(s.today()):
		return Recurrence{}, invalid("calendario.dataInicial is before today")
	case in.FinalDate != "" && final.Before(first):
		return Recurrence{}, invalid("calendario.dataFinal is before calendario.dataInicial")
	case in.AmountCents < 0 || in.FloorCents < 0 || (in.AmountCents > 0 && in.FloorCents > 0):
		return Recurrence{}, invalid("valor.valorRec or valor.valorMinimoRecebedor, not both")
	case in.RetryPolicy != NoRetries && in.RetryPolicy != ThreeRetries7:
		return Recurrence{}, invalid("politicaRetentativa is NAO_PERMITE or PERMITE_3R_7D")
	case len(in.Agreement) > 60:
		return Recurrence{}, invalid("recebedor.convenio up to 60 characters")
	}
	acct, err := s.holder(ctx, accountID)
	if err != nil {
		return Recurrence{}, err
	}
	prefix := "RN"
	if in.RetryPolicy == ThreeRetries7 {
		prefix = "RR"
	}
	now := s.stamp()
	r := Recurrence{
		AccountID: accountID, Status: RecCreated, DebtorTaxID: in.DebtorTaxID, DebtorName: in.DebtorName,
		Contract: in.Contract, Object: in.Object, Frequency: in.Frequency, FirstDate: in.FirstDate, FinalDate: in.FinalDate,
		AmountCents: in.AmountCents, FloorCents: in.FloorCents, RetryPolicy: in.RetryPolicy, Agreement: in.Agreement,
		CreditorName: acct.HolderName, CreditorTaxID: acct.TaxID, Journey: JourneyUndefined,
		History: []Update{{RecCreated, now}}, CreatedAt: now, UpdatedAt: now,
	}
	for range 3 {
		if r.ID, err = pix.NewMandateID(prefix, s.ispb, now); err != nil {
			return Recurrence{}, err
		}
		created, err := s.store.CreateRecurrence(ctx, r)
		if err != nil || created {
			return r, err
		}
	}
	return Recurrence{}, errors.New("automatic: no free recurrence id")
}

// Recurrence is a recurrence of the account with its requests, oldest first.
func (s *Receiver) Recurrence(ctx context.Context, accountID, id string) (Recurrence, []RecurrenceRequest, error) {
	r, found, err := s.store.Recurrence(ctx, id)
	if err != nil {
		return Recurrence{}, nil, err
	}
	if !found || r.AccountID != accountID {
		return Recurrence{}, nil, ErrRecurrenceNotFound
	}
	list, err := s.store.Requests(ctx, id)
	for i := range list {
		list[i] = s.viewRequest(list[i])
	}
	return r, list, err
}

// Recurrences lists the recurrences of an account made in [From, To), oldest first, with the total that match.
func (s *Receiver) Recurrences(ctx context.Context, q RecurrenceQuery) ([]Recurrence, int, error) {
	if q.AccountID == "" || q.Limit <= 0 || !q.From.Before(q.To) {
		return nil, 0, invalid("account, window and page required")
	}
	return s.store.Recurrences(ctx, q)
}

func (s *Receiver) viewRequest(r RecurrenceRequest) RecurrenceRequest {
	if open(r) && !s.now().Before(r.ExpiresAt) {
		r.Status = ReqExpired
		r.History = append(r.History, Update{ReqExpired, r.ExpiresAt})
	}
	return r
}

// open tells whether a request still waits for the payer.
func open(r RecurrenceRequest) bool {
	return r.Status == ReqCreated || r.Status == ReqSent || r.Status == ReqReceived
}

// withPayer is r with the payer named by the request.
func (r Recurrence) withPayer(req RecurrenceRequest) Recurrence {
	r.PayerISPB, r.PayerTaxID, r.PayerBranch, r.PayerAccount = req.PayerISPB, req.PayerTaxID, req.PayerBranch, req.PayerAccount
	return r
}

func (s *Receiver) mandateOf(r Recurrence, requestID, ref string, events ...pix.MandateEvent) pix.Mandate {
	return pix.Mandate{
		ID: r.ID, RequestID: requestID, Ref: ref, Frequency: Frequencies[r.Frequency], FirstDate: r.FirstDate,
		FinalDate: r.FinalDate, AmountCents: r.AmountCents, FloorCents: r.FloorCents, CreditorName: r.CreditorName,
		CreditorTaxID: r.CreditorTaxID, CreditorISPB: s.ispb, PayerTaxID: r.PayerTaxID, PayerISPB: r.PayerISPB,
		PayerBranch: r.PayerBranch, PayerAccount: r.PayerAccount, PayerCity: r.PayerCity, Contract: r.Contract,
		Description: r.Object, Events: events,
	}
}

// RequestInput is a request for the payer to confirm a recurrence: who pays, and until when they may confirm.
type RequestInput struct {
	RecurrenceID string
	ExpiresAt    time.Time
	PayerISPB    string
	PayerBranch  string
	PayerAccount string
	PayerTaxID   string
}

// CreateRequest asks the payer's PSP to have its user confirm a recurrence still CRIADA (pain.009). A recurrence takes
// one request at a time. A payer at the wallet itself is refused: both sides would be the wallet, which the SPI does not
// route, and the wallet does not confirm a recurrence inside.
func (s *Receiver) CreateRequest(ctx context.Context, accountID string, in RequestInput) (RecurrenceRequest, Recurrence, error) {
	switch {
	case !ispbRe.MatchString(in.PayerISPB):
		return RecurrenceRequest{}, Recurrence{}, invalid("destinatario.ispbParticipante has 8 characters")
	case in.PayerISPB == s.ispb:
		return RecurrenceRequest{}, Recurrence{}, invalid("the payer's PSP is this wallet: a recurrence between two of its customers is not supported, as the SPI routes no Pix Automático message from a participant to itself")
	case !accountRe.MatchString(in.PayerAccount) || (in.PayerBranch != "" && !branchRe.MatchString(in.PayerBranch)):
		return RecurrenceRequest{}, Recurrence{}, invalid("destinatario.conta (up to 20) and destinatario.agencia (up to 4 digits)")
	case !validTaxID(in.PayerTaxID):
		return RecurrenceRequest{}, Recurrence{}, invalid("destinatario needs a cpf or cnpj")
	case !in.ExpiresAt.After(s.now()):
		return RecurrenceRequest{}, Recurrence{}, invalid("calendario.dataExpiracaoSolicitacao is not in the future")
	}
	rec, _, err := s.Recurrence(ctx, accountID, in.RecurrenceID)
	if err != nil {
		return RecurrenceRequest{}, Recurrence{}, err
	}
	if rec.Status != RecCreated {
		return RecurrenceRequest{}, rec, fmt.Errorf("%w: the recurrence is %s, a request needs it CRIADA", ErrStatus, rec.Status)
	}
	if _, err := s.holder(ctx, accountID); err != nil {
		return RecurrenceRequest{}, rec, err
	}
	list, err := s.store.Requests(ctx, rec.ID)
	if err != nil {
		return RecurrenceRequest{}, rec, err
	}
	for _, r := range list {
		if open(s.viewRequest(r)) {
			return RecurrenceRequest{}, rec, fmt.Errorf("%w: the recurrence has a request waiting (%s)", ErrStatus, r.ID)
		}
	}
	now := s.stamp()
	id, err := pix.NewMandateID("SC", s.ispb, now)
	if err != nil {
		return RecurrenceRequest{}, rec, err
	}
	req := RecurrenceRequest{
		ID: id, RecurrenceID: rec.ID, AccountID: accountID, Status: ReqCreated, ExpiresAt: in.ExpiresAt.UTC(),
		PayerISPB: in.PayerISPB, PayerBranch: in.PayerBranch, PayerAccount: in.PayerAccount, PayerTaxID: in.PayerTaxID,
		History: []Update{{ReqCreated, now}}, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.store.CreateRequest(ctx, req); err != nil {
		return RecurrenceRequest{}, rec, err
	}
	m := s.mandateOf(rec.withPayer(req), req.ID, "", pix.MandateEvent{Type: "CRTN", At: rec.CreatedAt},
		pix.MandateEvent{Type: "CRAT", At: now}, pix.MandateEvent{Type: "EXPR", At: req.ExpiresAt})
	_, body, err := pix.NewPain009(s.ispb, m, now)
	if err := s.send(ctx, pix.KindPain009, body, err); err != nil {
		// the payer's PSP never got it: it does not hold the recurrence for another request
		if _, uerr := s.store.UpdateRequest(ctx, req.ID, func(r *RecurrenceRequest) bool {
			r.Status, r.UpdatedAt = ReqCancelled, s.stamp()
			r.History = append(r.History, Update{ReqCancelled, r.UpdatedAt})
			return true
		}); uerr != nil {
			slog.WarnContext(ctx, "cancel a request not sent", "request", req.ID, "err", uerr)
		}
		return RecurrenceRequest{}, rec, err
	}
	req, err = s.store.UpdateRequest(ctx, req.ID, func(r *RecurrenceRequest) bool {
		if r.Status != ReqCreated { // the payer's PSP answered first
			return false
		}
		r.Status, r.UpdatedAt = ReqSent, s.stamp()
		r.History = append(r.History, Update{ReqSent, r.UpdatedAt})
		return true
	})
	return s.viewRequest(req), rec, err
}

// Request is a request of the account, with its recurrence.
func (s *Receiver) Request(ctx context.Context, accountID, id string) (RecurrenceRequest, Recurrence, error) {
	req, found, err := s.store.Request(ctx, id)
	if err != nil {
		return RecurrenceRequest{}, Recurrence{}, err
	}
	if !found || req.AccountID != accountID {
		return RecurrenceRequest{}, Recurrence{}, ErrRequestNotFound
	}
	rec, found, err := s.store.Recurrence(ctx, req.RecurrenceID)
	if err == nil && !found {
		err = ErrRecurrenceNotFound
	}
	return s.viewRequest(req), rec, err
}

// CancelRecurrence has the customer cancel a recurrence CRIADA or APROVADA. The payer's PSP is told (pain.011) when it
// knows of it: SLCR for an approved one, ERSL for a request it still holds. The charges not yet paid are cancelled.
func (s *Receiver) CancelRecurrence(ctx context.Context, accountID, id string) (Recurrence, error) {
	rec, requests, err := s.Recurrence(ctx, accountID, id)
	if err != nil {
		return Recurrence{}, err
	}
	if rec.Status != RecCreated && rec.Status != RecApproved {
		return rec, fmt.Errorf("%w: the recurrence is %s", ErrStatus, rec.Status)
	}
	reason, told := "SLCR", rec
	if rec.Status == RecCreated {
		reason, told = "ERSL", Recurrence{}
		for _, r := range requests {
			if r.Status == ReqSent || r.Status == ReqReceived {
				told = rec.withPayer(r)
			}
		}
	}
	changed := false
	rec, err = s.store.UpdateRecurrence(ctx, id, func(r *Recurrence) bool {
		if r.Status != RecCreated && r.Status != RecApproved {
			return false
		}
		s.close(r, RecCancelled, &Closing{By: ByReceiver, Code: reason, Detail: closingDetail[reason]})
		changed = true
		return true
	})
	if err != nil {
		return Recurrence{}, err
	}
	if !changed {
		return rec, fmt.Errorf("%w: the recurrence is %s", ErrStatus, rec.Status)
	}
	if err := s.afterCancel(ctx, rec, reason, ByReceiver); err != nil {
		return rec, err
	}
	if told.ID == "" {
		return rec, nil
	}
	now := s.now()
	reqID, err := pix.NewMandateID("IC", s.ispb, now)
	if err != nil {
		return rec, err
	}
	m := s.mandateOf(told, reqID, "", pix.MandateEvent{Type: "CRTN", At: rec.CreatedAt}, pix.MandateEvent{Type: "CLTN", At: now})
	_, body, err := pix.NewPain011(s.ispb, pix.MandateCancellation{Originator: rec.CreditorTaxID, Reason: reason, Mandate: m}, now)
	return rec, s.send(ctx, pix.KindPain011, body, err)
}

// close ends r with status and why.
func (s *Receiver) close(r *Recurrence, status string, c *Closing) {
	r.Status, r.Closing, r.UpdatedAt = status, c, s.stamp()
	r.History = append(r.History, Update{status, r.UpdatedAt})
}

// afterCancel ends the requests still open and the charges not yet paid of a cancelled recurrence.
func (s *Receiver) afterCancel(ctx context.Context, rec Recurrence, code, by string) error {
	requests, err := s.store.Requests(ctx, rec.ID)
	if err != nil {
		return err
	}
	for _, r := range requests {
		if !open(r) {
			continue
		}
		if _, err := s.store.UpdateRequest(ctx, r.ID, func(r *RecurrenceRequest) bool {
			if !open(*r) {
				return false
			}
			r.Status, r.UpdatedAt = ReqCancelled, s.stamp()
			r.History = append(r.History, Update{ReqCancelled, r.UpdatedAt})
			return true
		}); err != nil {
			return err
		}
	}
	charges, _, err := s.store.Charges(ctx, ChargeQuery{AccountID: rec.AccountID, RecurrenceID: rec.ID})
	if err != nil {
		return err
	}
	for _, c := range charges {
		if c.Status != ChargeCreated && c.Status != ChargeActive {
			continue
		}
		if paid, err := s.paid(ctx, c); err != nil || paid {
			return err
		}
		if _, err := s.store.UpdateCharge(ctx, c.TxID, func(c *RecurringCharge) bool {
			if c.Status != ChargeCreated && c.Status != ChargeActive {
				return false
			}
			s.markCancelled(c, &Closing{By: by, Code: "SLCR", Detail: "the recurrence was cancelled (" + code + ")"})
			return true
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Receiver) markCancelled(c *RecurringCharge, why *Closing) {
	now := s.stamp()
	for i := range c.Attempts {
		if a := &c.Attempts[i]; a.Status == TryRequested || a.Status == TryScheduled {
			a.Status = TryCancelled
			a.History = append(a.History, Update{TryCancelled, now})
		}
	}
	c.Status, c.Closing, c.UpdatedAt = ChargeCancelled, why, now
	c.History = append(c.History, Update{ChargeCancelled, now})
}

// closingDetail describes the codes a recurrence or a charge ends with.
var closingDetail = map[string]string{
	"AP13": "the payer does not know the receiver", "AP14": "the payer refused the recurrence",
	"AP15": "the payer's PSP does not offer the Pix Automático", "SLCR": "cancelled by the receiver",
	"SLDB": "cancelled by the payer", "SLBD": "cancelled by the payer", "CCLD": "the recurrence was cancelled",
	"ACCT": "the account was closed", "BLCK": "the account is blocked", "OTHR": "cancelled", "ERSL": "the request was cancelled by the receiver",
	"ACCL": "the payer's account was closed", "FRUD": "cancelled for suspected fraud", "DCSD": "the payer died",
	"PCFD": "cancelled by the payer's PSP", "CPCL": "cancelled by the payer's PSP",
	"AB10": "the payer's account cannot be debited", "AC05": "the payer's account is closed",
	"AC06": "the payer's account is blocked", "AM02": "above the payer's maximum", "AM09": "not the recurrence's amount",
	"DENC": "another payer", "CRNC": "another receiver", "DTED": "outside the recurrence's dates",
	"DTNT": "a new try too late", "FCD1": "more than 10 days ahead", "FCD2": "less than 2 days ahead",
	"IRNT": "the recurrence allows no new tries", "MIDI": "the payer's PSP does not know the recurrence",
	"MSUC": "the recurrence is not active at the payer's PSP", "NIEC": "a try is still scheduled",
	"NIPA": "the charge was paid", "NITX": "no first try of the charge", "QUNT": "too many new tries",
}

func describe(code string) string {
	if d, ok := closingDetail[code]; ok {
		return d
	}
	return "refused with " + code
}

func newTxID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
