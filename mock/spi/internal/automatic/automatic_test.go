package automatic_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pixfake/mock/spi/internal/automatic"
	"pixfake/mock/spi/internal/automatic/automatictest"
	"pixfake/mock/spi/internal/iso"
	"pixfake/mock/spi/internal/memstore"
	"pixfake/mock/spi/internal/pix"
	"pixfake/mock/spi/internal/spi"
)

const (
	wallet     = "99000001"
	alfa       = "99000002"
	beta       = "99000003"
	mercadinho = "00678901"
	cnpj       = "45678912000155"
	ana        = "52998224725"
	anaAccount = "00123456"
)

var now = time.Date(2026, 12, 10, 13, 0, 0, 0, time.UTC) // 10:00 in Brasília

type env struct {
	t     *testing.T
	store *memstore.Store
	svc   *spi.Service
	auto  *automatic.Service
	read  int64
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	store := memstore.New()
	for _, a := range []pix.Account{
		{ISPB: beta, Branch: "0001", Number: mercadinho, Type: "CACC", HolderTaxID: cnpj, HolderName: "Mercadinho do Zé ME", Status: "ACTIVE"},
		{ISPB: alfa, Branch: "0001", Number: "00456789", Type: "CACC", HolderTaxID: "39053344705", HolderName: "Carlos Mendes", Status: "ACTIVE"},
	} {
		if _, err := store.CreateAccount(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := spi.NewService(store, 0)
	participants := pix.DefaultParticipants()
	auto := automatic.New(svc, automatic.NewMemory(), store, participants, log)
	auto.SetClock(func() time.Time { return now })
	proc := pix.NewProcessor(svc, store, participants, automatic.Responder{Automatic: auto, Next: pix.AccountResponder{Accounts: store}}, log)
	proc.SetClock(func() time.Time { return now })
	proc.Automatic, proc.OnSettled = auto, auto.OnSettled
	svc.SetHandler(proc)
	return &env{t: t, store: store, svc: svc, auto: auto}
}

// next returns the only message the wallet got since the last call, checked against the catalog's schema.
func (e *env) next() []byte {
	e.t.Helper()
	msgs, err := e.store.ReadAfter(context.Background(), wallet, e.read, 10)
	if err != nil || len(msgs) != 1 {
		e.t.Fatalf("wallet got %d messages, %v", len(msgs), err)
	}
	e.read = msgs[0].Seq
	checkXSD(e.t, msgs[0].Body)
	return msgs[0].Body
}

func (e *env) nothing() {
	e.t.Helper()
	msgs, _ := e.store.ReadAfter(context.Background(), wallet, e.read, 10)
	if len(msgs) != 0 {
		e.t.Fatalf("wallet got %d unexpected messages: %s", len(msgs), msgs[0].Body)
	}
}

func (e *env) send(body []byte, err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
	checkXSD(e.t, body)
	if _, err := e.svc.Receive(context.Background(), wallet, [][]byte{body}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) recurrence(id string) automatic.Recurrence {
	e.t.Helper()
	r, err := e.auto.Recurrence(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func at() string { return iso.FormatTime(now) }

func walletMsgID() string { return "M" + wallet + "abcdefghijklmnopqrstuvw" }

// approve runs Jornada 1 from the wallet's side: the pain.009 arrives, the wallet acknowledges it (PDNG), Ana confirms
// (CFDB) and the bank confirms back.
func (e *env) approve(in automatic.RecurrenceInput) automatic.Recurrence {
	e.t.Helper()
	r, err := e.auto.CreateRecurrence(context.Background(), in)
	if err != nil {
		e.t.Fatal(err)
	}
	req, err := iso.ParsePain009(e.next())
	if err != nil {
		e.t.Fatal(err)
	}
	m := req.Mandates()[0]
	if hdr, _ := iso.Header(e.mustLast()); hdr.Fr.ISPB() != pix.SPIISPB || hdr.To.ISPB() != wallet {
		e.t.Fatalf("pain.009 header = %+v", hdr)
	}
	if m.MndtID != r.ID || m.MndtReqID != r.RequestID || m.DbtrAgt.ISPB() != wallet || m.Cdtr.ID.TaxID() != cnpj ||
		m.SplmtryData.At("EXPR") == "" {
		e.t.Fatalf("pain.009 = %+v", m)
	}

	ack := m.Mandate
	ack.MndtReqID, ack.MndtRef = "IS"+wallet+"20261210ackackackac", m.MndtReqID
	e.send(iso.NewPain012(wallet, pix.SPIISPB, walletMsgID(), at(), wallet,
		iso.Accepted(ack, iso.NewSupplement(iso.MandatePending, "CRTN", at(), "UPDT", at()))).Marshal())
	e.nothing()
	if got := e.recurrence(r.ID); got.Status != automatic.Received {
		e.t.Fatalf("after PDNG: %s", got.Status)
	}

	confirm := m.Mandate
	confirm.MndtReqID = "IS" + wallet + "20261210confirmconf"
	confirm.Dbtr.PstlAdr = &struct {
		TwnNm string `xml:"TwnNm"`
	}{TwnNm: "0000000"}
	e.send(iso.NewPain012(wallet, pix.SPIISPB, walletMsgID(), at(), wallet,
		iso.Accepted(confirm, iso.NewSupplement(iso.MandateConfirmed, "CRTN", at(), "UPDT", at(), "AUT1", at()))).Marshal())
	back, err := iso.ParsePain012(e.next())
	if err != nil {
		e.t.Fatal(err)
	}
	rep := back.Reports()[0]
	if rep.Status() != iso.MandateConfirmed || rep.OrgnlMndt.OrgnlMndt.MndtRef != confirm.MndtReqID ||
		!strings.HasPrefix(rep.OrgnlMndt.OrgnlMndt.MndtReqID, "IS"+beta) {
		e.t.Fatalf("confirmation = %+v", rep)
	}
	got := e.recurrence(r.ID)
	if got.Status != automatic.Approved || got.PayerCity != "0000000" {
		e.t.Fatalf("after CFDB: %+v", got)
	}
	return got
}

func (e *env) mustLast() []byte {
	msgs, _ := e.store.ReadAfter(context.Background(), wallet, e.read-1, 1)
	return msgs[0].Body
}

func input() automatic.RecurrenceInput {
	return automatic.RecurrenceInput{
		Participant: beta, Account: mercadinho, PayerISPB: wallet, PayerBranch: "0001", PayerAccount: anaAccount, PayerTaxID: ana,
		FirstDate: "2026-12-10", AmountCents: 4990, Contract: "STREAMING-1", Description: "Plano mensal", Retries: true,
	}
}

func TestJourneyInstructionAndSettlement(t *testing.T) {
	e := newEnv(t)
	r := e.approve(input())
	if !r.Retries() || !strings.HasPrefix(r.ID, "RR"+beta+"20261210") || len(r.ID) != 29 {
		t.Fatalf("recurrence id %s", r.ID)
	}

	in, err := e.auto.SendInstruction(context.Background(), automatic.InstructionInput{MandateID: r.ID, Date: "2026-12-10", AmountCents: 4990, Message: "Dezembro"})
	if err != nil {
		t.Fatal(err)
	}
	req, err := iso.ParsePain013(e.next())
	if err != nil {
		t.Fatal(err)
	}
	p := req.Instructions()[0]
	if p.CdtTrfTx.PmtID.EndToEnd != in.EndToEndID || p.PmtInfID != in.TxID || p.CdtTrfTx.MndtRltdInf.MndtID != r.ID ||
		p.CdtTrfTx.Purp.Prtry != "AGND" || p.ReqdExctnDt == nil || p.CdtTrfTx.CdtrAcct.Number() != mercadinho {
		t.Fatalf("pain.013 = %+v", p)
	}
	if !strings.HasPrefix(in.EndToEndID, "E"+beta+"202612101500") {
		t.Fatalf("EndToEndId %s does not carry noon in Brasília", in.EndToEndID)
	}

	e.send(iso.NewPain014(wallet, pix.SPIISPB, walletMsgID(), at(), iso.NewInstructionStatus(p, "", at())).Marshal())
	e.nothing()
	if got, _ := e.auto.Instruction(context.Background(), in.EndToEndID); got.Status != automatic.InstructionScheduled {
		t.Fatalf("after ACSP: %+v", got)
	}

	pay := func(e2e, txID, amount string) iso.TxStatus {
		t.Helper()
		tx := iso.NewCreditTransfer(e2e, amount, at())
		tx.SetDebtor("Ana Souza", ana, wallet, "0001", anaAccount, "CACC")
		tx.SetCreditor(cnpj, beta, "0001", mercadinho, "CACC", "")
		tx.Mandate.Tp.LclInstrm.Prtry, tx.PmtID.TxID = "AUTO", txID
		e.send(iso.NewPacs008(wallet, pix.SPIISPB, walletMsgID(), at(), "NORM", "PAGAGD", tx).Marshal())
		st, err := iso.ParsePacs002(e.next())
		if err != nil {
			t.Fatal(err)
		}
		return st.Statuses()[0]
	}
	if st := pay(in.EndToEndID, in.TxID, "49.91"); st.Status != iso.StatusRejected || st.ReasonCode() != "INDT" {
		t.Fatalf("wrong amount: %+v", st)
	}

	in2, err := e.auto.SendInstruction(context.Background(), automatic.InstructionInput{MandateID: r.ID, Date: "2026-12-10", AmountCents: 4990})
	if err != nil {
		t.Fatal(err)
	}
	e.next()
	if st := pay(in2.EndToEndID, in2.TxID, "49.90"); st.Status != iso.StatusSettledPayer {
		t.Fatalf("payment: %+v", st)
	}
	if got, _ := e.auto.Instruction(context.Background(), in2.EndToEndID); got.Status != automatic.InstructionPaid {
		t.Fatalf("after settlement: %+v", got)
	}
	if st := pay("E"+wallet+"202612101300unknownxxxx", in2.TxID, "49.90"); st.Status != iso.StatusRejected || st.ReasonCode() != "UPAY" {
		t.Fatalf("no instruction: %+v", st)
	}
}

func TestPayerCancels(t *testing.T) {
	e := newEnv(t)
	r := e.approve(input())
	in, err := e.auto.SendInstruction(context.Background(), automatic.InstructionInput{MandateID: r.ID, Date: "2026-12-12", AmountCents: 4990})
	if err != nil {
		t.Fatal(err)
	}
	e.next()

	var m iso.Mandate
	m.MndtID, m.MndtReqID = r.ID, "IC"+wallet+"20261210cancelcance"
	m.SetCreditor(r.CreditorName, cnpj, beta)
	m.SetDebtor(ana, wallet, "0001", anaAccount)
	m.Ocrncs.SeqTp, m.Ocrncs.Frqcy.Tp, m.Ocrncs.FrstColltnDt, m.TrckgInd, m.RfrdDoc.Nb = "RCUR", "MNTH", "2026-12-10", "false", r.Contract
	e.send(iso.NewPain011(wallet, pix.SPIISPB, walletMsgID(), at(), wallet,
		iso.NewCancellation(m, ana, "SLDB", iso.NewSupplement("", "CRTN", at(), "CLTN", at()))).Marshal())
	rep, err := iso.ParsePain012(e.next())
	if err != nil {
		t.Fatal(err)
	}
	if a := rep.Reports()[0]; a.Status() != iso.MandateCancelled || a.OrgnlMndt.OrgnlMndt.MndtRef != m.MndtReqID {
		t.Fatalf("answer to the cancellation = %+v", a)
	}
	got := e.recurrence(r.ID)
	if got.Status != automatic.Cancelled || got.CancelledBy != "PAYER" || got.Reason != "SLDB" {
		t.Fatalf("recurrence = %+v", got)
	}
	if got, _ := e.auto.Instruction(context.Background(), in.EndToEndID); got.Status != automatic.InstructionCancelled {
		t.Fatalf("instruction = %+v", got)
	}
	if _, err := e.auto.SendInstruction(context.Background(), automatic.InstructionInput{MandateID: r.ID, Date: "2026-12-12", AmountCents: 1}); !errors.Is(err, automatic.ErrConflict) {
		t.Fatalf("instruction of a cancelled recurrence: %v", err)
	}

	// The same pain.011 again: the bank no longer has it active.
	m.MndtReqID = "IC" + wallet + "20261210cancelagain"
	e.send(iso.NewPain011(wallet, pix.SPIISPB, walletMsgID(), at(), wallet, iso.NewCancellation(m, ana, "SLDB", nil)).Marshal())
	if rep, _ := iso.ParsePain012(e.next()); rep.Reports()[0].Reason() != "MD01" {
		t.Fatalf("second cancellation = %+v", rep.Reports()[0])
	}
}

func TestBankCancelsAndRefusals(t *testing.T) {
	e := newEnv(t)
	r := e.approve(input())
	if _, err := e.auto.CancelRecurrence(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	req, err := iso.ParsePain011(e.next())
	if err != nil {
		t.Fatal(err)
	}
	if c := req.Cancellations()[0]; c.CxlRsn.Rsn.Prtry != "SLCR" || c.OrgnlMndt.OrgnlMndt.MndtID != r.ID || c.CxlRsn.Orgtr.ID.TaxID() != cnpj {
		t.Fatalf("pain.011 = %+v", c)
	}
	if _, err := e.auto.CancelRecurrence(context.Background(), r.ID); !errors.Is(err, automatic.ErrConflict) {
		t.Fatalf("second cancel: %v", err)
	}

	// Ana refuses a second recurrence.
	pending, err := e.auto.CreateRecurrence(context.Background(), input())
	if err != nil {
		t.Fatal(err)
	}
	m, _ := iso.ParsePain009(e.next())
	refused := m.Mandates()[0].Mandate
	refused.MndtReqID, refused.MndtRef = "IS"+wallet+"20261210refusedrefu", pending.RequestID
	e.send(iso.NewPain012(wallet, pix.SPIISPB, walletMsgID(), at(), wallet, iso.Refused(refused, "AP14")).Marshal())
	if got := e.recurrence(pending.ID); got.Status != automatic.Rejected || got.Reason != "AP14" {
		t.Fatalf("refused: %+v", got)
	}

	// A confirmation after the request expired is refused with AP07.
	in := input()
	in.Expiration = time.Minute
	late, err := e.auto.CreateRecurrence(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	m, _ = iso.ParsePain009(e.next())
	confirm := m.Mandates()[0].Mandate
	confirm.MndtReqID = "IS" + wallet + "20261210latelatelat"
	e.auto.SetClock(func() time.Time { return now.Add(2 * time.Minute) })
	e.send(iso.NewPain012(wallet, pix.SPIISPB, walletMsgID(), at(), wallet,
		iso.Accepted(confirm, iso.NewSupplement(iso.MandateConfirmed, "CRTN", at(), "UPDT", at(), "AUT1", at()))).Marshal())
	if rep, _ := iso.ParsePain012(e.next()); rep.Reports()[0].Reason() != "AP07" {
		t.Fatalf("late confirmation answered %+v", rep.Reports()[0])
	}
	if got := e.recurrence(late.ID); got.Status != automatic.Sent {
		t.Fatalf("late: %+v", got)
	}
}

// A simulated bank is never the payer's PSP: it refuses what only a payer's PSP gets.
func TestSimulatedPayerRefuses(t *testing.T) {
	e := newEnv(t)
	var m iso.Mandate
	m.MndtID, m.MndtReqID = "RN"+wallet+"20261210abcdefghijk", "SC"+wallet+"20261210abcdefghijk"
	m.Ocrncs.SeqTp, m.Ocrncs.Frqcy.Tp, m.Ocrncs.FrstColltnDt, m.TrckgInd, m.RfrdDoc.Nb = "RCUR", "MNTH", "2026-12-10", "false", "C1"
	m.SetCreditor("Padaria Pão Quente Ltda", "11222333000181", wallet)
	m.SetDebtor("39053344705", alfa, "0001", "00456789")
	e.send(iso.NewPain009(wallet, pix.SPIISPB, walletMsgID(), at(),
		iso.MandateRequest{Mandate: m, SplmtryData: *iso.NewSupplement("", "CRTN", at(), "CRAT", at(), "EXPR", at())}).Marshal())
	rep, err := iso.ParsePain012(e.next())
	if err != nil {
		t.Fatal(err)
	}
	if a := rep.Reports()[0]; a.Reason() != "AP15" || a.OrgnlMndt.OrgnlMndt.MndtRef != m.MndtReqID {
		t.Fatalf("answer = %+v", a)
	}

	p := iso.NewPaymentInstruction("abcdefghijklmnopqrstuvwxyz", "E"+wallet+"202612101500abcdefghijk", m.MndtID, "2026-12-10", "1.00", "AGND")
	p.SetDebtor("39053344705", alfa)
	p.SetCreditor("11222333000181", wallet, "0001", "00345678", "CACC")
	e.send(iso.NewPain013(wallet, pix.SPIISPB, walletMsgID(), at(), p).Marshal())
	st, err := iso.ParsePain014(e.next())
	if err != nil || st.Statuses()[0].Reason() != "MIDI" {
		t.Fatalf("pain.014 = %+v, %v", st, err)
	}
}

func TestRouting(t *testing.T) {
	e := newEnv(t)
	// a pain.009 whose creditor is not the sender
	var m iso.Mandate
	m.MndtID, m.MndtReqID = "RN"+beta+"20261210abcdefghijk", "SC"+beta+"20261210abcdefghijk"
	m.Ocrncs.SeqTp, m.Ocrncs.Frqcy.Tp, m.Ocrncs.FrstColltnDt, m.TrckgInd, m.RfrdDoc.Nb = "RCUR", "MNTH", "2026-12-10", "false", "C1"
	m.SetCreditor("Mercadinho", cnpj, beta)
	m.SetDebtor(ana, alfa, "0001", "1")
	e.send(iso.NewPain009(wallet, pix.SPIISPB, walletMsgID(), at(),
		iso.MandateRequest{Mandate: m, SplmtryData: *iso.NewSupplement("", "CRTN", at(), "CRAT", at(), "EXPR", at())}).Marshal())
	if hdr, _ := iso.Header(e.next()); hdr.MsgDefIdr != iso.Admi002ID {
		t.Fatalf("answer = %+v", hdr)
	}
}

func TestCreateValidation(t *testing.T) {
	e := newEnv(t)
	for name, change := range map[string]func(*automatic.RecurrenceInput){
		"not a simulated bank": func(in *automatic.RecurrenceInput) { in.Participant = wallet },
		"payer is the bank":    func(in *automatic.RecurrenceInput) { in.PayerISPB = beta },
		"bad frequency":        func(in *automatic.RecurrenceInput) { in.Frequency = "DAY" },
		"bad date":             func(in *automatic.RecurrenceInput) { in.FirstDate = "10/12/2026" },
		"final before first":   func(in *automatic.RecurrenceInput) { in.FinalDate = "2026-01-01" },
		"amount and floor":     func(in *automatic.RecurrenceInput) { in.FloorCents = 100 },
		"receiver is a person": func(in *automatic.RecurrenceInput) { in.Participant, in.Account = alfa, "00456789" },
		"unknown account":      func(in *automatic.RecurrenceInput) { in.Account = "999" },
		"bad payer":            func(in *automatic.RecurrenceInput) { in.PayerTaxID = "1" },
	} {
		in := input()
		change(&in)
		if _, err := e.auto.CreateRecurrence(context.Background(), in); !errors.Is(err, automatic.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	e.nothing()
}

func TestControl(t *testing.T) {
	e := newEnv(t)
	srv := httptest.NewServer(e.auto.Control())
	defer srv.Close()
	call := func(method, path, body string, want int) map[string]any {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var v map[string]any
		_ = json.NewDecoder(res.Body).Decode(&v)
		if res.StatusCode != want {
			t.Fatalf("%s %s = %d %v", method, path, res.StatusCode, v)
		}
		return v
	}
	v := call("POST", "/mock/automatic/recurrences", `{"participant":"99000003","account":"00678901","payerIspb":"99000001",
		"payerBranch":"0001","payerAccount":"00123456","payerTaxId":"52998224725","firstDate":"2026-12-10","minimumAmount":"100.00"}`,
		http.StatusCreated)
	id, _ := v["id"].(string)
	if v["status"] != automatic.Sent || v["minimumAmount"] != "100.00" || strings.HasPrefix(id, "RR") {
		t.Fatalf("created = %v", v)
	}
	m, _ := iso.ParsePain009(e.next())
	if adj := m.Mandates()[0].Adjstmnt; adj == nil || adj.Amt.Value != "100.00" || m.Mandates()[0].ColltnAmt != nil {
		t.Fatalf("pain.009 = %+v", m.Mandates()[0].Mandate)
	}
	call("POST", "/mock/automatic/recurrences", `{"participant":"99000003"}`, http.StatusUnprocessableEntity)
	call("POST", "/mock/automatic/recurrences", `{"nope":1}`, http.StatusBadRequest)
	call("GET", "/mock/automatic/recurrences/"+id, "", http.StatusOK)
	call("GET", "/mock/automatic/recurrences/nope", "", http.StatusNotFound)
	call("POST", "/mock/automatic/recurrences/"+id+"/instructions", `{"date":"2026-12-10","amount":"10.00"}`, http.StatusConflict)
	v = call("DELETE", "/mock/automatic/recurrences/"+id, "", http.StatusOK)
	if v["status"] != automatic.Cancelled || v["reason"] != "ERSL" {
		t.Fatalf("cancelled = %v", v)
	}
	e.next()
	call("DELETE", "/mock/automatic/recurrences/"+id, "", http.StatusConflict)

	r := e.approve(input())
	v = call("POST", "/mock/automatic/recurrences/"+r.ID+"/instructions", `{"date":"2026-12-11","amount":"49.90"}`, http.StatusCreated)
	e2e, _ := v["endToEndId"].(string)
	if v["status"] != automatic.InstructionSent || v["purpose"] != "AGND" {
		t.Fatalf("instruction = %v", v)
	}
	e.next()
	call("GET", "/mock/automatic/instructions/"+e2e, "", http.StatusOK)
	call("POST", "/mock/automatic/recurrences/"+r.ID+"/instructions", `{"date":"2026-12-11","amount":"49.90","purpose":"NTAG"}`,
		http.StatusUnprocessableEntity)
	v = call("GET", "/mock/automatic/recurrences/"+r.ID, "", http.StatusOK)
	if list, _ := v["instructions"].([]any); len(list) != 1 {
		t.Fatalf("instructions = %v", v["instructions"])
	}
}

func checkXSD(t *testing.T, body []byte) {
	t.Helper()
	if _, err := exec.LookPath("xmllint"); err != nil {
		return
	}
	hdr, err := iso.Header(body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hdr.MsgDefIdr, "pain.") && hdr.MsgDefIdr != iso.Camt055ID && hdr.MsgDefIdr != iso.Camt029ID {
		return
	}
	file := filepath.Join(t.TempDir(), "msg.xml")
	if err := os.WriteFile(file, body, 0o600); err != nil {
		t.Fatal(err)
	}
	xsd := filepath.Join("..", "..", "docs", "catalog", "spi.5.13.2", "xsd", hdr.MsgDefIdr+".xsd")
	out, _ := exec.Command("xmllint", "--noout", "--schema", xsd, file).CombinedOutput()
	for _, line := range bytes.Split(out, []byte("\n")) {
		if bytes.Contains(line, []byte("validity error")) && !bytes.Contains(line, []byte("Sgntr")) {
			t.Fatalf("schema errors in %s:\n%s\n%s", hdr.MsgDefIdr, out, body)
		}
	}
}

func TestMemoryStore(t *testing.T) {
	automatictest.Run(t, func(*testing.T) automatictest.Resetter { return automatic.NewMemory() })
}
