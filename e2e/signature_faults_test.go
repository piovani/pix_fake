package e2e

import (
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pixfake/e2e/internal/xmldsig"
)

// faultyClient signs as a participant, then breaks the message in one way.
func faultyMessage(t *testing.T, dir, name string, layout xmldsig.Layout, doc, fault string) string {
	t.Helper()
	if fault == "removed" {
		return doc
	}
	signer := name
	if fault == "wrong signer" {
		signer = "beta"
	}
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "certs", signer+"-pia.pem"), filepath.Join(dir, "keys", signer+"-pia.key"))
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	out, err := xmldsig.Sign([]byte(doc), layout, pair.PrivateKey.(*rsa.PrivateKey), cert)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	switch fault {
	case "digest altered":
		at := strings.Index(s, "<ds:DigestValue>") + len("<ds:DigestValue>")
		c := "A"
		if s[at] == 'A' {
			c = "B"
		}
		s = s[:at] + c + s[at+1:]
	case "content changed":
		before := "</Document>"
		if !layout.SPI {
			before = "<ds:Signature"
		}
		s = strings.Replace(s, before, " "+before, 1)
	}
	return s
}

var faults = []string{"removed", "digest altered", "content changed", "wrong signer"}

func presigned(t *testing.T, url, ispb, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	req.Header.Set("X-Participant-ISPB", ispb)
	req.Header.Set("X-E2E-Presigned", "yes")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp, string(out)
}

func TestSignatureFaultsSentToTheMocks(t *testing.T) {
	dir := os.Getenv("E2E_PKI_DIR")
	if dir == "" {
		t.Skip("signatures are checked with PKI_MODE=on")
	}
	e := newEnv(t)
	const sender = "99000001"

	for _, fault := range faults {
		t.Run("DICT "+fault, func(t *testing.T) {
			body := faultyMessage(t, dir, "wallet", xmldsig.DICT,
				"<DeleteEntryRequest><Key>nobody@example.com</Key><Participant>"+sender+"</Participant><Reason>USER_REQUESTED</Reason></DeleteEntryRequest>", fault)

			resp, out := presigned(t, e.dictURL+"/api/v2/entries/nobody@example.com/delete", sender, body)

			if resp.StatusCode != http.StatusBadRequest || !strings.Contains(out, "RequestSignatureInvalid") {
				t.Fatalf("%d %s", resp.StatusCode, out)
			}
		})
		t.Run("SPI "+fault, func(t *testing.T) {
			doc := "<Envelope>" + header(sender, "00038166", "M"+strings.ReplaceAll(fault, " ", ""), "pacs.008.spi.1.15") + "<Document><A>1</A></Document></Envelope>"

			resp, out := presigned(t, e.spiURL+"/api/v1/in/"+sender+"/msgs", sender, faultyMessage(t, dir, "wallet", xmldsig.SPI, doc, fault))

			// the ICOM accepts the message first and answers with an admi.002 that cites it
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("%d %s", resp.StatusCode, out)
			}
			id := resp.Header.Get("PI-ResourceId")
			e.waitFor(sender, "an admi.002 about "+id, func(m message) bool {
				return strings.HasPrefix(m.kind, "admi.002") && strings.Contains(string(m.body), id)
			})
		})
	}
}

func TestSignatureFaultsOfTheMocksAreCaughtByTheClient(t *testing.T) {
	dir := os.Getenv("E2E_PKI_DIR")
	if dir == "" {
		t.Skip("signatures are checked with PKI_MODE=on")
	}
	e := newEnv(t)
	raw, err := os.ReadFile(filepath.Join(dir, "certs", "bc-sign.pem"))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(raw)
	bacen, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	verify := func() error {
		resp, err := http.Get(e.dictURL + "/api/v2/refunds?Participant=99000001&ParticipantRole=CONTESTED")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		_, err = xmldsig.Verify(body, xmldsig.DICT, func(issuer string, serial *big.Int) (*x509.Certificate, bool) {
			return bacen, issuer == xmldsig.IssuerName(bacen) && serial.Cmp(bacen.SerialNumber) == 0
		})
		return err
	}
	control := func(method, body string) {
		req, err := http.NewRequest(method, e.dictURL+"/mock/signing-faults", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("%s signing-faults: %d", method, resp.StatusCode)
		}
	}
	defer control(http.MethodDelete, "")

	for _, fault := range []string{"unsigned", "digest", "content", "signer", "expired"} {
		control(http.MethodPost, `{"fault":"`+fault+`","count":1}`)
		if err := verify(); err == nil {
			t.Errorf("%s: the answer verified", fault)
		}
		if err := verify(); err != nil {
			t.Fatalf("after %s: %v", fault, err)
		}
	}
}
