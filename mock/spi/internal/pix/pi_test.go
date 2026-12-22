package pix_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pixfake/mock/spi/internal/iso"
	"pixfake/mock/spi/internal/pix"
)

const balanceRequestID = "M9900000112345678901234567890123"

func balanceRequest(owner, day string) []byte {
	period := ""
	if day != "" {
		period = "<RptgPrd><FrToDt><FrDt>" + day + "</FrDt></FrToDt><Tp>ALLL</Tp></RptgPrd>"
	}
	return []byte(`<Envelope xmlns="https://www.bcb.gov.br/pi/camt.060/1.9"><AppHdr><MsgDefIdr>camt.060.spi.1.9</MsgDefIdr></AppHdr>` +
		`<Document><AcctRptgReq><GrpHdr><MsgId>` + balanceRequestID + `</MsgId></GrpHdr><RptgReq><ReqdMsgNmId>camt.053</ReqdMsgNmId>` +
		`<AcctOwnr><Agt><FinInstnId><ClrSysMmbId><MmbId>` + owner + `</MmbId></ClrSysMmbId></FinInstnId></Agt></AcctOwnr>` + period +
		`<ReqdBalTp><CdOrPrtry><Prtry>CSA</Prtry></CdOrPrtry></ReqdBalTp></RptgReq></AcctRptgReq></Document></Envelope>`)
}

func (e *env) setBalance(ispb string, cents int64) {
	e.t.Helper()
	if err := e.store.SetPIBalance(context.Background(), ispb, pix.DefaultParticipants().Members(ispb), cents); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) position(ispb string) pix.PIPosition {
	e.t.Helper()
	p, err := e.store.PIPosition(context.Background(), ispb, pix.DefaultParticipants().Members(ispb), time.Time{})
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

// Resolução BCB 195, art. 36: the funds are blocked when the order is accepted, and an order the available balance does
// not cover is refused at once.
func TestOrderBeyondTheAvailableBalanceIsRefused(t *testing.T) {
	e := newEnv(t, nil)
	e.setBalance(alfa, 1500)
	e.sendOrder(order{sender: alfa, payee: wallet, e2e: e2eA, amount: "10.00"})
	if p := e.position(alfa); p.Available() != 500 || p.BlockedCents != 1000 || p.Total() != 1500 {
		t.Fatalf("waiting: %+v", p)
	}
	e.read(wallet)

	e.sendOrder(order{sender: alfa, payee: wallet, e2e: e2eB, amount: "10.00"})
	sts := e.readStatuses(alfa)
	if len(sts) != 1 || sts[0].Status != iso.StatusRejected || sts[0].ReasonCode() != "AM04" {
		t.Fatalf("statuses = %+v", sts)
	}
	e.noPayment(e2eB)

	// a refusal by the receiver releases what was blocked, and a settlement moves it
	e.send(wallet, statusFrom(t, wallet, e2eA, iso.StatusRejected, "AC07"))
	if p := e.position(alfa); p.Available() != 1500 || p.BlockedCents != 0 {
		t.Fatalf("after the refusal: %+v", p)
	}
	e.sendOrder(order{sender: alfa, payee: wallet, e2e: e2eB, amount: "10.00"})
	e.send(wallet, statusFrom(t, wallet, e2eB, iso.StatusAcceptedByReceiver, ""))
	if p := e.position(alfa); p.Total() != 500 || p.BlockedCents != 0 {
		t.Fatalf("settled: %+v", p)
	}
	if p := e.position(wallet); p.Total() != pix.DefaultPICents+1000 || p.Set {
		t.Fatalf("payee: %+v", p)
	}
}

func TestBalanceIsAnsweredWithCamt053(t *testing.T) {
	e := newEnv(t, nil)
	e.setBalance(wallet, 100000)
	e.sendOrder(order{sender: wallet, payee: alfa, e2e: e2eA, amount: "1.00"})
	e.readStatuses(wallet)
	before := e.position(wallet)
	e.send(wallet, balanceRequest(wallet, ""))

	got := e.read(wallet)
	if len(got) != 1 {
		t.Fatalf("got %d messages", len(got))
	}
	m, err := iso.ParseCamt053(got[0].Body)
	if err != nil {
		t.Fatal(err)
	}
	bal := map[string]string{}
	for _, b := range m.Balances() {
		bal[b.Type] = b.Amt.Value
	}
	if bal[iso.BalanceAvailable] != pix.FormatAmount(before.Available()) || bal[iso.BalanceBlocked] != pix.FormatAmount(before.BlockedCents) {
		t.Fatalf("balances = %v; position %+v", bal, before)
	}

	// the schema of the catalog
	if _, err := exec.LookPath("xmllint"); err != nil {
		t.Skip("xmllint not installed")
	}
	file := filepath.Join(t.TempDir(), "camt053.xml")
	if err := os.WriteFile(file, got[0].Body, 0o600); err != nil {
		t.Fatal(err)
	}
	// the message is unsigned here, so the empty Sgntr is the one thing the schema may complain of
	out, _ := exec.Command("xmllint", "--noout", "--schema", "../../docs/catalog/spi.5.13.2/xsd/camt.053.spi.1.4.xsd", file).CombinedOutput()
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "Schemas validity error") && !strings.Contains(line, "Sgntr") {
			t.Errorf("%s\n%s", line, got[0].Body)
		}
	}
}

func TestBalanceRequestsRefused(t *testing.T) {
	e := newEnv(t, nil)
	for name, body := range map[string][]byte{
		"another's account": balanceRequest(alfa, ""),
		"a day not over":    balanceRequest(wallet, e.clock.Format(time.DateOnly)),
		"not a date":        balanceRequest(wallet, "yesterday"),
	} {
		e.send(wallet, body)
		if got := e.readErrors(wallet); len(got) != 1 {
			t.Errorf("%s: %d admi.002", name, len(got))
		}
	}
	e.send(wallet, balanceRequest(wallet, e.clock.AddDate(0, 0, -1).Format(time.DateOnly)))
	if got := e.read(wallet); len(got) != 1 {
		t.Fatalf("a past day: %d messages", len(got))
	}
}

// An indirect participant has no account and no connection: its direct one sends and answers for it, and settles.
func TestIndirectParticipantSettlesThroughItsDirectOne(t *testing.T) {
	e := newEnv(t, nil)
	const gama = "99000004"
	// Banco Alfa as a real participant here, so that it has a queue and answers for itself
	ps := pix.DefaultParticipants()
	ps[alfa] = pix.Participant{ISPB: alfa, Name: "Banco Alfa"}
	e.proc = pix.NewProcessor(e.svc, e.store, ps, pix.AccountResponder{Accounts: e.store}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.proc.SetClock(func() time.Time { return e.clock })
	e.svc.SetHandler(e.proc)
	e.setBalance(wallet, 5000)

	// the wallet pays the indirect one: the order reaches the direct participant's queue, never the indirect's
	e.sendOrder(order{sender: wallet, payee: gama, e2e: e2eA, amount: "10.00"})
	if got := e.read(gama); len(got) != 0 {
		t.Fatalf("an indirect participant got %d messages", len(got))
	}
	if got := e.read(alfa); len(got) != 1 {
		t.Fatalf("the direct participant got %d messages", len(got))
	}
	// only the direct participant answers for it
	e.send(beta, statusFrom(t, beta, e2eA, iso.StatusAcceptedByReceiver, ""))
	if p := e.payment(e2eA); p.Status != pix.StatusPending {
		t.Fatalf("another participant answered: %+v", p)
	}
	before := e.position(alfa).Total()
	e.send(alfa, statusFrom(t, alfa, e2eA, iso.StatusAcceptedByReceiver, ""))
	if p := e.payment(e2eA); p.Status != pix.StatusSettled || p.PayeeISPB != gama {
		t.Fatalf("payment = %+v", p)
	}
	if got := e.position(alfa).Total() - before; got != 1000 {
		t.Fatalf("the direct participant's account moved %d", got)
	}
}

// What goes between two that settle in the same account needs no funds and moves nothing.
func TestSameDirectParticipant(t *testing.T) {
	e := newEnv(t, nil)
	const gama = "99000004"
	e.setBalance(alfa, 0)
	e.sendOrder(order{sender: alfa, payer: gama, payee: alfa, e2e: "E99000004202611141200AAAAAAAAAAA", amount: "10.00"})
	if p := e.position(alfa); p.Total() != 0 || p.BlockedCents != 0 {
		t.Fatalf("position = %+v", p)
	}
	if got := e.read(alfa); len(got) == 0 {
		t.Fatal("the order did not go on")
	}
}
