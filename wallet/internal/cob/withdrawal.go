package cob

import (
	"fmt"
	"regexp"

	"pixfake/wallet/internal/pix"
)

// Pix Saque and Pix Troco: an immediate charge with valor.retirada, of a customer of the wallet acting as an agent of
// the wallet, the withdrawal service facilitator (Manual de Padrões para Iniciação do Pix 2.10.0, section 2.7.1.1).

var withdrawalAmount = regexp.MustCompile(`^[0-9]{1,10}\.[0-9]{2}$`)

// WithISPB sets the wallet's ISPB, the only facilitator (prestadorDoServicoDeSaque) a charge of a saque or troco may
// name: the wallet is the one that pays the agent back.
func (s *Service) WithISPB(ispb string) *Service {
	s.ispb = ispb
	return s
}

// checkWithdrawal applies the rules of valor.retirada to c, which has one.
func (s *Service) checkWithdrawal(c Charge) error {
	item, purpose := c.Withdrawal.Item()
	if item == nil {
		return fmt.Errorf("%w: valor.retirada has a saque or a troco, not both", ErrInvalid)
	}
	cash, ok := pix.Cents(item.Valor)
	change := purpose == pix.PurposeChange
	switch {
	case c.Kind != KindCob:
		return fmt.Errorf("%w: only an immediate charge has valor.retirada", ErrInvalid)
	case c.Editable:
		return fmt.Errorf("%w: valor.modalidadeAlteracao of a saque or troco is 0", ErrInvalid)
	case !change && c.AmountCents != 0:
		return fmt.Errorf("%w: valor.original of a saque is 0.00", ErrInvalid)
	case change && c.AmountCents == 0:
		return fmt.Errorf("%w: valor.original of a troco is the purchase, above zero", ErrInvalid)
	case !ok || !withdrawalAmount.MatchString(item.Valor):
		return fmt.Errorf("%w: valor.retirada's valor %q is not like 10.50", ErrInvalid, item.Valor)
	case item.ModalidadeAlteracao != 0 && item.ModalidadeAlteracao != 1:
		return fmt.Errorf("%w: valor.retirada's modalidadeAlteracao is 0 or 1", ErrInvalid)
	case item.ModalidadeAlteracao == 0 && cash == 0:
		return fmt.Errorf("%w: valor.retirada's valor is above zero unless modalidadeAlteracao is 1", ErrInvalid)
	case item.ModalidadeAgente != pix.AgentCommerce && item.ModalidadeAgente != pix.AgentOther &&
		(change || item.ModalidadeAgente != pix.AgentFacilitator):
		return fmt.Errorf("%w: modalidadeAgente AGTEC, AGTOT or, of a saque, AGPSS", ErrInvalid)
	case s.ispb == "" || item.PrestadorDoServicoDeSaque != s.ispb:
		return fmt.Errorf("%w: prestadorDoServicoDeSaque is the wallet's ISPB %s", ErrInvalid, s.ispb)
	}
	return nil
}

// withdrawalReason is INDT when the payment's Pix Saque or Troco w does not match the charge c, or only one of them has
// one; "" otherwise.
func withdrawalReason(c Charge, amountCents int64, w *pix.Withdrawal) string {
	if c.Withdrawal == nil && w == nil {
		return ""
	}
	if c.Withdrawal == nil || w == nil {
		return "INDT"
	}
	item, purpose := c.Withdrawal.Item()
	cash, _ := pix.Cents(item.Valor)
	switch {
	case w.Purpose != purpose, w.AgentMode != item.ModalidadeAgente, w.Facilitator != item.PrestadorDoServicoDeSaque,
		w.PurchaseCents != c.AmountCents, w.CashCents <= 0, w.CashCents+w.PurchaseCents != amountCents,
		item.ModalidadeAlteracao == 0 && w.CashCents != cash:
		return "INDT"
	}
	return ""
}
