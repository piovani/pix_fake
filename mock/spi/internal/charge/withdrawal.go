package charge

import (
	"fmt"
	"regexp"

	"pixfake/mock/spi/internal/pix"
)

// Pix Saque and Pix Troco (valor.retirada of the API Pix; Manual de Padrões para Iniciação do Pix 2.10.0, section
// 2.7.1.1): only by a dynamic QR code. A saque has valor.original 0 and the cash in retirada.saque; a troco has the
// purchase in valor.original, above zero, and the cash in retirada.troco. The payer may change neither the purchase nor,
// unless the charge allows it, the cash.

const (
	KindSaque = "saque"
	KindTroco = "troco"
)

// The modalities of the agent (modalidadeAgente of the API Pix). AGPSS goes in the pacs.008 as AGFSS.
const (
	AgentCommerce    = "AGTEC"
	AgentOther       = "AGTOT"
	AgentFacilitator = "AGPSS"
)

var ispbPattern = regexp.MustCompile(`^[0-9]{8}$`)

// Withdrawal is the retirada of a charge; the zero value is none. Stored as JSON.
type Withdrawal struct {
	Kind        string `json:"kind,omitempty"` // KindSaque or KindTroco
	CashCents   int64  `json:"cash_cents,omitempty"`
	Editable    bool   `json:"editable,omitempty"` // modalidadeAlteracao 1 of the cash
	AgentMode   string `json:"agent_mode,omitempty"`
	Facilitator string `json:"facilitator,omitempty"` // prestadorDoServicoDeSaque, an ISPB
}

func (w Withdrawal) Present() bool { return w.Kind != "" }

// Purpose is Purp/Cd of the pacs.008 that pays it.
func (w Withdrawal) Purpose() string {
	if w.Kind == KindTroco {
		return pix.PurposeChange
	}
	return pix.PurposeWithdrawal
}

// checkWithdrawal applies the rules of valor.retirada to in, and fills the facilitator with the bank when left out.
func checkWithdrawal(in *Input) error {
	w := &in.Withdrawal
	if !w.Present() {
		return nil
	}
	if w.Facilitator == "" {
		w.Facilitator = in.Participant
	}
	switch {
	case in.DueDate != "":
		return fmt.Errorf("%w: a cobv has no saque or troco", ErrInvalid)
	case w.Kind != KindSaque && w.Kind != KindTroco:
		return fmt.Errorf("%w: withdrawal kind saque or troco", ErrInvalid)
	case in.Editable:
		return fmt.Errorf("%w: the payer cannot change valor.original of a saque or troco", ErrInvalid)
	case w.Kind == KindSaque && in.AmountCents != 0:
		return fmt.Errorf("%w: a saque has amount 0.00, the cash goes in the withdrawal", ErrInvalid)
	case w.Kind == KindTroco && in.AmountCents <= 0:
		return fmt.Errorf("%w: a troco has the purchase as its amount, above zero", ErrInvalid)
	case w.CashCents < 0 || (w.CashCents == 0 && !w.Editable):
		return fmt.Errorf("%w: the cash is above zero unless the payer may change it", ErrInvalid)
	case w.AgentMode != AgentCommerce && w.AgentMode != AgentOther && (w.Kind == KindTroco || w.AgentMode != AgentFacilitator):
		return fmt.Errorf("%w: agent mode AGTEC, AGTOT or (a saque only) AGPSS", ErrInvalid)
	case !ispbPattern.MatchString(w.Facilitator):
		return fmt.Errorf("%w: the facilitator is an ISPB of 8 digits", ErrInvalid)
	}
	return nil
}

// retirada is valor.retirada of the payload.
type retirada struct {
	Saque *retiradaItem `json:"saque,omitempty"`
	Troco *retiradaItem `json:"troco,omitempty"`
}

type retiradaItem struct {
	Valor                     string `json:"valor"`
	ModalidadeAlteracao       int    `json:"modalidadeAlteracao"`
	ModalidadeAgente          string `json:"modalidadeAgente"`
	PrestadorDoServicoDeSaque string `json:"prestadorDoServicoDeSaque"`
}

func retiradaOf(w Withdrawal) *retirada {
	if !w.Present() {
		return nil
	}
	item := &retiradaItem{Valor: amount(w.CashCents), ModalidadeAgente: w.AgentMode, PrestadorDoServicoDeSaque: w.Facilitator}
	if w.Editable {
		item.ModalidadeAlteracao = 1
	}
	if w.Kind == KindTroco {
		return &retirada{Troco: item}
	}
	return &retirada{Saque: item}
}

// withdrawalMismatch tells why the payment p does not pay the saque or troco of c, or a payment with one a charge
// without it; "" when it does.
func withdrawalMismatch(c Charge, p pix.Payment) string {
	w, pw := c.Withdrawal, p.Withdrawal
	switch {
	case !w.Present() && pw == nil:
		return ""
	case !w.Present():
		return "the charge is not a saque or troco"
	case pw == nil:
		return "the charge is a " + w.Kind + ", the payment is not"
	case pw.Purpose != w.Purpose():
		return "purpose differs from the " + w.Kind
	case pw.AgentMode != pacsAgentMode(w.AgentMode):
		return "agent mode differs from the charge"
	case pw.Facilitator != w.Facilitator:
		return "facilitator differs from the charge"
	case pw.PurchaseCents != c.AmountCents:
		return "purchase differs from the charge"
	case !w.Editable && pw.CashCents != w.CashCents:
		return "cash differs from the charge"
	}
	return ""
}

// pacsAgentMode is how the pacs.008 writes a modality of the API Pix.
func pacsAgentMode(mode string) string {
	if mode == AgentFacilitator {
		return "AGFSS"
	}
	return mode
}
