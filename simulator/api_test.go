package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateCobCallsThePixAPI(t *testing.T) {
	var got struct {
		method, path, account string
		body                  map[string]any
	}
	pix := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.method, got.path, got.account = r.Method, r.URL.Path, r.Header.Get("X-Account-Id")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got.body)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"txid":"a1b2c3d4e5f6a7b8c9d0e1f2a3","status":"ATIVA","pixCopiaECola":"000201"}`))
	}))
	defer pix.Close()

	s := &sim{cfg: config{PixAPI: pix.URL}, http: pix.Client()}
	m := http.NewServeMux()
	s.routes(m)
	req := httptest.NewRequest(http.MethodPost, "/api/wallet/accounts/acc-1/cob",
		strings.NewReader(`{"tx_id":"a1b2c3d4e5f6a7b8c9d0e1f2a3","key":"52998224725","amount_cents":1205,"editable":true,"expiration":60,"payer_request":"Order 42"}`))
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"pixCopiaECola"`) {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
	if got.method != http.MethodPut || got.path != "/api/v2/cob/a1b2c3d4e5f6a7b8c9d0e1f2a3" || got.account != "acc-1" {
		t.Fatalf("request %s %s account %q", got.method, got.path, got.account)
	}
	valor, _ := got.body["valor"].(map[string]any)
	cal, _ := got.body["calendario"].(map[string]any)
	if got.body["chave"] != "52998224725" || valor["original"] != "12.05" || valor["modalidadeAlteracao"] != float64(1) ||
		cal["expiracao"] != float64(60) || got.body["solicitacaoPagador"] != "Order 42" {
		t.Fatalf("body %v", got.body)
	}
}

func TestCreateCobWithoutTxIDPostsAndReportsTheProblem(t *testing.T) {
	var method string
	pix := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"type":"https://pix.bcb.gov.br/api/v2/error/CobOperacaoInvalida","title":"Cobrança inválida.","status":400,"detail":"the key is not of the account"}`))
	}))
	defer pix.Close()

	s := &sim{cfg: config{PixAPI: pix.URL}, http: pix.Client()}
	m := http.NewServeMux()
	s.routes(m)
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/wallet/accounts/acc-1/cob", strings.NewReader(`{"key":"x","amount_cents":100}`)))

	if method != "POST /api/v2/cob" {
		t.Fatalf("request %s", method)
	}
	var out struct{ Error string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(out.Error, "400") || !strings.Contains(out.Error, "the key is not of the account") {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
}
