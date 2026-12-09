package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"pixfake/wallet/internal/seed"
)

// Pix Automático, the wallet as Padaria's PSP: Padaria, a company, asks payers at the simulated banks to authorize a
// recurrence (Jornada 1), then charges them. Carlos (Banco Alfa) accepts at once; Daniela (Banco Beta) refuses through
// the SPI mock's control API.

const carlosCPF = "39053344705"

type walletRec struct {
	IDRec  string `json:"idRec"`
	Status string `json:"status"`
}

type walletCobR struct {
	TxID       string `json:"txid"`
	Status     string `json:"status"`
	Tentativas []struct {
		EndToEndID string `json:"endToEndId"`
		Status     string `json:"status"`
	} `json:"tentativas"`
}

// requestRecurrence has Padaria create a recurrence of 49.90 a month from today and send its request to the payer.
func (e env) requestRecurrence(t *testing.T, cpf, name, bank, account string) walletRec {
	t.Helper()
	var rec walletRec
	body := fmt.Sprintf(`{"vinculo":{"contrato":"C-%d","objeto":"Pães do mês","devedor":{"cpf":%q,"nome":%q}},
		"calendario":{"dataInicial":%q,"periodicidade":"MENSAL"},"valor":{"valorRec":"49.90"},
		"politicaRetentativa":"NAO_PERMITE"}`, time.Now().UnixNano()%1e9, cpf, name, brasiliaDay(t, 0))
	if st := e.pixAPIDo(t, http.MethodPost, "/api/v2/rec", seed.PadariaID, body, &rec); st != http.StatusCreated || rec.Status != "CRIADA" {
		t.Fatalf("POST /rec: %d %+v", st, rec)
	}
	var req struct {
		IDSolicRec string `json:"idSolicRec"`
		Status     string `json:"status"`
	}
	body = fmt.Sprintf(`{"idRec":%q,"calendario":{"dataExpiracaoSolicitacao":%q},
		"destinatario":{"agencia":"0001","conta":%q,"cpf":%q,"ispbParticipante":%q}}`,
		rec.IDRec, time.Now().Add(time.Hour).UTC().Format(time.RFC3339), account, cpf, bank)
	if st := e.pixAPIDo(t, http.MethodPost, "/api/v2/solicrec", seed.PadariaID, body, &req); st != http.StatusCreated {
		t.Fatalf("POST /solicrec: %d %+v", st, req)
	}
	return rec
}

func (e env) recStatus(t *testing.T, id string) string {
	t.Helper()
	var rec walletRec
	e.pixAPIDo(t, http.MethodGet, "/api/v2/rec/"+id, seed.PadariaID, "", &rec)
	return rec.Status
}

func TestAutomaticReceiverCharge(t *testing.T) {
	e := needPixAPI(t)
	rec := e.requestRecurrence(t, carlosCPF, "Carlos Mendes", bankAlfa, carlosAccount)
	eventually(t, "the recurrence approved by Carlos", func() bool { return e.recStatus(t, rec.IDRec) == "APROVADA" })

	// a charge due today (WALLET_SCHEDULE_ALLOW_TODAY), which Banco Alfa schedules and pays
	txID := fmt.Sprintf("padaria%019d", time.Now().UnixNano())
	body := fmt.Sprintf(`{"idRec":%q,"calendario":{"dataDeVencimento":%q},"valor":{"original":"49.90"},"ajusteDiaUtil":false,
		"recebedor":{"agencia":"0001","conta":"00345678","tipoConta":"CORRENTE"}}`, rec.IDRec, brasiliaDay(t, 0))
	var c walletCobR
	if st := e.pixAPIDo(t, http.MethodPut, "/api/v2/cobr/"+txID, seed.PadariaID, body, &c); st != http.StatusCreated {
		t.Fatalf("PUT /cobr: %d %+v", st, c)
	}
	eventually(t, "the charge paid", func() bool {
		c = walletCobR{}
		return e.pixAPIDo(t, http.MethodGet, "/api/v2/cobr/"+txID, seed.PadariaID, "", &c) == http.StatusOK && c.Status == "CONCLUIDA"
	})
	if len(c.Tentativas) != 1 || c.Tentativas[0].Status != "PAGA" {
		t.Fatalf("tries: %+v", c.Tentativas)
	}

	// Padaria cancels: Banco Alfa cancels the authorization
	var cancelled walletRec
	if st := e.pixAPIDo(t, http.MethodPatch, "/api/v2/rec/"+rec.IDRec, seed.PadariaID, `{"status":"CANCELADA"}`, &cancelled); st != http.StatusOK ||
		cancelled.Status != "CANCELADA" {
		t.Fatalf("PATCH /rec: %d %+v", st, cancelled)
	}
	eventually(t, "the authorization cancelled at Banco Alfa", func() bool {
		var a struct {
			Status string `json:"status"`
		}
		e.mockAutomatic(t, http.MethodGet, "/authorizations/"+rec.IDRec, "", http.StatusOK, &a)
		return a.Status == "CANCELLED"
	})
}

func TestAutomaticReceiverRefusedAndCancelledByThePayer(t *testing.T) {
	e := needPixAPI(t)
	// Daniela is asked; Banco Beta waits for her answer, and she refuses
	rec := e.requestRecurrence(t, "16899535009", "Daniela Rocha", bankBeta, "00567890")
	eventually(t, "the request pending at Banco Beta", func() bool {
		resp, err := http.Get(e.spi + "/mock/automatic/authorizations/" + rec.IDRec)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		var a struct {
			Status string `json:"status"`
		}
		return json.NewDecoder(resp.Body).Decode(&a) == nil && a.Status == "PENDING"
	})
	e.mockAutomatic(t, http.MethodPost, "/authorizations/"+rec.IDRec+"/reject", `{"reason":"AP14"}`, http.StatusOK, nil)
	eventually(t, "the recurrence refused", func() bool { return e.recStatus(t, rec.IDRec) == "REJEITADA" })

	// Carlos accepts another, then cancels it at Banco Alfa
	rec = e.requestRecurrence(t, carlosCPF, "Carlos Mendes", bankAlfa, carlosAccount)
	eventually(t, "the recurrence approved by Carlos", func() bool { return e.recStatus(t, rec.IDRec) == "APROVADA" })
	e.mockAutomatic(t, http.MethodDelete, "/authorizations/"+rec.IDRec, "", http.StatusOK, nil)
	eventually(t, "the recurrence cancelled by Carlos", func() bool { return e.recStatus(t, rec.IDRec) == "CANCELADA" })
}

func TestAutomaticReceiverCancelsCharge(t *testing.T) {
	e := needPixAPI(t)
	rec := e.requestRecurrence(t, carlosCPF, "Carlos Mendes", bankAlfa, carlosAccount)
	eventually(t, "the recurrence approved by Carlos", func() bool { return e.recStatus(t, rec.IDRec) == "APROVADA" })

	// due in two days: within the cancellation deadline whatever the time of day
	txID := fmt.Sprintf("cancela%019d", time.Now().UnixNano())
	body := fmt.Sprintf(`{"idRec":%q,"calendario":{"dataDeVencimento":%q},"valor":{"original":"49.90"},"ajusteDiaUtil":false,
		"recebedor":{"agencia":"0001","conta":"00345678","tipoConta":"CORRENTE"}}`, rec.IDRec, brasiliaDay(t, 2))
	var c walletCobR
	if st := e.pixAPIDo(t, http.MethodPut, "/api/v2/cobr/"+txID, seed.PadariaID, body, &c); st != http.StatusCreated {
		t.Fatalf("PUT /cobr: %d %+v", st, c)
	}
	get := func() walletCobR {
		var c walletCobR
		e.pixAPIDo(t, http.MethodGet, "/api/v2/cobr/"+txID, seed.PadariaID, "", &c)
		return c
	}
	eventually(t, "the charge scheduled at Banco Alfa", func() bool { return get().Status == "ATIVA" })

	if st := e.pixAPIDo(t, http.MethodPatch, "/api/v2/cobr/"+txID, seed.PadariaID, `{"status":"CANCELADA"}`, &c); st != http.StatusOK {
		t.Fatalf("PATCH /cobr: %d %+v", st, c)
	}
	eventually(t, "the charge cancelled", func() bool { return get().Status == "CANCELADA" })
	if c = get(); len(c.Tentativas) != 1 || c.Tentativas[0].Status != "CANCELADA" {
		t.Fatalf("tries: %+v", c.Tentativas)
	}
	var a struct {
		Charges []map[string]any `json:"charges"`
	}
	e.mockAutomatic(t, http.MethodGet, "/authorizations/"+rec.IDRec, "", http.StatusOK, &a)
	if len(a.Charges) != 1 || a.Charges[0]["status"] != "CANCELLED" {
		t.Fatalf("at Banco Alfa: %+v", a.Charges)
	}
}
