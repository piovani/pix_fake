package pix

import (
	"encoding/json"
	"testing"
)

// The confirmation of a journey by QR code: AUTn, no request referred to, and the debtor when it is not the payer.
func TestPain012OfAQRCodeJourney(t *testing.T) {
	m := testMandate()
	m.RequestID, m.PayerCity, m.FloorCents, m.AmountCents = "IS9900000120261205abcdefghijk", "3550308", 0, 4990
	m.DebtorName, m.DebtorTaxID = "Carlos Mendes", "39053344705"
	m.Events = []MandateEvent{{"CRTN", testNow}, {"UPDT", testNow}, {"AUT3", testNow}}
	_, body, err := NewPain012("99000001", MandateReport{Accepted: true, Status: MandateConfirmed, Mandate: m}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	checkSchema(t, body)
	got, err := ParsePain012(body)
	if err != nil || got[0].Mandate.DebtorTaxID != m.DebtorTaxID || got[0].Mandate.DebtorName != m.DebtorName ||
		got[0].Mandate.Ref != "" || !got[0].Mandate.At("AUT3").Equal(testNow) {
		t.Fatalf("pain.012 = %+v, %v", got, err)
	}
}

func TestRecPayloadMandate(t *testing.T) {
	var p RecPayload
	if err := json.Unmarshal([]byte(`{"idRec":"RN9900000320261201abcdefghijk","vinculo":{"contrato":"C1"},
		"calendario":{"dataInicial":"2026-12-10","dataFinal":"2027-12-10","periodicidade":"SEMESTRAL"},
		"valor":{"valorRec":"49.90"},"politicaRetentativa":"NAO_PERMITE",
		"recebedor":{"cnpj":"45678912000155","nome":"Mercadinho","ispbParticipante":"99000003"},
		"atualizacao":[{"status":"CANCELADA","data":"2026-12-03T00:00:00Z"},{"status":"CRIADA","data":"2026-12-01T00:00:00Z"}]}`), &p); err != nil {
		t.Fatal(err)
	}
	m, err := p.Mandate()
	if err != nil || m.AmountCents != 4990 || m.Frequency != "MIAN" || m.Retries() || m.At("CRTN").IsZero() {
		t.Fatalf("Mandate = %+v, %v", m, err)
	}
	if state, _ := p.State(); state != "CANCELADA" {
		t.Errorf("State = %s", state)
	}
	p.Valor.ValorMinimoRecebedor = "1.00"
	if _, err := p.Mandate(); err == nil {
		t.Error("both amounts accepted")
	}
}
