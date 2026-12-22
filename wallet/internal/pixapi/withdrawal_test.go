package pixapi

import (
	"net/http"
	"testing"

	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
)

func TestPutCobWithdrawal(t *testing.T) {
	f := newFixture()
	c := activeCharge()
	c.AmountCents, c.Editable = 3000, false
	c.Withdrawal = &pix.Retirada{Troco: &pix.RetiradaItem{Valor: "50.00", ModalidadeAgente: "AGTEC", PrestadorDoServicoDeSaque: "99000001"}}
	f.charges.charge = c
	body := `{"valor":{"original":"30.00","retirada":{"troco":{"valor":"50.00","modalidadeAlteracao":0,
		"modalidadeAgente":"AGTEC","prestadorDoServicoDeSaque":"99000001"}}},"chave":"ana@example.com"}`
	rec := f.do(t, http.MethodPut, "/api/v2/cob/"+txID, body, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if w := f.charges.in.Withdrawal; w == nil || w.Troco == nil || w.Troco.Valor != "50.00" || w.Troco.PrestadorDoServicoDeSaque != "99000001" {
		t.Fatalf("input withdrawal = %+v", w)
	}
	troco := decodeJSON(t, rec)["valor"].(map[string]any)["retirada"].(map[string]any)["troco"].(map[string]any)
	if troco["valor"] != "50.00" || troco["modalidadeAgente"] != "AGTEC" {
		t.Fatalf("retirada = %v", troco)
	}

	rec = f.do(t, http.MethodPatch, "/api/v2/cob/"+txID, `{"valor":{"retirada":{"troco":{"valor":"20.00","modalidadeAgente":"AGTEC",
		"prestadorDoServicoDeSaque":"99000001"}}}}`, true)
	if rec.Code != http.StatusOK || f.charges.rev.Withdrawal == nil || (*f.charges.rev.Withdrawal).Troco.Valor != "20.00" {
		t.Fatalf("patch: %d %+v", rec.Code, f.charges.rev.Withdrawal)
	}
}

func TestGetPixWithdrawal(t *testing.T) {
	f := newFixture()
	f.payments.one = payment.Payment{EndToEndID: "E1234567820260301000000000000009", AmountCents: 8000, FinishedAt: created, Withdrawal: &pix.Withdrawal{
		Purpose: pix.PurposeChange, AgentMode: "AGTEC", Facilitator: "99000001", CashCents: 5000, PurchaseCents: 3000,
	}}
	rec := f.do(t, http.MethodGet, "/api/v2/pix/E1234567820260301000000000000009", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	c := decodeJSON(t, rec)["componentesValor"].(map[string]any)
	troco := c["troco"].(map[string]any)
	if c["original"].(map[string]any)["valor"] != "30.00" || troco["valor"] != "50.00" || troco["modalidadeAgente"] != "AGTEC" ||
		troco["prestadorDeServicoDeSaque"] != "99000001" {
		t.Fatalf("componentesValor = %v", c)
	}
}
