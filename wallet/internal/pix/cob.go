package pix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"pixfake/wallet/internal/jws"
)

var (
	ErrChargeNotFound = errors.New("pix: charge not found at the location")
	ErrChargeInvalid  = errors.New("pix: charge payload invalid")
)

// Status of an immediate charge (CobStatus of the API Pix 2.10.0).
const (
	CobActive         = "ATIVA"
	CobConcluded      = "CONCLUIDA"
	CobRemovedByUser  = "REMOVIDA_PELO_USUARIO_RECEBEDOR"
	CobRemovedByPSP   = "REMOVIDA_PELO_PSP"
	DefaultExpiration = 86400
)

// CobPayload is what the location of a dynamic QR code serves (CobPayload of the API Pix 2.10.0; Manual de Padrões para
// Iniciação do Pix 2.10.0, section 2.7.1.1).
type CobPayload struct {
	Revisao    int `json:"revisao"`
	Calendario struct {
		Criacao      time.Time `json:"criacao"`
		Apresentacao time.Time `json:"apresentacao"`
		Expiracao    int       `json:"expiracao,omitempty"`
	} `json:"calendario"`
	Devedor *Devedor `json:"devedor,omitempty"`
	Valor   struct {
		Original            string          `json:"original"`
		ModalidadeAlteracao int             `json:"modalidadeAlteracao,omitempty"`
		Retirada            json.RawMessage `json:"retirada,omitempty"`
	} `json:"valor"`
	Chave              string          `json:"chave"`
	TxID               string          `json:"txid"`
	SolicitacaoPagador string          `json:"solicitacaoPagador,omitempty"`
	InfoAdicionais     []InfoAdicional `json:"infoAdicionais,omitempty"`
	Status             string          `json:"status"`
}

type Devedor struct {
	CPF  string `json:"cpf,omitempty"`
	CNPJ string `json:"cnpj,omitempty"`
	Nome string `json:"nome,omitempty"`
}

type InfoAdicional struct {
	Nome  string `json:"nome"`
	Valor string `json:"valor"`
}

// ExpiresAt is when the charge stops taking payments: its creation plus expiracao (24 hours when left out).
func (p CobPayload) ExpiresAt() time.Time {
	exp := p.Calendario.Expiracao
	if exp <= 0 {
		exp = DefaultExpiration
	}
	return p.Calendario.Criacao.Add(time.Duration(exp) * time.Second)
}

// LocationClient reads the payload of a dynamic QR code at its location and checks its signature.
type LocationClient struct {
	client   *http.Client
	scheme   string
	verifier jws.Verifier
}

// NewLocationClient reads locations over scheme: https in the real world, http against the mocks.
func NewLocationClient(scheme string) *LocationClient {
	c := &http.Client{Timeout: 5 * time.Second}
	return &LocationClient{client: c, scheme: scheme, verifier: jws.Verifier{Client: c, Scheme: scheme}}
}

func (c *LocationClient) ReadCharge(ctx context.Context, location string) (CobPayload, error) {
	host, _, _ := strings.Cut(location, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.scheme+"://"+location, nil)
	if err != nil || host == "" {
		return CobPayload{}, fmt.Errorf("%w: location %q", ErrChargeInvalid, location)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return CobPayload{}, fmt.Errorf("%w: location: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case err != nil:
		return CobPayload{}, fmt.Errorf("%w: location: %v", ErrUnavailable, err)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return CobPayload{}, ErrChargeNotFound
	case resp.StatusCode != http.StatusOK:
		return CobPayload{}, fmt.Errorf("%w: location answered %d", ErrUnavailable, resp.StatusCode)
	}

	raw, err := c.verifier.Verify(ctx, string(body), host)
	switch {
	case errors.Is(err, jws.ErrUnavailable):
		return CobPayload{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	case err != nil:
		return CobPayload{}, fmt.Errorf("%w: %v", ErrChargeInvalid, err)
	}
	var p CobPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return CobPayload{}, fmt.Errorf("%w: %v", ErrChargeInvalid, err)
	}
	if p.TxID == "" || p.Chave == "" || p.Status == "" || p.Calendario.Criacao.IsZero() || p.Valor.Original == "" {
		return CobPayload{}, fmt.Errorf("%w: txid, chave, status, calendario.criacao and valor.original are required", ErrChargeInvalid)
	}
	return p, nil
}
