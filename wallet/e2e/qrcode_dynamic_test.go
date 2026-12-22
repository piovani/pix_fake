package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/brcode"
	"pixfake/wallet/internal/jws"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/seed"
)

const carlosAccount = "00456789"

// uniqueTxID makes a txid of 26 to 35 letters and digits, as charges take; prefix has up to 16.
func uniqueTxID(prefix string) string {
	return fmt.Sprintf("%s%0*d", prefix, max(19, 26-len(prefix)), time.Now().UnixNano())
}

type mockCharge struct {
	TxID         string `json:"tx_id"`
	Status       string `json:"status"`
	Amount       string `json:"amount"`
	PayerRequest string `json:"payer_request"`
	Location     string `json:"location"`
	Payload      string `json:"payload"`
	EndToEndID   string `json:"end_to_end_id"`
}

func needSPI(t *testing.T) env {
	t.Helper()
	e := setup(t)
	if e.spi == "" {
		t.Skip("WALLET_E2E_SPI_URL is not set")
	}
	return e
}

func needPixAPI(t *testing.T) env {
	t.Helper()
	e := setup(t)
	if e.pixAPI == "" {
		t.Skip("WALLET_E2E_PIX_API_URL is not set")
	}
	return e
}

// alfaCharge has Banco Alfa make a charge for Carlos's key.
func (e env) alfaCharge(t *testing.T, amount string, editable bool, payerRequest string) mockCharge {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"participant": bankAlfa, "account": carlosAccount, "key": carlosPhone, "amount": amount, "editable": editable,
		"tx_id": uniqueTxID("alfacob"), "expiration": 3600, "payer_request": payerRequest,
	})
	req, err := http.NewRequestWithContext(ctx(t), http.MethodPost, e.spi+"/mock/charges", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var c mockCharge
	if resp.StatusCode != http.StatusCreated || json.NewDecoder(resp.Body).Decode(&c) != nil || c.Payload == "" {
		t.Fatalf("Banco Alfa could not make the charge: status %d", resp.StatusCode)
	}
	return c
}

func (e env) alfaChargeStatus(t *testing.T, txID string) mockCharge {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx(t), http.MethodGet, e.spi+"/mock/charges/"+bankAlfa+"/"+txID, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var c mockCharge
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&c) != nil {
		t.Fatalf("GET charge %s: status %d", txID, resp.StatusCode)
	}
	return c
}

// pixAPIDo calls the wallet's API Pix as account (none when empty) and decodes the answer into out, if given.
func (e env) pixAPIDo(t *testing.T, method, path, account, body string, out any) int {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	base, client := e.pixAPI, e.http
	if strings.HasPrefix(path, "/qr/") && e.qr != "" { // the public locations have their own listener, with no certificate
		base, client = e.qr, http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx(t), method, base+path, r)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if account != "" {
		req.Header.Set("X-Account-Id", account)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode < 300 {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	return resp.StatusCode
}

type walletCob struct {
	TxID               string `json:"txid"`
	Status             string `json:"status"`
	Location           string `json:"location"`
	Chave              string `json:"chave"`
	SolicitacaoPagador string `json:"solicitacaoPagador"`
	PixCopiaECola      string `json:"pixCopiaECola"`
	Valor              struct {
		Original string `json:"original"`
	} `json:"valor"`
	Pix []walletPix `json:"pix"`
}

type walletPix struct {
	EndToEndID string `json:"endToEndId"`
	TxID       string `json:"txid"`
	Valor      string `json:"valor"`
}

func (e env) createCob(t *testing.T, account, txID, key, amount, payerRequest string) walletCob {
	t.Helper()
	body := fmt.Sprintf(`{"calendario":{"expiracao":3600},"valor":{"original":%q},"chave":%q,"solicitacaoPagador":%q}`, amount, key, payerRequest)
	var c walletCob
	if st := e.pixAPIDo(t, http.MethodPut, "/api/v2/cob/"+txID, account, body, &c); st != http.StatusCreated {
		t.Fatalf("PUT /cob/%s: status %d", txID, st)
	}
	return c
}

func (e env) waitCobConcluded(t *testing.T, account, txID string) walletCob {
	t.Helper()
	var c walletCob
	eventually(t, "the charge "+txID+" concluding", func() bool {
		c = walletCob{}
		return e.pixAPIDo(t, http.MethodGet, "/api/v2/cob/"+txID, account, "", &c) == http.StatusOK && c.Status == "CONCLUIDA"
	})
	return c
}

// removeAlfaCharge has Banco Alfa remove its charge.
func (e env) removeAlfaCharge(t *testing.T, txID string) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx(t), http.MethodDelete, e.spi+"/mock/charges/"+bankAlfa+"/"+txID, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE charge %s: status %d", txID, resp.StatusCode)
	}
}

// cobPayload reads a charge's location of the wallet, the way a payer's bank does, and checks its JWS.
func (e env) cobPayload(t *testing.T, location string) pix.CobPayload {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx(t), http.MethodGet, qrScheme()+"://"+location, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	token, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/jose" {
		t.Fatalf("location: status %d, %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	host, _, _ := strings.Cut(location, "/")
	raw, err := jws.Verifier{Scheme: qrScheme()}.Verify(ctx(t), string(token), host)
	if err != nil {
		t.Fatalf("the location's JWS: %v", err)
	}
	var p pix.CobPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("payload: %v", err)
	}
	return p
}

// waitMockRejected waits for the SPI to reject the payment id, and returns its reason code.
func (e env) waitMockRejected(t *testing.T, id string) string {
	t.Helper()
	p := e.mockPayment(t, id, func(p map[string]any) bool { return p["status"] == "REJECTED" || p["settled_at"] != nil })
	if p["status"] != "REJECTED" {
		t.Fatalf("the SPI settled a payment that should be refused: %v", p)
	}
	code, _ := p["reason_code"].(string)
	return code
}

// Ana pays the dynamic QR code of a charge of Carlos at Banco Alfa: the order goes as QRDN with the charge's txid, and
// concludes the charge.
func TestPayDynamicQRCode(t *testing.T) {
	e := needSPI(t)
	c := e.alfaCharge(t, "12.34", false, "Informe o numero do pedido")

	r := e.resolveQR(t, c.Payload)
	if r.BookTransfer || r.Payee.Name != "Carlos Mendes" || r.Payee.Participant != bankAlfa || r.AmountCents != 1234 ||
		r.TxId != c.TxID || r.AmountEditable || r.PayerRequest != "Informe o numero do pedido" {
		t.Fatalf("resolution: %v", r)
	}
	_, err := e.pay(t, r.ResolutionId, 1235, "")
	wantCode(t, "an amount other than the charge's", err, codes.InvalidArgument)

	p, err := e.pay(t, r.ResolutionId, 1234, "pedido 99")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if p.Initiation != "QRDN" || p.TxId != c.TxID {
		t.Fatalf("payment: %v", p)
	}
	if done := e.waitFinished(t, p.Id, 60*time.Second); done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED {
		t.Fatalf("finished: %v", done)
	}
	got := e.mockPayment(t, p.EndToEndId, func(map[string]any) bool { return true })
	if got["initiation"] != "QRDN" || got["tx_id"] != c.TxID {
		t.Fatalf("the SPI got: %v", got)
	}

	var charge mockCharge
	eventually(t, "the charge concluding", func() bool {
		charge = e.alfaChargeStatus(t, c.TxID)
		return charge.Status == "CONCLUIDA"
	})
	if charge.EndToEndID != p.EndToEndId {
		t.Errorf("charge concluded by %s, paid by %s", charge.EndToEndID, p.EndToEndId)
	}

	_, err = e.payments.ResolveQRCode(ctx(t), &walletv1.ResolveQRCodeRequest{AccountId: seed.AnaID, Payload: c.Payload})
	wantCode(t, "a charge already paid", err, codes.FailedPrecondition)
}

// Carlos's charge lets the payer change the amount: Ana pays more than suggested.
func TestPayDynamicQRCodeAmountEditable(t *testing.T) {
	e := needSPI(t)
	c := e.alfaCharge(t, "5.00", true, "")

	r := e.resolveQR(t, c.Payload)
	if !r.AmountEditable || r.AmountCents != 500 || r.TxId != c.TxID {
		t.Fatalf("resolution: %v", r)
	}
	p, err := e.pay(t, r.ResolutionId, 750, "")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if done := e.waitFinished(t, p.Id, 60*time.Second); done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || done.AmountCents != 750 {
		t.Fatalf("finished: %v", done)
	}
}

// Carlos removes his charge before Ana reads it.
func TestDynamicQRCodeRemoved(t *testing.T) {
	e := needSPI(t)
	c := e.alfaCharge(t, "3.00", false, "")

	e.removeAlfaCharge(t, c.TxID)
	_, err := e.payments.ResolveQRCode(ctx(t), &walletv1.ResolveQRCodeRequest{AccountId: seed.AnaID, Payload: c.Payload})
	wantCode(t, "a removed charge", err, codes.FailedPrecondition)
}

// Ana makes a charge through the API Pix; Carlos, at Banco Alfa, reads its signed location and pays it, and the charge
// concludes with the Pix listed.
func TestReceiveDynamicQRCode(t *testing.T) {
	e := needPixAPI(t)
	if e.spi == "" {
		t.Skip("WALLET_E2E_SPI_URL is not set")
	}
	since := time.Now().Add(-time.Minute)
	txID := uniqueTxID("anacob")
	c := e.createCob(t, seed.AnaID, txID, anaEmail, "15.00", "Numero da nota")
	if c.TxID != txID || c.Status != "ATIVA" || c.Valor.Original != "15.00" || c.Chave != anaEmail {
		t.Fatalf("charge: %+v", c)
	}
	code, err := brcode.Parse(c.PixCopiaECola)
	if err != nil || !code.Dynamic() || code.URL != c.Location {
		t.Fatalf("pixCopiaECola: %+v, %v (location %s)", code, err, c.Location)
	}

	if payload := e.cobPayload(t, c.Location); payload.TxID != txID || payload.Valor.Original != "15.00" || payload.Chave != anaEmail {
		t.Fatalf("payload: %+v", payload)
	}

	id := e.bankPays(t, fmt.Sprintf(`{"from":"99000002","to":"99000001","to_account":"00123456","amount":"15.00","key":%q,"initiation":"QRDN","tx_id":%q}`,
		anaEmail, txID))
	e.mockPayment(t, id, func(p map[string]any) bool { return p["settled_at"] != nil })

	done := e.waitCobConcluded(t, seed.AnaID, txID)
	if len(done.Pix) != 1 || done.Pix[0].EndToEndID != id || done.Pix[0].TxID != txID || done.Pix[0].Valor != "15.00" {
		t.Fatalf("concluded charge: %+v", done)
	}

	var list struct {
		Pix []walletPix `json:"pix"`
	}
	q := url.Values{"inicio": {since.UTC().Format(time.RFC3339)}, "fim": {time.Now().Add(time.Minute).UTC().Format(time.RFC3339)}, "txid": {txID}}
	if st := e.pixAPIDo(t, http.MethodGet, "/api/v2/pix?"+q.Encode(), seed.AnaID, "", &list); st != http.StatusOK ||
		len(list.Pix) != 1 || list.Pix[0].EndToEndID != id {
		t.Fatalf("GET /pix: status %d, %+v", st, list)
	}
	var one walletPix
	if st := e.pixAPIDo(t, http.MethodGet, "/api/v2/pix/"+id, seed.AnaID, "", &one); st != http.StatusOK || one.TxID != txID || one.Valor != "15.00" {
		t.Fatalf("GET /pix/%s: status %d, %+v", id, st, one)
	}
}

// Ana pays a charge of Bruno: both are customers of the wallet, so it is a book transfer that concludes the charge.
func TestPayDynamicQRCodeOfTheWallet(t *testing.T) {
	e := needPixAPI(t)
	txID := uniqueTxID("brunocob")
	c := e.createCob(t, seed.BrunoID, txID, brunoPhone, "2.50", "")

	r := e.resolveQR(t, c.PixCopiaECola)
	if !r.BookTransfer || r.Payee.Name != "Bruno Lima" || r.AmountCents != 250 || r.TxId != txID {
		t.Fatalf("resolution: %v", r)
	}
	p, err := e.pay(t, r.ResolutionId, 250, "")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if done := e.waitFinished(t, p.Id, 60*time.Second); done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || done.TxId != txID {
		t.Fatalf("finished: %v", done)
	}
	if done := e.waitCobConcluded(t, seed.BrunoID, txID); len(done.Pix) != 1 || done.Pix[0].EndToEndID != p.EndToEndId {
		t.Fatalf("concluded charge: %+v", done)
	}
}

// The API Pix refuses a call without an account, a key of another account, and an unknown txid or location.
func TestPixAPIErrors(t *testing.T) {
	e := needPixAPI(t)
	body := `{"valor":{"original":"1.00"},"chave":"` + anaEmail + `"}`

	if st := e.pixAPIDo(t, http.MethodPut, "/api/v2/cob/"+uniqueTxID("semconta"), "", body, nil); st != http.StatusForbidden {
		t.Errorf("no X-Account-Id: status %d", st)
	}
	if st := e.pixAPIDo(t, http.MethodPut, "/api/v2/cob/"+uniqueTxID("chavealheia"), seed.BrunoID, body, nil); st != http.StatusBadRequest {
		t.Errorf("a key of another account: status %d", st)
	}
	if st := e.pixAPIDo(t, http.MethodGet, "/api/v2/cob/"+uniqueTxID("naoexiste"), seed.AnaID, "", nil); st != http.StatusNotFound {
		t.Errorf("an unknown txid: status %d", st)
	}
	if st := e.pixAPIDo(t, http.MethodGet, "/qr/v2/cob/"+uniqueTxID("tokeninexistente"), "", "", nil); st != http.StatusNotFound {
		t.Errorf("an unknown location: status %d", st)
	}
}

// Ana reads the same charge of Banco Alfa twice and pays both: Banco Alfa refuses the second as DUPL, and the money comes
// back.
func TestPayDynamicQRCodeTwice(t *testing.T) {
	e := needSPI(t)
	c := e.alfaCharge(t, "4.10", false, "")
	first, second := e.resolveQR(t, c.Payload), e.resolveQR(t, c.Payload)

	p, err := e.pay(t, first.ResolutionId, 410, "")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if done := e.waitFinished(t, p.Id, 60*time.Second); done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED {
		t.Fatalf("first: %v", done)
	}
	eventually(t, "the charge concluding", func() bool { return e.alfaChargeStatus(t, c.TxID).Status == "CONCLUIDA" })
	before := e.balance(t)
	p, err = e.pay(t, second.ResolutionId, 410, "")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if done := e.waitFinished(t, p.Id, 60*time.Second); done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_REJECTED || done.RejectCode != "DUPL" {
		t.Fatalf("second: %v", done)
	}
	if after := e.balance(t); after.AvailableCents != before.AvailableCents || after.ReservedCents != before.ReservedCents {
		t.Errorf("balance %v -> %v", before, after)
	}
}

// Banco Alfa removes its charge after Ana read it: it refuses her payment as BE17.
func TestPayDynamicQRCodeRemovedAfterReading(t *testing.T) {
	e := needSPI(t)
	c := e.alfaCharge(t, "3.20", false, "")
	r := e.resolveQR(t, c.Payload)
	e.removeAlfaCharge(t, c.TxID)

	p, err := e.pay(t, r.ResolutionId, 320, "")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if done := e.waitFinished(t, p.Id, 60*time.Second); done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_REJECTED || done.RejectCode != "BE17" {
		t.Fatalf("finished: %v", done)
	}
}

// Banco Alfa pays a charge of Ana twice: the wallet refuses the second as DUPL, and the charge lists one Pix.
func TestReceiveDynamicQRCodeTwice(t *testing.T) {
	e := needPixAPI(t)
	if e.spi == "" {
		t.Skip("WALLET_E2E_SPI_URL is not set")
	}
	txID := uniqueTxID("anadupl")
	e.createCob(t, seed.AnaID, txID, anaEmail, "6.00", "")
	body := fmt.Sprintf(`{"from":"99000002","to":"99000001","to_account":"00123456","amount":"6.00","key":%q,"initiation":"QRDN","tx_id":%q}`,
		anaEmail, txID)

	first := e.bankPays(t, body)
	e.mockPayment(t, first, func(p map[string]any) bool { return p["settled_at"] != nil })
	if code := e.waitMockRejected(t, e.bankPays(t, body)); code != "DUPL" {
		t.Errorf("second: reason %q", code)
	}
	if done := e.waitCobConcluded(t, seed.AnaID, txID); len(done.Pix) != 1 || done.Pix[0].EndToEndID != first {
		t.Fatalf("concluded charge: %+v", done)
	}
}

// Banco Alfa pays a charge of Ana of fixed amount with another amount: the wallet refuses it as INDT.
func TestReceiveDynamicQRCodeWrongAmount(t *testing.T) {
	e := needPixAPI(t)
	if e.spi == "" {
		t.Skip("WALLET_E2E_SPI_URL is not set")
	}
	txID := uniqueTxID("anaindt")
	e.createCob(t, seed.AnaID, txID, anaEmail, "7.00", "")
	id := e.bankPays(t, fmt.Sprintf(`{"from":"99000002","to":"99000001","to_account":"00123456","amount":"7.01","key":%q,"initiation":"QRDN","tx_id":%q}`,
		anaEmail, txID))
	if code := e.waitMockRejected(t, id); code != "INDT" {
		t.Errorf("reason %q", code)
	}
	var c walletCob
	if st := e.pixAPIDo(t, http.MethodGet, "/api/v2/cob/"+txID, seed.AnaID, "", &c); st != http.StatusOK || c.Status != "ATIVA" || len(c.Pix) != 0 {
		t.Errorf("charge: status %d, %+v", st, c)
	}
}

// Ana reads a charge of Bruno twice and pays both: the second book transfer is refused at once.
func TestPayDynamicQRCodeOfTheWalletTwice(t *testing.T) {
	e := needPixAPI(t)
	txID := uniqueTxID("brunodupl")
	c := e.createCob(t, seed.BrunoID, txID, brunoPhone, "1.30", "")
	first, second := e.resolveQR(t, c.PixCopiaECola), e.resolveQR(t, c.PixCopiaECola)

	p, err := e.pay(t, first.ResolutionId, 130, "")
	if err != nil || p.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED {
		t.Fatalf("first: %v, %v", p, err)
	}
	before := e.balance(t)
	_, err = e.pay(t, second.ResolutionId, 130, "")
	wantCode(t, "a charge already paid", err, codes.FailedPrecondition)
	if after := e.balance(t); after.AvailableCents != before.AvailableCents {
		t.Errorf("balance %v -> %v", before, after)
	}
}

// Ana removes her charge: Bruno cannot read it, and its location says it was removed.
func TestDynamicQRCodeRemovedByThePayee(t *testing.T) {
	e := needPixAPI(t)
	txID := uniqueTxID("anaremove")
	c := e.createCob(t, seed.AnaID, txID, anaEmail, "8.00", "")

	var removed walletCob
	if st := e.pixAPIDo(t, http.MethodPatch, "/api/v2/cob/"+txID, seed.AnaID, `{"status":"REMOVIDA_PELO_USUARIO_RECEBEDOR"}`, &removed); st != http.StatusOK ||
		removed.Status != "REMOVIDA_PELO_USUARIO_RECEBEDOR" {
		t.Fatalf("PATCH: status %d, %+v", st, removed)
	}
	_, err := e.payments.ResolveQRCode(ctx(t), &walletv1.ResolveQRCodeRequest{AccountId: seed.BrunoID, Payload: c.PixCopiaECola})
	wantCode(t, "a removed charge", err, codes.FailedPrecondition)
	if p := e.cobPayload(t, c.Location); p.Status != "REMOVIDA_PELO_USUARIO_RECEBEDOR" {
		t.Errorf("location: %+v", p)
	}
}

// Bruno changes the amount of his charge: Ana reads the new one, at revision 1, and cannot pay the old one.
func TestDynamicQRCodeRevised(t *testing.T) {
	e := needPixAPI(t)
	txID := uniqueTxID("brunorev")
	c := e.createCob(t, seed.BrunoID, txID, brunoPhone, "10.00", "")

	if st := e.pixAPIDo(t, http.MethodPatch, "/api/v2/cob/"+txID, seed.BrunoID, `{"valor":{"original":"12.00"}}`, nil); st != http.StatusOK {
		t.Fatalf("PATCH: status %d", st)
	}
	r := e.resolveQR(t, c.PixCopiaECola)
	if r.AmountCents != 1200 || r.TxId != txID {
		t.Fatalf("resolution: %v", r)
	}
	if p := e.cobPayload(t, c.Location); p.Revisao != 1 || p.Valor.Original != "12.00" {
		t.Errorf("payload: %+v", p)
	}
	_, err := e.pay(t, r.ResolutionId, 1000, "")
	wantCode(t, "the amount before the revision", err, codes.InvalidArgument)
}

// A charge of Bruno that lasts an hour is refused after it.
func TestDynamicQRCodeExpired(t *testing.T) {
	e := needPixAPI(t)
	txID := uniqueTxID("brunoexp")
	var c walletCob
	body := `{"calendario":{"expiracao":3600},"valor":{"original":"1.00"},"chave":"` + brunoPhone + `"}`
	if st := e.pixAPIDo(t, http.MethodPut, "/api/v2/cob/"+txID, seed.BrunoID, body, &c); st != http.StatusCreated {
		t.Fatalf("PUT: status %d", st)
	}
	moveClock(t, 2*time.Hour)
	_, err := e.payments.ResolveQRCode(ctx(t), &walletv1.ResolveQRCodeRequest{AccountId: seed.AnaID, Payload: c.PixCopiaECola})
	wantCode(t, "an expired charge", err, codes.FailedPrecondition)
}

// The wallet makes the txid when the charge comes by POST, and a charge made by PUT takes a location made before it.
func TestCobGeneratedTxIDAndLocation(t *testing.T) {
	e := needPixAPI(t)
	body := `{"calendario":{"expiracao":3600},"valor":{"original":"1.50"},"chave":"` + anaEmail + `"}`
	var made walletCob
	if st := e.pixAPIDo(t, http.MethodPost, "/api/v2/cob", seed.AnaID, body, &made); st != http.StatusCreated || len(made.TxID) != 32 {
		t.Fatalf("POST /cob: status %d, %+v", st, made)
	}

	var loc struct {
		ID       int64  `json:"id"`
		Location string `json:"location"`
		TxID     string `json:"txid"`
	}
	if st := e.pixAPIDo(t, http.MethodPost, "/api/v2/loc", seed.AnaID, `{"tipoCob":"cob"}`, &loc); st != http.StatusCreated || loc.ID == 0 || loc.TxID != "" {
		t.Fatalf("POST /loc: status %d, %+v", st, loc)
	}
	txID := uniqueTxID("analoc")
	body = fmt.Sprintf(`{"calendario":{"expiracao":3600},"loc":{"id":%d},"valor":{"original":"1.50"},"chave":%q}`, loc.ID, anaEmail)
	var c walletCob
	if st := e.pixAPIDo(t, http.MethodPut, "/api/v2/cob/"+txID, seed.AnaID, body, &c); st != http.StatusCreated || c.Location != loc.Location {
		t.Fatalf("PUT /cob: status %d, %+v (location %s)", st, c, loc.Location)
	}
	path := fmt.Sprintf("/api/v2/loc/%d", loc.ID)
	if st := e.pixAPIDo(t, http.MethodGet, path, seed.AnaID, "", &loc); st != http.StatusOK || loc.TxID != txID {
		t.Fatalf("GET %s: status %d, %+v", path, st, loc)
	}
}

// Banco Alfa's location does not answer: the wallet cannot read the charge.
func TestDynamicQRCodeLocationUnavailable(t *testing.T) {
	e := needSPI(t)
	c := e.alfaCharge(t, "2.00", false, "")
	e.failSPI(t, "", "/qr/", http.StatusServiceUnavailable, 0)
	t.Cleanup(func() { e.clearSPIFaults(t) })

	_, err := e.payments.ResolveQRCode(ctx(t), &walletv1.ResolveQRCodeRequest{AccountId: seed.AnaID, Payload: c.Payload})
	wantCode(t, "a location that does not answer", err, codes.Unavailable)
}
