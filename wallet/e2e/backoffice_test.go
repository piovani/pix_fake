package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

func ops(t *testing.T, method, path, token, body string, want int, out any) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx(t), method, os.Getenv("WALLET_E2E_BACKOFFICE_URL")+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != want {
		t.Fatalf("%s %s = %d, want %d: %s %v", method, path, resp.StatusCode, want, raw, err)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
}

// A MED case from report to closed, decided through the operators' API.
func TestBackofficeDecidesAReport(t *testing.T) {
	e := needMED(t)
	if os.Getenv("WALLET_E2E_BACKOFFICE_URL") == "" {
		t.Skip("WALLET_E2E_BACKOFFICE_URL is not set")
	}
	const analyst, supervisor = "e2e-analyst-token-00", "e2e-supervisor-token"
	before := e.balance(t)
	_, report := e.reportPayment(t, "7.00")

	var queue []struct {
		ID           string `json:"id"`
		BlockedCents int64  `json:"blockedCents"`
	}
	ops(t, http.MethodGet, "/ops/reports", analyst, "", http.StatusOK, &queue)
	waiting := func(id string) bool {
		return slices.ContainsFunc(queue, func(r struct {
			ID           string `json:"id"`
			BlockedCents int64  `json:"blockedCents"`
		}) bool {
			return r.ID == id
		})
	}
	if !waiting(report) {
		t.Fatalf("%s is not in the queue: %+v", report, queue)
	}
	ops(t, http.MethodPost, "/ops/reports/"+report+"/agree", analyst, `{"fraudType":"SCAMMER_ACCOUNT"}`, http.StatusForbidden, nil)
	ops(t, http.MethodPost, "/ops/reports/"+report+"/disagree", analyst, `{"details":"legitimate sale"}`, http.StatusOK, nil)
	if r := e.report(t, report); r.Status != "CLOSED" || r.AnalysisResult != "DISAGREED" {
		t.Fatalf("report in the DICT: %+v", r)
	}
	ops(t, http.MethodPost, "/ops/reports/"+report+"/agree", supervisor, `{"fraudType":"SCAMMER_ACCOUNT"}`, http.StatusConflict, nil)
	eventually(t, "the blocked money given back", func() bool { return e.balance(t).AvailableCents == before.AvailableCents+700 })
}
