package openfinance

import (
	"context"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pix"
)

type payee pix.AccountType

func (p payee) GetEntry(context.Context, pix.GetEntryParams) (pix.Entry, error) {
	var e pix.Entry
	e.Owner.Name, e.Owner.TaxIDNumber = "Mercadinho do Zé ME", "45678912000155"
	e.Account.Participant, e.Account.Branch, e.Account.AccountNumber, e.Account.AccountType = "99000003", "0001", "00678901", pix.AccountType(p)
	return e, nil
}

// The client against the real mock/openfinance: make run there, then WALLET_TEST_OPENFINANCE_URL=http://localhost:8084.
func TestLiveHolder(t *testing.T) {
	base := os.Getenv("WALLET_TEST_OPENFINANCE_URL")
	if base == "" {
		t.Skip("WALLET_TEST_OPENFINANCE_URL is not set")
	}
	ctx := context.Background()
	control := func(path, body string) {
		t.Helper()
		res, err := http.Post(base+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if out, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusOK {
			t.Fatalf("POST %s = %d %s", path, res.StatusCode, out)
		}
	}
	client := NewClient(base+"/open-banking/payments/v4", "dev-initiator", "99000001000191", DefaultHTTP())
	a := accounts{"ana": {ID: "ana", HolderName: "Ana Souza", TaxID: "52998224725", Status: ledger.Active}}
	for n, kind := range []pix.AccountType{pix.AccountChecking, pix.AccountPayment, pix.AccountSavings} {
		t.Run(string(kind), func(t *testing.T) {
			s := New(a, keys{}, payee(kind), client, &memory{}, "99000001")
			in := CreateInput{AccountID: "ana", RequestID: "r" + strconv.Itoa(n) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36),
				Key: "+5531999990004", AmountCents: 1234, Description: "compras"}
			i, err := s.Create(ctx, in)
			if err != nil || i.ConsentStatus != "AWAITING_AUTHORISATION" {
				t.Fatalf("Create = %+v, %v", i, err)
			}
			control("/mock/consents/authorise", `{"consentId":"`+i.ConsentID+`"}`)
			paid, err := s.Submit(ctx, "ana", i.ID, 1234)
			if err != nil || paid.PaymentStatus != "RCVD" {
				t.Fatalf("Submit = %+v, %v", paid, err)
			}
			again, err := client.CreatePayment(ctx, i)
			if err != nil || again.ID != paid.PaymentID {
				t.Fatalf("repeated CreatePayment = %+v, %v; want %s", again, err, paid.PaymentID)
			}
			control("/mock/payments/status", `{"paymentId":"`+paid.PaymentID+`","status":"ACSC"}`)
			if got, err := s.Get(ctx, "ana", i.ID); err != nil || got.PaymentStatus != "ACSC" {
				t.Fatalf("Get = %+v, %v", got, err)
			}
		})
	}
}
