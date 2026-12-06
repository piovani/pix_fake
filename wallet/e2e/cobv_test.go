package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/seed"
)

// Pix Cobrança: charges with a due date (cobv). The wallet runs with WALLET_COBV_ALLOW_PAST_DUE=true in make e2e, so a
// charge can be made already late and its fine and interest seen.

// lateDueDate is the last business day before today in Brasília: a charge due then is late today, whatever the weekday.
func lateDueDate() time.Time {
	d := pix.Today(time.Now()).AddDate(0, 0, -1)
	for d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
		d = d.AddDate(0, 0, -1)
	}
	return d
}

var lateTerms = pix.DueTerms{
	Multa: &pix.DueTerm{Modalidade: 2, ValorPerc: "2.00"}, Juros: &pix.DueTerm{Modalidade: 1, ValorPerc: "0.25"},
}

type walletCobV struct {
	TxID       string `json:"txid"`
	Status     string `json:"status"`
	Location   string `json:"location"`
	Calendario struct {
		DataDeVencimento string `json:"dataDeVencimento"`
	} `json:"calendario"`
	PixCopiaECola string      `json:"pixCopiaECola"`
	Pix           []walletPix `json:"pix"`
}

// createLateCobV has account make a cobv of 100.00 due on lateDueDate with lateTerms, and returns it with the final
// amount it has today.
func (e env) createLateCobV(t *testing.T, account, txID, key string) (walletCobV, int64) {
	t.Helper()
	due := lateDueDate()
	body := fmt.Sprintf(`{"calendario":{"dataDeVencimento":%q,"validadeAposVencimento":30},
		"devedor":{"cpf":"12345678909","nome":"Carlos Mendes"},"valor":{"original":"100.00",
		"multa":{"modalidade":2,"valorPerc":"2.00"},"juros":{"modalidade":1,"valorPerc":"0.25"}},"chave":%q,
		"solicitacaoPagador":"Numero da nota"}`, pix.FormatDate(due), key)
	var c walletCobV
	if st := e.pixAPIDo(t, http.MethodPut, "/api/v2/cobv/"+txID, account, body, &c); st != http.StatusCreated {
		t.Fatalf("PUT /cobv/%s: status %d", txID, st)
	}
	if c.Status != "ATIVA" || c.Calendario.DataDeVencimento != pix.FormatDate(due) || !strings.Contains(c.Location, "/qr/v2/cobv/") {
		t.Fatalf("cobv: %+v", c)
	}
	return c, lateTerms.Amount(10000, due, pix.Today(time.Now())).Final
}

func (e env) waitCobVConcluded(t *testing.T, account, txID string) walletCobV {
	t.Helper()
	var c walletCobV
	eventually(t, "the cobv "+txID+" concluding", func() bool {
		c = walletCobV{}
		return e.pixAPIDo(t, http.MethodGet, "/api/v2/cobv/"+txID, account, "", &c) == http.StatusOK && c.Status == "CONCLUIDA"
	})
	return c
}

// Bruno charges Carlos's debt with a cobv already late; Ana pays it for him, valor.final with the fine and the interest,
// by book transfer, and the charge concludes.
func TestPayLateDueChargeOfTheWallet(t *testing.T) {
	e := needPixAPI(t)
	txID := uniqueTxID("brunocobv")
	c, final := e.createLateCobV(t, seed.BrunoID, txID, brunoPhone)
	if final <= 10200 {
		t.Fatalf("final %d: want the fine and some interest", final)
	}

	// The location, as a payer's bank reads it.
	status := e.pixAPIDo(t, http.MethodGet, "/qr/v2/cobv/"+c.Location[strings.LastIndex(c.Location, "/")+1:]+
		"?DPP="+pix.FormatDate(lateDueDate().AddDate(0, 0, -1)), "", "", nil)
	if status != http.StatusBadRequest {
		t.Errorf("a DPP before today: status %d", status)
	}

	r := e.resolveQR(t, c.PixCopiaECola)
	d := r.GetDueAmount()
	if !r.BookTransfer || r.AmountCents != final || r.AmountEditable || r.TxId != txID || r.DueDate != pix.FormatDate(lateDueDate()) ||
		d.GetOriginalCents() != 10000 || d.GetFineCents() != 200 || d.GetInterestCents() != final-10200 || d.GetFinalCents() != final ||
		r.PayerRequest != "Numero da nota" {
		t.Fatalf("resolution: %v", r)
	}
	if _, err := e.pay(t, r.ResolutionId, 10000, ""); err == nil {
		t.Fatal("the original amount was taken")
	}
	p, err := e.pay(t, r.ResolutionId, final, "nota 12")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if done := e.waitFinished(t, p.Id, 60*time.Second); done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || done.TxId != txID {
		t.Fatalf("finished: %v", done)
	}
	done := e.waitCobVConcluded(t, seed.BrunoID, txID)
	if len(done.Pix) != 1 || done.Pix[0].EndToEndID != p.EndToEndId || done.Pix[0].Valor != pix.FormatCents(final) {
		t.Fatalf("concluded: %+v", done)
	}

	var list struct {
		Cobs []walletCobV `json:"cobs"`
	}
	q := url.Values{"inicio": {time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}, "fim": {time.Now().Add(time.Hour).UTC().Format(time.RFC3339)},
		"status": {"CONCLUIDA"}}
	if st := e.pixAPIDo(t, http.MethodGet, "/api/v2/cobv?"+q.Encode(), seed.BrunoID, "", &list); st != http.StatusOK {
		t.Fatalf("GET /cobv: status %d", st)
	}
	found := false
	for _, c := range list.Cobs {
		found = found || c.TxID == txID
	}
	if !found {
		t.Errorf("GET /cobv does not list %s: %+v", txID, list)
	}
	if st := e.pixAPIDo(t, http.MethodGet, "/api/v2/cob/"+txID, seed.BrunoID, "", nil); st != http.StatusNotFound {
		t.Errorf("a cobv read at /cob: status %d", st)
	}
}

// Banco Alfa pays a late cobv of Ana: the original amount is refused as INDT, valor.final of the day settles it.
func TestReceiveDueChargeFromAnotherBank(t *testing.T) {
	e := needPixAPI(t)
	if e.spi == "" {
		t.Skip("WALLET_E2E_SPI_URL is not set")
	}
	txID := uniqueTxID("anacobv")
	_, final := e.createLateCobV(t, seed.AnaID, txID, anaEmail)
	order := func(cents int64) string {
		return fmt.Sprintf(`{"from":"99000002","to":"99000001","to_account":"00123456","amount":%q,"key":%q,"initiation":"QRDN","tx_id":%q}`,
			pix.FormatCents(cents), anaEmail, txID)
	}
	if code := e.waitMockRejected(t, e.bankPays(t, order(10000))); code != "INDT" {
		t.Errorf("the original amount: reason %q", code)
	}
	id := e.bankPays(t, order(final))
	e.mockPayment(t, id, func(p map[string]any) bool { return p["settled_at"] != nil })
	if done := e.waitCobVConcluded(t, seed.AnaID, txID); len(done.Pix) != 1 || done.Pix[0].EndToEndID != id {
		t.Fatalf("concluded: %+v", done)
	}
}

// Ana pays a late cobv of Carlos at Banco Alfa: the wallet reads it for today and pays valor.final, which concludes it.
func TestPayDueChargeOfAnotherBank(t *testing.T) {
	e := needSPI(t)
	due := lateDueDate()
	body, _ := json.Marshal(map[string]any{
		"participant": bankAlfa, "account": carlosAccount, "key": carlosPhone, "amount": "50.00", "tx_id": uniqueTxID("alfacobv"),
		"due_date": pix.FormatDate(due), "validity_after_due": 10, "debtor_name": "Ana Souza", "debtor_tax_id": "12345678909",
		"multa": lateTerms.Multa, "juros": lateTerms.Juros, "payer_request": "Contrato",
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
	if resp.StatusCode != http.StatusCreated || json.NewDecoder(resp.Body).Decode(&c) != nil || !strings.Contains(c.Location, "/cobv/") {
		t.Fatalf("Banco Alfa could not make the cobv: status %d, %+v", resp.StatusCode, c)
	}
	final := lateTerms.Amount(5000, due, pix.Today(time.Now())).Final

	r := e.resolveQR(t, c.Payload)
	if r.BookTransfer || r.Payee.Participant != bankAlfa || r.AmountCents != final || r.TxId != c.TxID || r.DueDate != pix.FormatDate(due) ||
		r.GetDueAmount().GetFineCents() != 100 || r.PayerRequest != "Contrato" {
		t.Fatalf("resolution: %v", r)
	}
	p, err := e.pay(t, r.ResolutionId, final, "")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if done := e.waitFinished(t, p.Id, 60*time.Second); done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED {
		t.Fatalf("finished: %v", done)
	}
	eventually(t, "the cobv concluding", func() bool { return e.alfaChargeStatus(t, c.TxID).Status == "CONCLUIDA" })
}
