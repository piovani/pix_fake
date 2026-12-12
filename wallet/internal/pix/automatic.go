package pix

import (
	"encoding/xml"
	"fmt"
	"time"
)

// The messages of the Pix Automático (catalog spi.5.13.2): the receiver's PSP asks the payer's PSP to have its user
// authorize a recurrence (pain.009); both answer with a report (pain.012) and may cancel it (pain.011); the receiver's
// PSP sends each charge (pain.013) and the payer's PSP accepts or refuses to schedule it (pain.014).

const (
	KindPain009 = "pain.009"
	KindPain011 = "pain.011"
	KindPain012 = "pain.012"
	KindPain013 = "pain.013"
	KindPain014 = "pain.014"

	msgPain009 = "pain.009.spi.1.1"
	msgPain011 = "pain.011.spi.1.3"
	msgPain012 = "pain.012.spi.1.4"
	msgPain013 = "pain.013.spi.2.2"
	msgPain014 = "pain.014.spi.2.4"

	nsPain009 = "https://www.bcb.gov.br/pi/pain.009/1.1"
	nsPain011 = "https://www.bcb.gov.br/pi/pain.011/1.3"
	nsPain012 = "https://www.bcb.gov.br/pi/pain.012/1.4"
	nsPain013 = "https://www.bcb.gov.br/pi/pain.013/2.2"
	nsPain014 = "https://www.bcb.gov.br/pi/pain.014/2.4"

	// InitiationAutomatic is the initiation of a payment of the Pix Automático; it goes with priority NORM and PAGAGD.
	InitiationAutomatic = "AUTO"
)

// Status of a recurrence in a pain.012.
const (
	MandatePending   = "PDNG" // the payer's PSP got the request, its user has not decided
	MandateConfirmed = "CFDB" // confirmed by the payer
	MandateCancelled = "CCLD"
)

// Purposes of a pain.013.
const (
	PurposeSchedule = "AGND" // the first try of a charge
	PurposeRetry    = "NTAG" // a new try after the due date
	PurposeResend   = "RIFL" // a resend on the due date after a settlement error
)

// MandateEvent is a dated event of a recurrence: CRTN (created), CRAT (request sent), EXPR (request expires), UPDT,
// AUT1 (authorized by the payer), CLTN (cancelled)...
type MandateEvent struct {
	Type string
	At   time.Time
}

// Mandate is a recurrence as the pain.009, pain.011 and pain.012 carry it.
type Mandate struct {
	ID        string // idRecorrencia, R + R/N (new tries after the due date or not) + ISPB + date + 11
	RequestID string // SC (pain.009), IS (pain.012) or IC (pain.011) + ISPB + date + 11
	Ref       string // in a pain.012: the request it answers
	Frequency string // WEEK, MNTH, QURT, MIAN, YEAR
	FirstDate string // YYYY-MM-DD
	FinalDate string
	// a fixed amount, or the lowest maximum the payer may set (pain.009 only); both zero when the amount varies
	AmountCents   int64
	FloorCents    int64
	CreditorName  string
	CreditorTaxID string // a CNPJ
	CreditorISPB  string
	PayerTaxID    string
	PayerISPB     string
	PayerBranch   string
	PayerAccount  string
	PayerCity     string // codMun IBGE of the payer, in the payer's confirmation
	Contract      string
	Description   string
	// who owes, when it is not the payer (UltmtDbtr)
	DebtorName  string
	DebtorTaxID string
	Events      []MandateEvent
}

// Retries tells whether the recurrence allows new tries after a due date.
func (m Mandate) Retries() bool { return len(m.ID) > 1 && m.ID[1] == 'R' }

// At is the time of the event typ, zero when absent.
func (m Mandate) At(typ string) time.Time {
	for _, e := range m.Events {
		if e.Type == typ {
			return e.At
		}
	}
	return time.Time{}
}

// MandateReport is a pain.012: Accepted with Status, or refused with Reason.
type MandateReport struct {
	Accepted bool
	Reason   string
	Status   string
	Mandate  Mandate
}

// MandateCancellation is a pain.011: Originator (CPF or CNPJ) cancels Mandate for Reason (SLDB, SLCR, ERSL...).
type MandateCancellation struct {
	Originator string
	Reason     string
	Mandate    Mandate
}

// Instruction is a pain.013: a charge of a recurrence, paid on Date with the EndToEndId the receiver's PSP made.
type Instruction struct {
	TxID        string // idConciliacaoRecebedor, the TxId of the pacs.008
	EndToEndID  string
	MandateID   string
	Date        string    // due date, YYYY-MM-DD
	RequestedAt time.Time // AGND only
	AmountCents int64
	Purpose     string
	PayerTaxID  string
	PayerISPB   string
	Receiver    Party // ISPB, TaxID, Branch, Account, AccountType
	Message     string
}

// InstructionStatus is a pain.014: the payer's PSP schedules (Reason empty) or refuses an instruction.
type InstructionStatus struct {
	TxID          string
	EndToEndID    string
	Reason        string
	DecidedAt     time.Time
	ReceiverISPB  string
	ReceiverTaxID string
}

type mandateXML struct {
	MndtID    string `xml:"MndtId"`
	MndtReqID string `xml:"MndtReqId"`
	Ocrncs    struct {
		SeqTp string `xml:"SeqTp"`
		Frqcy struct {
			Tp string `xml:"Tp"`
		} `xml:"Frqcy"`
		FrstColltnDt string `xml:"FrstColltnDt"`
		FnlColltnDt  string `xml:"FnlColltnDt,omitempty"`
	} `xml:"Ocrncs"`
	TrckgInd  string     `xml:"TrckgInd"`
	ColltnAmt *amountXML `xml:"ColltnAmt,omitempty"`
	Adjstmnt  *struct {
		DtAdjstmntRuleInd string    `xml:"DtAdjstmntRuleInd"`
		Amt               amountXML `xml:"Amt"`
	} `xml:"Adjstmnt,omitempty"`
	Cdtr struct {
		Nm string       `xml:"Nm"`
		ID privateIDXML `xml:"Id"`
	} `xml:"Cdtr"`
	CdtrAgt agentXML `xml:"CdtrAgt"`
	Dbtr    struct {
		PstlAdr *struct {
			TwnNm string `xml:"TwnNm"`
		} `xml:"PstlAdr,omitempty"`
		ID privateIDXML `xml:"Id"`
	} `xml:"Dbtr"`
	DbtrAcct struct {
		ID struct {
			Othr accountIDXML `xml:"Othr"`
		} `xml:"Id"`
	} `xml:"DbtrAcct"`
	DbtrAgt   agentXML `xml:"DbtrAgt"`
	UltmtDbtr *struct {
		Nm string       `xml:"Nm"`
		ID privateIDXML `xml:"Id"`
	} `xml:"UltmtDbtr,omitempty"`
	MndtRef string `xml:"MndtRef,omitempty"`
	RfrdDoc struct {
		Nb      string `xml:"Nb"`
		CdtrRef string `xml:"CdtrRef,omitempty"`
	} `xml:"RfrdDoc"`
}

type supplementXML struct {
	Envlp struct {
		Details []struct {
			Type string `xml:"MndtPrcgTp"`
			At   string `xml:"PrcgDtTm"`
		} `xml:"MndtPrcgDtls"`
		Status string `xml:"MndtSts,omitempty"`
	} `xml:"Envlp"`
}

func supplementOf(status string, events []MandateEvent) *supplementXML {
	s := &supplementXML{}
	for _, e := range events {
		s.Envlp.Details = append(s.Envlp.Details, struct {
			Type string `xml:"MndtPrcgTp"`
			At   string `xml:"PrcgDtTm"`
		}{e.Type, e.At.UTC().Format(timeLayout)})
	}
	s.Envlp.Status = status
	return s
}

func (s *supplementXML) events() []MandateEvent {
	if s == nil {
		return nil
	}
	var out []MandateEvent
	for _, d := range s.Envlp.Details {
		at, _ := parseTime(d.At)
		out = append(out, MandateEvent{Type: d.Type, At: at})
	}
	return out
}

// toXML writes m; the floor goes only in a pain.009, the city only in a pain.012.
func (m Mandate) toXML(floor, city bool) mandateXML {
	var x mandateXML
	x.MndtID, x.MndtReqID, x.MndtRef = m.ID, m.RequestID, m.Ref
	x.Ocrncs.SeqTp, x.Ocrncs.Frqcy.Tp, x.Ocrncs.FrstColltnDt, x.Ocrncs.FnlColltnDt = "RCUR", m.Frequency, m.FirstDate, m.FinalDate
	x.TrckgInd = "false"
	if m.AmountCents > 0 {
		x.ColltnAmt = &amountXML{Currency: "BRL", Value: formatAmount(m.AmountCents)}
	} else if floor && m.FloorCents > 0 {
		x.Adjstmnt = &struct {
			DtAdjstmntRuleInd string    `xml:"DtAdjstmntRuleInd"`
			Amt               amountXML `xml:"Amt"`
		}{"true", amountXML{Currency: "BRL", Value: formatAmount(m.FloorCents)}}
	}
	x.Cdtr.Nm, x.Cdtr.ID, x.CdtrAgt = m.CreditorName, privateID(m.CreditorTaxID), agentOf(m.CreditorISPB)
	if city && m.PayerCity != "" {
		x.Dbtr.PstlAdr = &struct {
			TwnNm string `xml:"TwnNm"`
		}{m.PayerCity}
	}
	x.Dbtr.ID, x.DbtrAgt = privateID(m.PayerTaxID), agentOf(m.PayerISPB)
	x.DbtrAcct.ID.Othr = accountIDXML{ID: m.PayerAccount, Issr: m.PayerBranch}
	x.RfrdDoc.Nb, x.RfrdDoc.CdtrRef = m.Contract, m.Description
	if m.DebtorTaxID != "" && m.DebtorTaxID != m.PayerTaxID {
		x.UltmtDbtr = &struct {
			Nm string       `xml:"Nm"`
			ID privateIDXML `xml:"Id"`
		}{m.DebtorName, privateID(m.DebtorTaxID)}
	}
	return x
}

func (x mandateXML) mandate(s *supplementXML) (Mandate, error) {
	m := Mandate{
		ID: x.MndtID, RequestID: x.MndtReqID, Ref: x.MndtRef, Frequency: x.Ocrncs.Frqcy.Tp, FirstDate: x.Ocrncs.FrstColltnDt,
		FinalDate: x.Ocrncs.FnlColltnDt, CreditorName: x.Cdtr.Nm, CreditorTaxID: x.Cdtr.ID.PrvtId.Othr.ID,
		CreditorISPB: x.CdtrAgt.FinInstnId.ClrSysMmbId.MmbID, PayerTaxID: x.Dbtr.ID.PrvtId.Othr.ID,
		PayerISPB: x.DbtrAgt.FinInstnId.ClrSysMmbId.MmbID, PayerBranch: x.DbtrAcct.ID.Othr.Issr,
		PayerAccount: x.DbtrAcct.ID.Othr.ID, Contract: x.RfrdDoc.Nb, Description: x.RfrdDoc.CdtrRef, Events: s.events(),
	}
	if x.UltmtDbtr != nil {
		m.DebtorName, m.DebtorTaxID = x.UltmtDbtr.Nm, x.UltmtDbtr.ID.PrvtId.Othr.ID
	}
	if x.Dbtr.PstlAdr != nil {
		m.PayerCity = x.Dbtr.PstlAdr.TwnNm
	}
	var err error
	if x.ColltnAmt != nil {
		if m.AmountCents, err = parseAmount(x.ColltnAmt.Value); err != nil {
			return Mandate{}, err
		}
	}
	if x.Adjstmnt != nil {
		if m.FloorCents, err = parseAmount(x.Adjstmnt.Amt.Value); err != nil {
			return Mandate{}, err
		}
	}
	return m, nil
}

type instructingGroupXML struct {
	MsgID    string   `xml:"MsgId"`
	CreDtTm  string   `xml:"CreDtTm"`
	InstgAgt agentXML `xml:"InstgAgt"`
}

type pain009XML struct {
	XMLName  xml.Name  `xml:"Envelope"`
	Xmlns    string    `xml:"xmlns,attr"`
	AppHdr   appHdrXML `xml:"AppHdr"`
	Document struct {
		Req struct {
			GrpHdr struct {
				MsgID   string `xml:"MsgId"`
				CreDtTm string `xml:"CreDtTm"`
			} `xml:"GrpHdr"`
			Mndt []struct {
				mandateXML
				SplmtryData supplementXML `xml:"SplmtryData"`
			} `xml:"Mndt"`
		} `xml:"MndtInitnReq"`
	} `xml:"Document"`
}

// NewPain009 asks the payer's PSP of m to have its user authorize it; m.Events carries CRTN, CRAT and EXPR.
func NewPain009(ispb string, m Mandate, now time.Time) (msgID string, body []byte, err error) {
	if msgID, err = NewMessageID(ispb); err != nil {
		return "", nil, err
	}
	created := now.UTC().Format(timeLayout)
	x := pain009XML{Xmlns: nsPain009, AppHdr: newAppHdr(ispb, spiISPB, msgID, msgPain009, created)}
	x.Document.Req.GrpHdr.MsgID, x.Document.Req.GrpHdr.CreDtTm = msgID, created
	x.Document.Req.Mndt = append(x.Document.Req.Mndt, struct {
		mandateXML
		SplmtryData supplementXML `xml:"SplmtryData"`
	}{m.toXML(true, false), *supplementOf("", m.Events)})
	body, err = marshalMessage(x)
	return msgID, body, err
}

func ParsePain009(body []byte) ([]Mandate, error) {
	var x pain009XML
	if err := xml.Unmarshal(body, &x); err != nil {
		return nil, fmt.Errorf("spi: invalid pain.009: %w", err)
	}
	var out []Mandate
	for _, r := range x.Document.Req.Mndt {
		m, err := r.mandate(&r.SplmtryData)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

type pain012XML struct {
	XMLName  xml.Name  `xml:"Envelope"`
	Xmlns    string    `xml:"xmlns,attr"`
	AppHdr   appHdrXML `xml:"AppHdr"`
	Document struct {
		Rpt struct {
			GrpHdr  instructingGroupXML `xml:"GrpHdr"`
			Details []struct {
				AccptncRslt struct {
					Accptd  bool `xml:"Accptd"`
					RjctRsn *struct {
						Prtry string `xml:"Prtry"`
					} `xml:"RjctRsn,omitempty"`
				} `xml:"AccptncRslt"`
				OrgnlMndt struct {
					OrgnlMndt mandateXML `xml:"OrgnlMndt"`
				} `xml:"OrgnlMndt"`
				SplmtryData *supplementXML `xml:"SplmtryData,omitempty"`
			} `xml:"UndrlygAccptncDtls"`
		} `xml:"MndtAccptncRpt"`
	} `xml:"Document"`
}

// NewPain012 reports on a recurrence. A refusal carries no status nor events.
func NewPain012(ispb string, r MandateReport, now time.Time) (msgID string, body []byte, err error) {
	if msgID, err = NewMessageID(ispb); err != nil {
		return "", nil, err
	}
	created := now.UTC().Format(timeLayout)
	x := pain012XML{Xmlns: nsPain012, AppHdr: newAppHdr(ispb, spiISPB, msgID, msgPain012, created)}
	x.Document.Rpt.GrpHdr = instructingGroupXML{MsgID: msgID, CreDtTm: created, InstgAgt: agentOf(ispb)}
	x.Document.Rpt.Details = make([]struct {
		AccptncRslt struct {
			Accptd  bool `xml:"Accptd"`
			RjctRsn *struct {
				Prtry string `xml:"Prtry"`
			} `xml:"RjctRsn,omitempty"`
		} `xml:"AccptncRslt"`
		OrgnlMndt struct {
			OrgnlMndt mandateXML `xml:"OrgnlMndt"`
		} `xml:"OrgnlMndt"`
		SplmtryData *supplementXML `xml:"SplmtryData,omitempty"`
	}, 1)
	d := &x.Document.Rpt.Details[0]
	d.OrgnlMndt.OrgnlMndt = r.Mandate.toXML(false, true)
	if r.Accepted {
		d.AccptncRslt.Accptd, d.SplmtryData = true, supplementOf(r.Status, r.Mandate.Events)
	} else {
		d.AccptncRslt.RjctRsn = &struct {
			Prtry string `xml:"Prtry"`
		}{r.Reason}
	}
	body, err = marshalMessage(x)
	return msgID, body, err
}

func ParsePain012(body []byte) ([]MandateReport, error) {
	var x pain012XML
	if err := xml.Unmarshal(body, &x); err != nil {
		return nil, fmt.Errorf("spi: invalid pain.012: %w", err)
	}
	var out []MandateReport
	for _, d := range x.Document.Rpt.Details {
		m, err := d.OrgnlMndt.OrgnlMndt.mandate(d.SplmtryData)
		if err != nil {
			return nil, err
		}
		r := MandateReport{Accepted: d.AccptncRslt.Accptd, Mandate: m}
		if d.AccptncRslt.RjctRsn != nil {
			r.Reason = d.AccptncRslt.RjctRsn.Prtry
		}
		if d.SplmtryData != nil {
			r.Status = d.SplmtryData.Envlp.Status
		}
		out = append(out, r)
	}
	return out, nil
}

type pain011XML struct {
	XMLName  xml.Name  `xml:"Envelope"`
	Xmlns    string    `xml:"xmlns,attr"`
	AppHdr   appHdrXML `xml:"AppHdr"`
	Document struct {
		Req struct {
			GrpHdr  instructingGroupXML `xml:"GrpHdr"`
			Details []struct {
				CxlRsn struct {
					Orgtr struct {
						ID privateIDXML `xml:"Id"`
					} `xml:"Orgtr"`
					Rsn struct {
						Prtry string `xml:"Prtry"`
					} `xml:"Rsn"`
				} `xml:"CxlRsn"`
				OrgnlMndt struct {
					OrgnlMndt mandateXML `xml:"OrgnlMndt"`
				} `xml:"OrgnlMndt"`
				SplmtryData *supplementXML `xml:"SplmtryData,omitempty"`
			} `xml:"UndrlygCxlDtls"`
		} `xml:"MndtCxlReq"`
	} `xml:"Document"`
}

// NewPain011 cancels a recurrence; c.Mandate.Events carries CRTN and CLTN.
func NewPain011(ispb string, c MandateCancellation, now time.Time) (msgID string, body []byte, err error) {
	if msgID, err = NewMessageID(ispb); err != nil {
		return "", nil, err
	}
	created := now.UTC().Format(timeLayout)
	x := pain011XML{Xmlns: nsPain011, AppHdr: newAppHdr(ispb, spiISPB, msgID, msgPain011, created)}
	x.Document.Req.GrpHdr = instructingGroupXML{MsgID: msgID, CreDtTm: created, InstgAgt: agentOf(ispb)}
	x.Document.Req.Details = make([]struct {
		CxlRsn struct {
			Orgtr struct {
				ID privateIDXML `xml:"Id"`
			} `xml:"Orgtr"`
			Rsn struct {
				Prtry string `xml:"Prtry"`
			} `xml:"Rsn"`
		} `xml:"CxlRsn"`
		OrgnlMndt struct {
			OrgnlMndt mandateXML `xml:"OrgnlMndt"`
		} `xml:"OrgnlMndt"`
		SplmtryData *supplementXML `xml:"SplmtryData,omitempty"`
	}, 1)
	d := &x.Document.Req.Details[0]
	d.CxlRsn.Orgtr.ID, d.CxlRsn.Rsn.Prtry = privateID(c.Originator), c.Reason
	d.OrgnlMndt.OrgnlMndt = c.Mandate.toXML(false, false)
	if len(c.Mandate.Events) > 0 {
		d.SplmtryData = supplementOf("", c.Mandate.Events)
	}
	body, err = marshalMessage(x)
	return msgID, body, err
}

func ParsePain011(body []byte) ([]MandateCancellation, error) {
	var x pain011XML
	if err := xml.Unmarshal(body, &x); err != nil {
		return nil, fmt.Errorf("spi: invalid pain.011: %w", err)
	}
	var out []MandateCancellation
	for _, d := range x.Document.Req.Details {
		m, err := d.OrgnlMndt.OrgnlMndt.mandate(d.SplmtryData)
		if err != nil {
			return nil, err
		}
		out = append(out, MandateCancellation{Originator: d.CxlRsn.Orgtr.ID.PrvtId.Othr.ID, Reason: d.CxlRsn.Rsn.Prtry, Mandate: m})
	}
	return out, nil
}

type zeroPartyXML struct {
	ID struct {
		OrgID struct {
			Othr struct {
				ID string `xml:"Id"`
			} `xml:"Othr"`
		} `xml:"OrgId"`
	} `xml:"Id"`
}

// the initiating party of a pain.013 and a pain.014 is always 14 zeros
func zeroParty() zeroPartyXML {
	var p zeroPartyXML
	p.ID.OrgID.Othr.ID = "00000000000000"
	return p
}

type paymentInstructionXML struct {
	PmtInfID    string `xml:"PmtInfId"`
	PmtMtd      string `xml:"PmtMtd"`
	ReqdExctnDt *struct {
		DtTm string `xml:"DtTm"`
	} `xml:"ReqdExctnDt,omitempty"`
	XpryDt struct {
		Dt string `xml:"Dt"`
	} `xml:"XpryDt"`
	Dbtr struct {
		ID privateIDXML `xml:"Id"`
	} `xml:"Dbtr"`
	DbtrAgt  agentXML `xml:"DbtrAgt"`
	CdtTrfTx struct {
		PmtID struct {
			EndToEnd string `xml:"EndToEndId"`
		} `xml:"PmtId"`
		PmtTpInf struct {
			InstrPrty string `xml:"InstrPrty"`
			SvcLvl    struct {
				Prtry string `xml:"Prtry"`
			} `xml:"SvcLvl"`
			LclInstrm struct {
				Prtry string `xml:"Prtry"`
			} `xml:"LclInstrm"`
		} `xml:"PmtTpInf"`
		Amt struct {
			InstdAmt amountXML `xml:"InstdAmt"`
		} `xml:"Amt"`
		ChrgBr      string `xml:"ChrgBr"`
		MndtRltdInf struct {
			MndtID string `xml:"MndtId"`
		} `xml:"MndtRltdInf"`
		CdtrAgt agentXML `xml:"CdtrAgt"`
		Cdtr    struct {
			ID privateIDXML `xml:"Id"`
		} `xml:"Cdtr"`
		CdtrAcct bankAccountXML `xml:"CdtrAcct"`
		Purp     struct {
			Prtry string `xml:"Prtry"`
		} `xml:"Purp"`
		RmtInf *remittanceXML `xml:"RmtInf,omitempty"`
	} `xml:"CdtTrfTx"`
}

type pain013XML struct {
	XMLName  xml.Name  `xml:"Envelope"`
	Xmlns    string    `xml:"xmlns,attr"`
	AppHdr   appHdrXML `xml:"AppHdr"`
	Document struct {
		Req struct {
			GrpHdr struct {
				MsgID    string       `xml:"MsgId"`
				CreDtTm  string       `xml:"CreDtTm"`
				NbOfTxs  string       `xml:"NbOfTxs"`
				InitgPty zeroPartyXML `xml:"InitgPty"`
			} `xml:"GrpHdr"`
			PmtInf []paymentInstructionXML `xml:"PmtInf"`
		} `xml:"CdtrPmtActvtnReq"`
	} `xml:"Document"`
}

func NewPain013(ispb string, in Instruction, now time.Time) (msgID string, body []byte, err error) {
	if in.AmountCents <= 0 {
		return "", nil, fmt.Errorf("%w: amount must be positive", ErrBadRequest)
	}
	if msgID, err = NewMessageID(ispb); err != nil {
		return "", nil, err
	}
	created := now.UTC().Format(timeLayout)
	x := pain013XML{Xmlns: nsPain013, AppHdr: newAppHdr(ispb, spiISPB, msgID, msgPain013, created)}
	g := &x.Document.Req.GrpHdr
	g.MsgID, g.CreDtTm, g.NbOfTxs, g.InitgPty = msgID, created, "1", zeroParty()
	var p paymentInstructionXML
	p.PmtInfID, p.PmtMtd, p.XpryDt.Dt = in.TxID, "TRF", in.Date
	if in.Purpose == PurposeSchedule {
		at := in.RequestedAt
		if at.IsZero() {
			at = now
		}
		p.ReqdExctnDt = &struct {
			DtTm string `xml:"DtTm"`
		}{at.UTC().Format(timeLayout)}
	}
	p.Dbtr.ID, p.DbtrAgt = privateID(in.PayerTaxID), agentOf(in.PayerISPB)
	t := &p.CdtTrfTx
	t.PmtID.EndToEnd = in.EndToEndID
	t.PmtTpInf.InstrPrty, t.PmtTpInf.SvcLvl.Prtry, t.PmtTpInf.LclInstrm.Prtry = "NORM", "PAGAGD", InitiationAutomatic
	t.Amt.InstdAmt = amountXML{Currency: "BRL", Value: formatAmount(in.AmountCents)}
	t.ChrgBr, t.MndtRltdInf.MndtID = "SLEV", in.MandateID
	t.CdtrAgt, t.Cdtr.ID, t.CdtrAcct = agentOf(in.Receiver.ISPB), privateID(in.Receiver.TaxID), bankAccount(in.Receiver, "")
	t.Purp.Prtry = in.Purpose
	if in.Message != "" {
		t.RmtInf = &remittanceXML{Text: in.Message}
	}
	x.Document.Req.PmtInf = []paymentInstructionXML{p}
	body, err = marshalMessage(x)
	return msgID, body, err
}

func ParsePain013(body []byte) ([]Instruction, error) {
	var x pain013XML
	if err := xml.Unmarshal(body, &x); err != nil {
		return nil, fmt.Errorf("spi: invalid pain.013: %w", err)
	}
	var out []Instruction
	for _, p := range x.Document.Req.PmtInf {
		t := p.CdtTrfTx
		cents, err := parseAmount(t.Amt.InstdAmt.Value)
		if err != nil {
			return nil, err
		}
		in := Instruction{
			TxID: p.PmtInfID, EndToEndID: t.PmtID.EndToEnd, MandateID: t.MndtRltdInf.MndtID, Date: p.XpryDt.Dt,
			AmountCents: cents, Purpose: t.Purp.Prtry, PayerTaxID: p.Dbtr.ID.PrvtId.Othr.ID,
			PayerISPB: p.DbtrAgt.FinInstnId.ClrSysMmbId.MmbID,
			Receiver: Party{
				ISPB: t.CdtrAgt.FinInstnId.ClrSysMmbId.MmbID, TaxID: t.Cdtr.ID.PrvtId.Othr.ID, Branch: t.CdtrAcct.ID.Othr.Issr,
				Account: t.CdtrAcct.ID.Othr.ID, AccountType: AccountType(t.CdtrAcct.Tp.Cd),
			},
		}
		if p.ReqdExctnDt != nil {
			in.RequestedAt, _ = parseTime(p.ReqdExctnDt.DtTm)
		}
		if t.RmtInf != nil {
			in.Message = t.RmtInf.Text
		}
		out = append(out, in)
	}
	return out, nil
}

type pain014XML struct {
	XMLName  xml.Name  `xml:"Envelope"`
	Xmlns    string    `xml:"xmlns,attr"`
	AppHdr   appHdrXML `xml:"AppHdr"`
	Document struct {
		Rpt struct {
			GrpHdr struct {
				MsgID    string       `xml:"MsgId"`
				CreDtTm  string       `xml:"CreDtTm"`
				InitgPty zeroPartyXML `xml:"InitgPty"`
			} `xml:"GrpHdr"`
			OrgnlGrpInfAndSts struct {
				OrgnlMsgID   string `xml:"OrgnlMsgId"`
				OrgnlMsgNmID string `xml:"OrgnlMsgNmId"`
			} `xml:"OrgnlGrpInfAndSts"`
			Statuses []struct {
				OrgnlPmtInfID string `xml:"OrgnlPmtInfId"`
				TxInfAndSts   struct {
					OrgnlEndToEnd string `xml:"OrgnlEndToEndId"`
					TxSts         string `xml:"TxSts"`
					StsRsnInf     *struct {
						Rsn struct {
							Prtry string `xml:"Prtry"`
						} `xml:"Rsn"`
					} `xml:"StsRsnInf,omitempty"`
					DbtrDcsnDtTm string `xml:"DbtrDcsnDtTm"`
					OrgnlTxRef   struct {
						CdtrAgt agentXML `xml:"CdtrAgt"`
						Cdtr    struct {
							ID privateIDXML `xml:"Id"`
						} `xml:"Cdtr"`
					} `xml:"OrgnlTxRef"`
				} `xml:"TxInfAndSts"`
			} `xml:"OrgnlPmtInfAndSts"`
		} `xml:"CdtrPmtActvtnReqStsRpt"`
	} `xml:"Document"`
}

func NewPain014(ispb string, st InstructionStatus, now time.Time) (msgID string, body []byte, err error) {
	if msgID, err = NewMessageID(ispb); err != nil {
		return "", nil, err
	}
	created := now.UTC().Format(timeLayout)
	x := pain014XML{Xmlns: nsPain014, AppHdr: newAppHdr(ispb, spiISPB, msgID, msgPain014, created)}
	r := &x.Document.Rpt
	r.GrpHdr.MsgID, r.GrpHdr.CreDtTm, r.GrpHdr.InitgPty = msgID, created, zeroParty()
	r.OrgnlGrpInfAndSts.OrgnlMsgID, r.OrgnlGrpInfAndSts.OrgnlMsgNmID = "00000000000000000000000000000000", "00000000"
	r.Statuses = make([]struct {
		OrgnlPmtInfID string `xml:"OrgnlPmtInfId"`
		TxInfAndSts   struct {
			OrgnlEndToEnd string `xml:"OrgnlEndToEndId"`
			TxSts         string `xml:"TxSts"`
			StsRsnInf     *struct {
				Rsn struct {
					Prtry string `xml:"Prtry"`
				} `xml:"Rsn"`
			} `xml:"StsRsnInf,omitempty"`
			DbtrDcsnDtTm string `xml:"DbtrDcsnDtTm"`
			OrgnlTxRef   struct {
				CdtrAgt agentXML `xml:"CdtrAgt"`
				Cdtr    struct {
					ID privateIDXML `xml:"Id"`
				} `xml:"Cdtr"`
			} `xml:"OrgnlTxRef"`
		} `xml:"TxInfAndSts"`
	}, 1)
	s := &r.Statuses[0]
	s.OrgnlPmtInfID = st.TxID
	t := &s.TxInfAndSts
	decided := st.DecidedAt
	if decided.IsZero() {
		decided = now
	}
	t.OrgnlEndToEnd, t.TxSts, t.DbtrDcsnDtTm = st.EndToEndID, StatusAccepted, decided.UTC().Format(timeLayout)
	if st.Reason != "" {
		t.TxSts = StatusRejected
		t.StsRsnInf = &struct {
			Rsn struct {
				Prtry string `xml:"Prtry"`
			} `xml:"Rsn"`
		}{}
		t.StsRsnInf.Rsn.Prtry = st.Reason
	}
	t.OrgnlTxRef.CdtrAgt, t.OrgnlTxRef.Cdtr.ID = agentOf(st.ReceiverISPB), privateID(st.ReceiverTaxID)
	body, err = marshalMessage(x)
	return msgID, body, err
}

func ParsePain014(body []byte) ([]InstructionStatus, error) {
	var x pain014XML
	if err := xml.Unmarshal(body, &x); err != nil {
		return nil, fmt.Errorf("spi: invalid pain.014: %w", err)
	}
	var out []InstructionStatus
	for _, s := range x.Document.Rpt.Statuses {
		t := s.TxInfAndSts
		st := InstructionStatus{
			TxID: s.OrgnlPmtInfID, EndToEndID: t.OrgnlEndToEnd, ReceiverISPB: t.OrgnlTxRef.CdtrAgt.FinInstnId.ClrSysMmbId.MmbID,
			ReceiverTaxID: t.OrgnlTxRef.Cdtr.ID.PrvtId.Othr.ID,
		}
		st.DecidedAt, _ = parseTime(t.DbtrDcsnDtTm)
		if t.TxSts == StatusRejected {
			st.Reason = "RJCT"
			if t.StsRsnInf != nil && t.StsRsnInf.Rsn.Prtry != "" {
				st.Reason = t.StsRsnInf.Rsn.Prtry
			}
		}
		out = append(out, st)
	}
	return out, nil
}

// NewMandateID makes an id of the Pix Automático: prefix (RR, RN, SC, IS, IC) + ISPB + date in Brasília + 11 characters.
func NewMandateID(prefix, ispb string, now time.Time) (string, error) {
	suffix, err := randomString(11)
	if err != nil {
		return "", err
	}
	return prefix + ispb + now.In(brasilia).Format("20060102") + suffix, nil
}

func parseTime(s string) (time.Time, error) {
	if t, err := time.Parse(timeLayout, s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339Nano, s)
}
