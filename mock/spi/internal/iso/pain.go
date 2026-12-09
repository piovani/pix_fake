package iso

import (
	"encoding/xml"
	"fmt"
)

// The messages of the Pix Automático (catalog spi.5.13.2): the receiver's PSP asks the payer to authorize a recurrence
// (pain.009), both sides answer with a report (pain.012) and cancel it (pain.011); the receiver's PSP sends each charge
// (pain.013) and the payer's PSP accepts or refuses to schedule it (pain.014).
const (
	Pain009ID = "pain.009.spi.1.1"
	Pain011ID = "pain.011.spi.1.3"
	Pain012ID = "pain.012.spi.1.4"
	Pain013ID = "pain.013.spi.2.2"
	Pain014ID = "pain.014.spi.2.4"

	nsPain009 = "https://www.bcb.gov.br/pi/pain.009/1.1"
	nsPain011 = "https://www.bcb.gov.br/pi/pain.011/1.3"
	nsPain012 = "https://www.bcb.gov.br/pi/pain.012/1.4"
	nsPain013 = "https://www.bcb.gov.br/pi/pain.013/2.2"
	nsPain014 = "https://www.bcb.gov.br/pi/pain.014/2.4"
)

// Status of a recurrence in a pain.012.
const (
	MandatePending   = "PDNG"
	MandateConfirmed = "CFDB"
	MandateCancelled = "CCLD"
)

// Mandate is the recurrence as the pain.009, pain.011 and pain.012 carry it. Adjstmnt is only in the pain.009, MndtRef
// and the payer's municipality (Dbtr/PstlAdr) only in the pain.012.
type Mandate struct {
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
	TrckgInd  string  `xml:"TrckgInd"`
	ColltnAmt *Amount `xml:"ColltnAmt,omitempty"`
	Adjstmnt  *struct {
		DtAdjstmntRuleInd string `xml:"DtAdjstmntRuleInd"`
		Amt               Amount `xml:"Amt"`
	} `xml:"Adjstmnt,omitempty"`
	Cdtr struct {
		Nm string `xml:"Nm"`
		ID PrvtID `xml:"Id"`
	} `xml:"Cdtr"`
	CdtrAgt Agent `xml:"CdtrAgt"`
	Dbtr    struct {
		PstlAdr *struct {
			TwnNm string `xml:"TwnNm"`
		} `xml:"PstlAdr,omitempty"`
		ID PrvtID `xml:"Id"`
	} `xml:"Dbtr"`
	DbtrAcct struct {
		ID struct {
			Othr struct {
				Number string `xml:"Id"`
				Branch string `xml:"Issr,omitempty"`
			} `xml:"Othr"`
		} `xml:"Id"`
	} `xml:"DbtrAcct"`
	DbtrAgt   Agent       `xml:"DbtrAgt"`
	UltmtDbtr *NamedParty `xml:"UltmtDbtr,omitempty"`
	MndtRef   string      `xml:"MndtRef,omitempty"`
	RfrdDoc   struct {
		Nb      string `xml:"Nb"`
		CdtrRef string `xml:"CdtrRef,omitempty"`
	} `xml:"RfrdDoc"`
}

// NamedParty is a person with name and CPF or CNPJ (the ultimate debtor).
type NamedParty struct {
	Nm string `xml:"Nm"`
	ID PrvtID `xml:"Id"`
}

// SetCreditor fills the receiving user and its participant.
func (m *Mandate) SetCreditor(name, cnpj, ispb string) {
	m.Cdtr.Nm, m.Cdtr.ID, m.CdtrAgt = name, newPrvtID(cnpj), newAgent(ispb)
}

// SetDebtor fills the paying user, its account and its participant.
func (m *Mandate) SetDebtor(taxID, ispb, branch, number string) {
	m.Dbtr.ID, m.DbtrAgt = newPrvtID(taxID), newAgent(ispb)
	m.DbtrAcct.ID.Othr.Number, m.DbtrAcct.ID.Othr.Branch = number, branch
}

// SetUltimateDebtor fills who owes, when it is not the payer.
func (m *Mandate) SetUltimateDebtor(name, taxID string) {
	m.UltmtDbtr = &NamedParty{Nm: name, ID: newPrvtID(taxID)}
}

// ProcessingDetail is a dated event of the recurrence (CRTN, CRAT, EXPR, UPDT, AUT1, CLTN...).
type ProcessingDetail struct {
	Type string `xml:"MndtPrcgTp"`
	At   string `xml:"PrcgDtTm"`
}

// MandateSupplement holds the dated events of a recurrence and, in a pain.012, its status.
type MandateSupplement struct {
	Envlp struct {
		Details []ProcessingDetail `xml:"MndtPrcgDtls"`
		Status  string             `xml:"MndtSts,omitempty"`
	} `xml:"Envlp"`
}

// At returns the time of the event typ, empty when absent.
func (s *MandateSupplement) At(typ string) string {
	if s == nil {
		return ""
	}
	for _, d := range s.Envlp.Details {
		if d.Type == typ {
			return d.At
		}
	}
	return ""
}

// NewSupplement lists the events in order, as pairs of type and time.
func NewSupplement(status string, events ...string) *MandateSupplement {
	s := &MandateSupplement{}
	for i := 0; i+1 < len(events); i += 2 {
		s.Envlp.Details = append(s.Envlp.Details, ProcessingDetail{Type: events[i], At: events[i+1]})
	}
	s.Envlp.Status = status
	return s
}

type instructingGroup struct {
	MsgID    string `xml:"MsgId"`
	CreDtTm  string `xml:"CreDtTm"`
	InstgAgt Agent  `xml:"InstgAgt"`
}

// Pain009 asks the payer's participant to have its user authorize a recurrence.
type Pain009 struct {
	XMLName  xml.Name `xml:"Envelope"`
	Xmlns    string   `xml:"xmlns,attr"`
	AppHdr   AppHdr   `xml:"AppHdr"`
	Document struct {
		Req struct {
			GrpHdr struct {
				MsgID   string `xml:"MsgId"`
				CreDtTm string `xml:"CreDtTm"`
			} `xml:"GrpHdr"`
			Mndt []MandateRequest `xml:"Mndt"`
		} `xml:"MndtInitnReq"`
	} `xml:"Document"`
}

// MandateRequest is a recurrence of a pain.009 with its creation, request and expiry times (CRTN, CRAT, EXPR).
type MandateRequest struct {
	Mandate
	SplmtryData MandateSupplement `xml:"SplmtryData"`
}

func NewPain009(from, to, msgID, createdAt string, m MandateRequest) *Pain009 {
	p := &Pain009{Xmlns: nsPain009}
	p.AppHdr = newHeader(from, to, msgID, Pain009ID, createdAt)
	p.Document.Req.GrpHdr.MsgID, p.Document.Req.GrpHdr.CreDtTm = msgID, createdAt
	p.Document.Req.Mndt = []MandateRequest{m}
	return p
}

func ParsePain009(body []byte) (*Pain009, error) {
	var m Pain009
	if err := xml.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("invalid pain.009: %w", err)
	}
	return &m, nil
}

func (m *Pain009) Mandates() []MandateRequest { return m.Document.Req.Mndt }
func (m *Pain009) Marshal() ([]byte, error)   { return marshal(m) }

// Pain012 reports on a recurrence: the answer to a pain.009, the payer's decision, the receiver's confirmation of it,
// and the answer to a pain.011.
type Pain012 struct {
	XMLName  xml.Name `xml:"Envelope"`
	Xmlns    string   `xml:"xmlns,attr"`
	AppHdr   AppHdr   `xml:"AppHdr"`
	Document struct {
		Rpt struct {
			GrpHdr  instructingGroup    `xml:"GrpHdr"`
			Details []MandateAcceptance `xml:"UndrlygAccptncDtls"`
		} `xml:"MndtAccptncRpt"`
	} `xml:"Document"`
}

type MandateAcceptance struct {
	AccptncRslt struct {
		Accptd  bool `xml:"Accptd"`
		RjctRsn *struct {
			Prtry string `xml:"Prtry"`
		} `xml:"RjctRsn,omitempty"`
	} `xml:"AccptncRslt"`
	OrgnlMndt struct {
		OrgnlMndt Mandate `xml:"OrgnlMndt"`
	} `xml:"OrgnlMndt"`
	// absent in a rejection
	SplmtryData *MandateSupplement `xml:"SplmtryData,omitempty"`
}

// Accepted builds a positive report of m; supplement carries the status.
func Accepted(m Mandate, supplement *MandateSupplement) MandateAcceptance {
	var a MandateAcceptance
	a.AccptncRslt.Accptd = true
	a.OrgnlMndt.OrgnlMndt, a.SplmtryData = m, supplement
	return a
}

// Refused builds a negative report of m with a reason (AP13, AP14, MD01...).
func Refused(m Mandate, reason string) MandateAcceptance {
	var a MandateAcceptance
	a.AccptncRslt.RjctRsn = &struct {
		Prtry string `xml:"Prtry"`
	}{Prtry: reason}
	a.OrgnlMndt.OrgnlMndt = m
	return a
}

// Reason is the rejection reason, empty when accepted.
func (a MandateAcceptance) Reason() string {
	if a.AccptncRslt.RjctRsn == nil {
		return ""
	}
	return a.AccptncRslt.RjctRsn.Prtry
}

// Status is the recurrence status reported (PDNG, CFDB, CCLD), empty in a rejection.
func (a MandateAcceptance) Status() string {
	if a.SplmtryData == nil {
		return ""
	}
	return a.SplmtryData.Envlp.Status
}

func NewPain012(from, to, msgID, createdAt, instructing string, a MandateAcceptance) *Pain012 {
	p := &Pain012{Xmlns: nsPain012}
	p.AppHdr = newHeader(from, to, msgID, Pain012ID, createdAt)
	p.Document.Rpt.GrpHdr = instructingGroup{MsgID: msgID, CreDtTm: createdAt, InstgAgt: newAgent(instructing)}
	p.Document.Rpt.Details = []MandateAcceptance{a}
	return p
}

func ParsePain012(body []byte) (*Pain012, error) {
	var m Pain012
	if err := xml.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("invalid pain.012: %w", err)
	}
	return &m, nil
}

func (m *Pain012) Reports() []MandateAcceptance { return m.Document.Rpt.Details }
func (m *Pain012) Marshal() ([]byte, error)     { return marshal(m) }

// Pain011 cancels a recurrence, or a pain.009 still pending.
type Pain011 struct {
	XMLName  xml.Name `xml:"Envelope"`
	Xmlns    string   `xml:"xmlns,attr"`
	AppHdr   AppHdr   `xml:"AppHdr"`
	Document struct {
		Req struct {
			GrpHdr  instructingGroup      `xml:"GrpHdr"`
			Details []MandateCancellation `xml:"UndrlygCxlDtls"`
		} `xml:"MndtCxlReq"`
	} `xml:"Document"`
}

type MandateCancellation struct {
	CxlRsn struct {
		Orgtr struct {
			ID PrvtID `xml:"Id"`
		} `xml:"Orgtr"`
		Rsn struct {
			Prtry string `xml:"Prtry"`
		} `xml:"Rsn"`
	} `xml:"CxlRsn"`
	OrgnlMndt struct {
		OrgnlMndt Mandate `xml:"OrgnlMndt"`
	} `xml:"OrgnlMndt"`
	SplmtryData *MandateSupplement `xml:"SplmtryData,omitempty"`
}

// NewCancellation cancels m for reason, asked by originator (a CPF or CNPJ).
func NewCancellation(m Mandate, originator, reason string, supplement *MandateSupplement) MandateCancellation {
	var c MandateCancellation
	c.CxlRsn.Orgtr.ID, c.CxlRsn.Rsn.Prtry = newPrvtID(originator), reason
	c.OrgnlMndt.OrgnlMndt, c.SplmtryData = m, supplement
	return c
}

func NewPain011(from, to, msgID, createdAt, instructing string, c MandateCancellation) *Pain011 {
	p := &Pain011{Xmlns: nsPain011}
	p.AppHdr = newHeader(from, to, msgID, Pain011ID, createdAt)
	p.Document.Req.GrpHdr = instructingGroup{MsgID: msgID, CreDtTm: createdAt, InstgAgt: newAgent(instructing)}
	p.Document.Req.Details = []MandateCancellation{c}
	return p
}

func ParsePain011(body []byte) (*Pain011, error) {
	var m Pain011
	if err := xml.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("invalid pain.011: %w", err)
	}
	return &m, nil
}

func (m *Pain011) Cancellations() []MandateCancellation { return m.Document.Req.Details }
func (m *Pain011) Marshal() ([]byte, error)             { return marshal(m) }

type initiatingParty struct {
	ID struct {
		OrgID struct {
			Othr struct {
				ID string `xml:"Id"`
			} `xml:"Othr"`
		} `xml:"OrgId"`
	} `xml:"Id"`
}

// the initiating party of a pain.013 and pain.014 is always 14 zeros
func zeroParty() initiatingParty {
	var p initiatingParty
	p.ID.OrgID.Othr.ID = "00000000000000"
	return p
}

// Pain013 is a charge of a recurrence, sent for the payer's participant to schedule.
type Pain013 struct {
	XMLName  xml.Name `xml:"Envelope"`
	Xmlns    string   `xml:"xmlns,attr"`
	AppHdr   AppHdr   `xml:"AppHdr"`
	Document struct {
		Req struct {
			GrpHdr struct {
				MsgID    string          `xml:"MsgId"`
				CreDtTm  string          `xml:"CreDtTm"`
				NbOfTxs  string          `xml:"NbOfTxs"`
				InitgPty initiatingParty `xml:"InitgPty"`
			} `xml:"GrpHdr"`
			PmtInf []PaymentInstruction `xml:"PmtInf"`
		} `xml:"CdtrPmtActvtnReq"`
	} `xml:"Document"`
}

// PaymentInstruction is one charge: PmtInfId is the txid the pacs.008 carries, EndToEndId the one it is paid with.
type PaymentInstruction struct {
	PmtInfID    string `xml:"PmtInfId"`
	PmtMtd      string `xml:"PmtMtd"`
	ReqdExctnDt *struct {
		DtTm string `xml:"DtTm"`
	} `xml:"ReqdExctnDt,omitempty"`
	XpryDt struct {
		Dt string `xml:"Dt"`
	} `xml:"XpryDt"`
	Dbtr struct {
		ID PrvtID `xml:"Id"`
	} `xml:"Dbtr"`
	DbtrAgt   Agent       `xml:"DbtrAgt"`
	UltmtDbtr *NamedParty `xml:"UltmtDbtr,omitempty"`
	CdtTrfTx  struct {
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
			InstdAmt Amount `xml:"InstdAmt"`
		} `xml:"Amt"`
		ChrgBr      string `xml:"ChrgBr"`
		MndtRltdInf struct {
			MndtID string `xml:"MndtId"`
		} `xml:"MndtRltdInf"`
		CdtrAgt Agent `xml:"CdtrAgt"`
		Cdtr    struct {
			ID PrvtID `xml:"Id"`
		} `xml:"Cdtr"`
		CdtrAcct Account `xml:"CdtrAcct"`
		Purp     struct {
			Prtry string `xml:"Prtry"`
		} `xml:"Purp"`
		RmtInf *struct {
			Ustrd string `xml:"Ustrd"`
		} `xml:"RmtInf,omitempty"`
	} `xml:"CdtTrfTx"`
}

// Purposes of a pain.013: the first try of a charge, a new try after its due date, or a resend after a settlement error.
const (
	PurposeSchedule = "AGND"
	PurposeRetry    = "NTAG"
	PurposeResend   = "RIFL"
)

// NewPaymentInstruction starts a charge of mandateID due on date (YYYY-MM-DD) for amount; fill the parties with
// SetDebtor and SetCreditor.
func NewPaymentInstruction(txID, e2e, mandateID, date, amount, purpose string) PaymentInstruction {
	var p PaymentInstruction
	p.PmtInfID, p.PmtMtd, p.XpryDt.Dt = txID, "TRF", date
	t := &p.CdtTrfTx
	t.PmtID.EndToEnd = e2e
	t.PmtTpInf.InstrPrty, t.PmtTpInf.SvcLvl.Prtry, t.PmtTpInf.LclInstrm.Prtry = "NORM", "PAGAGD", "AUTO"
	t.Amt.InstdAmt = Amount{Ccy: "BRL", Value: amount}
	t.ChrgBr, t.MndtRltdInf.MndtID, t.Purp.Prtry = "SLEV", mandateID, purpose
	return p
}

func (p *PaymentInstruction) SetDebtor(taxID, ispb string) {
	p.Dbtr.ID, p.DbtrAgt = newPrvtID(taxID), newAgent(ispb)
}

func (p *PaymentInstruction) SetCreditor(cnpj, ispb, branch, number, accType string) {
	t := &p.CdtTrfTx
	t.Cdtr.ID, t.CdtrAgt = newPrvtID(cnpj), newAgent(ispb)
	t.CdtrAcct.ID.Othr.Number, t.CdtrAcct.ID.Othr.Branch, t.CdtrAcct.Tp.Cd = number, branch, accType
}

func NewPain013(from, to, msgID, createdAt string, p PaymentInstruction) *Pain013 {
	m := &Pain013{Xmlns: nsPain013}
	m.AppHdr = newHeader(from, to, msgID, Pain013ID, createdAt)
	g := &m.Document.Req.GrpHdr
	g.MsgID, g.CreDtTm, g.NbOfTxs, g.InitgPty = msgID, createdAt, "1", zeroParty()
	m.Document.Req.PmtInf = []PaymentInstruction{p}
	return m
}

func ParsePain013(body []byte) (*Pain013, error) {
	var m Pain013
	if err := xml.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("invalid pain.013: %w", err)
	}
	return &m, nil
}

func (m *Pain013) Instructions() []PaymentInstruction { return m.Document.Req.PmtInf }
func (m *Pain013) Marshal() ([]byte, error)           { return marshal(m) }

// Pain014 is the payer's participant accepting (ACSP) or refusing (RJCT) to schedule a pain.013.
type Pain014 struct {
	XMLName  xml.Name `xml:"Envelope"`
	Xmlns    string   `xml:"xmlns,attr"`
	AppHdr   AppHdr   `xml:"AppHdr"`
	Document struct {
		Rpt struct {
			GrpHdr struct {
				MsgID    string          `xml:"MsgId"`
				CreDtTm  string          `xml:"CreDtTm"`
				InitgPty initiatingParty `xml:"InitgPty"`
			} `xml:"GrpHdr"`
			OrgnlGrpInfAndSts struct {
				OrgnlMsgID   string `xml:"OrgnlMsgId"`
				OrgnlMsgNmID string `xml:"OrgnlMsgNmId"`
			} `xml:"OrgnlGrpInfAndSts"`
			Statuses []InstructionStatus `xml:"OrgnlPmtInfAndSts"`
		} `xml:"CdtrPmtActvtnReqStsRpt"`
	} `xml:"Document"`
}

type InstructionStatus struct {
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
			CdtrAgt Agent `xml:"CdtrAgt"`
			Cdtr    struct {
				ID PrvtID `xml:"Id"`
			} `xml:"Cdtr"`
		} `xml:"OrgnlTxRef"`
	} `xml:"TxInfAndSts"`
}

// NewInstructionStatus answers the instruction p: ACSP when reason is empty, RJCT with it otherwise.
func NewInstructionStatus(p PaymentInstruction, reason, decidedAt string) InstructionStatus {
	var s InstructionStatus
	s.OrgnlPmtInfID = p.PmtInfID
	t := &s.TxInfAndSts
	t.OrgnlEndToEnd, t.TxSts, t.DbtrDcsnDtTm = p.CdtTrfTx.PmtID.EndToEnd, StatusAcceptedByReceiver, decidedAt
	if reason != "" {
		t.TxSts = StatusRejected
		t.StsRsnInf = &struct {
			Rsn struct {
				Prtry string `xml:"Prtry"`
			} `xml:"Rsn"`
		}{}
		t.StsRsnInf.Rsn.Prtry = reason
	}
	t.OrgnlTxRef.CdtrAgt, t.OrgnlTxRef.Cdtr.ID = p.CdtTrfTx.CdtrAgt, p.CdtTrfTx.Cdtr.ID
	return s
}

// Reason is the code of a refusal, empty when accepted.
func (s InstructionStatus) Reason() string {
	if s.TxInfAndSts.StsRsnInf == nil {
		return ""
	}
	return s.TxInfAndSts.StsRsnInf.Rsn.Prtry
}

func NewPain014(from, to, msgID, createdAt string, st InstructionStatus) *Pain014 {
	m := &Pain014{Xmlns: nsPain014}
	m.AppHdr = newHeader(from, to, msgID, Pain014ID, createdAt)
	r := &m.Document.Rpt
	r.GrpHdr.MsgID, r.GrpHdr.CreDtTm, r.GrpHdr.InitgPty = msgID, createdAt, zeroParty()
	r.OrgnlGrpInfAndSts.OrgnlMsgID, r.OrgnlGrpInfAndSts.OrgnlMsgNmID = "00000000000000000000000000000000", "00000000"
	r.Statuses = []InstructionStatus{st}
	return m
}

func ParsePain014(body []byte) (*Pain014, error) {
	var m Pain014
	if err := xml.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("invalid pain.014: %w", err)
	}
	return &m, nil
}

func (m *Pain014) Statuses() []InstructionStatus { return m.Document.Rpt.Statuses }
func (m *Pain014) Marshal() ([]byte, error)      { return marshal(m) }

func newHeader(from, to, msgID, def, createdAt string) AppHdr {
	return AppHdr{Fr: NewParty(from), To: NewParty(to), BizMsgIdr: msgID, MsgDefIdr: def, CreDt: createdAt}
}

// Readdress rewrites the application header of a message the SPI forwards: from the SPI to the participant.
func Readdress(body []byte, from, to string) ([]byte, error) {
	hdr, err := Header(body)
	if err != nil {
		return nil, err
	}
	var v interface{ Marshal() ([]byte, error) }
	switch hdr.MsgDefIdr {
	case Camt055ID:
		m, err := ParseCamt055(body)
		if err != nil {
			return nil, err
		}
		m.AppHdr.Fr, m.AppHdr.To, v = NewParty(from), NewParty(to), m
	case Camt029ID:
		m, err := ParseCamt029(body)
		if err != nil {
			return nil, err
		}
		m.AppHdr.Fr, m.AppHdr.To, v = NewParty(from), NewParty(to), m
	case Pain009ID:
		m, err := ParsePain009(body)
		if err != nil {
			return nil, err
		}
		m.AppHdr.Fr, m.AppHdr.To, v = NewParty(from), NewParty(to), m
	case Pain011ID:
		m, err := ParsePain011(body)
		if err != nil {
			return nil, err
		}
		m.AppHdr.Fr, m.AppHdr.To, v = NewParty(from), NewParty(to), m
	case Pain012ID:
		m, err := ParsePain012(body)
		if err != nil {
			return nil, err
		}
		m.AppHdr.Fr, m.AppHdr.To, v = NewParty(from), NewParty(to), m
	case Pain013ID:
		m, err := ParsePain013(body)
		if err != nil {
			return nil, err
		}
		m.AppHdr.Fr, m.AppHdr.To, v = NewParty(from), NewParty(to), m
	case Pain014ID:
		m, err := ParsePain014(body)
		if err != nil {
			return nil, err
		}
		m.AppHdr.Fr, m.AppHdr.To, v = NewParty(from), NewParty(to), m
	default:
		return nil, fmt.Errorf("%s is not a Pix Automático message", hdr.MsgDefIdr)
	}
	return v.Marshal()
}
