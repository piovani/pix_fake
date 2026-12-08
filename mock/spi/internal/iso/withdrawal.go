package iso

// SetWithdrawal makes tx a Pix Saque (purpose OTHR, purchase "") or a Pix Troco (GSCB) made through an agent of modality
// mode (AGTEC, AGTOT or AGFSS) of the facilitator with ISPB issuer. The amount of tx is left as it is.
func (tx *CreditTransfer) SetWithdrawal(purpose, mode, issuer, cash, purchase string) {
	s := &Structured{RfrdDocInf: &ReferredDocument{}}
	s.RfrdDocInf.Tp.CdOrPrtry.Prtry, s.RfrdDocInf.Tp.Issr = mode, issuer
	s.RfrdDocAmt = &struct {
		AdjstmntAmtAndRsn []Adjustment `xml:"AdjstmntAmtAndRsn"`
	}{}
	if purchase != "" {
		s.RfrdDocAmt.AdjstmntAmtAndRsn = append(s.RfrdDocAmt.AdjstmntAmtAndRsn, Adjustment{Amount{Ccy: "BRL", Value: purchase}, "VLCP"})
	}
	s.RfrdDocAmt.AdjstmntAmtAndRsn = append(s.RfrdDocAmt.AdjstmntAmtAndRsn, Adjustment{Amount{Ccy: "BRL", Value: cash}, "VLDN"})
	tx.Purpose.Cd = purpose
	if tx.RmtInf == nil {
		tx.RmtInf = &Remittance{}
	}
	tx.RmtInf.Strd = s
}
