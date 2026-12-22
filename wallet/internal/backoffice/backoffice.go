// Package backoffice is the operators' HTTP API: what needs a decision, and the decisions. It calls the same services
// as the operations commands (cmd/med, cmd/reports), and is not the customers' API.
package backoffice

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/med"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/platform/audit"
)

type Role string

const (
	// Analyst reads the queues, refuses a report and resends a refused book-transfer report.
	Analyst Role = "analyst"
	// Supervisor does all of that and agrees with a report, which sends the customer's money back to the payer.
	Supervisor Role = "supervisor"
)

// Operator is one entry of the list in config. Phase 8's certificates are not asked here: the token is the identity.
type Operator struct {
	Name  string `json:"name"`
	Role  Role   `json:"role"`
	Token string `json:"token"`
}

const minToken = 16

// Operators reads the list from its JSON.
func Operators(raw string) ([]Operator, error) {
	var list []Operator
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, fmt.Errorf("operators: %w", err)
	}
	for _, o := range list {
		if o.Name == "" || (o.Role != Analyst && o.Role != Supervisor) || len(o.Token) < minToken {
			return nil, fmt.Errorf("operators: %q needs a name, a role (analyst or supervisor) and a token of %d characters or more", o.Name, minToken)
		}
	}
	return list, nil
}

type Fraud interface {
	AwaitingAnalysis(ctx context.Context) ([]med.Report, error)
	Analyse(ctx context.Context, a med.Analysis) (med.Report, error)
}

type Payments interface {
	RejectedReports(ctx context.Context) ([]payment.Payment, error)
	ResendReport(ctx context.Context, paymentID string) (bool, error)
}

type Accounts interface {
	NotActive(ctx context.Context) ([]ledger.Account, error)
}

type Server struct {
	fraud     Fraud
	payments  Payments
	accounts  Accounts
	operators []Operator
}

func New(fraud Fraud, payments Payments, accounts Accounts, operators []Operator) *Server {
	return &Server{fraud: fraud, payments: payments, accounts: accounts, operators: operators}
}

type report struct {
	ID            string    `json:"id"`
	TransactionID string    `json:"transactionId"`
	AccountID     string    `json:"accountId,omitempty"`
	Situation     string    `json:"situation"`
	Details       string    `json:"details,omitempty"`
	AmountCents   int64     `json:"amountCents"`
	BlockedCents  int64     `json:"blockedCents"`
	CreatedAt     time.Time `json:"createdAt"`
	Deadline      time.Time `json:"deadline"`
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.handle(mux, "GET /ops/reports", Analyst, s.reports)
	s.handle(mux, "POST /ops/reports/{id}/agree", Supervisor, s.analyse(true))
	s.handle(mux, "POST /ops/reports/{id}/disagree", Analyst, s.analyse(false))
	s.handle(mux, "GET /ops/book-reports", Analyst, s.bookReports)
	s.handle(mux, "POST /ops/book-reports/{id}/resend", Analyst, s.resend)
	s.handle(mux, "GET /ops/accounts/blocked", Analyst, s.blocked)
	return mux
}

type problem struct {
	Error string `json:"error"`
}

// handle asks for an operator of need; a supervisor may do what an analyst may.
func (s *Server) handle(mux *http.ServeMux, pattern string, need Role, h func(*http.Request) (int, any, error)) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		op, ok := s.operator(r)
		switch {
		case !ok:
			reply(w, http.StatusUnauthorized, problem{"an operator token is needed"})
			return
		case need == Supervisor && op.Role != Supervisor:
			slog.WarnContext(r.Context(), "back office: refused", "operator", op.Name, "path", r.URL.Path)
			reply(w, http.StatusForbidden, problem{"only a supervisor may do this"})
			return
		}
		status, body, err := h(r.WithContext(audit.WithActor(r.Context(), "operator:"+op.Name)))
		if err != nil {
			status, body = failure(r.Context(), err)
		}
		reply(w, status, body)
	})
}

func (s *Server) operator(r *http.Request) (Operator, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return Operator{}, false
	}
	i := slices.IndexFunc(s.operators, func(o Operator) bool { return subtle.ConstantTimeCompare([]byte(o.Token), []byte(token)) == 1 })
	if i < 0 {
		return Operator{}, false
	}
	return s.operators[i], true
}

func failure(ctx context.Context, err error) (int, any) {
	switch {
	case errors.Is(err, med.ErrReportNotFound):
		return http.StatusNotFound, problem{err.Error()}
	case errors.Is(err, med.ErrNotAnalysable):
		return http.StatusConflict, problem{err.Error()}
	case errors.Is(err, med.ErrInvalid):
		return http.StatusBadRequest, problem{err.Error()}
	}
	slog.ErrorContext(ctx, "back office", "err", err)
	return http.StatusInternalServerError, problem{"internal error"}
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func toReport(r med.Report) report {
	return report{ID: r.ID, TransactionID: r.TransactionID, AccountID: r.AccountID, Situation: r.Situation, Details: r.Details,
		AmountCents: r.AmountCents, BlockedCents: r.BlockedCents, CreatedAt: r.CreatedAt, Deadline: r.Deadline()}
}

func (s *Server) reports(r *http.Request) (int, any, error) {
	list, err := s.fraud.AwaitingAnalysis(r.Context())
	out := make([]report, len(list))
	for i, rep := range list {
		out[i] = toReport(rep)
	}
	return http.StatusOK, out, err
}

func (s *Server) analyse(agree bool) func(*http.Request) (int, any, error) {
	return func(r *http.Request) (int, any, error) {
		var in struct {
			FraudType string `json:"fraudType"`
			Details   string `json:"details"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
			return http.StatusBadRequest, problem{"the body is JSON"}, nil
		}
		done, err := s.fraud.Analyse(r.Context(), med.Analysis{ReportID: r.PathValue("id"), Agree: agree, FraudType: in.FraudType, Details: in.Details})
		return http.StatusOK, map[string]any{"id": done.ID, "result": done.Result, "blockedCents": done.BlockedCents}, err
	}
}

func (s *Server) bookReports(r *http.Request) (int, any, error) {
	list, err := s.payments.RejectedReports(r.Context())
	out := make([]map[string]any, len(list))
	for i, p := range list {
		out[i] = map[string]any{"paymentId": p.ID, "endToEndId": p.EndToEndID, "reason": p.ReportReason, "amountCents": p.AmountCents}
	}
	return http.StatusOK, out, err
}

func (s *Server) resend(r *http.Request) (int, any, error) {
	ok, err := s.payments.ResendReport(r.Context(), r.PathValue("id"))
	if err == nil && !ok {
		return http.StatusNotFound, problem{"no refused report on that payment"}, nil
	}
	return http.StatusOK, map[string]any{"paymentId": r.PathValue("id")}, err
}

func (s *Server) blocked(r *http.Request) (int, any, error) {
	list, err := s.accounts.NotActive(r.Context())
	out := make([]map[string]any, len(list))
	for i, a := range list {
		out[i] = map[string]any{"accountId": a.ID, "branch": a.Branch, "number": a.Number, "status": a.Status}
	}
	return http.StatusOK, out, err
}
