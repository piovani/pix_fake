package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"pixfake/wallet/internal/brcode"
	"pixfake/wallet/internal/jws"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/seed"
)

type callbackPix struct {
	EndToEndID string `json:"endToEndId"`
	TxID       string `json:"txid"`
	Devolucoes []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Valor  string `json:"valor"`
	} `json:"devolucoes"`
}

// Phase 10: a receiver's system is told about a Pix of a charge and about its devolution, asked through the API Pix.
func TestPixAPIDevolutionsAndWebhook(t *testing.T) {
	e := setup(t)
	if e.pixAPI == "" || e.spi == "" {
		t.Skip("WALLET_E2E_PIX_API_URL and WALLET_E2E_SPI_URL are needed")
	}
	var mu sync.Mutex
	var told []callbackPix
	receiver := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var body struct{ Pix []callbackPix }
		raw, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/hook/pix" || json.Unmarshal(raw, &body) != nil {
			t.Errorf("callback %s: %s", r.URL.Path, raw)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		told = append(told, body.Pix...)
	}))
	defer receiver.Close()
	wait := func(what, e2e string, done func(callbackPix) bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			mu.Lock()
			for _, p := range told {
				if p.EndToEndID == e2e && done(p) {
					mu.Unlock()
					return
				}
			}
			mu.Unlock()
		}
		t.Fatalf("the webhook was not told of %s", what)
	}

	hook := "/api/v2/webhook/" + anaEmail
	if st := e.pixAPIDo(t, http.MethodPut, hook, seed.AnaID, fmt.Sprintf(`{"webhookUrl":%q}`, receiver.URL+"/hook"), nil); st != http.StatusOK {
		t.Fatalf("PUT webhook: %d", st)
	}
	t.Cleanup(func() { e.pixAPIDo(t, http.MethodDelete, hook, seed.AnaID, "", nil) })
	for _, path := range []string{hook, "/api/v2/webhook"} {
		if st := e.pixAPIDo(t, http.MethodGet, path, seed.AnaID, "", nil); st != http.StatusOK {
			t.Fatalf("GET %s: %d", path, st)
		}
	}

	txID := uniqueTxID("webhook")
	e.createCob(t, seed.AnaID, txID, anaEmail, "4.00", "webhook")
	id := e.bankPays(t, fmt.Sprintf(`{"from":"99000002","to":"99000001","to_account":"00123456","amount":"4.00","key":%q,"initiation":"QRDN","tx_id":%q}`,
		anaEmail, txID))
	wait("the Pix", id, func(p callbackPix) bool { return p.TxID == txID })

	devolution := "/api/v2/pix/" + id + "/devolucao/d1"
	var got struct{ ID, RtrID, Status, Natureza string }
	for range 2 { // asking again is the same devolution
		first := got.RtrID
		if st := e.pixAPIDo(t, http.MethodPut, devolution, seed.AnaID, `{"valor":"1.50"}`, &got); st != http.StatusCreated {
			t.Fatalf("PUT devolucao: %d", st)
		}
		if got.ID != "d1" || got.Natureza != "ORIGINAL" || (first != "" && got.RtrID != first) {
			t.Fatalf("devolucao: %+v", got)
		}
	}
	if st := e.pixAPIDo(t, http.MethodPut, devolution, seed.AnaID, `{"valor":"1.60"}`, nil); st != http.StatusBadRequest {
		t.Fatalf("another value under the same id: %d", st)
	}
	if st := e.pixAPIDo(t, http.MethodPut, "/api/v2/pix/"+id+"/devolucao/d2", seed.AnaID, `{"valor":"3.00"}`, nil); st != http.StatusBadRequest {
		t.Fatalf("more than the Pix: %d", st)
	}
	wait("the devolution", id, func(p callbackPix) bool {
		return len(p.Devolucoes) == 1 && p.Devolucoes[0].ID == "d1" && p.Devolucoes[0].Status == "DEVOLVIDO"
	})
	if st := e.pixAPIDo(t, http.MethodGet, devolution, seed.AnaID, "", &got); st != http.StatusOK || got.Status != "DEVOLVIDO" {
		t.Fatalf("GET devolucao: %d %+v", st, got)
	}
}

// Journey 2: a company of the wallet offers a recurrence by QR code and a customer of another bank authorizes it. The
// test is that bank: the wallet does not take a composite code of its own on the payer's side.
func TestPixAPIRecurrenceOfferedByQRCode(t *testing.T) {
	e := setup(t)
	if e.pixAPI == "" || e.spi == "" {
		t.Skip("WALLET_E2E_PIX_API_URL and WALLET_E2E_SPI_URL are needed")
	}
	var loc struct {
		ID       int64
		Location string
	}
	if st := e.pixAPIDo(t, http.MethodPost, "/api/v2/locrec", seed.PadariaID, "", &loc); st != http.StatusCreated {
		t.Fatalf("POST locrec: %d", st)
	}
	one := fmt.Sprintf("/api/v2/locrec/%d", loc.ID)
	window := fmt.Sprintf("?inicio=%s&fim=%s", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
		time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	for _, path := range []string{one, "/api/v2/locrec" + window} {
		if st := e.pixAPIDo(t, http.MethodGet, path, seed.PadariaID, "", nil); st != http.StatusOK {
			t.Fatalf("GET %s: %d", path, st)
		}
	}
	first := time.Now().AddDate(0, 0, 3).Format(time.DateOnly)
	body := fmt.Sprintf(`{"vinculo":{"contrato":"%s","devedor":{"cpf":"52998224725","nome":"Ana Souza"}},
		"calendario":{"dataInicial":%q,"periodicidade":"MENSAL"},"valor":{"valorRec":"9.90"},
		"politicaRetentativa":"NAO_PERMITE","loc":%d}`, uniqueTxID("qr")[:20], first, loc.ID)
	type rec struct {
		IDRec    string
		Status   string
		DadosQR  *struct{ Jornada, PixCopiaECola string }
		Ativacao struct{ TipoJornada string }
	}
	var made rec
	if st := e.pixAPIDo(t, http.MethodPost, "/api/v2/rec", seed.PadariaID, body, &made); st != http.StatusCreated {
		t.Fatalf("POST rec: %d", st)
	}
	if made.DadosQR == nil || made.DadosQR.Jornada != "JORNADA_2" || !strings.HasPrefix(made.DadosQR.PixCopiaECola, "000201") {
		t.Fatalf("dadosQR: %+v", made.DadosQR)
	}

	code, err := brcode.Parse(made.DadosQR.PixCopiaECola)
	if err != nil || code.RecURL != loc.Location {
		t.Fatalf("pixCopiaECola: %+v, %v (location %s)", code, err, loc.Location)
	}
	e.confirmAtAnotherBank(t, e.recPayload(t, code.RecURL), "AUT2")

	var now rec
	for deadline := time.Now().Add(20 * time.Second); now.Status != "APROVADA" && time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
		e.pixAPIDo(t, http.MethodGet, "/api/v2/rec/"+made.IDRec, seed.PadariaID, "", &now)
	}
	if now.Status != "APROVADA" || now.Ativacao.TipoJornada != "JORNADA_2" {
		t.Fatalf("recurrence: %+v", now)
	}
	if st := e.pixAPIDo(t, http.MethodDelete, one+"/idRec", seed.PadariaID, "", nil); st != http.StatusOK {
		t.Fatalf("DELETE %s/idRec: %d", one, st)
	}
}

// recPayload reads the location of a recurrence the way a payer's bank does, and checks its JWS.
func (e env) recPayload(t *testing.T, location string) pix.RecPayload {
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
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("location: %d %s", resp.StatusCode, token)
	}
	host, _, _ := strings.Cut(location, "/")
	raw, err := jws.Verifier{Scheme: qrScheme()}.Verify(ctx(t), string(token), host)
	if err != nil {
		t.Fatalf("the location's JWS: %v", err)
	}
	var p pix.RecPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("payload: %v", err)
	}
	return p
}

// confirmAtAnotherBank sends the pain.012 of a payer of Banco Alfa who authorized what the QR code offered.
func (e env) confirmAtAnotherBank(t *testing.T, p pix.RecPayload, journey string) {
	t.Helper()
	const bank = "99000002"
	m, err := p.Mandate()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	m.RequestID, err = pix.NewMandateID("IS", bank, now)
	if err != nil {
		t.Fatal(err)
	}
	m.PayerISPB, m.PayerTaxID, m.PayerBranch, m.PayerAccount, m.PayerCity = bank, "39053344705", "0001", "00456789", "3550308"
	m.Events = append(m.Events, pix.MandateEvent{Type: "UPDT", At: now}, pix.MandateEvent{Type: journey, At: now})
	_, body, err := pix.NewPain012(bank, pix.MandateReport{Accepted: true, Status: pix.MandateConfirmed, Mandate: m}, now)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(os.Getenv("WALLET_E2E_SPI_URL")+"/in/"+bank+"/msgs", "application/xml; charset=utf-8", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		out, _ := io.ReadAll(resp.Body)
		t.Fatalf("pain.012: %d %s", resp.StatusCode, out)
	}
}
