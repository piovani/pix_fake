package automatic_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"pixfake/mock/spi/internal/automatic"
	"pixfake/mock/spi/internal/iso"
	"pixfake/mock/spi/internal/pix"
)

func (e *env) charge(mandateID string) automatic.Instruction {
	e.t.Helper()
	in, err := e.auto.SendInstruction(context.Background(), automatic.InstructionInput{MandateID: mandateID, Date: "2026-12-12", AmountCents: 4990})
	if err != nil {
		e.t.Fatal(err)
	}
	e.next()
	return in
}

func (e *env) instruction(id string) automatic.Instruction {
	e.t.Helper()
	in, err := e.auto.Instruction(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return in
}

func TestBankCancelsInstruction(t *testing.T) {
	e := newEnv(t)
	r := e.approve(input())
	in := e.charge(r.ID)
	srv := httptest.NewServer(e.auto.Control())
	defer srv.Close()
	ask := func(query string, want int) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/mock/automatic/instructions/"+in.EndToEndID+query, nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("DELETE%s = %d, want %d", query, res.StatusCode, want)
		}
	}
	ask("?reason=SLBD", http.StatusUnprocessableEntity)

	ask("", http.StatusAccepted)
	req, err := iso.ParseCamt055(e.next())
	if err != nil {
		t.Fatal(err)
	}
	c := req.Cancellation()
	if c.TxInf.OrgnlEndToEnd != in.EndToEndID || c.OrgnlPmtInfID != in.TxID || c.CxlRsnInf.Rsn.Prtry != "SLCR" ||
		c.Type() != iso.RequestedByReceiverPSP || req.Assignment().From() != beta || req.Assignment().To() != wallet ||
		len(c.PmtCxlID) != 29 || c.PmtCxlID[:10] != "CA"+beta {
		t.Fatalf("camt.055 = %+v", c)
	}
	if got := e.instruction(in.EndToEndID); got.CancellationStatus != automatic.CancellationPending || got.Status != automatic.InstructionSent {
		t.Fatalf("waiting: %+v", got)
	}
	answer := func(rejection string) {
		e.send(iso.NewCamt029(wallet, pix.SPIISPB, walletMsgID(), at(), wallet, beta, iso.NewCancellationStatus(c, rejection)).Marshal())
		e.nothing()
	}
	answer("FBRD")
	if got := e.instruction(in.EndToEndID); got.CancellationStatus != automatic.CancellationRejected ||
		got.CancellationRejection != "FBRD" || got.Status != automatic.InstructionSent {
		t.Fatalf("rejected: %+v", got)
	}

	ask("?reason=OTHR", http.StatusAccepted)
	again, err := iso.ParseCamt055(e.next())
	if err != nil || again.Cancellation().PmtCxlID == c.PmtCxlID {
		t.Fatalf("a new request: %v", err)
	}
	c = again.Cancellation()
	answer("")
	if got := e.instruction(in.EndToEndID); got.CancellationStatus != automatic.CancellationAccepted || got.Status != automatic.InstructionCancelled {
		t.Fatalf("accepted: %+v", got)
	}
	ask("", http.StatusConflict)
	if _, err := e.auto.CancelInstruction(context.Background(), "nope", ""); !errors.Is(err, automatic.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestPayerCancelsInstruction(t *testing.T) {
	e := newEnv(t)
	r := e.approve(input())
	in := e.charge(r.ID)
	notify := func(txID, e2e, typ string) string {
		t.Helper()
		c := iso.NewPaymentCancellation("CA"+wallet+"20261210payercancel", txID, e2e, ana, "SLBD", typ, at())
		e.send(iso.NewCamt055(wallet, pix.SPIISPB, walletMsgID(), at(), wallet, beta, c).Marshal())
		a, err := iso.ParseCamt029(e.next())
		if err != nil {
			t.Fatal(err)
		}
		if a.Status().OrgnlPmtInfCxlID != c.PmtCxlID || a.Assignment().From() != beta {
			t.Fatalf("camt.029 = %+v", a.Status())
		}
		return a.Status().Rejection()
	}
	if code := notify(in.TxID, "E"+beta+"202612121500nothingher1", iso.CancelledByPayerPSP); code != "FF08" {
		t.Fatalf("unknown: %s", code)
	}
	if code := notify("another", in.EndToEndID, iso.CancelledByPayerPSP); code != "CH16" {
		t.Fatalf("txid: %s", code)
	}
	// the bank got no such charge as the payer's PSP
	if code := notify(in.TxID, in.EndToEndID, iso.RequestedByReceiverPSP); code != "FF08" {
		t.Fatalf("as payer: %s", code)
	}
	for range 2 {
		if code := notify(in.TxID, in.EndToEndID, iso.CancelledByPayerPSP); code != "" {
			t.Fatalf("accepted: %s", code)
		}
	}
	got := e.instruction(in.EndToEndID)
	if got.Status != automatic.InstructionCancelled || got.CancellationBy != "PAYER" || got.CancellationReason != "SLBD" {
		t.Fatalf("instruction = %+v", got)
	}
}

func TestCancellationRouting(t *testing.T) {
	e := newEnv(t)
	c := iso.NewPaymentCancellation("CA"+wallet+"20261210routingrout", "tx", "E"+beta+"202612121500routingrout", ana, "SLBD",
		iso.CancelledByPayerPSP, at())
	notSupported := func(body []byte, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.Receive(context.Background(), wallet, [][]byte{body}); err != nil {
			t.Fatal(err)
		}
		if hdr, _ := iso.Header(e.next()); hdr.MsgDefIdr != iso.Admi002ID {
			t.Fatalf("answer = %+v", hdr)
		}
	}
	// the assigner is not the sender
	notSupported(iso.NewCamt055(wallet, pix.SPIISPB, walletMsgID(), at(), alfa, beta, c).Marshal())
	// not the cancellation of a scheduled charge
	c.PmtCxlID = "XX1"
	notSupported(iso.NewCamt055(wallet, pix.SPIISPB, walletMsgID(), at(), wallet, beta, c).Marshal())
}
