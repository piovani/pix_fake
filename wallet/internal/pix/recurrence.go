package pix

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Status of a recurrence in the payload of its location (atualizacao.status).
const RecCreated = "CRIADA"

// Retry policies of a recurrence (politicaRetentativa).
const (
	RecNoRetries = "NAO_PERMITE"
	RecRetries   = "PERMITE_3R_7D"
)

// RecPayload is what the location of the recurrence of a composite QR code serves (Manual de Padrões para Iniciação do
// Pix 2.10.0, section 2.8.4.2).
type RecPayload struct {
	IDRec   string `json:"idRec"`
	Vinculo struct {
		Objeto   string   `json:"objeto,omitempty"`
		Devedor  *Devedor `json:"devedor,omitempty"`
		Contract string   `json:"contrato"`
	} `json:"vinculo"`
	Calendario struct {
		DataInicial   string `json:"dataInicial"`
		DataFinal     string `json:"dataFinal,omitempty"`
		Periodicidade string `json:"periodicidade"`
	} `json:"calendario"`
	Valor struct {
		ValorRec             string `json:"valorRec,omitempty"`
		ValorMinimoRecebedor string `json:"valorMinimoRecebedor,omitempty"`
	} `json:"valor"`
	Recebedor struct {
		CNPJ             string `json:"cnpj"`
		Nome             string `json:"nome"`
		ISPBParticipante string `json:"ispbParticipante"`
	} `json:"recebedor"`
	PoliticaRetentativa string `json:"politicaRetentativa"`
	Atualizacao         []struct {
		Status string    `json:"status"`
		Data   time.Time `json:"data"`
	} `json:"atualizacao"`
}

// State is the latest status of the recurrence and Created when it was created (zero when not told).
func (p RecPayload) State() (status string, created time.Time) {
	var latest time.Time
	for _, a := range p.Atualizacao {
		if a.Status == RecCreated {
			created = a.Data
		}
		if status == "" || !a.Data.Before(latest) {
			status, latest = a.Status, a.Data
		}
	}
	return status, created
}

// Frequencies of the pain.* for the periodicidade of the API Pix.
var recFrequencies = map[string]string{
	"SEMANAL": "WEEK", "MENSAL": "MNTH", "TRIMESTRAL": "QURT", "SEMESTRAL": "MIAN", "ANUAL": "YEAR",
}

// Mandate is the recurrence of the payload as the pain.012 carries it, without the payer. ErrChargeInvalid when a
// required field is missing or badly formed.
func (p RecPayload) Mandate() (Mandate, error) {
	bad := func(what string) (Mandate, error) {
		return Mandate{}, fmt.Errorf("%w: recurrence %s", ErrChargeInvalid, what)
	}
	status, created := p.State()
	m := Mandate{
		ID: p.IDRec, Frequency: recFrequencies[p.Calendario.Periodicidade], FirstDate: p.Calendario.DataInicial,
		FinalDate: p.Calendario.DataFinal, CreditorName: p.Recebedor.Nome, CreditorTaxID: p.Recebedor.CNPJ,
		CreditorISPB: p.Recebedor.ISPBParticipante, Contract: p.Vinculo.Contract, Description: p.Vinculo.Objeto,
	}
	if !created.IsZero() {
		m.Events = []MandateEvent{{Type: "CRTN", At: created}}
	}
	if d := p.Vinculo.Devedor; d != nil {
		m.DebtorName, m.DebtorTaxID = d.Nome, d.CPF+d.CNPJ
	}
	if _, err := ParseDate(m.FirstDate); err != nil {
		return bad("dataInicial")
	}
	if _, err := ParseDate(m.FinalDate); m.FinalDate != "" && (err != nil || m.FinalDate < m.FirstDate) {
		return bad("dataFinal")
	}
	switch {
	case len(m.ID) != 29 || m.ID[0] != 'R' || (m.ID[1] != 'R' && m.ID[1] != 'N'):
		return bad("idRec")
	case (p.PoliticaRetentativa != RecRetries && p.PoliticaRetentativa != RecNoRetries) ||
		m.Retries() != (p.PoliticaRetentativa == RecRetries):
		return bad("politicaRetentativa")
	case m.Frequency == "":
		return bad("periodicidade")
	case m.CreditorName == "" || len(m.CreditorTaxID) != 14 || len(m.CreditorISPB) != 8:
		return bad("recebedor")
	case m.Contract == "" || len(m.Contract) > 35 || len([]rune(m.Description)) > 35:
		return bad("vinculo")
	case status == "":
		return bad("atualizacao")
	}
	for _, v := range []struct {
		text string
		dst  *int64
	}{{p.Valor.ValorRec, &m.AmountCents}, {p.Valor.ValorMinimoRecebedor, &m.FloorCents}} {
		if v.text == "" {
			continue
		}
		cents, ok := Cents(v.text)
		if !ok || cents <= 0 {
			return bad("valor " + v.text)
		}
		*v.dst = cents
	}
	if m.AmountCents > 0 && m.FloorCents > 0 {
		return bad("with both valorRec and valorMinimoRecebedor")
	}
	return m, nil
}

// ReadRecurrence reads the recurrence at its location, signature checked, and returns the token as served.
func (c *LocationClient) ReadRecurrence(ctx context.Context, location string) (RecPayload, string, error) {
	raw, token, err := c.read(ctx, location, "")
	if err != nil {
		return RecPayload{}, "", err
	}
	var p RecPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return RecPayload{}, "", fmt.Errorf("%w: %v", ErrChargeInvalid, err)
	}
	return p, token, nil
}
