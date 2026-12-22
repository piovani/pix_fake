package automatic_test

import (
	"context"
	"testing"

	"pixfake/mock/spi/internal/automatic"
	"pixfake/mock/spi/internal/iso"
	"pixfake/mock/spi/internal/pix"
)

const padaria = "11222333000181"

// request sends, as the wallet is the receiver's PSP, a pain.009 for a customer of Banco Alfa.
func (e *env) request(id, number, taxID string) iso.Mandate {
	e.t.Helper()
	var m iso.Mandate
	m.MndtID, m.MndtReqID = id, "SC"+wallet+"20261210"+id[len(id)-11:]
	m.Ocrncs.SeqTp, m.Ocrncs.Frqcy.Tp, m.Ocrncs.FrstColltnDt, m.TrckgInd, m.RfrdDoc.Nb = "RCUR", "MNTH", "2026-12-10", "false", "C1"
	m.ColltnAmt = &iso.Amount{Ccy: "BRL", Value: "49.90"}
	m.SetCreditor("Padaria Pão Quente Ltda", padaria, wallet)
	m.SetDebtor(taxID, alfa, "0001", number)
	e.send(iso.NewPain009(wallet, pix.SPIISPB, walletMsgID(), at(),
		iso.MandateRequest{Mandate: m, SplmtryData: *iso.NewSupplement("", "CRTN", at(), "CRAT", at(), "EXPR",
			iso.FormatTime(now.Add(24*3600e9)))}).Marshal())
	return m
}

func (e *env) report() iso.MandateAcceptance {
	e.t.Helper()
	msgs, err := e.store.ReadAfter(context.Background(), wallet, e.read, 1)
	if err != nil || len(msgs) != 1 {
		e.t.Fatalf("wallet got %d messages, %v", len(msgs), err)
	}
	e.read = msgs[0].Seq
	checkXSD(e.t, msgs[0].Body)
	rep, err := iso.ParsePain012(msgs[0].Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return rep.Reports()[0]
}

func TestSimulatedPayer(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	// Carlos accepts at once: PDNG, then CFDB with AUT1 and his municipality
	m := e.request("RR"+wallet+"20261210carloscarlo", "00456789", "39053344705")
	if a := e.report(); !a.AccptncRslt.Accptd || a.Status() != iso.MandatePending || a.OrgnlMndt.OrgnlMndt.MndtRef != m.MndtReqID {
		t.Fatalf("PDNG = %+v", a)
	}
	conf := e.report()
	if !conf.AccptncRslt.Accptd || conf.Status() != iso.MandateConfirmed || conf.SplmtryData.At("AUT1") == "" ||
		conf.OrgnlMndt.OrgnlMndt.Dbtr.PstlAdr == nil {
		t.Fatalf("CFDB = %+v", conf)
	}
	back := conf.OrgnlMndt.OrgnlMndt
	back.MndtReqID, back.MndtRef = "IS"+wallet+"20261210backbackbac", conf.OrgnlMndt.OrgnlMndt.MndtReqID
	e.send(iso.NewPain012(wallet, pix.SPIISPB, walletMsgID(), at(), wallet,
		iso.Accepted(back, iso.NewSupplement(iso.MandateConfirmed, "AUT1", at()))).Marshal())
	e.nothing()

	// a charge for today is scheduled, one of another amount refused
	due := "2026-12-10"
	instr := func(e2e, txID, amount string) iso.InstructionStatus {
		p := iso.NewPaymentInstruction(txID, e2e, m.MndtID, due, amount, "AGND")
		p.SetDebtor("39053344705", alfa)
		p.SetCreditor(padaria, wallet, "0001", "00345678", "CACC")
		e.send(iso.NewPain013(wallet, pix.SPIISPB, walletMsgID(), at(), p).Marshal())
		st, err := iso.ParsePain014(e.next())
		if err != nil {
			t.Fatal(err)
		}
		return st.Statuses()[0]
	}
	if st := instr("E"+wallet+"202612101500differentam", "differentamountdifferentam", "10.00"); st.Reason() != "AM09" {
		t.Fatalf("other amount: %+v", st)
	}
	e2e := "E" + wallet + "202612101500abcdefghijk"
	if st := instr(e2e, "abcdefghijklmnopqrstuvwxyz", "49.90"); st.Reason() != "" {
		t.Fatalf("scheduled: %+v", st)
	}
	if err := e.auto.PayDue(ctx); err != nil {
		t.Fatal(err)
	}
	pay, err := iso.ParsePacs008(e.next())
	if err != nil {
		t.Fatal(err)
	}
	tx := pay.Document.FIToFICstmrCdtTrf.CdtTrfTxInf[0]
	if tx.PmtID.EndToEnd != e2e || tx.PmtID.TxID != "abcdefghijklmnopqrstuvwxyz" || tx.Mandate.Tp.LclInstrm.Prtry != "AUTO" {
		t.Fatalf("pacs.008 = %+v", tx)
	}
	e.send(iso.NewPacs002(wallet, pix.SPIISPB, walletMsgID(), at(), iso.NewTxStatus(e2e, "ACSP")).Marshal())
	e.next() // the SPI's pacs.002 to the wallet
	if c, _ := e.auto.PayerCharge(ctx, e2e); c.Status != automatic.ChargePaid {
		t.Fatalf("charge = %+v", c)
	}

	// the receiver's PSP cancels a charge not yet due; a paid one stays
	cancel := func(id, txID, e2e string) string {
		t.Helper()
		x := iso.NewPaymentCancellation("CA"+wallet+"20261210"+id, txID, e2e, padaria, "SLCR", iso.RequestedByReceiverPSP, at())
		e.send(iso.NewCamt055(wallet, pix.SPIISPB, walletMsgID(), at(), wallet, alfa, x).Marshal())
		a, err := iso.ParseCamt029(e.next())
		if err != nil {
			t.Fatal(err)
		}
		return a.Status().Rejection()
	}
	if code := cancel("paidpaidpai", "abcdefghijklmnopqrstuvwxyz", e2e); code != "PRJL" {
		t.Fatalf("paid: %q", code)
	}
	due = "2026-12-12"
	later := "E" + wallet + "202612121500abcdefghijk"
	if st := instr(later, "latertxidlatertxidlatertxid", "49.90"); st.Reason() != "" {
		t.Fatalf("later: %+v", st)
	}
	if code := cancel("laterlaterl", "latertxidlatertxidlatertxid", later); code != "" {
		t.Fatalf("cancel: %q", code)
	}
	if c, _ := e.auto.PayerCharge(ctx, later); c.Status != automatic.ChargeCancelled {
		t.Fatalf("charge = %+v", c)
	}

	// Carlos cancels: pain.011 SLDB to the wallet
	if _, err := e.auto.CancelAuthorization(ctx, m.MndtID); err != nil {
		t.Fatal(err)
	}
	c, err := iso.ParsePain011(e.next())
	if err != nil || c.Cancellations()[0].CxlRsn.Rsn.Prtry != "SLDB" {
		t.Fatalf("pain.011 = %+v, %v", c, err)
	}
}

func TestSimulatedPayerRefuses(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.request("RN"+wallet+"20261210nosuchaccou", "99999999", "39053344705")
	if a := e.report(); a.Reason() != "AC01" {
		t.Fatalf("unknown account: %+v", a)
	}
	e.request("RN"+wallet+"20261210wrongtaxidx", "00456789", "16899535009")
	if a := e.report(); a.Reason() != "AP02" {
		t.Fatalf("other tax id: %+v", a)
	}

	// Mercadinho's owner waits; then refuses with AP13
	if _, err := e.store.CreateAccount(ctx, pix.Account{ISPB: alfa, Branch: "0001", Number: "00999999", Type: "CACC",
		HolderTaxID: "16899535009", HolderName: "Daniela Rocha", Status: "ACTIVE"}); err != nil {
		t.Fatal(err)
	}
	m := e.request("RN"+wallet+"20261210danieladani", "00999999", "16899535009")
	if a := e.report(); a.Status() != iso.MandatePending {
		t.Fatalf("PDNG = %+v", a)
	}
	e.nothing()
	if _, err := e.auto.RejectAuthorization(ctx, m.MndtID, "AP13"); err != nil {
		t.Fatal(err)
	}
	if a := e.report(); a.AccptncRslt.Accptd || a.Reason() != "AP13" || a.OrgnlMndt.OrgnlMndt.MndtRef != m.MndtReqID {
		t.Fatalf("refused = %+v", a)
	}

	p := iso.NewPaymentInstruction("abcdefghijklmnopqrstuvwxyz", "E"+wallet+"202612101500abcdefghijk", m.MndtID, "2026-12-10", "1.00", "AGND")
	p.SetDebtor("16899535009", alfa)
	p.SetCreditor(padaria, wallet, "0001", "00345678", "CACC")
	e.send(iso.NewPain013(wallet, pix.SPIISPB, walletMsgID(), at(), p).Marshal())
	st, err := iso.ParsePain014(e.next())
	if err != nil || st.Statuses()[0].Reason() != "MSUC" {
		t.Fatalf("pain.014 = %+v, %v", st, err)
	}
}

// The SPI refuses the order for lack of funds in the bank's PI account, so it never becomes a payment.
func TestSimulatedPayerWithoutPIFunds(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	m := e.request("RR"+wallet+"20261210carloscarlo", "00456789", "39053344705")
	e.report()
	conf := e.report()
	back := conf.OrgnlMndt.OrgnlMndt
	back.MndtReqID, back.MndtRef = "IS"+wallet+"20261210backbackbac", conf.OrgnlMndt.OrgnlMndt.MndtReqID
	e.send(iso.NewPain012(wallet, pix.SPIISPB, walletMsgID(), at(), wallet,
		iso.Accepted(back, iso.NewSupplement(iso.MandateConfirmed, "AUT1", at()))).Marshal())
	e2e := "E" + wallet + "202612101500abcdefghijk"
	p := iso.NewPaymentInstruction("abcdefghijklmnopqrstuvwxyz", e2e, m.MndtID, "2026-12-10", "49.90", "AGND")
	p.SetDebtor("39053344705", alfa)
	p.SetCreditor(padaria, wallet, "0001", "00345678", "CACC")
	e.send(iso.NewPain013(wallet, pix.SPIISPB, walletMsgID(), at(), p).Marshal())
	e.next() // pain.014
	if err := e.store.SetPIBalance(ctx, alfa, pix.DefaultParticipants().Members(alfa), 100); err != nil {
		t.Fatal(err)
	}
	if err := e.auto.PayDue(ctx); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.auto.PayerCharge(ctx, e2e); c.Status != automatic.ChargeFailed || c.Reason != "AM04" {
		t.Fatalf("charge = %+v", c)
	}
}
