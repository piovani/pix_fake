package automatic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"pixfake/mock/spi/internal/charge"
	"pixfake/mock/spi/internal/iso"
)

// The journeys of authorization by composite QR code, the simulated bank as the receiver's PSP (Manual de Padrões para
// Iniciação do Pix 2.10.0, sections 2.8 and 3.3; Manual de Fluxos 5.1.2 to 5.1.4): the bank keeps a recurrence nobody
// was asked about (OFFERED), serves it signed at a location and puts that location in a QR code. The payer's PSP of
// whoever reads it confirms the authorization with a pain.012 (AUT2, AUT3 or AUT4), which the bank confirms back; in
// journey 3 only after the immediate charge was paid (AP08 otherwise).

// Journeys of a composite QR code.
const (
	JourneyAuthorize    = 2
	JourneyPayAndAccept = 3
	JourneyPayThenOffer = 4
)

// WithQR lets the banks offer recurrences by QR code; their locations are served and signed as those of the charges.
func (s *Service) WithQR(charges *charge.Service) *Service {
	s.charges = charges
	return s
}

// QRInput is a recurrence to offer by QR code. ChargeTxID adds the payment of a charge of the bank, immediate (journey
// 3) or with a due date (journey 4); Key that of a static code (journey 4); neither is journey 2.
type QRInput struct {
	Participant string
	Account     string
	Frequency   string // MNTH when empty
	FirstDate   string
	FinalDate   string
	AmountCents int64
	FloorCents  int64
	Contract    string
	Description string
	Retries     bool
	Expiration  time.Duration
	DebtorName  string
	DebtorTaxID string

	ChargeTxID     string
	Key            string
	KeyAmountCents int64
}

// CreateQRRecurrence stores a recurrence offered by QR code and returns it with the code ("Pix Copia e Cola").
func (s *Service) CreateQRRecurrence(ctx context.Context, in QRInput) (Recurrence, string, error) {
	if s.charges == nil {
		return Recurrence{}, "", fmt.Errorf("%w: QR codes are off", ErrInvalid)
	}
	r, err := s.newRecurrence(ctx, RecurrenceInput{
		Participant: in.Participant, Account: in.Account, Frequency: in.Frequency, FirstDate: in.FirstDate,
		FinalDate: in.FinalDate, AmountCents: in.AmountCents, FloorCents: in.FloorCents, Contract: in.Contract,
		Description: in.Description, Retries: in.Retries, Expiration: in.Expiration,
	})
	if err != nil {
		return Recurrence{}, "", err
	}
	switch {
	case in.DebtorName == "" || !taxIDs.MatchString(in.DebtorTaxID):
		return Recurrence{}, "", fmt.Errorf("%w: debtor name and CPF or CNPJ required", ErrInvalid)
	case in.ChargeTxID != "" && in.Key != "":
		return Recurrence{}, "", fmt.Errorf("%w: a charge or a key, not both", ErrInvalid)
	case in.KeyAmountCents < 0 || (in.KeyAmountCents > 0 && in.Key == "") || len(in.Key) > 77:
		return Recurrence{}, "", fmt.Errorf("%w: key up to 77 characters, its amount only with it", ErrInvalid)
	}
	r.Status, r.Journey, r.Token = Offered, JourneyAuthorize, charge.NewToken()
	r.DebtorName, r.DebtorTaxID = in.DebtorName, in.DebtorTaxID
	switch {
	case in.Key != "":
		r.Journey, r.StaticKey, r.StaticAmountCents = JourneyPayThenOffer, in.Key, in.KeyAmountCents
	case in.ChargeTxID != "":
		c, _, err := s.charges.Get(ctx, in.Participant, in.ChargeTxID)
		if errors.Is(err, charge.ErrNotFound) {
			return Recurrence{}, "", fmt.Errorf("%w: no charge of the bank with that txid", ErrInvalid)
		}
		if err != nil {
			return Recurrence{}, "", err
		}
		if c.Account != r.Account || c.Status != charge.Active || c.Withdrawal.Present() {
			return Recurrence{}, "", fmt.Errorf("%w: the charge must be active, of the account, and no Pix Saque or Troco", ErrInvalid)
		}
		r.Journey, r.ChargeTxID = JourneyPayAndAccept, c.TxID
		if c.Due() {
			r.Journey = JourneyPayThenOffer
		}
	}
	code, err := s.BRCode(ctx, r)
	if err != nil {
		return Recurrence{}, "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return r, code, s.store.CreateRecurrence(ctx, r)
}

// BRCode is the composite QR code of a recurrence offered by QR code.
func (s *Service) BRCode(ctx context.Context, r Recurrence) (string, error) {
	c := charge.Composite{
		Name: r.CreditorName, Key: r.StaticKey, AmountCents: r.StaticAmountCents,
		RecLocation: s.charges.RecurrenceLocation(r.Participant, r.Token),
	}
	if r.ChargeTxID != "" {
		ch, _, err := s.charges.Get(ctx, r.Participant, r.ChargeTxID)
		if err != nil {
			return "", err
		}
		c.Location = s.charges.Location(ch)
	}
	return c.BRCode()
}

// recPayload is the JSON a recurrence's location serves (section 2.8.4.2).
type recPayload struct {
	IDRec   string `json:"idRec"`
	Vinculo struct {
		Objeto   string            `json:"objeto,omitempty"`
		Devedor  map[string]string `json:"devedor"`
		Contrato string            `json:"contrato"`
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
	PoliticaRetentativa string      `json:"politicaRetentativa"`
	Atualizacao         []recUpdate `json:"atualizacao"`
}

type recUpdate struct {
	Status string `json:"status"`
	Data   string `json:"data"`
}

var periodicities = map[string]string{"WEEK": "SEMANAL", "MNTH": "MENSAL", "QURT": "TRIMESTRAL", "MIAN": "SEMESTRAL", "YEAR": "ANUAL"}

func (s *Service) payloadOf(r Recurrence) recPayload {
	var p recPayload
	p.IDRec = r.ID
	p.Vinculo.Objeto, p.Vinculo.Contrato = r.Description, r.Contract
	taxKind := "cpf"
	if len(r.DebtorTaxID) == 14 {
		taxKind = "cnpj"
	}
	p.Vinculo.Devedor = map[string]string{taxKind: r.DebtorTaxID, "nome": r.DebtorName}
	p.Calendario.DataInicial, p.Calendario.DataFinal = r.FirstDate, r.FinalDate
	p.Calendario.Periodicidade = periodicities[r.Frequency]
	if r.AmountCents > 0 {
		p.Valor.ValorRec = money(r.AmountCents)
	}
	if r.FloorCents > 0 {
		p.Valor.ValorMinimoRecebedor = money(r.FloorCents)
	}
	p.Recebedor.CNPJ, p.Recebedor.Nome, p.Recebedor.ISPBParticipante = r.CreditorTaxID, r.CreditorName, r.Participant
	p.PoliticaRetentativa = "NAO_PERMITE"
	if r.Retries() {
		p.PoliticaRetentativa = "PERMITE_3R_7D"
	}
	p.Atualizacao = []recUpdate{{"CRIADA", iso.FormatTime(r.CreatedAt)}}
	now := map[string]string{Approved: "APROVADA", Rejected: "REJEITADA", Cancelled: "CANCELADA"}[r.Status]
	at := r.UpdatedAt
	if r.Status == Offered && !s.now().Before(r.ExpiresAt) {
		now, at = "EXPIRADA", r.ExpiresAt
	}
	if now != "" {
		p.Atualizacao = append(p.Atualizacao, recUpdate{now, iso.FormatTime(at)})
	}
	return p
}

// Signed returns the JWS of the recurrence whose location token is given.
func (s *Service) Signed(ctx context.Context, participant, token string) (string, error) {
	r, err := s.store.RecurrenceByToken(ctx, token)
	if err != nil {
		return "", err
	}
	if r.Participant != participant || s.charges == nil {
		return "", ErrNotFound
	}
	body, err := json.Marshal(s.payloadOf(r))
	if err != nil {
		return "", err
	}
	return s.charges.SignPayload(participant, body)
}

// Public serves the locations of the recurrences, GET /qr/v2/{ispb}/rec/{token}, and leaves the rest to next.
func (s *Service) Public(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /qr/v2/{ispb}/rec/{token}", func(w http.ResponseWriter, r *http.Request) {
		jws, err := s.Signed(r.Context(), r.PathValue("ispb"), r.PathValue("token"))
		switch {
		case errors.Is(err, ErrNotFound):
			fail(w, http.StatusNotFound, "no recurrence at this location")
		case err != nil:
			fail(w, http.StatusServiceUnavailable, err.Error())
		default:
			w.Header().Set("Content-Type", "application/jose")
			_, _ = w.Write([]byte(jws))
		}
	})
	mux.Handle("/", next)
	return mux
}

// refusalOfQR is why the bank does not take the confirmation of a recurrence it offered by QR code, "" when it does.
func (s *Service) refusalOfQR(ctx context.Context, r Recurrence, mndt iso.Mandate, a iso.MandateAcceptance) (string, error) {
	switch {
	case r.Status != Offered || !s.now().Before(r.ExpiresAt):
		return "AP07", nil
	case a.SplmtryData.At(fmt.Sprintf("AUT%d", r.Journey)) == "":
		return "CH16", nil
	case mndt.Cdtr.ID.TaxID() != r.CreditorTaxID:
		return "AP06", nil
	case r.Journey != JourneyPayAndAccept:
		return "", nil
	}
	c, _, err := s.charges.Get(ctx, r.Participant, r.ChargeTxID)
	if err != nil {
		return "", err
	}
	// the EndToEndId carries the ISPB of the payer's participant
	if c.Status != charge.Concluded || len(c.EndToEndID) < 9 || c.EndToEndID[1:9] != mndt.DbtrAgt.ISPB() {
		return "AP08", nil
	}
	return "", nil
}
