package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/seed"
)

func wantRefused(t *testing.T, what string, err error, code codes.Code) {
	t.Helper()
	if status.Code(err) != code {
		t.Errorf("%s: error = %v; want %v", what, err, code)
	}
}

func TestAConnectionWithoutACertificateIsRefused(t *testing.T) {
	needMTLS(t)
	e := setup(t)
	balance := func(who string) error {
		conn := dialWallet(t, who)
		_, err := walletv1.NewAccountServiceClient(conn).GetBalance(ctx(t), &walletv1.GetBalanceRequest{AccountId: seed.AnaID})
		return err
	}

	if err := balance(""); err == nil {
		t.Error("gRPC with TLS and no client certificate answered")
	}
	if _, err := walletv1.NewAccountServiceClient(dialPlain(t)).GetBalance(ctx(t), &walletv1.GetBalanceRequest{AccountId: seed.AnaID}); err == nil {
		t.Error("gRPC in plain text answered")
	}
	if e.pixAPI != "" {
		anon := e
		anon.http = httpClient(t, "")
		req, _ := http.NewRequestWithContext(ctx(t), http.MethodGet, e.pixAPI+"/api/v2/cob/"+uniqueTxID("anon"), nil)
		req.Header.Set("X-Account-Id", seed.AnaID)
		if resp, err := anon.http.Do(req); err == nil {
			resp.Body.Close()
			t.Errorf("the API Pix answered %d to a client with no certificate", resp.StatusCode)
		}
	}
}

// The wallet's own server certificate has the wrong purpose for a client: the chain is right and the call is still refused.
func TestACertificateOfAnotherPurposeIsRefused(t *testing.T) {
	needMTLS(t)
	dir := os.Getenv("WALLET_E2E_CERT_DIR")
	if _, err := os.Stat(filepath.Join(dir, "wallet-api-server-chain.pem")); err != nil {
		t.Skipf("no server certificate to misuse: %v", err)
	}
	conn := dialWallet(t, "wallet-api-server")

	_, err := walletv1.NewAccountServiceClient(conn).GetBalance(ctx(t), &walletv1.GetBalanceRequest{AccountId: seed.AnaID})

	if err == nil {
		t.Fatal("a server certificate was accepted as a client certificate")
	}
}

func TestACustomerActsOnlyOnItsAccounts(t *testing.T) {
	e := setup(t)
	ana, bruno := e.asCustomer(t, "ana"), e.asCustomer(t, "bruno")
	balance := func(c env, account string) error {
		_, err := c.accounts.GetBalance(ctx(t), &walletv1.GetBalanceRequest{AccountId: account})
		return err
	}

	if err := balance(ana, seed.AnaID); err != nil {
		t.Errorf("Ana on her account: %v", err)
	}
	if err := balance(ana, seed.ConjuntaID); err != nil {
		t.Errorf("Ana on the joint account: %v", err)
	}
	if err := balance(bruno, seed.ConjuntaID); err != nil {
		t.Errorf("Bruno on the joint account: %v", err)
	}
	wantRefused(t, "Bruno on Ana's account", balance(bruno, seed.AnaID), codes.PermissionDenied)
	wantRefused(t, "Ana on Bruno's account", balance(ana, seed.BrunoID), codes.PermissionDenied)
	wantRefused(t, "Ana on an account that does not exist", balance(ana, "0a1b2c3d-ffff-4000-8000-00000000ffff"), codes.PermissionDenied)
}

func TestTheHeaderChangesNothingOverMTLS(t *testing.T) {
	e := setup(t)
	bruno := e.asCustomer(t, "bruno")
	asAna := metadata.AppendToOutgoingContext(ctx(t), "x-customer-id", seed.AnaID)

	_, err := bruno.accounts.GetBalance(asAna, &walletv1.GetBalanceRequest{AccountId: seed.AnaID})

	wantRefused(t, "Bruno's certificate with Ana's x-customer-id", err, codes.PermissionDenied)
}

func TestAnOperatorReachesAnyAccount(t *testing.T) {
	needMTLS(t)
	e := setup(t)

	for _, id := range []string{seed.AnaID, seed.BrunoID, seed.PadariaID, seed.ConjuntaID} {
		if _, err := e.accounts.GetBalance(ctx(t), &walletv1.GetBalanceRequest{AccountId: id}); err != nil {
			t.Errorf("the operator on %s: %v", id, err)
		}
	}
}

func TestTheAPIPixActsOnlyForTheAccountsOfTheCertificate(t *testing.T) {
	needMTLS(t)
	e := setup(t)
	if e.pixAPI == "" {
		t.Skip("WALLET_E2E_PIX_API_URL is not set")
	}
	ana := e.asCustomer(t, "ana")
	path := "/api/v2/cob/" + uniqueTxID("a5")

	if st := ana.pixAPIDo(t, http.MethodGet, path, seed.BrunoID, "", nil); st != http.StatusForbidden {
		t.Errorf("Ana's certificate naming Bruno's account: %d; want 403", st)
	}
	if st := ana.pixAPIDo(t, http.MethodGet, path, seed.AnaID, "", nil); st != http.StatusNotFound {
		t.Errorf("Ana's certificate on her own account, a charge that does not exist: %d; want 404", st)
	}
	if st := e.pixAPIDo(t, http.MethodGet, path, seed.BrunoID, "", nil); st != http.StatusNotFound {
		t.Errorf("the operator on Bruno's account: %d; want 404 (it reaches the account)", st)
	}
}
