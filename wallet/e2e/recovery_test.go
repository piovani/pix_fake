package e2e

import (
	"net/http"
	"strings"
	"testing"

	walletv1 "pixfake/wallet/gen/wallet/v1"
)

// The funds recovery of the MED, on both sides. As the payer's participant, Ana contests a payment tracking the funds:
// the wallet opens a funds recovery, follows its events and asks for the refunds. As a counterparty, Banco Alfa opens a
// funds recovery on a payment Ana received: the wallet handles its report like any other, and applies its updates and
// its cancellation.

type dictRecovery struct {
	ID     string `xml:"Id"`
	Status string `xml:"Status"`
}

func (e env) recovery(t *testing.T, id string) dictRecovery {
	t.Helper()
	var out struct {
		Recovery dictRecovery `xml:"FundsRecovery"`
	}
	e.asBank(t, http.MethodGet, "/funds-recoveries/"+id, "", http.StatusOK, &out)
	return out.Recovery
}

// recoveryOfReport is the funds recovery that opened a report Banco Alfa sees.
func (e env) recoveryOfReport(t *testing.T, report string) string {
	t.Helper()
	var out struct {
		Report struct {
			FundsRecoveryID string `xml:"FundsRecoveryId"`
		} `xml:"InfractionReport"`
	}
	e.asBank(t, http.MethodGet, "/infraction-reports/"+report, "", http.StatusOK, &out)
	return out.Report.FundsRecoveryID
}

func TestContestTrackingFunds(t *testing.T) {
	e := needMED(t)
	contests := e.contests
	paid := e.paidToCarlos(t, 3300)
	before := e.balance(t)

	res, err := contests.ContestPayment(ctx(t), &walletv1.ContestPaymentRequest{
		PaymentId: paid.Id, Situation: walletv1.ContestSituation_CONTEST_SITUATION_SCAM, Details: "Golpe do falso leilão",
		RequestId: requestID(t), TrackFunds: true,
	})
	if err != nil {
		t.Fatalf("ContestPayment: %v", err)
	}
	c := res.Contest
	if c.Status != walletv1.ContestStatus_CONTEST_STATUS_REPORTED || !c.TrackFunds {
		t.Fatalf("contest: %v", c)
	}
	report := e.reportAgainstBank(t, paid.EndToEndId)
	recovery := e.recoveryOfReport(t, report)
	if recovery == "" {
		t.Fatal("the report on the payment is not of a funds recovery")
	}

	// Banco Alfa agrees; the DICT tells the wallet the funds recovery was analysed, and the wallet asks for the refunds.
	e.bankAnalyses(t, report, "AGREED")
	e.waitContest(t, contests, c.Id, walletv1.ContestStatus_CONTEST_STATUS_REFUND_REQUESTED)
	eventually(t, "the funds recovery refunding", func() bool { return e.recovery(t, recovery).Status == "REFUNDING" })

	refundID, amount := e.openRefundOn(t, paid.EndToEndId)
	if amount != "33.00" {
		t.Fatalf("refund asked for %s", amount)
	}
	rtr := e.bankReturns(t, paid.EndToEndId, refundID)
	done := e.waitContest(t, contests, c.Id, walletv1.ContestStatus_CONTEST_STATUS_REFUNDED)
	if done.RefundedCents != 3300 || done.ReturnEndToEndId != rtr {
		t.Fatalf("contest: %v", done)
	}
	if got := e.recovery(t, recovery).Status; got != "COMPLETED" {
		t.Fatalf("funds recovery: %s", got)
	}
	eventually(t, "the return credited", func() bool { return e.balance(t).AvailableCents == before.AvailableCents+3300 })
}

func TestContestTrackingFundsCancelled(t *testing.T) {
	e := needMED(t)
	contests := e.contests
	paid := e.paidToCarlos(t, 400)
	res, err := contests.ContestPayment(ctx(t), &walletv1.ContestPaymentRequest{
		PaymentId: paid.Id, Situation: walletv1.ContestSituation_CONTEST_SITUATION_COERCION, RequestId: requestID(t), TrackFunds: true,
	})
	if err != nil {
		t.Fatalf("ContestPayment: %v", err)
	}
	report := e.reportAgainstBank(t, paid.EndToEndId)
	recovery := e.recoveryOfReport(t, report)
	cancelled, err := contests.CancelContest(ctx(t), &walletv1.CancelContestRequest{ContestId: res.Contest.Id})
	if err != nil || cancelled.Contest.Status != walletv1.ContestStatus_CONTEST_STATUS_CANCELLED {
		t.Fatalf("CancelContest: %v, %v", cancelled, err)
	}
	if got := e.recovery(t, recovery).Status; got != "CANCELLED" {
		t.Fatalf("funds recovery: %s", got)
	}
	if r := e.report(t, report); r.Status != "CANCELLED" {
		t.Fatalf("report: %+v", r)
	}

	// One funds recovery per payment, ever: tracking again ends rejected.
	again, err := contests.ContestPayment(ctx(t), &walletv1.ContestPaymentRequest{
		PaymentId: paid.Id, Situation: walletv1.ContestSituation_CONTEST_SITUATION_COERCION, RequestId: requestID(t), TrackFunds: true,
	})
	if err != nil || again.Contest.Status != walletv1.ContestStatus_CONTEST_STATUS_REJECTED || again.Contest.Rejection == "" {
		t.Fatalf("track again: %v, %v", again, err)
	}
}

// bankRecovers has Banco Alfa pay Ana amount and open a funds recovery on it once the DICT knows it, and waits for the
// wallet to acknowledge the report it opened against the wallet. It returns the funds recovery and the report.
func (e env) bankRecovers(t *testing.T, amount string) (string, string) {
	t.Helper()
	e2e := e.bankPays(t, `{"from":"99000002","to":"99000001","to_account":"00123456","amount":"`+amount+`","key":"ana.souza@example.com"}`)
	if got := e.waitReceived(t, e2e); got == nil || got.Status.String() != "PAYMENT_STATUS_SETTLED" {
		t.Fatalf("received: %v", got)
	}
	e.waitDICTKnows(t, e2e)
	var out struct {
		Recovery dictRecovery `xml:"FundsRecovery"`
	}
	e.asBank(t, http.MethodPost, "/funds-recoveries", `<CreateFundsRecoveryRequest><Participant>`+bankAlfa+`</Participant><FundsRecovery>`+
		`<RootTransactionId>`+e2e+`</RootTransactionId><SituationType>SCAM</SituationType><ReportDetails>Golpe do falso parente</ReportDetails>`+
		`<ContactInformation><Email>med@alfa.example</Email><Phone>+5511911112222</Phone></ContactInformation></FundsRecovery>`+
		`</CreateFundsRecoveryRequest>`, http.StatusCreated, &out)
	var reports struct {
		Reports []struct {
			ID            string `xml:"Id"`
			TransactionID string `xml:"TransactionId"`
		} `xml:"InfractionReports>InfractionReport"`
	}
	e.asBank(t, http.MethodGet, "/funds-recoveries/"+out.Recovery.ID+"/infraction-reports", "", http.StatusOK, &reports)
	report := ""
	for _, r := range reports.Reports {
		if r.TransactionID == e2e {
			report = r.ID
		}
	}
	if report == "" {
		t.Fatalf("the funds recovery opened no report on %s", e2e)
	}
	eventually(t, "the wallet acknowledging report "+report, func() bool { return e.report(t, report).Status == "ACKNOWLEDGED" })
	return out.Recovery.ID, report
}

func TestFundsRecoveryAgainstTheWallet(t *testing.T) {
	e := needMED(t)
	before := e.balance(t)
	recovery, report := e.bankRecovers(t, "12.00")
	if got := e.balance(t); got.ReservedCents != before.ReservedCents+1200 {
		t.Fatalf("balance %v -> %v; want 12.00 blocked", before, got)
	}

	// Banco Alfa changes what it says; the DICT tells the wallet, which reads the report again.
	e.asBank(t, http.MethodPut, "/funds-recoveries/"+recovery, `<UpdateFundsRecoveryRequest><FundsRecoveryId>`+recovery+`</FundsRecoveryId>`+
		`<Participant>`+bankAlfa+`</Participant><SituationType>COERCION</SituationType><ReportDetails>Pagou sob ameaca</ReportDetails>`+
		`</UpdateFundsRecoveryRequest>`, http.StatusOK, nil)
	eventually(t, "the wallet seeing the update", func() bool {
		out := run(t, "med", "list")
		return strings.Contains(out, report) && strings.Contains(out, "COERCION") && strings.Contains(out, "Pagou sob ameaca")
	})

	run(t, "med", "agree", report, "MULE_ACCOUNT", "Conta de passagem")
	if got := e.recovery(t, recovery).Status; got != "ANALYSED" {
		t.Fatalf("funds recovery: %s", got)
	}
	e.asBank(t, http.MethodPost, "/funds-recoveries/"+recovery+"/refund", `<RefundFundsRecoveryRequest><Participant>`+bankAlfa+`</Participant>`+
		`<FundsRecoveryId>`+recovery+`</FundsRecoveryId></RefundFundsRecoveryRequest>`, http.StatusOK, nil)
	eventually(t, "the wallet answering the refund", func() bool { return e.recovery(t, recovery).Status == "COMPLETED" })
	if got := e.balance(t); got.AvailableCents != before.AvailableCents || got.ReservedCents != before.ReservedCents {
		t.Fatalf("balance %v -> %v; want the 12.00 gone back", before, got)
	}
}

func TestFundsRecoveryAgainstTheWalletCancelled(t *testing.T) {
	e := needMED(t)
	before := e.balance(t)
	recovery, _ := e.bankRecovers(t, "4.00")
	e.asBank(t, http.MethodPost, "/funds-recoveries/"+recovery+"/cancel", `<CancelFundsRecoveryRequest><Participant>`+bankAlfa+`</Participant>`+
		`<FundsRecoveryId>`+recovery+`</FundsRecoveryId></CancelFundsRecoveryRequest>`, http.StatusOK, nil)
	eventually(t, "the block given back", func() bool {
		got := e.balance(t)
		return got.AvailableCents == before.AvailableCents+400 && got.ReservedCents == before.ReservedCents
	})
}
