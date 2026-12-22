package e2e

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/seed"
)

// Whatever stops halfway, the same questions at the end: was the money settled or given back, was the customer debited
// exactly once, and does the ledger add up.

// ctl kills or starts one of the wallet's processes (scripts/e2e.sh writes the command).
func ctl(t *testing.T, action, process string) {
	t.Helper()
	cmd := exec.Command(os.Getenv("WALLET_E2E_CTL"), action, process) //nolint:gosec // the test run's own script
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s %s: %v", action, process, err)
	}
}

func needCTL(t *testing.T) env {
	t.Helper()
	if os.Getenv("WALLET_E2E_CTL") == "" || os.Getenv("WALLET_E2E_BIN") == "" {
		t.Skip("WALLET_E2E_CTL and WALLET_E2E_BIN are not set")
	}
	e := needSPI(t)
	e.clearSPIFaults(t)
	t.Cleanup(func() { e.clearSPIFaults(t) })
	return e
}

// send pays 100 centavos from Ana to Carlos, at Banco Alfa, and returns the payment with the balance before it.
func (e env) send(t *testing.T) (*walletv1.Payment, int64) {
	t.Helper()
	before := e.balance(t).GetAvailableCents()
	p, err := e.pay(t, e.resolve(t, carlosPhone).GetResolutionId(), 100, "chaos")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	return p, before
}

// settledOnce waits for the payment to settle and checks that it left the account once.
func (e env) settledOnce(t *testing.T, p *walletv1.Payment, before int64) {
	t.Helper()
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(300 * time.Millisecond) {
		res, err := e.payments.GetPayment(ctx(t), &walletv1.GetPaymentRequest{PaymentId: p.GetId()}, grpc.WaitForReady(true))
		if err != nil {
			t.Fatalf("GetPayment: %v", err)
		}
		if res.GetPayment().GetStatus() == walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not settled: %v", res.GetPayment())
		}
	}
	if b := e.balance(t); b.GetAvailableCents() != before-100 {
		t.Errorf("available = %d, want %d", b.GetAvailableCents(), before-100)
	}
	e.balanceAddsUp(t)
}

func (e env) balanceAddsUp(t *testing.T) {
	t.Helper()
	out, err := exec.Command(filepath.Join(os.Getenv("WALLET_E2E_BIN"), "wallet-reports"), "balance-check").CombinedOutput() //nolint:gosec
	if err != nil {
		t.Errorf("balance check: %v\n%s", err, out)
	}
}

func TestChaosSPIDownWhenSending(t *testing.T) {
	e := needCTL(t)
	e.failSPI(t, http.MethodPost, "/api/v1/in/", http.StatusServiceUnavailable, 0)
	p, before := e.send(t)
	if p.GetStatus() != walletv1.PaymentStatus_PAYMENT_STATUS_PENDING {
		t.Fatalf("status = %v", p.GetStatus())
	}
	e.clearSPIFaults(t)
	e.settledOnce(t, p, before)
}

func TestChaosAPIKilledBeforeTheMessageLeaves(t *testing.T) {
	e := needCTL(t)
	e.failSPI(t, http.MethodPost, "/api/v1/in/", http.StatusServiceUnavailable, 0)
	p, before := e.send(t)
	ctl(t, "kill", "worker")
	ctl(t, "kill", "api")
	e.clearSPIFaults(t)
	ctl(t, "start", "api")
	ctl(t, "start", "worker")
	e.settledOnce(t, p, before)
}

func TestChaosAnswerArrivesWhileTheWalletIsDown(t *testing.T) {
	e := needCTL(t)
	ctl(t, "kill", "worker")
	t.Cleanup(func() { ctl(t, "stop", "worker"); ctl(t, "start", "worker") })
	p, before := e.send(t)
	ctl(t, "kill", "api")
	ctl(t, "start", "api")
	ctl(t, "start", "worker") // the SPI kept its answer
	e.settledOnce(t, p, before)
}

func TestChaosDICTDown(t *testing.T) {
	e := needCTL(t)
	key := uniqueEmail(t)
	id := requestID(t)

	e.failNext(t, http.MethodPost, "/api/v2/entries", http.StatusServiceUnavailable)
	if _, err := e.register(t, seed.AnaID, walletv1.KeyType_KEY_TYPE_EMAIL, key, id); status.Code(err) != codes.Unavailable {
		t.Fatalf("registering with the DICT down: %v", err)
	}
	if _, err := e.register(t, seed.AnaID, walletv1.KeyType_KEY_TYPE_EMAIL, key, id); err != nil {
		t.Fatalf("registering again: %v", err)
	}
	t.Cleanup(func() { _, _ = e.keys.RemoveKey(ctx(t), &walletv1.RemoveKeyRequest{AccountId: seed.AnaID, Key: key}) })

	other := uniqueEmail(t)
	if _, err := e.bank.CreateEntry(ctx(t), pix.Entry{Key: other, KeyType: pix.KeyEmail, Account: alfaAccount, Owner: alfaOwner("39053344705")},
		requestID(t)); err != nil {
		t.Fatal(err)
	}
	e.failNext(t, http.MethodGet, "/api/v2/entries/", http.StatusServiceUnavailable)
	_, err := e.payments.ResolveKey(ctx(t), &walletv1.ResolveKeyRequest{AccountId: seed.AnaID, Key: other})
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("resolving with the DICT down: %v", err)
	}
	e.resolve(t, other)
	e.balanceAddsUp(t)
}
