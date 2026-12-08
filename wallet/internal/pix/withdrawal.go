package pix

import (
	"fmt"
	"regexp"
	"time"
)

// Pix Saque and Pix Troco: cash handed to the payer by an agent of a withdrawal service facilitator (FSS), paid by a
// dynamic QR code whose charge carries valor.retirada (Manual de Padrões para Iniciação do Pix 2.10.0, sections 2.7.1.1
// and 3.2.2). In the pacs.008 they are Purp OTHR (saque) or GSCB (troco), with the agent's modality, the facilitator and
// the amounts in RmtInf/Strd.

const (
	PurposePayment    = "IPAY"
	PurposeWithdrawal = "OTHR" // Pix Saque
	PurposeChange     = "GSCB" // Pix Troco

	ReasonCash     = "VLDN" // valor do recurso em espécie
	ReasonPurchase = "VLCP" // valor da compra, of a Pix Troco
)

// The agent's modalities as the API Pix writes them (modalidadeAgente); AGPSS is AGFSS in the pacs.008.
const (
	AgentCommerce       = "AGTEC"
	AgentOther          = "AGTOT"
	AgentFacilitator    = "AGPSS"
	agentFacilitatorISO = "AGFSS"
)

var ispbPattern = regexp.MustCompile(`^[0-9]{8}$`)

// Withdrawal is the Pix Saque or Troco of a payment, as the pacs.008 carries it. AgentMode is in the API Pix's domain
// (AGPSS, not AGFSS).
type Withdrawal struct {
	Purpose       string `json:"purpose"` // PurposeWithdrawal or PurposeChange
	AgentMode     string `json:"agent_mode"`
	Facilitator   string `json:"facilitator"` // ISPB of the withdrawal service facilitator
	CashCents     int64  `json:"cash_cents"`
	PurchaseCents int64  `json:"purchase_cents,omitempty"` // of a Pix Troco only
}

// Night tells whether t is in the night period of Pix Saque and Troco, 20:00 to 06:00 in Brasília.
func Night(t time.Time) bool {
	h := t.In(brasilia).Hour()
	return h >= 20 || h < 6
}

// Change tells a Pix Troco.
func (w Withdrawal) Change() bool { return w.Purpose == PurposeChange }

// Check applies the rules of the catalog's guide (PACS008.xlsx) on the purpose and the structured block.
func (w Withdrawal) Check(totalCents int64) error {
	switch {
	case w.Purpose != PurposeWithdrawal && w.Purpose != PurposeChange:
		return fmt.Errorf("%w: purpose %q of a withdrawal", ErrBadRequest, w.Purpose)
	case w.AgentMode != AgentCommerce && w.AgentMode != AgentOther && (w.Change() || w.AgentMode != AgentFacilitator):
		return fmt.Errorf("%w: agent modality %q", ErrBadRequest, w.AgentMode)
	case !ispbPattern.MatchString(w.Facilitator):
		return fmt.Errorf("%w: facilitator ISPB %q", ErrBadRequest, w.Facilitator)
	case w.CashCents <= 0 || (w.Change() && w.PurchaseCents <= 0) || (!w.Change() && w.PurchaseCents != 0):
		return fmt.Errorf("%w: a saque has cash only, a troco cash and a purchase", ErrBadRequest)
	case w.CashCents+w.PurchaseCents != totalCents:
		return fmt.Errorf("%w: cash and purchase do not add up to the amount", ErrBadRequest)
	}
	return nil
}

// Retirada is valor.retirada of a charge: a saque or a troco, never both.
type Retirada struct {
	Saque *RetiradaItem `json:"saque,omitempty"`
	Troco *RetiradaItem `json:"troco,omitempty"`
}

type RetiradaItem struct {
	Valor                     string `json:"valor"`
	ModalidadeAlteracao       int    `json:"modalidadeAlteracao"`
	ModalidadeAgente          string `json:"modalidadeAgente"`
	PrestadorDoServicoDeSaque string `json:"prestadorDoServicoDeSaque"`
}

// Item is the saque or the troco, with the purpose that pays it; nil, "" when neither or both are present.
func (r *Retirada) Item() (*RetiradaItem, string) {
	switch {
	case r == nil || (r.Saque == nil) == (r.Troco == nil):
		return nil, ""
	case r.Saque != nil:
		return r.Saque, PurposeWithdrawal
	}
	return r.Troco, PurposeChange
}

type referredDocXML struct {
	Tp struct {
		CdOrPrtry struct {
			Prtry string `xml:"Prtry"`
		} `xml:"CdOrPrtry"`
		Issr string `xml:"Issr"`
	} `xml:"Tp"`
}

type adjustmentXML struct {
	Amt amountXML `xml:"Amt"`
	Rsn string    `xml:"Rsn"`
}

type structuredXML struct {
	RfrdDocInf *referredDocXML `xml:"RfrdDocInf,omitempty"`
	RfrdDocAmt *struct {
		AdjstmntAmtAndRsn []adjustmentXML `xml:"AdjstmntAmtAndRsn"`
	} `xml:"RfrdDocAmt,omitempty"`
}

func structuredOf(w Withdrawal) *structuredXML {
	s := &structuredXML{RfrdDocInf: &referredDocXML{}}
	mode := w.AgentMode
	if mode == AgentFacilitator {
		mode = agentFacilitatorISO
	}
	s.RfrdDocInf.Tp.CdOrPrtry.Prtry, s.RfrdDocInf.Tp.Issr = mode, w.Facilitator
	s.RfrdDocAmt = &struct {
		AdjstmntAmtAndRsn []adjustmentXML `xml:"AdjstmntAmtAndRsn"`
	}{}
	if w.Change() {
		s.RfrdDocAmt.AdjstmntAmtAndRsn = append(s.RfrdDocAmt.AdjstmntAmtAndRsn,
			adjustmentXML{amountXML{"BRL", formatAmount(w.PurchaseCents)}, ReasonPurchase})
	}
	s.RfrdDocAmt.AdjstmntAmtAndRsn = append(s.RfrdDocAmt.AdjstmntAmtAndRsn,
		adjustmentXML{amountXML{"BRL", formatAmount(w.CashCents)}, ReasonCash})
	return s
}

// withdrawalOf reads the Pix Saque or Troco of a pacs.008; nil for any other purpose. It is not checked: the SPI did.
func withdrawalOf(purpose string, s *structuredXML) *Withdrawal {
	if (purpose != PurposeWithdrawal && purpose != PurposeChange) || s == nil || s.RfrdDocInf == nil {
		return nil
	}
	w := &Withdrawal{Purpose: purpose, AgentMode: s.RfrdDocInf.Tp.CdOrPrtry.Prtry, Facilitator: s.RfrdDocInf.Tp.Issr}
	if w.AgentMode == agentFacilitatorISO {
		w.AgentMode = AgentFacilitator
	}
	if s.RfrdDocAmt != nil {
		for _, a := range s.RfrdDocAmt.AdjstmntAmtAndRsn {
			cents, _ := parseAmount(a.Amt.Value)
			switch a.Rsn {
			case ReasonCash:
				w.CashCents = cents
			case ReasonPurchase:
				w.PurchaseCents = cents
			}
		}
	}
	return w
}
