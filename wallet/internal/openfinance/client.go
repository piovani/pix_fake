package openfinance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"pixfake/wallet/internal/pix"
)

// Statuses of a consent.
const (
	Authorised = "AUTHORISED"
	Consumed   = "CONSUMED"
	Rejected   = "REJECTED"
)

type Consent struct {
	ID            string
	Status        string
	RejectionCode string
}

type Payment struct {
	ID            string
	Status        string
	RejectionCode string
}

// HolderError is a refusal of the holder, with its first code.
type HolderError struct {
	Status int
	Code   string
	Detail string
}

func (e *HolderError) Error() string {
	return fmt.Sprintf("openfinance: the holder refused (%d %s): %s", e.Status, e.Code, e.Detail)
}

// Client speaks the Payments API with the stand-in security profile of mock/openfinance: a static token for client
// credentials, the token and the consent id for the authorisation code, and unsigned JSON.
type Client struct {
	base  string // up to and including /open-banking/payments/v4
	token string
	cnpj  string // cnpjInitiator
	http  *http.Client
}

func NewClient(base, token, cnpj string, hc *http.Client) *Client {
	return &Client{base: strings.TrimRight(base, "/"), token: token, cnpj: cnpj, http: hc}
}

// DefaultHTTP is the client the wallet uses: traced, with a deadline.
func DefaultHTTP() *http.Client {
	return &http.Client{Timeout: 5 * time.Second, Transport: otelhttp.NewTransport(http.DefaultTransport)}
}

type document struct {
	Identification string `json:"identification"`
	Rel            string `json:"rel"`
}

type account struct {
	ISPB        string `json:"ispb"`
	Issuer      string `json:"issuer,omitempty"`
	Number      string `json:"number"`
	AccountType string `json:"accountType"`
}

func creditorAccount(c Creditor) account {
	return account{ISPB: c.ISPB, Issuer: c.Branch, Number: c.Number, AccountType: c.AccountType}
}

func amount(cents int64) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }

type answer struct {
	ConsentID string `json:"consentId"`
	PaymentID string `json:"paymentId"`
	Status    string `json:"status"`
	Rejection struct {
		Code string `json:"code"`
	} `json:"rejectionReason"`
}

func (c *Client) CreateConsent(ctx context.Context, i Initiation) (Consent, error) {
	person := "PESSOA_NATURAL"
	if len(i.Creditor.TaxID) == 14 {
		person = "PESSOA_JURIDICA"
	}
	body := map[string]any{"data": map[string]any{
		"loggedUser": map[string]any{"document": document{Identification: i.PayerTaxID, Rel: "CPF"}},
		"creditor":   map[string]any{"personType": person, "cpfCnpj": i.Creditor.TaxID, "name": i.Creditor.Name},
		"payment": map[string]any{"type": "PIX", "date": i.Date, "currency": "BRL", "amount": amount(i.AmountCents),
			"details": map[string]any{"localInstrument": "DICT", "proxy": i.Key, "creditorAccount": creditorAccount(i.Creditor)}},
	}}
	var out struct {
		Data answer `json:"data"`
	}
	if err := c.do(ctx, http.MethodPost, "/consents", c.token, "c-"+i.EndToEndID, body, &out); err != nil {
		return Consent{}, err
	}
	return consentOf(out.Data)
}

func consentOf(a answer) (Consent, error) {
	if a.ConsentID == "" || a.Status == "" {
		return Consent{}, fmt.Errorf("%w: a consent without id or status", ErrHolder)
	}
	return Consent{ID: a.ConsentID, Status: a.Status, RejectionCode: a.Rejection.Code}, nil
}

func paymentOf(a answer) (Payment, error) {
	if a.PaymentID == "" || a.Status == "" {
		return Payment{}, fmt.Errorf("%w: a payment without id or status", ErrHolder)
	}
	return Payment{ID: a.PaymentID, Status: a.Status, RejectionCode: a.Rejection.Code}, nil
}

func (c *Client) Consent(ctx context.Context, id string) (Consent, error) {
	var out struct {
		Data answer `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/consents/"+url.PathEscape(id), c.token, "", nil, &out); err != nil {
		return Consent{}, err
	}
	return consentOf(out.Data)
}

func (c *Client) CreatePayment(ctx context.Context, i Initiation) (Payment, error) {
	item := map[string]any{"endToEndId": i.EndToEndID, "localInstrument": "DICT", "proxy": i.Key, "cnpjInitiator": c.cnpj,
		"payment": map[string]any{"amount": amount(i.AmountCents), "currency": "BRL"}, "creditorAccount": creditorAccount(i.Creditor)}
	if i.Description != "" {
		item["remittanceInformation"] = i.Description
	}
	var out struct {
		Data []answer `json:"data"`
	}
	// the idempotency keys come from the EndToEndId (32 characters), which is the initiation's alone
	err := c.do(ctx, http.MethodPost, "/pix/payments", c.token+":"+i.ConsentID, "p-"+i.EndToEndID, map[string]any{"data": []any{item}}, &out)
	if err != nil {
		return Payment{}, err
	}
	if len(out.Data) != 1 {
		return Payment{}, fmt.Errorf("%w: %d payments for one", ErrHolder, len(out.Data))
	}
	return paymentOf(out.Data[0])
}

func (c *Client) Payment(ctx context.Context, id string) (Payment, error) {
	var out struct {
		Data answer `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/pix/payments/"+url.PathEscape(id), c.token, "", nil, &out); err != nil {
		return Payment{}, err
	}
	return paymentOf(out.Data)
}

func (c *Client) do(ctx context.Context, method, path, bearer, idempotencyKey string, body, into any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return err
	}
	interaction, err := pix.NewRequestID()
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("x-fapi-interaction-id", interaction)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-idempotency-key", idempotencyKey)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrHolder, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrHolder, err)
	}
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		var e struct {
			Errors []struct {
				Code   string `json:"code"`
				Detail string `json:"detail"`
			} `json:"errors"`
		}
		if res.StatusCode != http.StatusUnprocessableEntity || json.Unmarshal(raw, &e) != nil || len(e.Errors) == 0 {
			return fmt.Errorf("%w: status %d", ErrHolder, res.StatusCode)
		}
		return &HolderError{Status: res.StatusCode, Code: e.Errors[0].Code, Detail: e.Errors[0].Detail}
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("%w: %v", ErrHolder, err)
	}
	return nil
}
