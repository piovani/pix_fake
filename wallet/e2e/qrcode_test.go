package e2e

import (
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/brcode"
	"pixfake/wallet/internal/seed"
)

const (
	anaEmail   = "ana.souza@example.com"
	brunoPhone = "+5511999990002"
)

func (e env) resolveQR(t *testing.T, payload string) *walletv1.ResolveQRCodeResponse {
	t.Helper()
	res, err := e.payments.ResolveQRCode(ctx(t), &walletv1.ResolveQRCodeRequest{AccountId: seed.AnaID, Payload: payload})
	if err != nil {
		t.Fatalf("ResolveQRCode: %v", err)
	}
	return res
}

func (e env) staticQR(t *testing.T, in *walletv1.CreateStaticQRCodeRequest) string {
	t.Helper()
	res, err := e.payments.CreateStaticQRCode(ctx(t), in)
	if err != nil {
		t.Fatalf("CreateStaticQRCode: %v", err)
	}
	return res.Payload
}

// Ana pays the static QR code of a shop of Carlos, at Banco Alfa: the order goes as QRES with the code's txid.
func TestPayStaticQRCode(t *testing.T) {
	e := setup(t)
	payload, err := brcode.Encode(brcode.Code{
		Key: carlosPhone, AmountCents: 230, TxID: "pedido42", Info: "Cafe e pao", Name: "Padaria do Carlos", City: "RIO DE JANEIRO",
	})
	if err != nil {
		t.Fatal(err)
	}

	r := e.resolveQR(t, payload)
	if r.BookTransfer || r.Payee.Name != "Carlos Mendes" || r.Payee.Participant != "99000002" || r.AmountCents != 230 ||
		r.TxId != "pedido42" || r.Info != "Cafe e pao" {
		t.Fatalf("resolution: %v", r)
	}
	_, err = e.pay(t, r.ResolutionId, 231, "")
	wantCode(t, "an amount other than the code's", err, codes.InvalidArgument)

	p, err := e.pay(t, r.ResolutionId, 230, "")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if p.Initiation != "QRES" || p.TxId != "pedido42" {
		t.Fatalf("payment: %v", p)
	}
	if done := e.waitFinished(t, p.Id, 60*time.Second); done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED {
		t.Fatalf("finished: %v", done)
	}
	if e.spi != "" {
		got := e.mockPayment(t, p.EndToEndId, func(map[string]any) bool { return true })
		if got["initiation"] != "QRES" || got["tx_id"] != "pedido42" || got["payee"].(map[string]any)["key"] != carlosPhone {
			t.Fatalf("the SPI got: %v", got)
		}
	}
}

// Ana shows a static QR code; Carlos, at Banco Alfa, pays it and the wallet records the txid with the payment.
func TestReceiveStaticQRCode(t *testing.T) {
	e := setup(t)
	if e.spi == "" {
		t.Skip("WALLET_E2E_SPI_URL is not set")
	}
	txID := fmt.Sprintf("venda%d", time.Now().UnixNano()%1e9)
	payload := e.staticQR(t, &walletv1.CreateStaticQRCodeRequest{AccountId: seed.AnaID, Key: anaEmail, AmountCents: 310, TxId: txID})
	code, err := brcode.Parse(payload)
	if err != nil || code.Key != anaEmail || code.AmountCents != 310 || code.TxID != txID || code.Name != "Ana Souza" {
		t.Fatalf("code: %+v, %v", code, err)
	}

	// Banco Alfa reads the code as its app would, and sends what it says.
	id := e.bankPays(t, fmt.Sprintf(`{"from":"99000002","to":"99000001","to_account":"00123456","amount":"3.10","key":%q,"initiation":"QRES","tx_id":%q}`,
		code.Key, code.TxID))
	e.mockPayment(t, id, func(p map[string]any) bool { return p["settled_at"] != nil })

	got := e.waitReceived(t, id)
	if got == nil || got.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || got.AmountCents != 310 ||
		got.Initiation != "QRES" || got.TxId != txID {
		t.Fatalf("received payment: %v", got)
	}
}

// Ana pays Bruno's QR code: both are customers of the wallet, so it is a book transfer that keeps the txid.
func TestPayStaticQRCodeOfTheWallet(t *testing.T) {
	e := setup(t)
	payload := e.staticQR(t, &walletv1.CreateStaticQRCodeRequest{AccountId: seed.BrunoID, Key: brunoPhone, TxId: "mesa7"})

	r := e.resolveQR(t, payload)
	if !r.BookTransfer || r.Payee.Name != "Bruno Lima" || r.AmountCents != 0 || r.TxId != "mesa7" {
		t.Fatalf("resolution: %v", r)
	}
	p, err := e.pay(t, r.ResolutionId, 120, "conta da mesa 7")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if p.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || p.Type != walletv1.PaymentType_PAYMENT_TYPE_BOOK_TRANSFER || p.TxId != "mesa7" {
		t.Fatalf("payment: %v", p)
	}
	if in := e.receivedBy(t, seed.BrunoID, p.EndToEndId); in == nil || in.TxId != "mesa7" || in.Initiation != "QRES" {
		t.Fatalf("Bruno's side: %v", in)
	}
}

func TestQRCodeErrors(t *testing.T) {
	e := setup(t)
	dynamic, _ := brcode.Encode(brcode.Code{URL: "pix.example.com/cob/abc", Name: "Carlos Mendes", City: "RIO DE JANEIRO"})

	_, err := e.payments.ResolveQRCode(ctx(t), &walletv1.ResolveQRCodeRequest{AccountId: seed.AnaID, Payload: "not a QR code"})
	wantCode(t, "not a BR Code", err, codes.InvalidArgument)
	_, err = e.payments.ResolveQRCode(ctx(t), &walletv1.ResolveQRCodeRequest{AccountId: seed.AnaID, Payload: dynamic})
	wantCode(t, "a location that cannot be reached", err, codes.Unavailable)
	_, err = e.payments.CreateStaticQRCode(ctx(t), &walletv1.CreateStaticQRCodeRequest{AccountId: seed.AnaID, Key: brunoPhone})
	wantCode(t, "a key of another account", err, codes.InvalidArgument)
	_, err = e.payments.CreateStaticQRCode(ctx(t), &walletv1.CreateStaticQRCodeRequest{AccountId: seed.AnaID, Key: anaEmail, TxId: "has-dash"})
	wantCode(t, "a txid with a dash", err, codes.InvalidArgument)
}
