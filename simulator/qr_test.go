package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
)

type fakePayments struct {
	walletv1.PaymentServiceClient
	staticReq  *walletv1.CreateStaticQRCodeRequest
	staticErr  error
	resolveReq *walletv1.ResolveQRCodeRequest
	resolveRes *walletv1.ResolveQRCodeResponse
	resolveErr error
	payReq     *walletv1.CreatePaymentRequest
	payErr     error
}

func (f *fakePayments) CreateStaticQRCode(_ context.Context, in *walletv1.CreateStaticQRCodeRequest, _ ...grpc.CallOption) (*walletv1.CreateStaticQRCodeResponse, error) {
	f.staticReq = in
	if f.staticErr != nil {
		return nil, f.staticErr
	}
	return &walletv1.CreateStaticQRCodeResponse{Payload: "000201static"}, nil
}

func (f *fakePayments) ResolveQRCode(_ context.Context, in *walletv1.ResolveQRCodeRequest, _ ...grpc.CallOption) (*walletv1.ResolveQRCodeResponse, error) {
	f.resolveReq = in
	if f.resolveErr != nil {
		return nil, f.resolveErr
	}
	return f.resolveRes, nil
}

func (f *fakePayments) CreatePayment(_ context.Context, in *walletv1.CreatePaymentRequest, _ ...grpc.CallOption) (*walletv1.CreatePaymentResponse, error) {
	f.payReq = in
	if f.payErr != nil {
		return nil, f.payErr
	}
	return &walletv1.CreatePaymentResponse{Payment: &walletv1.Payment{EndToEndId: "E99000001202612140800abc"}}, nil
}

func serve(s *sim, method, path, body string) *httptest.ResponseRecorder {
	m := http.NewServeMux()
	s.routes(m)
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

func TestWalletStaticQRPassesTheFieldsAndReturnsThePayload(t *testing.T) {
	f := &fakePayments{}
	rec := serve(&sim{payments: f}, http.MethodPost, "/api/wallet/accounts/acc-1/qr",
		`{"key":"52998224725","amount_cents":1500,"tx_id":"TX1","info":"coffee"}`)

	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"payload":"000201static"}` {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
	if f.staticReq.AccountId != "acc-1" || f.staticReq.Key != "52998224725" || f.staticReq.AmountCents != 1500 ||
		f.staticReq.TxId != "TX1" || f.staticReq.Info != "coffee" {
		t.Fatalf("request %v", f.staticReq)
	}
}

func TestWalletStaticQRRejectsAMalformedBody(t *testing.T) {
	f := &fakePayments{}
	rec := serve(&sim{payments: f}, http.MethodPost, "/api/wallet/accounts/acc-1/qr", `{`)

	if rec.Code != http.StatusBadRequest || f.staticReq != nil {
		t.Fatalf("answer %d, called the wallet: %v", rec.Code, f.staticReq != nil)
	}
}

func TestWalletStaticQRReportsAWalletError(t *testing.T) {
	f := &fakePayments{staticErr: status.Error(codes.InvalidArgument, "key not of the account")}
	rec := serve(&sim{payments: f}, http.MethodPost, "/api/wallet/accounts/acc-1/qr", `{"key":"x"}`)

	var out struct{ Error string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusUnprocessableEntity || out.Error != "InvalidArgument: key not of the account" {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
}

func TestWalletStaticQRReportsATransportFailureAsBadGateway(t *testing.T) {
	f := &fakePayments{staticErr: errors.New("connection refused")}
	rec := serve(&sim{payments: f}, http.MethodPost, "/api/wallet/accounts/acc-1/qr", `{"key":"x"}`)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
}

func TestPayQRUsesTheAmountOfTheCode(t *testing.T) {
	f := &fakePayments{resolveRes: &walletv1.ResolveQRCodeResponse{ResolutionId: "res-1", AmountCents: 2500}}
	rec := serve(&sim{payments: f}, http.MethodPost, "/api/wallet/pay-qr",
		`{"account_id":"acc-1","payload":"  000201abc  ","message":"lunch"}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
	if f.resolveReq.AccountId != "acc-1" || f.resolveReq.Payload != "000201abc" {
		t.Fatalf("resolve request %v", f.resolveReq)
	}
	if f.payReq.ResolutionId != "res-1" || f.payReq.AmountCents != 2500 || f.payReq.Message != "lunch" {
		t.Fatalf("payment request %v", f.payReq)
	}
	var out struct {
		QR      map[string]any `json:"qr"`
		Payment map[string]any `json:"payment"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Payment["end_to_end_id"] != "E99000001202612140800abc" || out.QR["resolution_id"] != "res-1" {
		t.Fatalf("body %s", rec.Body)
	}
}

func TestPayQRAmountGivenOverridesTheCode(t *testing.T) {
	f := &fakePayments{resolveRes: &walletv1.ResolveQRCodeResponse{ResolutionId: "res-1", AmountCents: 2500}}
	rec := serve(&sim{payments: f}, http.MethodPost, "/api/wallet/pay-qr",
		`{"account_id":"acc-1","payload":"000201abc","amount_cents":900}`)

	if rec.Code != http.StatusOK || f.payReq.AmountCents != 900 {
		t.Fatalf("answer %d, amount %v", rec.Code, f.payReq)
	}
}

func TestPayQRRejectsAMalformedBody(t *testing.T) {
	f := &fakePayments{}
	rec := serve(&sim{payments: f}, http.MethodPost, "/api/wallet/pay-qr", `not json`)

	if rec.Code != http.StatusBadRequest || f.resolveReq != nil {
		t.Fatalf("answer %d, resolved: %v", rec.Code, f.resolveReq != nil)
	}
}

func TestPayQRStopsWhenTheCodeCannotBeResolved(t *testing.T) {
	f := &fakePayments{resolveErr: status.Error(codes.NotFound, "no such key")}
	rec := serve(&sim{payments: f}, http.MethodPost, "/api/wallet/pay-qr", `{"account_id":"acc-1","payload":"bad"}`)

	var out struct{ Error string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusUnprocessableEntity || out.Error != "NotFound: no such key" || f.payReq != nil {
		t.Fatalf("answer %d %s, paid: %v", rec.Code, rec.Body, f.payReq != nil)
	}
}

func TestPayQRFailingPaymentStillReturnsTheResolvedCode(t *testing.T) {
	f := &fakePayments{
		resolveRes: &walletv1.ResolveQRCodeResponse{ResolutionId: "res-1", AmountCents: 2500},
		payErr:     status.Error(codes.FailedPrecondition, "insufficient funds"),
	}
	rec := serve(&sim{payments: f}, http.MethodPost, "/api/wallet/pay-qr", `{"account_id":"acc-1","payload":"000201abc"}`)

	var out struct {
		Error string         `json:"error"`
		QR    map[string]any `json:"qr"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusUnprocessableEntity || out.Error != "FailedPrecondition: insufficient funds" || out.QR["resolution_id"] != "res-1" {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
}

func TestGetCobForwardsTheTxIDAndAccount(t *testing.T) {
	var method, path, account string
	pix := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path, account = r.Method, r.URL.EscapedPath(), r.Header.Get("X-Account-Id")
		_, _ = io.WriteString(w, `{"txid":"tx 1","status":"ATIVA"}`)
	}))
	defer pix.Close()

	rec := serve(&sim{cfg: config{PixAPI: pix.URL}, http: pix.Client()}, http.MethodGet, "/api/wallet/accounts/acc-1/cob/tx%201", "")

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ATIVA"`) {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
	if method != http.MethodGet || path != "/api/v2/cob/tx%201" || account != "acc-1" {
		t.Fatalf("request %s %s account %q", method, path, account)
	}
}

func TestPixAnswerReportsAnUnreachableAPI(t *testing.T) {
	pix := httptest.NewServer(http.NotFoundHandler())
	url := pix.URL
	pix.Close()

	rec := serve(&sim{cfg: config{PixAPI: url}, http: &http.Client{}}, http.MethodGet, "/api/wallet/accounts/acc-1/cob/tx1", "")

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
}

func TestCreateCobRejectsANegativeAmountAndAMalformedBody(t *testing.T) {
	s := &sim{cfg: config{PixAPI: "http://unused.invalid"}, http: &http.Client{}}

	for name, body := range map[string]string{"negative": `{"key":"x","amount_cents":-1}`, "malformed": `{`} {
		if rec := serve(s, http.MethodPost, "/api/wallet/accounts/acc-1/cob", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: answer %d %s", name, rec.Code, rec.Body)
		}
	}
}

func TestCobBodyFormatsTheAmountAndOmitsWhatIsEmpty(t *testing.T) {
	body := cobBody(cobInput{Key: "k", AmountCents: 5})

	valor, _ := body["valor"].(map[string]any)
	if valor["original"] != "0.05" || valor["modalidadeAlteracao"] != nil || body["calendario"] != nil || body["solicitacaoPagador"] != nil {
		t.Fatalf("body %v", body)
	}
}
