// Package locrec is the receiver's side of the journeys of the Pix Automático that start at a composite QR code (Manual
// de Padrões para Iniciação do Pix, section 2.8): the location a recurrence is served at, the code that carries it, and
// which journey a confirmation of the payer's PSP, sent with no request before it, belongs to.
package locrec

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"pixfake/wallet/internal/automatic"
	"pixfake/wallet/internal/brcode"
	"pixfake/wallet/internal/cob"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/clock"
)

var (
	ErrNotFound = errors.New("locrec: location not found")
	ErrInvalid  = errors.New("locrec: invalid")
)

const recPath = "/qr/v2/rec/"

type Location struct {
	ID        int64
	AccountID string
	Token     string
	RecID     string // empty while free
	TxID      string
	CreatedAt time.Time
}

type Store interface {
	Create(ctx context.Context, l Location) (Location, error)
	ByID(ctx context.Context, id int64) (Location, bool, error)
	ByRec(ctx context.Context, recID string) (Location, bool, error)
	ByToken(ctx context.Context, token string) (Location, bool, error)
	List(ctx context.Context, accountID string, from, to time.Time, limit, offset int) ([]Location, int, error)
	// Bind gives a free location the recurrence; false when it is taken or the recurrence has another.
	Bind(ctx context.Context, id int64, recID string) (bool, error)
	Unbind(ctx context.Context, id int64) error
	SetTxID(ctx context.Context, id int64, txID string) error
}

type Recurrences interface {
	// Recurrence reads a recurrence whoever its account is.
	Recurrence(ctx context.Context, id string) (automatic.Recurrence, bool, error)
}

type Charges interface {
	Get(ctx context.Context, accountID, txID string) (cob.Charge, error)
	GetDue(ctx context.Context, accountID, txID string) (cob.Charge, error)
}

type Signer interface {
	Sign(payload []byte) (string, error)
}

type Service struct {
	store      Store
	recs       Recurrences
	charges    Charges
	signer     Signer // nil where no location is served (the worker)
	host, city string
	ispb       string
	now        func() time.Time
}

func New(store Store, recs Recurrences, charges Charges, signer Signer, host, city, ispb string) *Service {
	return &Service{store: store, recs: recs, charges: charges, signer: signer, host: host, city: city, ispb: ispb, now: clock.Now}
}

// URL is the address of a location as a BR Code takes it, without the protocol.
func (s *Service) URL(l Location) string { return s.host + recPath + l.Token }

func (s *Service) Create(ctx context.Context, accountID string) (Location, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return Location{}, err
	}
	return s.store.Create(ctx, Location{AccountID: accountID, Token: hex.EncodeToString(b), CreatedAt: s.now()})
}

func (s *Service) Get(ctx context.Context, accountID string, id int64) (Location, error) {
	l, found, err := s.store.ByID(ctx, id)
	if err == nil && (!found || l.AccountID != accountID) {
		err = ErrNotFound
	}
	return l, err
}

// ByRec is the location of a recurrence, if it has one.
func (s *Service) ByRec(ctx context.Context, recID string) (Location, bool, error) {
	return s.store.ByRec(ctx, recID)
}

func (s *Service) List(ctx context.Context, accountID string, from, to time.Time, limit, offset int) ([]Location, int, error) {
	return s.store.List(ctx, accountID, from, to, limit, offset)
}

// Link offers the recurrence, which must be of the account and still unconfirmed, at the location.
func (s *Service) Link(ctx context.Context, accountID string, id int64, recID string) error {
	l, err := s.Get(ctx, accountID, id)
	if err != nil {
		return err
	}
	r, found, err := s.recs.Recurrence(ctx, recID)
	switch {
	case err != nil:
		return err
	case !found || r.AccountID != accountID || r.Status != automatic.RecCreated:
		return fmt.Errorf("%w: only a recurrence of the account that is CRIADA takes a location", ErrInvalid)
	case len(r.CreditorTaxID) != 14:
		return fmt.Errorf("%w: a recurrence offered by QR code is of a company (CNPJ)", ErrInvalid)
	case l.RecID == recID:
		return nil
	}
	bound, err := s.store.Bind(ctx, id, recID)
	if err == nil && !bound {
		err = fmt.Errorf("%w: the location is taken, or the recurrence has another", ErrInvalid)
	}
	return err
}

func (s *Service) Unlink(ctx context.Context, accountID string, id int64) (Location, error) {
	l, err := s.Get(ctx, accountID, id)
	if err != nil {
		return Location{}, err
	}
	l.RecID, l.TxID = "", ""
	return l, s.store.Unbind(ctx, id)
}

// Offer makes the composite code of a recurrence that has a location: alone (journey 2), with the immediate charge txID
// (journey 3) or with the charge with a due date txID (journey 4).
func (s *Service) Offer(ctx context.Context, accountID string, r automatic.Recurrence, txID string) (journey, code string, err error) {
	l, found, err := s.store.ByRec(ctx, r.ID)
	if err != nil {
		return "", "", err
	}
	if !found || l.AccountID != accountID {
		return "", "", fmt.Errorf("%w: the recurrence has no location", ErrInvalid)
	}
	c := brcode.Code{Name: brcode.Name(r.CreditorName), City: s.city, RecURL: s.URL(l)}
	journey = automatic.Journey2
	if txID != "" {
		charge, err := s.charges.Get(ctx, accountID, txID)
		journey = automatic.Journey3
		if errors.Is(err, cob.ErrNotFound) {
			charge, err = s.charges.GetDue(ctx, accountID, txID)
			journey = automatic.Journey4
		}
		switch {
		case errors.Is(err, cob.ErrNotFound):
			return "", "", fmt.Errorf("%w: no charge of the account with that txid", ErrInvalid)
		case err != nil:
			return "", "", err
		case charge.Status != "ATIVA" || charge.Location.ID == 0 || charge.Withdrawal != nil:
			return "", "", fmt.Errorf("%w: the charge is active, has a location and is no Pix Saque or Troco", ErrInvalid)
		}
		c.URL = s.host + "/qr/v2/" + charge.Kind + "/" + charge.Location.Token
	}
	if err := s.store.SetTxID(ctx, l.ID, txID); err != nil {
		return "", "", err
	}
	code, err = brcode.Encode(c)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return journey, code, nil
}

// Payload is the signed recurrence served at the location with token (GET /qr/v2/rec/{token}).
func (s *Service) Payload(ctx context.Context, token string) (string, error) {
	l, found, err := s.store.ByToken(ctx, token)
	if err != nil {
		return "", err
	}
	if !found || l.RecID == "" {
		return "", ErrNotFound
	}
	r, found, err := s.recs.Recurrence(ctx, l.RecID)
	if err != nil {
		return "", err
	}
	if !found || r.Status != automatic.RecCreated {
		return "", ErrNotFound
	}
	body, err := json.Marshal(payloadOf(r, s.ispb))
	if err != nil {
		return "", err
	}
	return s.signer.Sign(body)
}

func payloadOf(r automatic.Recurrence, ispb string) pix.RecPayload {
	var p pix.RecPayload
	p.IDRec = r.ID
	p.Vinculo.Contract, p.Vinculo.Objeto = r.Contract, r.Object
	d := &pix.Devedor{Nome: r.DebtorName}
	if len(r.DebtorTaxID) == 11 {
		d.CPF = r.DebtorTaxID
	} else {
		d.CNPJ = r.DebtorTaxID
	}
	p.Vinculo.Devedor = d
	p.Calendario.DataInicial, p.Calendario.DataFinal, p.Calendario.Periodicidade = r.FirstDate, r.FinalDate, r.Frequency
	if r.AmountCents > 0 {
		p.Valor.ValorRec = cob.Amount(r.AmountCents)
	}
	if r.FloorCents > 0 {
		p.Valor.ValorMinimoRecebedor = cob.Amount(r.FloorCents)
	}
	p.Recebedor.CNPJ, p.Recebedor.Nome, p.Recebedor.ISPBParticipante = r.CreditorTaxID, r.CreditorName, ispb
	p.PoliticaRetentativa = r.RetryPolicy
	p.Atualizacao = append(p.Atualizacao, struct {
		Status string    `json:"status"`
		Data   time.Time `json:"data"`
	}{pix.RecCreated, r.CreatedAt})
	return p
}

// Journey implements automatic.Journeys: a confirmation with no request is of the QR code of the recurrence's location.
// In journey 3 the immediate charge must have been paid first (Manual de Fluxos 5.1.3).
func (s *Service) Journey(ctx context.Context, r automatic.Recurrence, m pix.Mandate) (journey, txID string, ok bool, err error) {
	l, found, err := s.store.ByRec(ctx, r.ID)
	if err != nil || !found {
		return "", "", false, err
	}
	switch {
	case !m.At("AUT2").IsZero():
		return automatic.Journey2, "", true, nil
	case !m.At("AUT4").IsZero():
		return automatic.Journey4, l.TxID, true, nil
	case m.At("AUT3").IsZero() || l.TxID == "":
		return "", "", false, nil
	}
	charge, err := s.charges.Get(ctx, r.AccountID, l.TxID)
	if errors.Is(err, cob.ErrNotFound) {
		return "", "", false, nil
	}
	if err != nil || charge.Status != "CONCLUIDA" {
		return "", "", false, err
	}
	return automatic.Journey3, l.TxID, true, nil
}
