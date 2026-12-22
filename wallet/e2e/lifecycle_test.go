package e2e

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	walletv1 "pixfake/wallet/gen/wallet/v1"
)

// The certificate life cycle of phase 32.11. The wallet signs with the copy of its CERTPIA in WALLET_E2E_CERTS, which
// each scenario replaces by a certificate of its own; that one is what gets expired or revoked, so the ones the rest of
// the suite uses are never touched. The CERTPIA is the one deactivated because the SPI checks it on every message.
type lifecycle struct {
	env
	tool, dir, certs, sta string
}

func needLifecycle(t *testing.T) lifecycle {
	t.Helper()
	l := lifecycle{tool: os.Getenv("WALLET_E2E_PKI_TOOL"), dir: os.Getenv("E2E_PKI_DIR"),
		certs: os.Getenv("WALLET_E2E_CERTS"), sta: os.Getenv("WALLET_E2E_STA_URL")}
	if !pkiOn() || l.tool == "" || l.certs == "" || l.sta == "" {
		t.Skip("the certificate scenarios need PKI_MODE=on (make e2e)")
	}
	l.env = setup(t)
	files := map[string][]byte{}
	for _, name := range []string{"wallet-pia.pem", "wallet-pia.key"} {
		raw, err := os.ReadFile(filepath.Join(l.certs, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = raw
	}
	t.Cleanup(func() {
		for name, raw := range files {
			_ = os.WriteFile(filepath.Join(l.certs, name), raw, 0o600)
		}
	})
	return l
}

func (l lifecycle) pki(t *testing.T, args ...string) {
	t.Helper()
	out, err := exec.Command(l.tool, append(args, "--dir", l.dir)...).CombinedOutput()
	if err != nil {
		t.Fatalf("pki %v: %v\n%s", args, err, out)
	}
}

type issued struct {
	name, serial string
	pem          []byte
}

func (l lifecycle) issue(t *testing.T, extra ...string) issued {
	t.Helper()
	name := "lc-" + strings.ToLower(uniqueTxID("cert"))[4:20]
	l.pki(t, append([]string{"issue", "--name", name, "--type", "pia", "--ispb", walletISPB, "--sisbacen", "1",
		"--env", "t", "--legal-name", "Wallet"}, extra...)...)
	raw, err := os.ReadFile(filepath.Join(l.dir, "certs", name+".pem"))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(raw)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return issued{name: name, serial: cert.SerialNumber.Text(16), pem: raw}
}

func (l lifecycle) call(t *testing.T, method, url, token string, body []byte) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx(t), method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

func (l lifecycle) upload(t *testing.T, code string, c issued) int {
	t.Helper()
	status, _ := l.call(t, http.MethodPost, l.sta+"/api/v1/sta/files/"+code, "", c.pem)
	return status
}

// install puts the pair in the files the wallet signs with.
func (l lifecycle) install(t *testing.T, c issued) {
	t.Helper()
	key, err := os.ReadFile(filepath.Join(l.dir, "keys", c.name+".key"))
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{"wallet-pia.pem": c.pem, "wallet-pia.key": key} {
		if err := os.WriteFile(filepath.Join(l.certs, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// activated gives the STA's sweep and the mocks' lists, read at most once a second, time to see a new certificate.
func activated() { time.Sleep(2 * time.Second) }

func (l lifecycle) newActive(t *testing.T, extra ...string) issued {
	t.Helper()
	c := l.issue(t, extra...)
	if status := l.upload(t, "CPIA", c); status != http.StatusOK {
		t.Fatalf("upload: %d", status)
	}
	activated()
	l.install(t, c)
	return c
}

func (l lifecycle) send(t *testing.T) *walletv1.Payment {
	t.Helper()
	p, err := l.pay(t, l.resolve(t, carlosPhone).ResolutionId, 3, "lifecycle")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	return p
}

func (l lifecycle) paysNow(t *testing.T) {
	t.Helper()
	p := l.send(t)
	if done := l.waitFinished(t, p.Id, 30*time.Second); done.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED {
		t.Fatalf("the payment ended %v %s", done.Status, done.RejectCode)
	}
}

// refused waits for the lists to be read again and for the STA's sweep, then checks that a payment does not settle.
func (l lifecycle) refused(t *testing.T) {
	t.Helper()
	time.Sleep(4 * time.Second)
	p := l.send(t)
	for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		res, err := l.payments.GetPayment(ctx(t), &walletv1.GetPaymentRequest{PaymentId: p.Id})
		if err != nil {
			t.Fatal(err)
		}
		if res.Payment.Status == walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED {
			t.Fatal("a payment signed with a deactivated certificate settled")
		}
	}
}

func TestLifecycleRotationWithBothActive(t *testing.T) {
	l := needLifecycle(t)
	old := l.newActive(t)
	l.paysNow(t)
	l.newActive(t)
	l.paysNow(t)
	l.install(t, old) // the old one is still active
	l.paysNow(t)
}

func TestLifecycleDeactivatedADayBeforeExpiry(t *testing.T) {
	l := needLifecycle(t)
	l.newActive(t, "--not-after", time.Now().Add(24*time.Hour+15*time.Second).UTC().Format(time.RFC3339))
	l.paysNow(t)
	time.Sleep(16 * time.Second)
	l.refused(t)
	l.newActive(t)
	l.paysNow(t)
}

func TestLifecycleRevokedByTheCRL(t *testing.T) {
	l := needLifecycle(t)
	c := l.newActive(t)
	l.paysNow(t)
	l.pki(t, "revoke", "--serial", c.serial)
	l.pki(t, "crl")
	crl, err := os.ReadFile(filepath.Join(l.dir, "crl.pem"))
	if err != nil {
		t.Fatal(err)
	}
	if status, body := l.call(t, http.MethodPut, l.sta+"/mock/crl", "", crl); status != http.StatusNoContent {
		t.Fatalf("CRL: %d %s", status, body)
	}
	l.refused(t)
	l.newActive(t)
	l.paysNow(t)
}

func TestLifecycleDeactivationProposalApprovedByAnotherOperator(t *testing.T) {
	l := needLifecycle(t)
	c := l.newActive(t)
	l.paysNow(t)
	status, body := l.call(t, http.MethodPost, l.sta+"/spbweb/api/v1/certificates/"+c.serial+"/deactivation-proposals",
		"dev-proponent", []byte(`{"justification":"key lost"}`))
	var proposal struct {
		ID json.Number `json:"id"`
	}
	if status != http.StatusCreated || json.Unmarshal(body, &proposal) != nil {
		t.Fatalf("propose: %d %s", status, body)
	}
	status, body = l.call(t, http.MethodPost, l.sta+"/spbweb/api/v1/deactivation-proposals/"+proposal.ID.String()+"/approve",
		"dev-confirmacao", []byte(`{}`))
	if status != http.StatusOK {
		t.Fatalf("approve: %d %s", status, body)
	}
	l.refused(t)
	l.newActive(t)
	l.paysNow(t)
}

func TestLifecycleUploadedWithTheWrongPurpose(t *testing.T) {
	l := needLifecycle(t)
	c := l.issue(t)
	if status := l.upload(t, "CPIC", c); status != http.StatusUnprocessableEntity {
		t.Fatalf("a CERTPIA uploaded as CPIC: %d", status)
	}
	l.install(t, c)
	l.refused(t) // never accepted, so it signs for nobody
	if status := l.upload(t, "CPIA", c); status != http.StatusOK {
		t.Fatalf("upload: %d", status)
	}
	activated()
	l.paysNow(t)
}

func TestLifecycleBacenRollsOutANewSigningCertificate(t *testing.T) {
	l := needLifecycle(t)
	raw, err := os.ReadFile(filepath.Join(l.dir, "certs", "bc-sign-next.pem"))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(raw)
	next, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	notice, _ := json.Marshal(map[string]any{"serial": next.SerialNumber.Text(16), "message": "new certificate",
		"effectiveAt": time.Now().Add(3 * time.Second)})
	if status, body := l.call(t, http.MethodPost, l.sta+"/mock/notices", "", notice); status != http.StatusCreated {
		t.Fatalf("notice: %d %s", status, body)
	}
	time.Sleep(4 * time.Second)
	share := func(url, percent string) {
		if status, body := l.call(t, http.MethodPut, url+"/mock/signing", "", []byte(`{"nextPercent":`+percent+`}`)); status != http.StatusOK {
			t.Fatalf("share %s at %s: %d %s", percent, url, status, body)
		}
	}
	mocks := []string{os.Getenv("WALLET_E2E_DICT_ADMIN_URL"), os.Getenv("WALLET_E2E_SPI_ADMIN_URL")}
	t.Cleanup(func() {
		for _, m := range mocks {
			share(m, "0")
		}
	})
	// half and then all: the wallet accepts both certificates
	for _, percent := range []string{"50", "100"} {
		for _, m := range mocks {
			share(m, percent)
		}
		l.paysNow(t)
		l.paysNow(t)
	}
}
