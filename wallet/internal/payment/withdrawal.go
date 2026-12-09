package payment

import (
	"context"
	"fmt"
	"strings"

	"pixfake/wallet/internal/brcode"
	"pixfake/wallet/internal/pix"
)

// The limits the regulation of Pix lets a PSP set for the cash of a Pix Saque or Troco, per transaction: R$ 500 by day,
// R$ 100 from 20:00 to 06:00 in Brasília.
const (
	DefaultWithdrawalDayLimit   = 50000
	DefaultWithdrawalNightLimit = 10000
)

// ErrWithdrawalLimit is the cash of a Pix Saque or Troco above the wallet's limit for the time of day.
var ErrWithdrawalLimit = fmt.Errorf("%w: cash above the limit of Pix Saque and Troco", ErrInvalid)

// WithWithdrawalLimits sets the most cash, in cents, a Pix Saque or Troco may give by day and at night; 0 keeps the
// default.
func (s *Service) WithWithdrawalLimits(dayCents, nightCents int64) *Service {
	if dayCents > 0 {
		s.withdrawalDay = dayCents
	}
	if nightCents > 0 {
		s.withdrawalNight = nightCents
	}
	return s
}

func (s *Service) withdrawalLimit() int64 {
	if pix.Night(s.now()) {
		return s.withdrawalNight
	}
	return s.withdrawalDay
}

// resolveWithdrawal reads a charge of a Pix Saque or Troco (valor.retirada; Manual de Padrões para Iniciação do Pix
// 2.10.0, section 2.7.1.1): a saque has valor.original 0 and the cash in retirada.saque; a troco the purchase in
// valor.original and the cash in retirada.troco. The payer changes neither the purchase nor, unless retirada's
// modalidadeAlteracao is 1, the cash. The amount of the payment is purchase plus cash.
func (s *Service) resolveWithdrawal(ctx context.Context, accountID string, p pix.CobPayload, token string) (QRResolution, error) {
	item, purpose := p.Valor.Retirada.Item()
	if item == nil {
		return QRResolution{}, fmt.Errorf("%w: valor.retirada has a saque or a troco", ErrQRCodeInvalid)
	}
	purchase, ok1 := pix.Cents(p.Valor.Original)
	cash, ok2 := pix.Cents(item.Valor)
	change := purpose == pix.PurposeChange
	switch {
	case !ok1 || !cobAmount.MatchString(p.Valor.Original) || !ok2 || !cobAmount.MatchString(item.Valor):
		return QRResolution{}, fmt.Errorf("%w: valor.original %q, retirada valor %q", ErrQRCodeInvalid, p.Valor.Original, item.Valor)
	case p.Valor.ModalidadeAlteracao != 0:
		return QRResolution{}, fmt.Errorf("%w: valor.original of a saque or troco cannot be changed", ErrQRCodeInvalid)
	case !change && purchase != 0, change && purchase == 0:
		return QRResolution{}, fmt.Errorf("%w: valor.original is 0 in a saque, the purchase in a troco", ErrQRCodeInvalid)
	case item.ModalidadeAlteracao != 0 && item.ModalidadeAlteracao != 1, item.ModalidadeAlteracao == 0 && cash == 0:
		return QRResolution{}, fmt.Errorf("%w: retirada's modalidadeAlteracao and valor", ErrQRCodeInvalid)
	}
	w := pix.Withdrawal{
		Purpose: purpose, AgentMode: item.ModalidadeAgente, Facilitator: item.PrestadorDoServicoDeSaque, CashCents: cash,
		PurchaseCents: purchase,
	}
	editable := item.ModalidadeAlteracao == 1
	probe := w
	if probe.CashCents == 0 {
		probe.CashCents = 1 // only the fields are checked here; the payer types the cash
	}
	if err := probe.Check(probe.CashCents + probe.PurchaseCents); err != nil {
		return QRResolution{}, fmt.Errorf("%w: %v", ErrQRCodeInvalid, err)
	}
	if !editable && cash > s.withdrawalLimit() {
		return QRResolution{}, fmt.Errorf("%w (%d cents)", ErrWithdrawalLimit, s.withdrawalLimit())
	}
	fixed := purchase + cash
	if editable {
		fixed, w.CashCents = 0, 0
	}
	res, err := s.resolve(ctx, Resolution{
		AccountID: accountID, Key: p.Chave, Initiation: InitiationDynamic, TxID: p.TxID, AmountCents: fixed,
		ChargeJWS: token, ChargeRevision: p.Revisao, Withdrawal: &w, CashEditable: editable,
	})
	if err != nil {
		return QRResolution{}, err
	}
	info := make([]string, len(p.InfoAdicionais))
	for i, a := range p.InfoAdicionais {
		info[i] = a.Nome + ": " + a.Valor
	}
	out := QRResolution{
		Resolution: res, Info: strings.Join(info, "; "), PayerRequest: p.SolicitacaoPagador, ExpiresAt: p.ExpiresAt(),
	}
	if editable && cash > 0 {
		out.SuggestedCents = purchase + cash
	}
	return out, nil
}

// resolveStaticWithdrawal reads a static code with the facilitator (fss), a Pix Saque: the code's amount is the cash,
// typed by the payer when absent, and the agent is a store (AGTEC), as other agents must use a dynamic code (manual, annex
// on the mapping of the static code to the pacs.008).
func (s *Service) resolveStaticWithdrawal(ctx context.Context, accountID string, code brcode.Code) (QRResolution, error) {
	if code.AmountCents > s.withdrawalLimit() {
		return QRResolution{}, fmt.Errorf("%w (%d cents)", ErrWithdrawalLimit, s.withdrawalLimit())
	}
	res, err := s.resolve(ctx, Resolution{
		AccountID: accountID, Key: code.Key, Initiation: InitiationStatic, TxID: code.TxID, AmountCents: code.AmountCents,
		Withdrawal: &pix.Withdrawal{
			Purpose: pix.PurposeWithdrawal, AgentMode: pix.AgentCommerce, Facilitator: code.FSS, CashCents: code.AmountCents,
		},
		CashEditable: code.AmountCents == 0,
	})
	if err != nil {
		return QRResolution{}, err
	}
	return QRResolution{Resolution: res, Info: code.Info}, nil
}

// staticWithdrawalReason is INDT when a payment of a static code that gives cash is not what such a code of the wallet
// makes: a saque, by a store, with the wallet as the facilitator. Nothing of the code is stored, so the amount is not
// checked.
func (s *Service) staticWithdrawalReason(initiation string, w *pix.Withdrawal) string {
	if w == nil || initiation != InitiationStatic {
		return ""
	}
	if w.Purpose != pix.PurposeWithdrawal || w.AgentMode != pix.AgentCommerce || w.Facilitator != s.ispb {
		return "INDT"
	}
	return ""
}

// withdrawalOf is the Pix Saque or Troco a payment of amountCents makes for res, nil for any other: the cash is what the
// amount leaves above the purchase when the payer chooses it.
func (s *Service) withdrawalOf(res Resolution, amountCents int64) (*pix.Withdrawal, error) {
	if res.Withdrawal == nil {
		return nil, nil
	}
	w := *res.Withdrawal
	if res.CashEditable {
		w.CashCents = amountCents - w.PurchaseCents
	}
	switch {
	case w.CashCents <= 0:
		return nil, fmt.Errorf("%w: the amount of a saque or troco is the purchase (%d cents) plus the cash", ErrInvalid, w.PurchaseCents)
	case w.CashCents+w.PurchaseCents != amountCents:
		return nil, fmt.Errorf("%w: the QR code sets the amount to %d cents", ErrInvalid, w.CashCents+w.PurchaseCents)
	case w.CashCents > s.withdrawalLimit():
		return nil, fmt.Errorf("%w (%d cents)", ErrWithdrawalLimit, s.withdrawalLimit())
	}
	return &w, nil
}
