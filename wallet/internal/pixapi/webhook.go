package pixapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/platform/clock"
	"pixfake/wallet/internal/webhook"
)

// Webhooks is the registry of the webhook module.
type Webhooks interface {
	Set(ctx context.Context, accountID, key, url, cnpj string) error
	Get(ctx context.Context, accountID, key string) (webhook.Webhook, error)
	Delete(ctx context.Context, accountID, key string) error
	List(ctx context.Context, accountID string, from, to time.Time, limit, offset int) ([]webhook.Webhook, int, error)
}

// WithWebhooks serves /webhook. It needs the accounts, for the CNPJ a webhook shows.
func (s *Server) WithWebhooks(w Webhooks) *Server {
	s.webhooks = w
	return s
}

const webhookKind = "WebhookOperacaoInvalida"

// CallbackBody is what is posted to a webhook: the Pix with its devolutions.
func CallbackBody(p payment.Payment, returns []payment.Payment) ([]byte, error) {
	v := toPix(p)
	for _, r := range returns {
		v.Devolucoes = append(v.Devolucoes, toDevolucao(r))
	}
	return json.Marshal(struct {
		Pix []pixView `json:"pix"`
	}{[]pixView{v}})
}

type webhookView struct {
	WebhookURL string    `json:"webhookUrl"`
	Chave      string    `json:"chave"`
	CNPJ       string    `json:"cnpj,omitempty"`
	Criacao    time.Time `json:"criacao"`
}

func toWebhook(w webhook.Webhook) webhookView {
	v := webhookView{WebhookURL: w.URL, Chave: w.Key, Criacao: w.CreatedAt.UTC()}
	// what is stored is the holder's tax id; the field is for a company's
	if len(w.CNPJ) == 14 {
		v.CNPJ = w.CNPJ
	}
	return v
}

func (s *Server) webhookFailed(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, webhook.ErrNotFound):
		problem(w, http.StatusNotFound, "WebhookNaoEncontrado", "Webhook não encontrado.", "no webhook for that chave")
	case errors.Is(err, webhook.ErrInvalid):
		problem(w, http.StatusBadRequest, webhookKind, "Webhook inválido.", err.Error())
	default:
		internal(w, r, err)
	}
}

func (s *Server) putWebhook(w http.ResponseWriter, r *http.Request, accountID string) {
	var body struct {
		WebhookURL string `json:"webhookUrl"`
	}
	if !decode(w, r, &body, webhookKind) {
		return
	}
	account, err := s.accounts.Account(r.Context(), accountID)
	if err != nil {
		internal(w, r, err)
		return
	}
	if err := s.webhooks.Set(r.Context(), accountID, r.PathValue("chave"), body.WebhookURL, account.TaxID); err != nil {
		s.webhookFailed(w, r, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) getWebhook(w http.ResponseWriter, r *http.Request, accountID string) {
	got, err := s.webhooks.Get(r.Context(), accountID, r.PathValue("chave"))
	if err != nil {
		s.webhookFailed(w, r, err)
		return
	}
	write(w, http.StatusOK, toWebhook(got))
}

func (s *Server) deleteWebhook(w http.ResponseWriter, r *http.Request, accountID string) {
	if err := s.webhooks.Delete(r.Context(), accountID, r.PathValue("chave")); err != nil {
		s.webhookFailed(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listWebhooks(w http.ResponseWriter, r *http.Request, accountID string) {
	q := r.URL.Query()
	// inicio and fim are optional here, unlike in the other lists
	if q.Get("inicio") == "" {
		q.Set("inicio", time.Unix(0, 0).UTC().Format(time.RFC3339))
	}
	if q.Get("fim") == "" {
		q.Set("fim", clock.Now().Add(time.Minute).UTC().Format(time.RFC3339))
	}
	p, ok := parseRange(w, q, "WebhookConsultaInvalida")
	if !ok {
		return
	}
	list, total, err := s.webhooks.List(r.Context(), accountID, p.Inicio, p.Fim, p.Paginacao.ItensPorPagina, p.offset())
	if err != nil {
		internal(w, r, err)
		return
	}
	p.paginate(total)
	out := struct {
		Parametros listParams    `json:"parametros"`
		Webhooks   []webhookView `json:"webhooks"`
	}{Parametros: p, Webhooks: []webhookView{}}
	for _, got := range list {
		out.Webhooks = append(out.Webhooks, toWebhook(got))
	}
	w.Header().Set("X-Total-Count", strconv.Itoa(total))
	write(w, http.StatusOK, out)
}
