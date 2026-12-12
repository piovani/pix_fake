package iso_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"pixfake/mock/spi/internal/iso"
)

func samplePainMandate() iso.Mandate {
	var m iso.Mandate
	m.MndtID, m.MndtReqID = "RR9900000320261205abcdefghijk", "SC9900000320261205abcdefghijk"
	m.Ocrncs.SeqTp, m.Ocrncs.Frqcy.Tp, m.Ocrncs.FrstColltnDt, m.Ocrncs.FnlColltnDt = "RCUR", "MNTH", "2026-12-10", "2027-12-10"
	m.TrckgInd = "false"
	m.ColltnAmt = &iso.Amount{Ccy: "BRL", Value: "49.90"}
	m.SetCreditor("Mercadinho do Zé ME", "45678912000155", "99000003")
	m.SetDebtor("52998224725", "99000001", "0001", "00123456")
	m.RfrdDoc.Nb, m.RfrdDoc.CdtrRef = "CONTRACT-1", "streaming"
	return m
}

func samplePainInstruction() iso.PaymentInstruction {
	p := iso.NewPaymentInstruction("abcdefghijklmnopqrstuvwxyz12", "E9900000320261210150000000000001", "RR9900000320261205abcdefghijk",
		"2026-12-10", "49.90", iso.PurposeSchedule)
	p.ReqdExctnDt = &struct {
		DtTm string `xml:"DtTm"`
	}{DtTm: "2026-12-05T12:00:00.000Z"}
	p.SetDebtor("52998224725", "99000001")
	p.SetCreditor("45678912000155", "99000003", "0001", "00678901", "CACC")
	return p
}

func TestPainRoundTripAndXSD(t *testing.T) {
	const at = "2026-12-05T12:00:00.000Z"
	m := samplePainMandate()
	req := iso.MandateRequest{Mandate: m, SplmtryData: *iso.NewSupplement("", "CRTN", at, "CRAT", at, "EXPR", "2026-12-06T12:00:00.000Z")}
	p009, err := iso.NewPain009("99000003", "00038166", "M99000003abcdefghijklmnopqrstuvw", at, req).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	got009, err := iso.ParsePain009(p009)
	if err != nil || len(got009.Mandates()) != 1 {
		t.Fatalf("parse pain.009: %v", err)
	}
	g := got009.Mandates()[0]
	if g.MndtID != m.MndtID || g.ColltnAmt.Value != "49.90" || g.Cdtr.ID.TaxID() != "45678912000155" || g.DbtrAgt.ISPB() != "99000001" ||
		g.DbtrAcct.ID.Othr.Number != "00123456" || g.SplmtryData.At("EXPR") != "2026-12-06T12:00:00.000Z" {
		t.Fatalf("pain.009 not preserved: %+v", g)
	}

	confirmed := m
	confirmed.MndtReqID = "IS9900000120261205abcdefghijk"
	confirmed.Dbtr.PstlAdr = &struct {
		TwnNm string `xml:"TwnNm"`
	}{TwnNm: "0000000"}
	p012, _ := iso.NewPain012("99000001", "00038166", "M99000001abcdefghijklmnopqrstuvw", at, "99000001",
		iso.Accepted(confirmed, iso.NewSupplement(iso.MandateConfirmed, "CRTN", at, "UPDT", at, "AUT1", at))).Marshal()
	refusedMandate := m
	refusedMandate.MndtReqID, refusedMandate.MndtRef = "IS9900000120261205abcdefghijl", m.MndtReqID
	p012rj, _ := iso.NewPain012("99000001", "00038166", "M99000001abcdefghijklmnopqrstuvx", at, "99000001",
		iso.Refused(refusedMandate, "AP14")).Marshal()
	got012, err := iso.ParsePain012(p012rj)
	if err != nil || got012.Reports()[0].Reason() != "AP14" || got012.Reports()[0].Status() != "" {
		t.Fatalf("pain.012 refusal: %+v %v", got012, err)
	}

	cancelled := m
	cancelled.MndtReqID = "IC9900000120261205abcdefghijk"
	p011, _ := iso.NewPain011("99000001", "00038166", "M99000001abcdefghijklmnopqrstuvy", at, "99000001",
		iso.NewCancellation(cancelled, "52998224725", "SLDB", iso.NewSupplement("", "CRTN", at, "CLTN", at))).Marshal()
	got011, err := iso.ParsePain011(p011)
	if err != nil || got011.Cancellations()[0].CxlRsn.Rsn.Prtry != "SLDB" || got011.Cancellations()[0].OrgnlMndt.OrgnlMndt.MndtID != m.MndtID {
		t.Fatalf("pain.011: %v", err)
	}

	instr := samplePainInstruction()
	p013, _ := iso.NewPain013("99000003", "00038166", "M99000003abcdefghijklmnopqrstuvz", at, instr).Marshal()
	got013, err := iso.ParsePain013(p013)
	if err != nil || got013.Instructions()[0].CdtTrfTx.PmtID.EndToEnd != "E9900000320261210150000000000001" ||
		got013.Instructions()[0].CdtTrfTx.CdtrAcct.Number() != "00678901" {
		t.Fatalf("pain.013: %v", err)
	}
	p014, _ := iso.NewPain014("99000001", "00038166", "M99000001abcdefghijklmnopqrstuva", at, iso.NewInstructionStatus(instr, "", at)).Marshal()
	p014rj, _ := iso.NewPain014("99000001", "00038166", "M99000001abcdefghijklmnopqrstuvb", at, iso.NewInstructionStatus(instr, "AM02", at)).Marshal()
	got014, err := iso.ParsePain014(p014rj)
	if err != nil || got014.Statuses()[0].Reason() != "AM02" || got014.Statuses()[0].TxInfAndSts.TxSts != "RJCT" {
		t.Fatalf("pain.014: %v", err)
	}

	forwarded, err := iso.Readdress(p013, "00038166", "99000001")
	if err != nil {
		t.Fatal(err)
	}
	if hdr, _ := iso.Header(forwarded); hdr.Fr.ISPB() != "00038166" || hdr.To.ISPB() != "99000001" {
		t.Fatalf("readdressed header = %+v", hdr)
	}

	if _, err := exec.LookPath("xmllint"); err != nil {
		t.Skip("xmllint not installed")
	}
	for name, c := range map[string]struct {
		xsd  string
		body []byte
	}{
		"pain.009":         {"pain.009.spi.1.1.xsd", p009},
		"pain.012":         {"pain.012.spi.1.4.xsd", p012},
		"pain.012 refusal": {"pain.012.spi.1.4.xsd", p012rj},
		"pain.011":         {"pain.011.spi.1.3.xsd", p011},
		"pain.013":         {"pain.013.spi.2.2.xsd", p013},
		"pain.013 sent on": {"pain.013.spi.2.2.xsd", forwarded},
		"pain.014":         {"pain.014.spi.2.4.xsd", p014},
		"pain.014 refusal": {"pain.014.spi.2.4.xsd", p014rj},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "msg.xml")
			if err := os.WriteFile(file, c.body, 0o600); err != nil {
				t.Fatal(err)
			}
			out, _ := exec.Command("xmllint", "--noout", "--schema", filepath.Join(pkg, "xsd", c.xsd), file).CombinedOutput()
			var problems []string
			for _, line := range strings.Split(string(out), "\n") {
				if strings.Contains(line, "Schemas validity error") && !strings.Contains(line, "Sgntr") {
					problems = append(problems, line)
				}
			}
			if len(problems) > 0 {
				t.Fatalf("schema errors:\n%s\n\nmessage:\n%s", strings.Join(problems, "\n"), c.body)
			}
		})
	}
}

// The catalog's own samples are read without error.
func TestPainCatalogSamples(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(pkg, "exemplos", "pain01[1-4]", "*.xml"))
	more, _ := filepath.Glob(filepath.Join(pkg, "exemplos", "pain009", "*.xml"))
	files = append(files, more...)
	if len(files) < 15 {
		t.Fatalf("found %d samples", len(files))
	}
	for _, f := range files {
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		hdr, err := iso.Header(body)
		if err != nil {
			t.Fatalf("%s: %v", filepath.Base(f), err)
		}
		var ok bool
		switch hdr.MsgDefIdr {
		case iso.Pain009ID:
			m, err := iso.ParsePain009(body)
			ok = err == nil && m.Mandates()[0].MndtID != ""
		case iso.Pain011ID:
			m, err := iso.ParsePain011(body)
			ok = err == nil && m.Cancellations()[0].CxlRsn.Rsn.Prtry != ""
		case iso.Pain012ID:
			m, err := iso.ParsePain012(body)
			ok = err == nil && m.Reports()[0].OrgnlMndt.OrgnlMndt.MndtID != ""
		case iso.Pain013ID:
			m, err := iso.ParsePain013(body)
			ok = err == nil && m.Instructions()[0].CdtTrfTx.PmtID.EndToEnd != ""
		case iso.Pain014ID:
			m, err := iso.ParsePain014(body)
			ok = err == nil && m.Statuses()[0].TxInfAndSts.TxSts != ""
		}
		if !ok {
			t.Errorf("%s (%s) not read", filepath.Base(f), hdr.MsgDefIdr)
		}
	}
}
