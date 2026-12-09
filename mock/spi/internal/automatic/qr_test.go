package automatic_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pixfake/mock/spi/internal/automatic"
	"pixfake/mock/spi/internal/charge"
	"pixfake/mock/spi/internal/iso"
	"pixfake/mock/spi/internal/pix"
)

func (e *env) withQR() *charge.Service {
	charges := charge.New(e.store, e.store, pix.DefaultParticipants(), "http://localhost:8081")
	e.auto.WithQR(charges)
	return charges
}

func qrInput() automatic.QRInput {
	return automatic.QRInput{
		Participant: beta, Account: mercadinho, FirstDate: "2026-12-10", FloorCents: 500, Contract: "C-QR",
		Description: "Plano mensal", Retries: true, DebtorName: "Carlos Mendes", DebtorTaxID: "39053344705",
	}
}

// payload reads the recurrence at its location, as the payer's PSP would (the signature is the wallet's to check).
func (e *env) payload(r automatic.Recurrence) map[string]any {
	e.t.Helper()
	srv := httptest.NewServer(e.auto.Public(http.NotFoundHandler()))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/qr/v2/" + r.Participant + "/rec/" + r.Token)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	parts := strings.Split(string(body), ".")
	if resp.Header.Get("Content-Type") != "application/jose" || len(parts) != 3 {
		e.t.Fatalf("location: %d %s", resp.StatusCode, body)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	var p map[string]any
	if err != nil || json.Unmarshal(raw, &p) != nil {
		e.t.Fatalf("payload: %v", err)
	}
	return p
}

// confirmQR is the wallet telling that Ana authorized r by the journey; it returns the bank's answer.
func (e *env) confirmQR(r automatic.Recurrence, journey, requestID string) iso.MandateAcceptance {
	e.t.Helper()
	var m iso.Mandate
	m.MndtID, m.MndtReqID, m.TrckgInd = r.ID, requestID, "false"
	m.Ocrncs.SeqTp, m.Ocrncs.Frqcy.Tp, m.Ocrncs.FrstColltnDt = "RCUR", r.Frequency, r.FirstDate
	m.SetCreditor(r.CreditorName, r.CreditorTaxID, r.Participant)
	m.SetDebtor(ana, wallet, "0001", anaAccount)
	m.Dbtr.PstlAdr = &struct {
		TwnNm string `xml:"TwnNm"`
	}{TwnNm: "3550308"}
	m.SetUltimateDebtor(r.DebtorName, r.DebtorTaxID)
	m.RfrdDoc.Nb = r.Contract
	e.send(iso.NewPain012(wallet, pix.SPIISPB, walletMsgID(), at(), wallet,
		iso.Accepted(m, iso.NewSupplement(iso.MandateConfirmed, "CRTN", at(), "UPDT", at(), journey, at()))).Marshal())
	back, err := iso.ParsePain012(e.next())
	if err != nil {
		e.t.Fatal(err)
	}
	got := back.Reports()[0]
	if got.OrgnlMndt.OrgnlMndt.MndtRef != requestID || got.OrgnlMndt.OrgnlMndt.DbtrAgt.ISPB() != wallet {
		e.t.Fatalf("answer = %+v", got)
	}
	return got
}

func is(n string) string { return "IS" + wallet + "20261210confirmqr0" + n }

func TestQRJourney2(t *testing.T) {
	e := newEnv(t)
	e.withQR()
	ctx := context.Background()
	r, code, err := e.auto.CreateQRRecurrence(ctx, qrInput())
	if err != nil {
		t.Fatal(err)
	}
	e.nothing()
	if r.Journey != automatic.JourneyAuthorize || r.Status != automatic.Offered || !strings.HasPrefix(code, "00020126180014br.gov.bcb.pix52040000") ||
		!strings.Contains(code, "localhost:8081/qr/v2/"+beta+"/rec/"+r.Token) {
		t.Fatalf("offer: %+v\n%s", r, code)
	}
	p := e.payload(r)
	if p["idRec"] != r.ID || p["politicaRetentativa"] != "PERMITE_3R_7D" || len(p["atualizacao"].([]any)) != 1 {
		t.Fatalf("payload = %v", p)
	}

	if got := e.confirmQR(r, "AUT1", is("1")); got.Reason() != "CH16" {
		t.Fatalf("another journey: %+v", got)
	}
	got := e.confirmQR(r, "AUT2", is("2"))
	if got.Status() != iso.MandateConfirmed || got.SplmtryData.At("AUT2") == "" || got.OrgnlMndt.OrgnlMndt.UltmtDbtr == nil {
		t.Fatalf("confirmation: %+v", got)
	}
	stored := e.recurrence(r.ID)
	if stored.Status != automatic.Approved || stored.PayerTaxID != ana || stored.PayerISPB != wallet || stored.PayerCity != "3550308" {
		t.Fatalf("approved: %+v", stored)
	}
	if again := e.confirmQR(r, "AUT2", is("2")); again.Status() != iso.MandateConfirmed {
		t.Fatalf("repeated: %+v", again)
	}
	if other := e.confirmQR(r, "AUT2", is("3")); other.Reason() != "AP07" {
		t.Fatalf("a second payer: %+v", other)
	}
	if u := e.payload(r)["atualizacao"].([]any); u[1].(map[string]any)["status"] != "APROVADA" {
		t.Fatalf("atualizacao = %v", u)
	}
	// its charges go to whoever authorized
	if _, err := e.auto.SendInstruction(ctx, automatic.InstructionInput{MandateID: r.ID, Date: "2026-12-10", AmountCents: 600}); err != nil {
		t.Fatal(err)
	}
	if req, err := iso.ParsePain013(e.next()); err != nil || req.Instructions()[0].DbtrAgt.ISPB() != wallet {
		t.Fatalf("pain.013: %v", err)
	}
}

func TestQRJourney3NeedsThePayment(t *testing.T) {
	e := newEnv(t)
	charges := e.withQR()
	ctx := context.Background()
	c, _, err := charges.Create(ctx, charge.Input{Participant: beta, Account: mercadinho, Key: cnpj, AmountCents: 1000})
	if err != nil {
		t.Fatal(err)
	}
	in := qrInput()
	in.ChargeTxID = c.TxID
	r, code, err := e.auto.CreateQRRecurrence(ctx, in)
	if err != nil || r.Journey != automatic.JourneyPayAndAccept || !strings.Contains(code, "/cob/"+c.Token) {
		t.Fatalf("offer: %+v, %v\n%s", r, err, code)
	}
	if got := e.confirmQR(r, "AUT3", is("1")); got.Reason() != "AP08" {
		t.Fatalf("not paid: %+v", got)
	}
	endToEnd := "E" + wallet + "202612101300abcdefghijk"
	if ok, err := e.store.ReserveCharge(ctx, beta, c.TxID, endToEnd); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := e.store.ConcludeCharge(ctx, beta, c.TxID, endToEnd, now); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if got := e.confirmQR(r, "AUT3", is("2")); got.Status() != iso.MandateConfirmed {
		t.Fatalf("paid: %+v", got)
	}
}

func TestQRJourney4AndOffers(t *testing.T) {
	e := newEnv(t)
	e.withQR()
	ctx := context.Background()
	in := qrInput()
	in.Key, in.KeyAmountCents = cnpj, 1990
	r, code, err := e.auto.CreateQRRecurrence(ctx, in)
	if err != nil || r.Journey != automatic.JourneyPayThenOffer || !strings.Contains(code, "0114"+cnpj) || !strings.Contains(code, "540519.90") {
		t.Fatalf("offer: %+v, %v\n%s", r, err, code)
	}
	// withdrawn before anyone took it: nobody to tell
	if got, err := e.auto.CancelRecurrence(ctx, r.ID); err != nil || got.Status != automatic.Cancelled {
		t.Fatalf("cancel: %+v, %v", got, err)
	}
	e.nothing()
	if got := e.confirmQR(r, "AUT4", is("1")); got.Reason() != "AP07" {
		t.Fatalf("cancelled: %+v", got)
	}

	late := qrInput()
	late.Expiration = time.Minute
	r, _, err = e.auto.CreateQRRecurrence(ctx, late)
	if err != nil {
		t.Fatal(err)
	}
	e.auto.SetClock(func() time.Time { return now.Add(time.Hour) })
	if u := e.payload(r)["atualizacao"].([]any); u[1].(map[string]any)["status"] != "EXPIRADA" {
		t.Fatalf("atualizacao = %v", u)
	}

	for name, change := range map[string]func(*automatic.QRInput){
		"no debtor":      func(in *automatic.QRInput) { in.DebtorName = "" },
		"no such charge": func(in *automatic.QRInput) { in.ChargeTxID = "abcdefghijklmnopqrstuvwxyz99" },
		"both payments":  func(in *automatic.QRInput) { in.ChargeTxID, in.Key = "x", cnpj },
		"not simulated":  func(in *automatic.QRInput) { in.Participant = wallet },
	} {
		bad := qrInput()
		change(&bad)
		if _, _, err := e.auto.CreateQRRecurrence(ctx, bad); !errors.Is(err, automatic.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestQRControl(t *testing.T) {
	e := newEnv(t)
	e.withQR()
	srv := httptest.NewServer(e.auto.Control())
	defer srv.Close()
	body, _ := json.Marshal(map[string]any{
		"participant": beta, "account": mercadinho, "firstDate": "2026-12-10", "amount": "9.90", "debtorName": "Ana Souza",
		"debtorTaxId": ana,
	})
	resp, err := http.Post(srv.URL+"/mock/automatic/qr-recurrences", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var v struct {
		ID, Status, Payload, Location string
		Journey                       int
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("%d, %v", resp.StatusCode, err)
	}
	if v.Status != automatic.Offered || v.Journey != 2 || v.Payload == "" || !strings.Contains(v.Payload, v.Location) {
		t.Fatalf("view = %+v", v)
	}
}
