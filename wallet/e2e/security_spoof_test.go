package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/seed"
)

const legitBankPayment = `{"from":"99000002","to":"99000001","to_account":"00123456","amount":"10.50","key":"ana.souza@example.com"}`

var (
	rtrIDElement  = regexp.MustCompile(`(<RtrId>)[^<]*(</RtrId>)`)
	amountElement = regexp.MustCompile(`(<IntrBkSttlmAmt[^>]*>)[^<]*(</IntrBkSttlmAmt>)`)
	msgIDElement  = regexp.MustCompile(`(<MsgId>)[^<]*(</MsgId>)`)
	bizMsgElement = regexp.MustCompile(`(<BizMsgIdr>)[^<]*(</BizMsgIdr>)`)
)

func (e env) storedMessage(t *testing.T, participant, direction string, contains ...string) string {
	t.Helper()
	q := url.Values{"participant": {participant}, "direction": {direction}, "limit": {"100"}}
	resp, err := http.Get(e.spi + "/mock/messages?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Messages []struct {
			Body string `json:"body"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	for _, m := range out.Messages {
		matches := true
		for _, c := range contains {
			matches = matches && strings.Contains(m.Body, c)
		}
		if matches {
			return m.Body
		}
	}
	t.Fatalf("no %s message of %s has %v", direction, participant, contains)
	return ""
}

func (e env) postAs(t *testing.T, ispb, xml string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx(t), http.MethodPost, e.spi+"/api/v1/in/"+ispb+"/msgs", strings.NewReader(xml))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func (e env) resolveAs(t *testing.T, account, key string) *walletv1.ResolveKeyResponse {
	t.Helper()
	res, err := e.payments.ResolveKey(ctx(t), &walletv1.ResolveKeyRequest{AccountId: account, Key: key})
	if err != nil {
		t.Fatalf("ResolveKey(%s) as %s: %v", key, account, err)
	}
	return res
}

func (e env) forgedPacs008(t *testing.T, amount string) (xml, endToEndID string) {
	t.Helper()
	legit := e.bankPays(t, legitBankPayment)
	e.waitReceived(t, legit)
	original := e.storedMessage(t, bankAlfa, "in", legit)
	forged, err := pix.NewEndToEndID(bankAlfa, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	xml = strings.ReplaceAll(original, legit, forged)
	xml = amountElement.ReplaceAllString(xml, "${1}"+amount+"${2}")
	xml = msgIDElement.ReplaceAllString(xml, "${1}M"+forged[1:]+"${2}")
	xml = bizMsgElement.ReplaceAllString(xml, "${1}B"+forged[1:]+"${2}")
	return xml, forged
}

func TestExploitD1_ForgedPacs008FromAnotherParticipantCreditsTheWallet(t *testing.T) {
	e := needSPI(t)
	xml, forged := e.forgedPacs008(t, "7.77")
	before := e.balance(t)

	status := e.postAs(t, bankAlfa, xml)

	if pkiOn() {
		// the copied signature no longer covers the content
		e.assertUntouched(t, before)
		return
	}
	if status != http.StatusCreated {
		t.Fatalf("the SPI answered %d to a pacs.008 sent with no credential as %s", status, bankAlfa)
	}
	received := e.waitReceived(t, forged)
	if received == nil || received.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED {
		t.Fatalf("the wallet did not settle the forged payment: %v", received)
	}
	if got := e.balance(t); got.AvailableCents != before.AvailableCents+777 {
		t.Fatalf("Ana: %v -> %v; the finding is that a message from nobody credited her 7.77", before, got)
	}
}

func TestADefense_ReplayedPacs008CreditsOnce(t *testing.T) {
	e := needSPI(t)
	xml, forged := e.forgedPacs008(t, "2.22")
	if pkiOn() {
		xml = unsigned(xml) // signed again by the sender itself
	}
	before := e.balance(t)
	if status := e.postAs(t, bankAlfa, xml); status != http.StatusCreated {
		t.Fatalf("first send: %d", status)
	}
	e.waitReceived(t, forged)
	afterFirst := e.balance(t)
	if afterFirst.AvailableCents != before.AvailableCents+222 {
		t.Fatalf("first send: %v -> %v; want +222", before, afterFirst)
	}

	replayStatus := e.postAs(t, bankAlfa, xml)
	time.Sleep(3 * time.Second)

	if got := e.balance(t); got.AvailableCents != afterFirst.AvailableCents {
		t.Fatalf("the replayed message (answered %d) credited again: %v -> %v", replayStatus, afterFirst, got)
	}
	list, err := e.payments.ListPayments(ctx(t), &walletv1.ListPaymentsRequest{AccountId: seed.AnaID, PageSize: 100})
	if err != nil {
		t.Fatalf("ListPayments: %v", err)
	}
	count := 0
	for _, p := range list.Payments {
		if p.EndToEndId == forged {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("the wallet holds %d payments for %s after the replay (answered %d); want 1", count, forged, replayStatus)
	}
	t.Logf("the SPI answered %d to the replay", replayStatus)
}

func TestADefense_ABankCannotChangeAnEntryOfAnotherParticipant(t *testing.T) {
	e := setup(t)
	email := uniqueEmail(t)
	if _, err := e.register(t, seed.AnaID, walletv1.KeyType_KEY_TYPE_EMAIL, email, requestID(t)); err != nil {
		t.Fatalf("register: %v", err)
	}
	e.cleanup(t, seed.AnaID, email)
	hijack := &pix.Account{Participant: bankAlfa, Branch: "0001", AccountNumber: "00999999", AccountType: pix.AccountChecking, OpeningDate: time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)}

	_, err := e.bank.UpdateEntry(ctx(t), pix.UpdateEntryParams{Key: email, Account: hijack})

	if err == nil {
		t.Fatal("Banco Alfa changed an entry of the wallet's participant")
	}
	if r := e.resolveAs(t, seed.BrunoID, email); r.Payee.Participant != walletISPB {
		t.Fatalf("the key now resolves to %s", r.Payee.Participant)
	}
}

func TestADefense_TheDICTRefusesToMoveAKeyToAnotherParticipant(t *testing.T) {
	e := setup(t)
	email := uniqueEmail(t)
	if _, err := e.register(t, seed.AnaID, walletv1.KeyType_KEY_TYPE_EMAIL, email, requestID(t)); err != nil {
		t.Fatalf("register: %v", err)
	}
	e.cleanup(t, seed.AnaID, email)
	toAlfa := &pix.Account{Participant: bankAlfa, Branch: "0001", AccountNumber: "00999999", AccountType: pix.AccountChecking, OpeningDate: time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)}

	_, err := e.wallet.UpdateEntry(ctx(t), pix.UpdateEntryParams{Key: email, Account: toAlfa})

	if err == nil {
		t.Fatal("the DICT moved a key to another participant on an update")
	}
	if r := e.resolveAs(t, seed.BrunoID, email); r.Payee.Participant != walletISPB {
		t.Fatalf("the key now resolves to %s", r.Payee.Participant)
	}
}

func tamperedKey(t *testing.T, e env) string {
	t.Helper()
	email := uniqueEmail(t)
	if _, err := e.register(t, seed.AnaID, walletv1.KeyType_KEY_TYPE_EMAIL, email, requestID(t)); err != nil {
		t.Fatalf("register: %v", err)
	}
	e.cleanup(t, seed.AnaID, email)
	padaria := &pix.Account{Participant: walletISPB, Branch: "0001", AccountNumber: "00345678", AccountType: pix.AccountChecking, OpeningDate: time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)}
	if _, err := e.wallet.UpdateEntry(ctx(t), pix.UpdateEntryParams{Key: email, Account: padaria}); err != nil {
		t.Fatalf("the update that names the owner's ISPB was refused: %v", err)
	}
	return email
}

func TestExploitD4_ClaimingTheOwnersISPBRedirectsAKeyForOtherBanks(t *testing.T) {
	e := setup(t)
	email := tamperedKey(t, e)

	entry, err := e.lookup(t, email)

	if err != nil || entry.Account.AccountNumber != "00345678" {
		t.Fatalf("another bank's lookup = %+v, %v; the finding is that it now pays account 00345678, and the DICT changed it on a header that only names the owner", entry.Account, err)
	}
}

func TestADefense_TheWalletResolvesItsOwnKeysLocallyNotFromTheDICT(t *testing.T) {
	e := setup(t)
	email := tamperedKey(t, e)

	r := e.resolveAs(t, seed.BrunoID, email)

	if r.Payee.AccountNumber != "00123456" || !r.BookTransfer {
		t.Fatalf("the wallet resolved its own key to account %s (book transfer %v); want Ana's 00123456 as a book transfer", r.Payee.AccountNumber, r.BookTransfer)
	}
}

func TestExploitD2_ForgedPacs004ReturnsAPaymentTheBankNeverReturned(t *testing.T) {
	e := needSPI(t)
	returned, kept := e.paidToCarlos(t, 1), e.paidToCarlos(t, 1)
	resp, err := http.Post(e.spi+"/mock/inbound/returns", "application/json",
		strings.NewReader(`{"end_to_end_id":"`+returned.EndToEndId+`","reason":"BE08"}`))
	if err != nil {
		t.Fatal(err)
	}
	var ret struct {
		ID string `json:"id"`
	}
	err = json.NewDecoder(resp.Body).Decode(&ret)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || err != nil || ret.ID == "" {
		t.Fatalf("the simulated bank could not return: status %d, %v", resp.StatusCode, err)
	}
	e.mockPayment(t, ret.ID, func(p map[string]any) bool { return p["status"] == "SETTLED" })
	e.waitReturnedCents(t, returned.Id, 1)
	original := e.storedMessage(t, bankAlfa, "in", returned.EndToEndId, "pacs.004")
	newReturn, err := pix.NewEndToEndID(bankAlfa, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	xml := strings.ReplaceAll(original, returned.EndToEndId, kept.EndToEndId)
	xml = rtrIDElement.ReplaceAllString(xml, "${1}D"+newReturn[1:]+"${2}")
	xml = msgIDElement.ReplaceAllString(xml, "${1}M"+newReturn[1:]+"${2}")
	xml = bizMsgElement.ReplaceAllString(xml, "${1}B"+newReturn[1:]+"${2}")
	before := e.balance(t)

	status := e.postAs(t, bankAlfa, xml)

	if pkiOn() {
		e.assertUntouched(t, before)
		e.waitReturnedCents(t, kept.Id, 0)
		return
	}
	if status != http.StatusCreated {
		t.Fatalf("the SPI answered %d to a forged pacs.004", status)
	}
	e.waitReturnedCents(t, kept.Id, 1)
	e.eventuallyBalance(t, before.AvailableCents+1)
}

func (e env) assertUntouched(t *testing.T, before *walletv1.GetBalanceResponse) {
	t.Helper()
	time.Sleep(3 * time.Second)
	if got := e.balance(t); got.AvailableCents != before.AvailableCents {
		t.Fatalf("a message with a broken signature moved money: %v -> %v", before, got)
	}
}

var signatureElement = regexp.MustCompile(`(?s)<Sgntr>.*</Sgntr>`)

func unsigned(xml string) string { return signatureElement.ReplaceAllString(xml, "<Sgntr></Sgntr>") }

func (e env) waitReturnedCents(t *testing.T, paymentID string, want int64) {
	t.Helper()
	var got int64
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		res, err := e.payments.GetPayment(ctx(t), &walletv1.GetPaymentRequest{PaymentId: paymentID})
		if err != nil {
			t.Fatalf("GetPayment: %v", err)
		}
		if got = res.Payment.ReturnedCents; got == want {
			return
		}
	}
	t.Fatalf("payment %s has %d centavos returned; want %d", paymentID, got, want)
}

func (e env) eventuallyBalance(t *testing.T, want int64) {
	t.Helper()
	var got int64
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		if got = e.balance(t).AvailableCents; got == want {
			return
		}
	}
	t.Fatalf("Ana's balance is %d; want %d, the credit of the forged return", got, want)
}
