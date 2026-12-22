package iso

import (
	"encoding/xml"
	"fmt"
)

// Camt060ID is the request a participant sends about its PI account; Camt053ID is the answer with the balance.
const (
	Camt060ID = "camt.060.spi.1.9"
	Camt053ID = "camt.053.spi.1.4"
	nsCamt053 = "https://www.bcb.gov.br/pi/camt.053/1.4"

	// Balance types of the camt.053: available and blocked.
	BalanceAvailable = "SADP"
	BalanceBlocked   = "SABK"
)

// Camt060 is the part of the request the mock reads.
type Camt060 struct {
	Document struct {
		Req struct {
			MsgID string `xml:"GrpHdr>MsgId"`
			Rptg  struct {
				Requested string `xml:"ReqdMsgNmId"`
				Owner     string `xml:"AcctOwnr>Agt>FinInstnId>ClrSysMmbId>MmbId"`
				Day       string `xml:"RptgPrd>FrToDt>FrDt"`
				Balance   string `xml:"ReqdBalTp>CdOrPrtry>Prtry"`
			} `xml:"RptgReq"`
		} `xml:"AcctRptgReq"`
	} `xml:"Document"`
}

// ParseCamt060 reads a camt.060 message.
func ParseCamt060(body []byte) (*Camt060, error) {
	var m Camt060
	if err := xml.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("invalid camt.060: %w", err)
	}
	return &m, nil
}

// MsgID identifies the request.
func (m *Camt060) MsgID() string { return m.Document.Req.MsgID }

// Requested is the message asked for.
func (m *Camt060) Requested() string { return m.Document.Req.Rptg.Requested }

// Owner is the ISPB of the account.
func (m *Camt060) Owner() string { return m.Document.Req.Rptg.Owner }

// Day is the past day asked for, empty for the balance now.
func (m *Camt060) Day() string { return m.Document.Req.Rptg.Day }

// Balance is the kind of balance asked for.
func (m *Camt060) Balance() string { return m.Document.Req.Rptg.Balance }

// Camt053 is the balance of a PI account.
type Camt053 struct {
	XMLName  xml.Name `xml:"Envelope"`
	Xmlns    string   `xml:"xmlns,attr"`
	AppHdr   AppHdr   `xml:"AppHdr"`
	Document struct {
		Stmt struct {
			GrpHdr struct {
				MsgID   string `xml:"MsgId"`
				CreDtTm string `xml:"CreDtTm"`
			} `xml:"GrpHdr"`
			Stmt struct {
				ID   string    `xml:"Id"`
				Acct string    `xml:"Acct>Id>Othr>Id"`
				Bal  []Balance `xml:"Bal"`
			} `xml:"Stmt"`
		} `xml:"BkToCstmrStmt"`
	} `xml:"Document"`
}

// Balance is one balance of the account.
type Balance struct {
	Type string `xml:"Tp>CdOrPrtry>Prtry"`
	Amt  struct {
		Ccy   string `xml:"Ccy,attr"`
		Value string `xml:",chardata"`
	} `xml:"Amt"`
	CdtDbt string `xml:"CdtDbtInd"`
	At     string `xml:"Dt>DtTm"`
}

// NewCamt053 builds the answer to the request requestID. A balance below zero, possible only if one was set while
// orders were in process, is sent as a debit.
func NewCamt053(from, to, msgID, createdAt, requestID, at, available, blocked string) *Camt053 {
	m := &Camt053{Xmlns: nsCamt053}
	m.AppHdr = AppHdr{Fr: NewParty(from), To: NewParty(to), BizMsgIdr: msgID, MsgDefIdr: Camt053ID, CreDt: createdAt}
	d := &m.Document.Stmt
	d.GrpHdr.MsgID, d.GrpHdr.CreDtTm = msgID, createdAt
	d.Stmt.ID, d.Stmt.Acct = requestID, to
	for _, b := range [][2]string{{BalanceAvailable, available}, {BalanceBlocked, blocked}} {
		bal := Balance{Type: b[0], CdtDbt: "CRDT", At: at}
		bal.Amt.Ccy, bal.Amt.Value = "BRL", b[1]
		if len(b[1]) > 0 && b[1][0] == '-' {
			bal.Amt.Value, bal.CdtDbt = b[1][1:], "DBIT"
		}
		d.Stmt.Bal = append(d.Stmt.Bal, bal)
	}
	return m
}

// Marshal returns the message as XML with the declaration.
func (m *Camt053) Marshal() ([]byte, error) { return marshal(m) }

// ParseCamt053 reads a camt.053 message.
func ParseCamt053(body []byte) (*Camt053, error) {
	var m Camt053
	if err := xml.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("invalid camt.053: %w", err)
	}
	return &m, nil
}

// Balances returns the balances of the account.
func (m *Camt053) Balances() []Balance { return m.Document.Stmt.Stmt.Bal }
