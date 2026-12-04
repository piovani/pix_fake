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
	resp, err := http.Post(e.spi+"/mock/charges", "application/json", strings.NewReader(string(body)))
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
	resp, err := http.Get(e.spi + "/mock/charges/" + bankAlfa + "/" + txID)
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
	req, err := http.NewRequestWithContext(ctx(t), method, e.pixAPI+path, r)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if account != "" {
		req.Header.Set("X-Account-Id", account)
	}
	resp, err := http.DefaultClient.Do(req)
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

	req, _ := http.NewRequest(http.MethodDelete, e.spi+"/mock/charges/"+bankAlfa+"/"+c.TxID, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE: status %d", resp.StatusCode)
	}
	_, err = e.payments.ResolveQRCode(ctx(t), &walletv1.ResolveQRCodeRequest{AccountId: seed.AnaID, Payload: c.Payload})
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

	resp, err := http.Get("http://" + c.Location)
	if err != nil {
		t.Fatal(err)
	}
	token, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/jose" {
		t.Fatalf("location: status %d, %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	host, _, _ := strings.Cut(c.Location, "/")
	raw, err := jws.Verifier{Scheme: "http"}.Verify(ctx(t), string(token), host)
	if err != nil {
		t.Fatalf("the location's JWS: %v", err)
	}
	var payload pix.CobPayload
	if err := json.Unmarshal(raw, &payload); err != nil || payload.TxID != txID || payload.Valor.Original != "15.00" || payload.Chave != anaEmail {
		t.Fatalf("payload: %+v, %v", payload, err)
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
