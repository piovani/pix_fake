package pix

import (
	"strings"

	"pixfake/mock/spi/internal/iso"
)

// Purposes of a pacs.008 (Purp/Cd) the mock settles.
const (
	PurposePayment    = "IPAY"
	PurposeWithdrawal = "OTHR" // Pix Saque
	PurposeChange     = "GSCB" // Pix Troco
)

// Reasons of the amounts of a Pix Saque or Pix Troco (RfrdDocAmt/AdjstmntAmtAndRsn/Rsn).
const (
	ReasonCash     = "VLDN"
	ReasonPurchase = "VLCP"
)

const (
	reasonBadPurpose     = "FF07"
	reasonBadSum         = "AM12"
	reasonUnknownService = "MD01"
)

// Withdrawal is what a Pix Saque or Pix Troco carries in RmtInf/Strd. It travels with the payment to the simulated
// receiver's decision and is not stored.
type Withdrawal struct {
	Purpose       string // OTHR or GSCB
	AgentMode     string // AGTEC, AGTOT or AGFSS
	Facilitator   string // ISPB of the withdrawal service facilitator
	CashCents     int64  // VLDN
	PurchaseCents int64  // VLCP, of a Pix Troco only
}

// checkPurpose applies the rules of the catalog's guide (PACS008.xlsx) on Purp and RmtInf/Strd: IPAY carries no Strd;
// OTHR one amount VLDN; GSCB two, VLCP and VLDN; both the agent's modality and the facilitator's ISPB. The amounts add up
// to IntrBkSttlmAmt.
func checkPurpose(tx iso.CreditTransfer) *rejection {
	var strd *iso.Structured
	if tx.RmtInf != nil {
		strd = tx.RmtInf.Strd
	}
	switch tx.Purpose.Cd {
	case PurposePayment:
		if strd != nil {
			return reject(reasonBadPurpose, "Strd must be absent when the purpose is IPAY")
		}
		return nil
	case PurposeWithdrawal, PurposeChange:
	default:
		return reject(reasonInvalidContent, "only purposes IPAY, OTHR (Pix Saque) and GSCB (Pix Troco) are supported")
	}
	if strd == nil || strd.RfrdDocInf == nil || strd.RfrdDocAmt == nil {
		return reject(reasonBadPurpose, "Strd with RfrdDocInf and RfrdDocAmt is required when the purpose is %s", tx.Purpose.Cd)
	}
	mode, issuer := strd.RfrdDocInf.Tp.CdOrPrtry.Prtry, strd.RfrdDocInf.Tp.Issr
	switch {
	case !oneOf(mode, "AGTEC", "AGTOT", "AGFSS"):
		return reject(reasonInvalidContent, "agent modality must be AGTEC, AGTOT or AGFSS")
	case tx.Purpose.Cd == PurposeChange && mode == "AGFSS":
		return reject(reasonInvalidContent, "a Pix Troco is made by an agent AGTEC or AGTOT")
	case !ispbPattern.MatchString(issuer):
		return reject(reasonInvalidContent, "Issr must be the ISPB of the withdrawal service facilitator")
	}
	amounts := map[string]int64{}
	for _, a := range strd.RfrdDocAmt.AdjstmntAmtAndRsn {
		cents, ok := ParseAmount(a.Amt.Value)
		switch {
		case a.Amt.Ccy != "BRL" || !ok:
			return reject(reasonInvalidContent, "invalid amount in AdjstmntAmtAndRsn")
		case cents == 0:
			return reject(reasonZeroAmount, "amount in AdjstmntAmtAndRsn is zero")
		case a.Rsn != ReasonCash && a.Rsn != ReasonPurchase:
			return reject(reasonInvalidContent, "Rsn must be VLDN or VLCP")
		}
		if _, dup := amounts[a.Rsn]; dup {
			return reject(reasonBadPurpose, "Rsn %s twice", a.Rsn)
		}
		amounts[a.Rsn] = cents
	}
	_, cash := amounts[ReasonCash]
	_, purchase := amounts[ReasonPurchase]
	switch tx.Purpose.Cd {
	case PurposeWithdrawal:
		if !cash || purchase {
			return reject(reasonBadPurpose, "a Pix Saque has one amount, VLDN")
		}
	case PurposeChange:
		if !cash || !purchase {
			return reject(reasonBadPurpose, "a Pix Troco has two amounts, VLCP and VLDN")
		}
	}
	if total, _ := ParseAmount(tx.Amount.Value); total != amounts[ReasonCash]+amounts[ReasonPurchase] {
		return reject(reasonBadSum, "the amounts of AdjstmntAmtAndRsn do not add up to IntrBkSttlmAmt")
	}
	return nil
}

// checkFacilitator refuses a Pix Saque or Troco whose facilitator is not a participant.
func (p *Processor) checkFacilitator(tx iso.CreditTransfer) *rejection {
	if w := withdrawalOf(tx); w != nil && !p.participants.Known(w.Facilitator) {
		return reject(reasonUnknownService, "the withdrawal service facilitator is not a participant")
	}
	return nil
}

// withdrawalOf reads the Pix Saque or Troco of a transaction checked by checkPurpose; nil for any other.
func withdrawalOf(tx iso.CreditTransfer) *Withdrawal {
	if (tx.Purpose.Cd != PurposeWithdrawal && tx.Purpose.Cd != PurposeChange) || tx.RmtInf == nil || tx.RmtInf.Strd == nil ||
		tx.RmtInf.Strd.RfrdDocInf == nil || tx.RmtInf.Strd.RfrdDocAmt == nil {
		return nil
	}
	s := tx.RmtInf.Strd
	w := &Withdrawal{
		Purpose: tx.Purpose.Cd, AgentMode: s.RfrdDocInf.Tp.CdOrPrtry.Prtry, Facilitator: strings.TrimSpace(s.RfrdDocInf.Tp.Issr),
	}
	for _, a := range s.RfrdDocAmt.AdjstmntAmtAndRsn {
		cents, _ := ParseAmount(a.Amt.Value)
		switch a.Rsn {
		case ReasonCash:
			w.CashCents = cents
		case ReasonPurchase:
			w.PurchaseCents = cents
		}
	}
	return w
}
