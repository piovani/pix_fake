package openfinance

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pix"
)

type accounts map[string]ledger.Account

func (a accounts) Account(_ context.Context, id string) (ledger.Account, error) {
	v, ok := a[id]
	if !ok {
		return v, ledger.ErrAccountNotFound
	}
	return v, nil
}

type keys map[string]string

func (k keys) AccountOf(_ context.Context, key string) (string, bool, error) {
	id, ok := k[key]
	return id, ok, nil
}

type dict struct{ asked *pix.GetEntryParams }

func (d dict) GetEntry(_ context.Context, p pix.GetEntryParams) (pix.Entry, error) {
	*d.asked = p
	var e pix.Entry
	e.Owner.Name, e.Owner.TaxIDNumber = "Carla Dias", "12345678909"
	e.Account.Participant, e.Account.Branch, e.Account.AccountNumber, e.Account.AccountType = "99000003", "0001", "7", pix.AccountChecking
	return e, nil
}

type memory struct{ list []Initiation }

func (m *memory) Insert(_ context.Context, i Initiation) (Initiation, error) {
	i.ID = strconv.Itoa(len(m.list) + 1)
	m.list = append(m.list, i)
	return i, nil
}

func (m *memory) find(match func(Initiation) bool) (Initiation, error) {
	for _, i := range m.list {
		if match(i) {
			return i, nil
		}
	}
	return Initiation{}, ErrNotFound
}

func (m *memory) Get(_ context.Context, account, id string) (Initiation, error) {
	return m.find(func(i Initiation) bool { return i.AccountID == account && i.ID == id })
}

func (m *memory) ByRequest(_ context.Context, account, request string) (Initiation, error) {
	return m.find(func(i Initiation) bool { return i.AccountID == account && i.RequestID == request })
}

func (m *memory) ByAccount(context.Context, string) ([]Initiation, error) { return m.list, nil }

func (m *memory) Save(_ context.Context, i Initiation) error {
	for n := range m.list {
		if m.list[n].ID == i.ID {
			m.list[n] = i
		}
	}
	return nil
}

// holder is a Payments API that checks what the wallet sends.
type holder struct {
	t       *testing.T
	status  string // of the consent
	payment string
	lose    bool   // the next payment is made and its answer lost
	refuse  string // the code every payment is refused with
	spend   bool   // a refusal consumes the consent
	bodies  []string
	keys    []string
}

func (h *holder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	bearer := "Bearer token"
	if r.URL.Path == "/pix/payments" {
		bearer = "Bearer token:urn:x:1"
	}
	if r.Header.Get("Authorization") != bearer || len(r.Header.Get("x-fapi-interaction-id")) != 36 {
		h.t.Errorf("%s %s: headers %v", r.Method, r.URL.Path, r.Header)
	}
	if r.Method == http.MethodPost {
		body, _ := io.ReadAll(r.Body)
		key := r.Header.Get("x-idempotency-key")
		if key == "" || len(key) > 40 || !json.Valid(body) {
			h.t.Errorf("%s: key %q body %s", r.URL.Path, key, body)
		}
		h.bodies, h.keys = append(h.bodies, string(body)), append(h.keys, key)
		if r.URL.Path == "/pix/payments" && h.refuse != "" {
			code := h.refuse
			if h.status == Consumed {
				code = "CONSENTIMENTO_INVALIDO"
			} else if h.spend {
				h.status = Consumed
			}
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"errors":[{"code":"`+code+`"}]}`)
			return
		}
		if r.URL.Path != "/pix/payments" || !h.lose {
			w.WriteHeader(http.StatusCreated)
		}
	}
	switch {
	case strings.HasPrefix(r.URL.Path, "/consents"):
		_, _ = io.WriteString(w, `{"data":{"consentId":"urn:x:1","status":"`+h.status+`"}}`)
	case r.Method == http.MethodPost:
		h.status = Consumed
		if h.lose {
			h.lose = false
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"paymentId":"pay-1","status":"RCVD"}]}`)
	default:
		_, _ = io.WriteString(w, `{"data":{"paymentId":"pay-1","status":"`+h.payment+`"}}`)
	}
}

func service(t *testing.T) (*Service, *holder, *pix.GetEntryParams) {
	h := &holder{t: t, status: "AWAITING_AUTHORISATION", payment: "ACSC"}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	asked := &pix.GetEntryParams{}
	a := accounts{
		"ana":  {ID: "ana", Branch: "0001", Number: "1", HolderName: "Ana Souza", TaxID: "52998224725", Status: ledger.Active},
		"shop": {ID: "shop", TaxID: "11222333000181", Status: ledger.Active},
	}
	s := New(a, keys{"+5511999990001": "ana"}, dict{asked}, NewClient(srv.URL, "token", "99000001000191", srv.Client()), &memory{}, "99000001")
	return s, h, asked
}

func TestInitiateAndPay(t *testing.T) {
	ctx := context.Background()
	s, h, asked := service(t)
	in := CreateInput{AccountID: "ana", RequestID: "r1", Key: "carla@example.com", AmountCents: 1234, Description: "rent"}
	i, err := s.Create(ctx, in)
	if err != nil || i.ConsentID != "urn:x:1" || i.Creditor.ISPB != "99000003" {
		t.Fatalf("Create = %+v, %v", i, err)
	}
	if asked.EndToEndID != i.EndToEndID || !strings.HasPrefix(i.EndToEndID, "E99000001") {
		t.Errorf("the DICT was asked with %q, the initiation has %q", asked.EndToEndID, i.EndToEndID)
	}
	if !strings.Contains(h.bodies[0], `"amount":"12.34"`) {
		t.Errorf("consent body %s", h.bodies[0])
	}
	if again, err := s.Create(ctx, in); err != nil || again.ID != i.ID || len(h.bodies) != 1 {
		t.Errorf("repeating = %+v, %v", again, err)
	}
	other := in
	other.AmountCents = 1
	if _, err := s.Create(ctx, other); !errors.Is(err, ErrConflict) {
		t.Errorf("same request id, other amount: %v", err)
	}

	if _, err := s.Submit(ctx, "ana", i.ID, 1234); !errors.Is(err, ErrState) {
		t.Errorf("before the authorisation: %v", err)
	}
	h.status = Authorised
	if _, err := s.Submit(ctx, "ana", i.ID, 1); !errors.Is(err, ErrInvalid) {
		t.Errorf("another amount: %v", err)
	}
	if _, err := s.Submit(ctx, "shop", i.ID, 1234); !errors.Is(err, ErrNotFound) {
		t.Errorf("another account: %v", err)
	}

	// the answer is lost; submitting again sends the same request with the same key
	h.lose = true
	if _, err := s.Submit(ctx, "ana", i.ID, 1234); !errors.Is(err, ErrHolder) {
		t.Fatalf("lost answer: %v", err)
	}
	paid, err := s.Submit(ctx, "ana", i.ID, 1234)
	if err != nil || paid.PaymentID != "pay-1" || paid.PaymentStatus != "RCVD" {
		t.Fatalf("Submit = %+v, %v", paid, err)
	}
	n := len(h.keys)
	if h.keys[n-1] != h.keys[n-2] || h.bodies[n-1] != h.bodies[n-2] {
		t.Errorf("the repeat differs: %v", h.keys)
	}
	if got, err := s.Get(ctx, "ana", i.ID); err != nil || got.PaymentStatus != "ACSC" {
		t.Errorf("Get = %+v, %v", got, err)
	}
}

func TestPayingOneself(t *testing.T) {
	s, _, asked := service(t)
	i, err := s.Create(context.Background(), CreateInput{AccountID: "ana", RequestID: "r", Key: "+5511999990001", AmountCents: 100})
	if err != nil || i.Creditor.ISPB != "99000001" || i.Creditor.AccountType != "CACC" || asked.Key != "" {
		t.Errorf("a top-up = %+v, %v", i, err)
	}
}

func TestRefusals(t *testing.T) {
	ctx := context.Background()
	s, _, _ := service(t)
	for name, tc := range map[string]struct {
		in   CreateInput
		want error
	}{
		"company":   {CreateInput{AccountID: "shop", RequestID: "r", Key: "k", AmountCents: 1}, ErrState},
		"amount":    {CreateInput{AccountID: "ana", RequestID: "r", Key: "k"}, ErrInvalid},
		"no id":     {CreateInput{AccountID: "ana", Key: "k", AmountCents: 1}, ErrInvalid},
		"no holder": {CreateInput{AccountID: "ana", RequestID: "r", Key: "k", AmountCents: 1}, ErrDisabled},
	} {
		svc := s
		if errors.Is(tc.want, ErrDisabled) {
			svc = New(accounts{}, keys{}, dict{}, nil, &memory{}, "99000001")
		}
		if _, err := svc.Create(ctx, tc.in); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
}

// authorised is an initiation the customer has authorised at the holder.
func authorised(t *testing.T) (*Service, *holder, Initiation) {
	s, h, _ := service(t)
	i, err := s.Create(context.Background(), CreateInput{AccountID: "ana", RequestID: "r1", Key: "carla@example.com", AmountCents: 100})
	if err != nil {
		t.Fatal(err)
	}
	h.status = Authorised
	return s, h, i
}

func TestGetRecoversALostAnswer(t *testing.T) {
	ctx := context.Background()
	s, h, i := authorised(t)
	if _, err := s.Get(ctx, "ana", i.ID); err != nil || len(h.keys) != 1 {
		t.Fatalf("reading an authorised consent sent %d requests, %v", len(h.keys), err)
	}
	h.lose = true
	if _, err := s.Submit(ctx, "ana", i.ID, 100); !errors.Is(err, ErrHolder) {
		t.Fatalf("lost answer: %v", err)
	}
	got, err := s.Get(ctx, "ana", i.ID)
	if err != nil || got.PaymentID != "pay-1" || got.ConsentStatus != Consumed {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if n := len(h.keys); n != 3 || h.keys[1] != h.keys[2] || h.bodies[1] != h.bodies[2] {
		t.Errorf("the replay differs: %v", h.keys)
	}
}

func TestPaymentRefusedByTheHolder(t *testing.T) {
	ctx := context.Background()
	s, h, i := authorised(t)
	h.refuse, h.spend = "NAO_INFORMADO", true
	wantRefused := func() {
		t.Helper()
		var no *HolderError
		if _, err := s.Submit(ctx, "ana", i.ID, 100); !errors.As(err, &no) || no.Code != "NAO_INFORMADO" {
			t.Errorf("Submit: %v", err)
		}
	}
	wantRefused()
	for range 2 {
		if got, err := s.Get(ctx, "ana", i.ID); err != nil || got.RejectionCode != "NAO_INFORMADO" || got.ConsentStatus != Consumed {
			t.Errorf("Get = %+v, %v", got, err)
		}
	}
	wantRefused()
	if len(h.keys) != 2 {
		t.Errorf("a refused payment was sent again: %v", h.keys)
	}
}

func TestRefusalThatKeepsTheConsent(t *testing.T) {
	ctx := context.Background()
	s, h, i := authorised(t)
	h.refuse = "SALDO_INSUFICIENTE"
	if _, err := s.Submit(ctx, "ana", i.ID, 100); err == nil {
		t.Fatal("refused payment accepted")
	}
	h.refuse = ""
	if paid, err := s.Submit(ctx, "ana", i.ID, 100); err != nil || paid.PaymentID != "pay-1" || paid.RejectionCode != "" {
		t.Errorf("Submit = %+v, %v", paid, err)
	}
}

func TestSubmitNeedsAnActiveAccount(t *testing.T) {
	ctx := context.Background()
	s, h, i := authorised(t)
	a := s.accounts.(accounts)["ana"]
	a.Status = ""
	s.accounts.(accounts)["ana"] = a
	if _, err := s.Submit(ctx, "ana", i.ID, 100); !errors.Is(err, ErrState) || len(h.keys) != 1 {
		t.Fatalf("a blocked account paid: %v, %d requests", err, len(h.keys))
	}
	h.status = Consumed // sent before the block, the answer lost
	if paid, err := s.Submit(ctx, "ana", i.ID, 100); err != nil || paid.PaymentID != "pay-1" {
		t.Errorf("replay = %+v, %v", paid, err)
	}
}

func TestStaleInitiation(t *testing.T) {
	ctx := context.Background()
	for name, age := range map[string]func(*Initiation){
		"another day":  func(i *Initiation) { i.Date = "2000-01-01" },
		"old EndToEnd": func(i *Initiation) { i.CreatedAt = i.CreatedAt.Add(-11 * time.Hour) },
	} {
		s, h, _ := service(t)
		in := CreateInput{AccountID: "ana", RequestID: "r1", Key: "carla@example.com", AmountCents: 100}
		i, err := s.prepare(ctx, in) // the request to the holder was never sent
		if err != nil {
			t.Fatal(err)
		}
		age(&i)
		if i, err = s.store.Insert(ctx, i); err != nil {
			t.Fatal(err)
		}
		for _, try := range []func() error{
			func() error { _, err := s.Create(ctx, in); return err },
			func() error { _, err := s.Submit(ctx, "ana", i.ID, 100); return err },
		} {
			if err := try(); !errors.Is(err, ErrState) || !strings.Contains(err.Error(), "new request_id") {
				t.Errorf("%s: %v", name, err)
			}
		}
		if len(h.keys) != 0 {
			t.Errorf("%s: sent %v", name, h.bodies)
		}
	}
}

// Another Submit may spend the consent while this one is on its way: its refusal says nothing about that payment.
func TestConsentSpentByAConcurrentSubmit(t *testing.T) {
	ctx := context.Background()
	s, h, i := authorised(t)
	h.refuse, h.spend = "CONSENTIMENTO_INVALIDO", true
	if _, err := s.Submit(ctx, "ana", i.ID, 100); err == nil {
		t.Fatal("refused payment accepted")
	}
	h.refuse = ""
	if got, err := s.Get(ctx, "ana", i.ID); err != nil || got.PaymentID != "pay-1" || got.RejectionCode != "" {
		t.Errorf("Get = %+v, %v", got, err)
	}
}
