package pix

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testMandate() Mandate {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	return Mandate{
		ID: "RR9900000320261205abcdefghijk", RequestID: "SC9900000320261205abcdefghijk", Frequency: "MNTH", FirstDate: "2026-12-10",
		FinalDate: "2027-12-10", FloorCents: 10000, CreditorName: "Mercadinho do Zé ME", CreditorTaxID: "45678912000155",
		CreditorISPB: "99000003", PayerTaxID: "52998224725", PayerISPB: "99000001", PayerBranch: "0001", PayerAccount: "00123456",
		Contract: "CT-1", Description: "Plano", Events: []MandateEvent{{"CRTN", at}, {"CRAT", at}, {"EXPR", at.Add(24 * time.Hour)}},
	}
}

func TestPainRoundTrip(t *testing.T) {
	m := testMandate()
	_, p009, err := NewPain009("99000003", m, testNow)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParsePain009(p009)
	if err != nil || len(got) != 1 {
		t.Fatalf("pain.009: %v", err)
	}
	if g := got[0]; g.ID != m.ID || g.FloorCents != 10000 || g.AmountCents != 0 || g.PayerAccount != "00123456" ||
		!g.At("EXPR").Equal(m.Events[2].At) || !g.Retries() {
		t.Fatalf("pain.009 = %+v", g)
	}

	confirmed := m
	confirmed.RequestID, confirmed.PayerCity, confirmed.FloorCents, confirmed.AmountCents = "IS9900000120261205abcdefghijk", "0000000", 0, 4990
	confirmed.Events = []MandateEvent{{"CRTN", testNow}, {"UPDT", testNow}, {"AUT1", testNow}}
	_, p012, err := NewPain012("99000001", MandateReport{Accepted: true, Status: MandateConfirmed, Mandate: confirmed}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	reports, err := ParsePain012(p012)
	if err != nil || !reports[0].Accepted || reports[0].Status != MandateConfirmed || reports[0].Mandate.PayerCity != "0000000" ||
		reports[0].Mandate.AmountCents != 4990 {
		t.Fatalf("pain.012 = %+v, %v", reports, err)
	}
	refused := m
	refused.RequestID, refused.Ref, refused.Events = "IS9900000120261205abcdefghijl", m.RequestID, nil
	_, p012rj, _ := NewPain012("99000001", MandateReport{Reason: "AP14", Mandate: refused}, testNow)
	if r, _ := ParsePain012(p012rj); r[0].Accepted || r[0].Reason != "AP14" || r[0].Mandate.Ref != m.RequestID {
		t.Fatalf("refusal = %+v", r)
	}

	cancelled := m
	cancelled.RequestID, cancelled.Events = "IC9900000120261205abcdefghijk", []MandateEvent{{"CRTN", testNow}, {"CLTN", testNow}}
	_, p011, _ := NewPain011("99000001", MandateCancellation{Originator: "52998224725", Reason: "SLDB", Mandate: cancelled}, testNow)
	if c, err := ParsePain011(p011); err != nil || c[0].Reason != "SLDB" || c[0].Originator != "52998224725" || c[0].Mandate.ID != m.ID {
		t.Fatalf("pain.011 = %+v, %v", c, err)
	}

	in := Instruction{
		TxID: "abcdefghijklmnopqrstuvwxyz12", EndToEndID: "E9900000320261210150000000000001", MandateID: m.ID, Date: "2026-12-10",
		AmountCents: 4990, Purpose: PurposeSchedule, PayerTaxID: "52998224725", PayerISPB: "99000001", Message: "Dezembro",
		Receiver: Party{ISPB: "99000003", TaxID: "45678912000155", Branch: "0001", Account: "00678901", AccountType: AccountChecking},
	}
	_, p013, err := NewPain013("99000003", in, testNow)
	if err != nil {
		t.Fatal(err)
	}
	ins, err := ParsePain013(p013)
	if err != nil || !ins[0].RequestedAt.Equal(testNow) {
		t.Fatalf("pain.013: %+v, %v", ins, err)
	}
	ins[0].RequestedAt = time.Time{}
	if ins[0] != in {
		t.Fatalf("pain.013 = %+v\nwant %+v", ins[0], in)
	}
	st := InstructionStatus{TxID: in.TxID, EndToEndID: in.EndToEndID, ReceiverISPB: "99000003", ReceiverTaxID: in.Receiver.TaxID}
	_, p014, _ := NewPain014("99000001", st, testNow)
	st.Reason = "AM02"
	_, p014rj, _ := NewPain014("99000001", st, testNow)
	if s, err := ParsePain014(p014rj); err != nil || s[0].Reason != "AM02" || s[0].EndToEndID != in.EndToEndID {
		t.Fatalf("pain.014 = %+v, %v", s, err)
	}
	if s, _ := ParsePain014(p014); s[0].Reason != "" || !s[0].DecidedAt.Equal(testNow) {
		t.Fatalf("pain.014 accepted = %+v", s)
	}

	o := testOrder()
	o.Initiation, o.Key, o.TxID = InitiationAutomatic, "", in.TxID
	_, p008, err := NewPacs008("99000001", o, testNow)
	if err != nil || !strings.Contains(string(p008), "<InstrPrty>NORM</InstrPrty>") || !strings.Contains(string(p008), "<Prtry>PAGAGD</Prtry>") {
		t.Fatalf("pacs.008 of a Pix Automático: %v\n%s", err, p008)
	}
	for _, body := range [][]byte{p009, p012, p012rj, p011, p013, p014, p014rj} {
		kind, err := MessageKind(body)
		if err != nil || !strings.HasPrefix(kind, "pain.") {
			t.Fatalf("kind %q, %v", kind, err)
		}
		checkSchema(t, body)
	}
}

// checkSchema validates body against the catalog kept by the SPI mock, when xmllint and the catalog are there.
func checkSchema(t *testing.T, body []byte) {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "mock", "spi", "docs", "catalog", "spi.5.13.2", "xsd")
	if _, err := exec.LookPath("xmllint"); err != nil {
		return
	}
	if _, err := os.Stat(dir); err != nil {
		return
	}
	var env struct{ def string }
	for _, def := range []string{msgPain009, msgPain011, msgPain012, msgPain013, msgPain014, msgCamt055, msgCamt029} {
		if strings.Contains(string(body), "<MsgDefIdr>"+def+"</MsgDefIdr>") {
			env.def = def
		}
	}
	file := filepath.Join(t.TempDir(), "msg.xml")
	if err := os.WriteFile(file, body, 0o600); err != nil {
		t.Fatal(err)
	}
	out, _ := exec.Command("xmllint", "--noout", "--schema", filepath.Join(dir, env.def+".xsd"), file).CombinedOutput()
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "validity error") && !strings.Contains(line, "Sgntr") {
			t.Fatalf("%s does not follow the schema:\n%s\n%s", env.def, out, body)
		}
	}
}
