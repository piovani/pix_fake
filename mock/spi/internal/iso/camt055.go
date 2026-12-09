package iso

import (
	"encoding/xml"
	"fmt"
	"strings"
)

// The cancellation of a charge of the Pix Automático not yet settled (catalog spi.5.13.2): either PSP sends a camt.055,
// the other answers with a camt.029.
const (
	Camt055ID = "camt.055.spi.1.1"
	Camt029ID = "camt.029.spi.1.2"

	nsCamt055 = "https://www.bcb.gov.br/pi/camt.055/1.1"
	nsCamt029 = "https://www.bcb.gov.br/pi/camt.029/1.2"

	CancelledByPayerPSP    = "DHIP"
	RequestedByReceiverPSP = "DHSR"
	CancellationAccepted   = "ACCR"
	CancellationRejected   = "RJCR"
)

// SchedulingCancellation tells whether a camt.055 or camt.029 is about a scheduled charge of the Pix Automático.
func SchedulingCancellation(def string, body []byte) bool {
	var err error
	switch def {
	case Camt055ID:
		_, err = ParseCamt055(body)
	case Camt029ID:
		_, err = ParseCamt029(body)
	default:
		return false
	}
	return err == nil
}

type assignee struct {
	Agt Agent `xml:"Agt"`
}

// Assignment says who sends a camt.055 or camt.029 to whom.
type Assignment struct {
	ID      string   `xml:"Id"`
	Assgnr  assignee `xml:"Assgnr"`
	Assgne  assignee `xml:"Assgne"`
	CreDtTm string   `xml:"CreDtTm"`
}

func newAssignment(msgID, from, to, createdAt string) Assignment {
	return Assignment{ID: msgID, Assgnr: assignee{newAgent(from)}, Assgne: assignee{newAgent(to)}, CreDtTm: createdAt}
}

func (a Assignment) From() string { return a.Assgnr.Agt.ISPB() }
func (a Assignment) To() string   { return a.Assgne.Agt.ISPB() }

type cancellationSupplement struct {
	Envlp struct {
		Details struct {
			Type string `xml:"CxlPrcgTp"`
			At   string `xml:"PrcgDtTm"`
		} `xml:"CxlPrcgDtls"`
	} `xml:"Envlp"`
}

func newCancellationSupplement(typ, at string) cancellationSupplement {
	var s cancellationSupplement
	s.Envlp.Details.Type, s.Envlp.Details.At = typ, at
	return s
}

// PaymentCancellation is the body of a camt.055.
type PaymentCancellation struct {
	PmtCxlID      string `xml:"PmtCxlId"`
	OrgnlPmtInfID string `xml:"OrgnlPmtInfId"`
	CxlRsnInf     struct {
		Orgtr struct {
			ID PrvtID `xml:"Id"`
		} `xml:"Orgtr"`
		Rsn struct {
			Prtry string `xml:"Prtry"`
		} `xml:"Rsn"`
	} `xml:"CxlRsnInf"`
	TxInf struct {
		OrgnlEndToEnd string                 `xml:"OrgnlEndToEndId"`
		SplmtryData   cancellationSupplement `xml:"SplmtryData"`
	} `xml:"TxInf"`
}

// NewPaymentCancellation cancels the charge (txID, e2e); typ is CancelledByPayerPSP or RequestedByReceiverPSP.
func NewPaymentCancellation(id, txID, e2e, originator, reason, typ, at string) PaymentCancellation {
	var c PaymentCancellation
	c.PmtCxlID, c.OrgnlPmtInfID, c.TxInf.OrgnlEndToEnd = id, txID, e2e
	c.CxlRsnInf.Orgtr.ID, c.CxlRsnInf.Rsn.Prtry = newPrvtID(originator), reason
	c.TxInf.SplmtryData = newCancellationSupplement(typ, at)
	return c
}

// Type is who cancels: CancelledByPayerPSP or RequestedByReceiverPSP.
func (c PaymentCancellation) Type() string { return c.TxInf.SplmtryData.Envlp.Details.Type }

type Camt055 struct {
	XMLName  xml.Name `xml:"Envelope"`
	Xmlns    string   `xml:"xmlns,attr"`
	AppHdr   AppHdr   `xml:"AppHdr"`
	Document struct {
		Req struct {
			Assgnmt Assignment `xml:"Assgnmt"`
			Undrlyg struct {
				Cxl PaymentCancellation `xml:"OrgnlPmtInfAndCxl"`
			} `xml:"Undrlyg"`
		} `xml:"CstmrPmtCxlReq"`
	} `xml:"Document"`
}

// NewCamt055 is sent by from (the header) about a cancellation assigned by assigner to assignee.
func NewCamt055(from, to, msgID, createdAt, assigner, assignee string, c PaymentCancellation) *Camt055 {
	m := &Camt055{Xmlns: nsCamt055, AppHdr: newHeader(from, to, msgID, Camt055ID, createdAt)}
	m.Document.Req.Assgnmt = newAssignment(msgID, assigner, assignee, createdAt)
	m.Document.Req.Undrlyg.Cxl = c
	return m
}

// ParseCamt055 reads the cancellation of a scheduled charge; any other use of the camt.055 is an error.
func ParseCamt055(body []byte) (*Camt055, error) {
	var m Camt055
	if err := xml.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("invalid camt.055: %w", err)
	}
	c := m.Cancellation()
	if !strings.HasPrefix(c.PmtCxlID, "CA") || c.TxInf.OrgnlEndToEnd == "" ||
		(c.Type() != CancelledByPayerPSP && c.Type() != RequestedByReceiverPSP) {
		return nil, fmt.Errorf("camt.055 is not the cancellation of a scheduled charge")
	}
	return &m, nil
}

func (m *Camt055) Assignment() Assignment            { return m.Document.Req.Assgnmt }
func (m *Camt055) Cancellation() PaymentCancellation { return m.Document.Req.Undrlyg.Cxl }
func (m *Camt055) Marshal() ([]byte, error)          { return marshal(m) }

// CancellationStatus is the body of a camt.029.
type CancellationStatus struct {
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
}

// NewCancellationStatus accepts c, or rejects it with rejection when not empty.
func NewCancellationStatus(c PaymentCancellation, rejection string) CancellationStatus {
	s := CancellationStatus{OrgnlPmtInfCxlID: c.PmtCxlID, OrgnlPmtInfID: c.OrgnlPmtInfID, PmtInfCxlSts: CancellationAccepted}
	s.TxInfAndSts.OrgnlEndToEnd = c.TxInf.OrgnlEndToEnd
	if rejection != "" {
		s.PmtInfCxlSts = CancellationRejected
		s.CxlStsRsnInf = &struct {
			Rsn struct {
				Prtry string `xml:"Prtry"`
			} `xml:"Rsn"`
		}{}
		s.CxlStsRsnInf.Rsn.Prtry = rejection
	}
	return s
}

// Rejection is the code of a rejected cancellation, empty when accepted.
func (s CancellationStatus) Rejection() string {
	switch {
	case s.PmtInfCxlSts != CancellationRejected:
		return ""
	case s.CxlStsRsnInf == nil || s.CxlStsRsnInf.Rsn.Prtry == "":
		return CancellationRejected
	}
	return s.CxlStsRsnInf.Rsn.Prtry
}

type Camt029 struct {
	XMLName  xml.Name `xml:"Envelope"`
	Xmlns    string   `xml:"xmlns,attr"`
	AppHdr   AppHdr   `xml:"AppHdr"`
	Document struct {
		Rsltn struct {
			Assgnmt Assignment `xml:"Assgnmt"`
			Sts     struct {
				Conf string `xml:"Conf"`
			} `xml:"Sts"`
			CxlDtls struct {
				Status CancellationStatus `xml:"OrgnlPmtInfAndSts"`
			} `xml:"CxlDtls"`
			SplmtryData cancellationSupplement `xml:"SplmtryData"`
		} `xml:"RsltnOfInvstgtn"`
	} `xml:"Document"`
}

func NewCamt029(from, to, msgID, createdAt, assigner, assignee string, s CancellationStatus) *Camt029 {
	m := &Camt029{Xmlns: nsCamt029, AppHdr: newHeader(from, to, msgID, Camt029ID, createdAt)}
	r := &m.Document.Rsltn
	r.Assgnmt, r.Sts.Conf, r.CxlDtls.Status = newAssignment(msgID, assigner, assignee, createdAt), "INFO", s
	typ := "DHAC"
	if s.PmtInfCxlSts == CancellationRejected {
		typ = "DHRC"
	}
	r.SplmtryData = newCancellationSupplement(typ, createdAt)
	return m
}

// ParseCamt029 reads the answer to the cancellation of a scheduled charge; any other use of the camt.029 is an error.
func ParseCamt029(body []byte) (*Camt029, error) {
	var m Camt029
	if err := xml.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("invalid camt.029: %w", err)
	}
	s := m.Status()
	if !strings.HasPrefix(s.OrgnlPmtInfCxlID, "CA") ||
		(s.PmtInfCxlSts != CancellationAccepted && s.PmtInfCxlSts != CancellationRejected) {
		return nil, fmt.Errorf("camt.029 is not the answer to the cancellation of a scheduled charge")
	}
	return &m, nil
}

func (m *Camt029) Assignment() Assignment     { return m.Document.Rsltn.Assgnmt }
func (m *Camt029) Status() CancellationStatus { return m.Document.Rsltn.CxlDtls.Status }
func (m *Camt029) Marshal() ([]byte, error)   { return marshal(m) }
