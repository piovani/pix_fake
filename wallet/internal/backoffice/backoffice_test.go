package backoffice

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/med"
	"pixfake/wallet/internal/payment"
)

type fakeFraud struct {
	analysed []med.Analysis
	err      error
}

var created = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func (f *fakeFraud) AwaitingAnalysis(context.Context) ([]med.Report, error) {
	return []med.Report{{ID: "r1", AmountCents: 500, BlockedCents: 300, CreatedAt: created}}, f.err
}

func (f *fakeFraud) Analyse(_ context.Context, a med.Analysis) (med.Report, error) {
	f.analysed = append(f.analysed, a)
	return med.Report{ID: a.ReportID, Result: med.Agreed}, f.err
}

type fakePayments struct{ found bool }

func (p *fakePayments) RejectedReports(context.Context) ([]payment.Payment, error) {
	return []payment.Payment{{ID: "p1", ReportReason: "AG01"}}, nil
}

func (p *fakePayments) ResendReport(context.Context, string) (bool, error) { return p.found, nil }

type fakeAccounts struct{}

func (fakeAccounts) NotActive(context.Context) ([]ledger.Account, error) {
	return []ledger.Account{{ID: "a1", Status: "BLOCKED"}}, nil
}

const analyst, supervisor = "analyst-token-000000", "supervisor-token-0000"

func server(t *testing.T) (http.Handler, *fakeFraud, *fakePayments) {
	t.Helper()
	ops, err := Operators(`[{"name":"ana","role":"analyst","token":"` + analyst + `"},{"name":"sam","role":"supervisor","token":"` + supervisor + `"}]`)
	if err != nil {
		t.Fatal(err)
	}
	f, p := &fakeFraud{}, &fakePayments{found: true}
	return New(f, p, fakeAccounts{}, ops).Handler(), f, p
}

func call(h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRoles(t *testing.T) {
	routes := []struct {
		method, path   string
		supervisorOnly bool
	}{
		{http.MethodGet, "/ops/reports", false},
		{http.MethodPost, "/ops/reports/r1/agree", true},
		{http.MethodPost, "/ops/reports/r1/disagree", false},
		{http.MethodGet, "/ops/book-reports", false},
		{http.MethodPost, "/ops/book-reports/p1/resend", false},
		{http.MethodGet, "/ops/accounts/blocked", false},
	}
	h, f, _ := server(t)
	for _, r := range routes {
		for _, token := range []string{"", "not-a-token-at-all-000"} {
			if got := call(h, r.method, r.path, token, "").Code; got != http.StatusUnauthorized {
				t.Errorf("%s %s without a known token = %d", r.method, r.path, got)
			}
		}
		want := http.StatusOK
		if r.supervisorOnly {
			want = http.StatusForbidden
		}
		if got := call(h, r.method, r.path, analyst, "").Code; got != want {
			t.Errorf("%s %s as analyst = %d, want %d", r.method, r.path, got, want)
		}
		if got := call(h, r.method, r.path, supervisor, "").Code; got != http.StatusOK {
			t.Errorf("%s %s as supervisor = %d", r.method, r.path, got)
		}
	}
	for _, a := range f.analysed {
		if a.ReportID != "r1" {
			t.Errorf("analysed %+v", a)
		}
	}
}

func TestQueueHasTheDeadline(t *testing.T) {
	h, _, _ := server(t)
	var list []report
	if err := json.Unmarshal(call(h, http.MethodGet, "/ops/reports", analyst, "").Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !list[0].Deadline.Equal(created.Add(med.AnalysisPeriod)) || list[0].BlockedCents != 300 {
		t.Fatalf("queue = %+v", list)
	}
}

func TestDecisionsAndTheirFailures(t *testing.T) {
	h, f, p := server(t)
	call(h, http.MethodPost, "/ops/reports/r1/agree", supervisor, `{"fraudType":"MULE_ACCOUNT","details":"x"}`)
	if len(f.analysed) != 1 || !f.analysed[0].Agree || f.analysed[0].FraudType != "MULE_ACCOUNT" {
		t.Fatalf("analysed %+v", f.analysed)
	}
	if got := call(h, http.MethodPost, "/ops/reports/r1/disagree", analyst, `{`).Code; got != http.StatusBadRequest {
		t.Errorf("broken body = %d", got)
	}
	for err, want := range map[error]int{med.ErrReportNotFound: 404, med.ErrNotAnalysable: 409, med.ErrInvalid: 400, context.Canceled: 500} {
		f.err = err
		if got := call(h, http.MethodPost, "/ops/reports/r1/disagree", analyst, "").Code; got != want {
			t.Errorf("%v = %d, want %d", err, got, want)
		}
	}
	p.found = false
	if got := call(h, http.MethodPost, "/ops/book-reports/p1/resend", analyst, "").Code; got != http.StatusNotFound {
		t.Errorf("nothing to resend = %d", got)
	}
}

func TestOperatorsRefusesAWeakList(t *testing.T) {
	for _, raw := range []string{"{", `[{"name":"a","role":"admin","token":"0123456789012345"}]`, `[{"name":"a","role":"analyst","token":"short"}]`} {
		if _, err := Operators(raw); err == nil {
			t.Errorf("Operators(%s) accepted", raw)
		}
	}
}
