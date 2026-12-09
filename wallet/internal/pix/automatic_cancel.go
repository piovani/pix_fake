package pix

import (
	"encoding/xml"
	"errors"
	"fmt"
	"time"
)

// The cancellation of a charge of the Pix Automático not yet settled (catalog spi.5.13.2): either PSP sends a camt.055,
// the other answers with a camt.029.

const (
	KindCamt055 = "camt.055"
	KindCamt029 = "camt.029"

	msgCamt055 = "camt.055.spi.1.1"
	msgCamt029 = "camt.029.spi.1.2"
	nsCamt055  = "https://www.bcb.gov.br/pi/camt.055/1.1"
	nsCamt029  = "https://www.bcb.gov.br/pi/camt.029/1.2"

	cancelledByPayerPSP    = "DHIP"
	requestedByReceiverPSP = "DHSR"
	cancellationAccepted   = "ACCR"
	cancellationRejected   = "RJCR"
)

// CancellationRequest is a camt.055. FromPayer tells the side that sends it: the payer's PSP informs a cancellation it
// made (DHIP), the receiver's PSP asks for one (DHSR).
type CancellationRequest struct {
	ID         string // idCancelamentoAgendamento: CA + ISPB + date + 11
	TxID       string // of the pain.013
	EndToEndID string // of the pain.013
	Originator string // CPF or CNPJ of who started it
	Reason     string // SLBD, SLCR, CCLD, ACCT, BLCK, FAIL or OTHR
	FromPayer  bool
	From       string // ISPB of the PSP that sends it
	To         string // ISPB of the other PSP
	At         time.Time
}

// CancellationAnswer is a camt.029: accepted when Rejection is empty.
type CancellationAnswer struct {
	ID         string // of the camt.055
	TxID       string
	EndToEndID string
	Rejection  string // AB09, AB10, CH16, CRNC, DENC, FBRD, FF08 or PRJL
	From       string
	To         string
	At         time.Time
}

// NewCancellationID makes an idCancelamentoAgendamento.
func NewCancellationID(ispb string, now time.Time) (string, error) {
	return NewMandateID("CA", ispb, now)
}

type assigneeXML struct {
	Agt agentXML `xml:"Agt"`
}

type assignmentXML struct {
	ID      string      `xml:"Id"`
	Assgnr  assigneeXML `xml:"Assgnr"`
	Assgne  assigneeXML `xml:"Assgne"`
	CreDtTm string      `xml:"CreDtTm"`
}

func assignment(msgID, from, to, created string) assignmentXML {
	return assignmentXML{ID: msgID, Assgnr: assigneeXML{agentOf(from)}, Assgne: assigneeXML{agentOf(to)}, CreDtTm: created}
}

func (a assignmentXML) parties() (from, to string) {
	return a.Assgnr.Agt.FinInstnId.ClrSysMmbId.MmbID, a.Assgne.Agt.FinInstnId.ClrSysMmbId.MmbID
}

type cancellationSupplementXML struct {
	Envlp struct {
		Details struct {
			Type string `xml:"CxlPrcgTp"`
			At   string `xml:"PrcgDtTm"`
		} `xml:"CxlPrcgDtls"`
	} `xml:"Envlp"`
}

func cancellationSupplement(typ string, at time.Time) cancellationSupplementXML {
	var s cancellationSupplementXML
	s.Envlp.Details.Type, s.Envlp.Details.At = typ, at.UTC().Format(timeLayout)
	return s
}

type camt055XML struct {
	XMLName  xml.Name  `xml:"Envelope"`
	Xmlns    string    `xml:"xmlns,attr"`
	AppHdr   appHdrXML `xml:"AppHdr"`
	Document struct {
		Req struct {
			Assgnmt assignmentXML `xml:"Assgnmt"`
			Undrlyg struct {
				Cxl struct {
					PmtCxlID      string `xml:"PmtCxlId"`
					OrgnlPmtInfID string `xml:"OrgnlPmtInfId"`
					CxlRsnInf     struct {
						Orgtr struct {
							ID privateIDXML `xml:"Id"`
						} `xml:"Orgtr"`
						Rsn struct {
							Prtry string `xml:"Prtry"`
						} `xml:"Rsn"`
					} `xml:"CxlRsnInf"`
					TxInf struct {
						OrgnlEndToEnd string                    `xml:"OrgnlEndToEndId"`
						SplmtryData   cancellationSupplementXML `xml:"SplmtryData"`
					} `xml:"TxInf"`
				} `xml:"OrgnlPmtInfAndCxl"`
			} `xml:"Undrlyg"`
		} `xml:"CstmrPmtCxlReq"`
	} `xml:"Document"`
}

// NewCamt055 writes r as sent by ispb to r.To; r.At is when the cancellation was asked or made.
func NewCamt055(ispb string, r CancellationRequest, now time.Time) (msgID string, body []byte, err error) {
	if msgID, err = NewMessageID(ispb); err != nil {
		return "", nil, err
	}
	created := now.UTC().Format(timeLayout)
	x := camt055XML{Xmlns: nsCamt055, AppHdr: newAppHdr(ispb, spiISPB, msgID, msgCamt055, created)}
	req := &x.Document.Req
	req.Assgnmt = assignment(msgID, ispb, r.To, created)
	c := &req.Undrlyg.Cxl
	c.PmtCxlID, c.OrgnlPmtInfID = r.ID, r.TxID
	c.CxlRsnInf.Orgtr.ID, c.CxlRsnInf.Rsn.Prtry = privateID(r.Originator), r.Reason
	typ := requestedByReceiverPSP
	if r.FromPayer {
		typ = cancelledByPayerPSP
	}
	at := r.At
	if at.IsZero() {
		at = now
	}
	c.TxInf.OrgnlEndToEnd, c.TxInf.SplmtryData = r.EndToEndID, cancellationSupplement(typ, at)
	body, err = marshalMessage(x)
	return msgID, body, err
}

func ParseCamt055(body []byte) (CancellationRequest, error) {
	var x camt055XML
	if err := xml.Unmarshal(body, &x); err != nil {
		return CancellationRequest{}, fmt.Errorf("spi: invalid camt.055: %w", err)
	}
	c := x.Document.Req.Undrlyg.Cxl
	d := c.TxInf.SplmtryData.Envlp.Details
	r := CancellationRequest{
		ID: c.PmtCxlID, TxID: c.OrgnlPmtInfID, EndToEndID: c.TxInf.OrgnlEndToEnd,
		Originator: c.CxlRsnInf.Orgtr.ID.PrvtId.Othr.ID, Reason: c.CxlRsnInf.Rsn.Prtry, FromPayer: d.Type == cancelledByPayerPSP,
	}
	r.From, r.To = x.Document.Req.Assgnmt.parties()
	r.At, _ = parseTime(d.At)
	if r.ID == "" || r.EndToEndID == "" || (d.Type != cancelledByPayerPSP && d.Type != requestedByReceiverPSP) {
		return CancellationRequest{}, errors.New("spi: camt.055 is not the cancellation of a scheduled charge")
	}
	return r, nil
}

type camt029XML struct {
	XMLName  xml.Name  `xml:"Envelope"`
	Xmlns    string    `xml:"xmlns,attr"`
	AppHdr   appHdrXML `xml:"AppHdr"`
	Document struct {
		Rsltn struct {
			Assgnmt assignmentXML `xml:"Assgnmt"`
			Sts     struct {
				Conf string `xml:"Conf"`
			} `xml:"Sts"`
			CxlDtls struct {
				Status struct {
					OrgnlPmtInfCxlID string `xml:"OrgnlPmtInfCxlId"`
					OrgnlPmtInfID    string `xml:"OrgnlPmtInfId"`
					PmtInfCxlSts     string `xml:"PmtInfCxlSts"`
					CxlStsRsnInf     *struct {
						Rsn struct {
							Prtry string `xml:"Prtry"`
						} `xml:"Rsn"`
					} `xml:"CxlStsRsnInf,omitempty"`
					TxInfAndSts struct {
						OrgnlEndToEnd string `xml:"OrgnlEndToEndId"`
					} `xml:"TxInfAndSts"`
				} `xml:"OrgnlPmtInfAndSts"`
			} `xml:"CxlDtls"`
			SplmtryData cancellationSupplementXML `xml:"SplmtryData"`
		} `xml:"RsltnOfInvstgtn"`
	} `xml:"Document"`
}

// NewCamt029 writes a as sent by ispb to a.To.
func NewCamt029(ispb string, a CancellationAnswer, now time.Time) (msgID string, body []byte, err error) {
	if msgID, err = NewMessageID(ispb); err != nil {
		return "", nil, err
	}
	created := now.UTC().Format(timeLayout)
	x := camt029XML{Xmlns: nsCamt029, AppHdr: newAppHdr(ispb, spiISPB, msgID, msgCamt029, created)}
	r := &x.Document.Rsltn
	r.Assgnmt, r.Sts.Conf = assignment(msgID, ispb, a.To, created), "INFO"
	s := &r.CxlDtls.Status
	s.OrgnlPmtInfCxlID, s.OrgnlPmtInfID, s.TxInfAndSts.OrgnlEndToEnd = a.ID, a.TxID, a.EndToEndID
	status, typ := cancellationAccepted, "DHAC"
	if a.Rejection != "" {
		status, typ = cancellationRejected, "DHRC"
		s.CxlStsRsnInf = &struct {
			Rsn struct {
				Prtry string `xml:"Prtry"`
			} `xml:"Rsn"`
		}{}
		s.CxlStsRsnInf.Rsn.Prtry = a.Rejection
	}
	s.PmtInfCxlSts = status
	at := a.At
	if at.IsZero() {
		at = now
	}
	r.SplmtryData = cancellationSupplement(typ, at)
	body, err = marshalMessage(x)
	return msgID, body, err
}

func ParseCamt029(body []byte) (CancellationAnswer, error) {
	var x camt029XML
	if err := xml.Unmarshal(body, &x); err != nil {
		return CancellationAnswer{}, fmt.Errorf("spi: invalid camt.029: %w", err)
	}
	s := x.Document.Rsltn.CxlDtls.Status
	a := CancellationAnswer{ID: s.OrgnlPmtInfCxlID, TxID: s.OrgnlPmtInfID, EndToEndID: s.TxInfAndSts.OrgnlEndToEnd}
	a.From, a.To = x.Document.Rsltn.Assgnmt.parties()
	a.At, _ = parseTime(x.Document.Rsltn.SplmtryData.Envlp.Details.At)
	switch {
	case a.ID == "" || (s.PmtInfCxlSts != cancellationAccepted && s.PmtInfCxlSts != cancellationRejected):
		return CancellationAnswer{}, errors.New("spi: camt.029 is not the answer to a cancellation of a scheduled charge")
	case s.PmtInfCxlSts == cancellationRejected:
		a.Rejection = cancellationRejected
		if s.CxlStsRsnInf != nil && s.CxlStsRsnInf.Rsn.Prtry != "" {
			a.Rejection = s.CxlStsRsnInf.Rsn.Prtry
		}
	}
	return a, nil
}
