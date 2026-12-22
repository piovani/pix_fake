package scenarios

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"slices"

	walletv1 "pixfake/wallet/gen/wallet/v1"
)

// asAlfa calls the DICT as Banco Alfa, the bank that received the money.
func (r *run) asAlfa(method, path, body string, out any) error {
	code, raw, err := r.w.DICT.Call(r.ctx, method, "/api/v2"+path, []byte(body), alfa)
	if err != nil {
		return err
	}
	if code != http.StatusOK {
		return fmt.Errorf("%s %s = %d: %.600s", method, path, code, raw)
	}
	if out == nil {
		return nil
	}
	return xml.Unmarshal(raw, out)
}

// unmark cancels the fraud markers an earlier run left on Carlos: the wallet would refuse to pay him.
func (r *run) unmark() error {
	var list struct {
		IDs []string `xml:"FraudMarkers>FraudMarker>Id"`
	}
	if err := r.asAlfa(http.MethodGet, "/fraud-markers?Participant="+alfa+"&Status=REGISTERED&TaxIdNumber="+carlosTaxID, "", &list); err != nil {
		return err
	}
	for _, id := range list.IDs {
		body := `<CancelFraudMarkerRequest><FraudMarkerId>` + id + `</FraudMarkerId><Participant>` + alfa + `</Participant></CancelFraudMarkerRequest>`
		if err := r.asAlfa(http.MethodPost, "/fraud-markers/"+id+"/cancel", body, nil); err != nil {
			return err
		}
	}
	return nil
}

func contestFundsRecovery(r *run) error {
	if err := r.unmark(); err != nil {
		return err
	}
	// enough to pay, whatever an earlier scenario left
	if err := r.receive(3300); err != nil {
		return err
	}
	paid, err := r.pay(carlosPhone, 3300)
	if err != nil {
		return err
	}
	e2e := paid.GetEndToEndId()
	if err := r.until("the payment settling", func() (bool, error) { return r.settled(e2e) }); err != nil {
		return err
	}
	if err := r.until("the DICT learning of it", func() (bool, error) {
		var list struct {
			Transactions []struct {
				ID string `json:"end_to_end_id"`
			}
		}
		err := r.http(http.MethodGet, r.w.DICT.URL+"/mock/transactions", "", nil, http.StatusOK, jsonInto(&list))
		for _, tx := range list.Transactions {
			if tx.ID == e2e {
				return true, nil
			}
		}
		return false, err
	}); err != nil {
		return err
	}
	r.say("Ana pays R$ 33.00 to Carlos, at Banco Alfa")

	res, err := r.contests.ContestPayment(r.ctx, &walletv1.ContestPaymentRequest{PaymentId: paid.GetId(),
		Situation: walletv1.ContestSituation_CONTEST_SITUATION_SCAM, Details: "Golpe do falso leilão", RequestId: uuid(), TrackFunds: true})
	if err != nil {
		return err
	}
	contest := res.GetContest().GetId()
	r.say("she contests it as a scam, asking for the funds to be tracked")
	waitFor := func(want walletv1.ContestStatus) error {
		return r.until("the contest becoming "+want.String(), func() (bool, error) {
			got, err := r.contests.GetContest(r.ctx, &walletv1.GetContestRequest{ContestId: contest})
			return got.GetContest().GetStatus() == want, err
		})
	}

	var reports struct {
		Reports []struct {
			ID            string `xml:"Id"`
			TransactionID string `xml:"TransactionId"`
		} `xml:"InfractionReports>InfractionReport"`
	}
	if err := r.asAlfa(http.MethodGet, "/infraction-reports?Participant="+alfa+"&IsCounterparty=true&Status=OPEN,ACKNOWLEDGED&Limit=200", "", &reports); err != nil {
		return err
	}
	report := ""
	for _, rep := range reports.Reports {
		if rep.TransactionID == e2e {
			report = rep.ID
		}
	}
	if report == "" {
		return fmt.Errorf("Banco Alfa has no report on %s", e2e)
	}
	if err := r.asAlfa(http.MethodPost, "/infraction-reports/"+report+"/acknowledge", `<AcknowledgeInfractionReportRequest><InfractionReportId>`+
		report+`</InfractionReportId><Participant>`+alfa+`</Participant></AcknowledgeInfractionReportRequest>`, nil); err != nil {
		return err
	}
	if err := r.asAlfa(http.MethodPost, "/infraction-reports/"+report+"/close", `<CloseInfractionReportRequest><InfractionReportId>`+report+
		`</InfractionReportId><Participant>`+alfa+`</Participant><FraudType>SCAMMER_ACCOUNT</FraudType><AnalysisResult>AGREED</AnalysisResult>`+
		`</CloseInfractionReportRequest>`, nil); err != nil {
		return err
	}
	r.say("Banco Alfa agrees it was a fraud")
	if err := waitFor(walletv1.ContestStatus_CONTEST_STATUS_REFUND_REQUESTED); err != nil {
		return err
	}

	// of a funds recovery, the refunds can be asked just after the contest says so
	var refund string
	if err := r.until("the refund being asked", func() (ok bool, err error) {
		refund, err = r.refundOn(e2e)
		return err == nil, err
	}); err != nil {
		return err
	}
	var ret struct {
		ID string `json:"id"`
	}
	if err := r.spi(http.MethodPost, "/mock/inbound/returns", `{"end_to_end_id":"`+e2e+`","reason":"FR01"}`, http.StatusCreated, &ret); err != nil {
		return err
	}
	if err := r.until("the return settling", func() (bool, error) {
		var p struct{ Status string }
		err := r.spi(http.MethodGet, "/mock/payments/"+ret.ID, "", http.StatusOK, &p)
		return p.Status == "SETTLED", err
	}); err != nil {
		return err
	}
	if err := r.asAlfa(http.MethodPost, "/refunds/"+refund+"/close", `<CloseRefundRequest><RefundId>`+refund+`</RefundId><Participant>`+alfa+
		`</Participant><RefundAnalysisResult>TOTALLY_ACCEPTED</RefundAnalysisResult><RefundTransactionId>`+ret.ID+
		`</RefundTransactionId></CloseRefundRequest>`, nil); err != nil {
		return err
	}
	if err := waitFor(walletv1.ContestStatus_CONTEST_STATUS_REFUNDED); err != nil {
		return err
	}
	r.say("Banco Alfa returns the money and the contest ends as refunded")
	return r.unmark()
}

func (r *run) refundOn(e2e string) (string, error) {
	var list struct {
		IDs []string `xml:"Refunds>Refund>Id"`
	}
	if err := r.asAlfa(http.MethodGet, "/refunds?Participant="+alfa+"&ParticipantRole=CONTESTED&Status=OPEN&Limit=200", "", &list); err != nil {
		return "", err
	}
	// the newest is last
	for _, id := range slices.Backward(list.IDs) {
		var full struct {
			TransactionID string `xml:"Refund>TransactionId"`
		}
		if err := r.asAlfa(http.MethodGet, "/refunds/"+id, "", &full); err != nil {
			return "", err
		}
		if full.TransactionID == e2e {
			return id, nil
		}
	}
	return "", fmt.Errorf("no refund was asked on %s", e2e)
}
