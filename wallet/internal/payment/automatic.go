package payment

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"pixfake/wallet/internal/pix"
)

// MessageHandler takes the SPI messages the payment module does not read (the pain.* of the Pix Automático); handled
// false leaves the message unhandled. An error has it delivered again, as for the other messages.
type MessageHandler interface {
	HandleMessage(ctx context.Context, kind string, m pix.Message) (handled bool, err error)
}

// WithMessages hands h the messages of the stream this module does not read.
func (s *Service) WithMessages(h MessageHandler) *Service {
	s.others = h
	return s
}

// RecurringCharges are the Pix Automático charges of the wallet's customers as receivers (cobr), checked when the
// pacs.008 AUTO that pays one arrives.
type RecurringCharges interface {
	// AutomaticPaymentReason is the code o must be refused with; "" accepts it.
	AutomaticPaymentReason(ctx context.Context, accountID string, o pix.PaymentOrder) (string, error)
}

// WithRecurringCharges has the wallet refuse the payments of the Pix Automático that pay no charge of its customers.
func (s *Service) WithRecurringCharges(c RecurringCharges) *Service {
	s.cobr = c
	return s
}

// AutomaticOrder is a payment of the Pix Automático: the receiver's PSP made the EndToEndId and fixes the txid, the
// amount and the account (pain.013).
type AutomaticOrder struct {
	AccountID   string
	EndToEndID  string
	TxID        string
	AmountCents int64
	Payee       Payee // Participant, TaxID, Branch, AccountNumber, AccountType
	ExpiresAt   time.Time
}

// ResolveAutomatic records what pays o, to be paid with Pay. There is one resolution per EndToEndId: called again, it
// returns the one there is, so a payment cut short is finished instead of made twice. A payee at the wallet itself is a
// book transfer.
func (s *Service) ResolveAutomatic(ctx context.Context, o AutomaticOrder) (Resolution, error) {
	switch {
	case o.AccountID == "" || o.EndToEndID == "" || o.TxID == "":
		return Resolution{}, fmt.Errorf("%w: account, EndToEndId and txid required", ErrInvalid)
	case o.AmountCents <= 0:
		return Resolution{}, fmt.Errorf("%w: amount must be positive", ErrInvalid)
	}
	if res, found, err := s.store.ResolutionByEndToEnd(ctx, o.EndToEndID); err != nil {
		return Resolution{}, err
	} else if found {
		if res.AccountID != o.AccountID || res.TxID != o.TxID || res.AmountCents != o.AmountCents {
			return Resolution{}, ErrResolutionConflict
		}
		return res, nil
	}
	acct, err := s.accounts.Account(ctx, o.AccountID)
	if err != nil {
		return Resolution{}, err
	}
	tag(ctx, o.EndToEndID, "")
	res := Resolution{
		AccountID: acct.ID, EndToEndID: o.EndToEndID, Payee: o.Payee, ExpiresAt: o.ExpiresAt, Initiation: pix.InitiationAutomatic,
		TxID: o.TxID, AmountCents: o.AmountCents,
	}
	if o.Payee.Participant == s.ispb {
		payee, err := s.accounts.AccountByNumber(ctx, o.Payee.Branch, o.Payee.AccountNumber)
		if err != nil {
			return Resolution{}, err
		}
		if payee.ID == acct.ID {
			return Resolution{}, fmt.Errorf("%w: the payee is the payer", ErrInvalid)
		}
		res.BookTransfer, res.PayeeAccountID, res.Payee = true, payee.ID, s.partyOf(payee, "")
	}
	saved, err := s.store.SaveResolution(ctx, res)
	if isCode(err, "23505") { // another run saved it first
		if again, found, rerr := s.store.ResolutionByEndToEnd(ctx, o.EndToEndID); rerr == nil && found {
			return again, nil
		}
	}
	return saved, err
}

func (p *Postgres) ResolutionByEndToEnd(ctx context.Context, endToEndID string) (Resolution, bool, error) {
	var id string
	err := p.pool.QueryRow(ctx, `SELECT id FROM resolutions WHERE end_to_end_id = $1`, endToEndID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Resolution{}, false, nil
	}
	if err != nil {
		return Resolution{}, false, err
	}
	return p.Resolution(ctx, id)
}
