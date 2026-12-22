package cob

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/wallet/internal/brcode"
	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/jws"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/db/dbtest"
)

const (
	anaID   = "0b8f6f5e-9a8e-4c55-8d4a-0d6f2b7f1a11"
	brunoID = "1c9f7f6e-ab9f-4d66-9e5b-1e7f3c8f2b22"
	closed  = "2daf8f7f-bcaf-4e77-af6c-2f8f4d9f3c33"
	ana2ID  = "4fcfafaf-debf-4f99-8faf-4fafaf6f5e55" // a second account of Ana's
	anaKey  = "ana@example.com"
	txID    = "pedido42abcdefghijklmnopqrst"
)

type fakeKeys map[string]string

func (k fakeKeys) AccountOf(_ context.Context, key string) (string, bool, error) {
	id, ok := k[key]
	return id, ok, nil
}

type fakePayments struct {
	paid []payment.Payment
	err  error
	q    payment.ReceivedQuery
}

// Without Statuses it gives every payment in paid, as if all were settled.
func (p *fakePayments) ReceivedPix(_ context.Context, q payment.ReceivedQuery) ([]payment.Payment, int, error) {
	p.q = q
	if len(q.Statuses) == 0 {
		return p.paid, len(p.paid), p.err
	}
	var out []payment.Payment
	for _, got := range p.paid {
		if slices.Contains(q.Statuses, got.Status) {
			out = append(out, got)
		}
	}
	return out, len(out), p.err
}

type fixture struct {
	svc      *Service
	payments *fakePayments
	keys     fakeKeys
	accounts *ledger.Ledger
	pool     *pgxpool.Pool
	signer   *jws.Signer
	clock    time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := dbtest.NewPool(t)
	ctx := context.Background()
	accounts := customer.Ledger(pool)
	for i, id := range []string{anaID, brunoID, closed} {
		if _, err := accounts.Open(ctx, ledger.Account{ID: id, Branch: "0001", Number: "0012345" + string(rune('0'+i)),
			HolderName: "Ana Souza de Albuquerque Cavalcanti", TaxID: "1234567890" + string(rune('0'+i))}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := accounts.Open(ctx, ledger.Account{ID: ana2ID, Branch: "0001", Number: "00123459",
		HolderName: "Ana Souza de Albuquerque Cavalcanti", TaxID: "12345678900"}); err != nil {
		t.Fatal(err)
	}
	if err := accounts.SetStatus(ctx, closed, ledger.Closed); err != nil {
		t.Fatal(err)
	}
	signer, err := jws.NewSigner("http://pix.wallet.example/qr/v2/jwks")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		payments: &fakePayments{}, accounts: accounts, pool: pool, signer: signer,
		clock: time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC),
		keys: fakeKeys{anaKey: anaID, "bruno@example.com": brunoID, "closed@example.com": closed,
			"ana2@example.com": ana2ID},
	}
	f.svc = New(accounts, f.keys, f.payments, NewPostgres(pool), signer, "pix.wallet.example", "RECIFE")
	f.svc.now = func() time.Time { return f.clock }
	return f
}

func input() Input {
	return Input{
		Key: anaKey, AmountCents: 1250, PayerRequest: "Número do pedido?",
		Info: []pix.InfoAdicional{{Nome: "Mesa", Valor: "7"}}, Debtor: &pix.Devedor{CPF: "12345678909", Nome: "Carlos"},
	}
}

func TestCreateAndRead(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c, err := f.svc.Create(ctx, anaID, txID, input())
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != pix.CobActive || c.Expiration != pix.DefaultExpiration || c.Location.ID == 0 || c.Location.TxID != txID ||
		!c.CreatedAt.Equal(f.clock) {
		t.Fatalf("charge = %+v", c)
	}
	got, err := f.svc.Get(ctx, anaID, txID)
	if err != nil || got.Key != anaKey || got.AmountCents != 1250 || got.Debtor == nil || got.Debtor.Nome != "Carlos" ||
		len(got.Info) != 1 || got.Location.Token != c.Location.Token || f.payments.q.TxID != txID {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if _, err := f.svc.Get(ctx, brunoID, txID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other account: %v", err)
	}

	code, err := f.svc.BRCode(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := brcode.Parse(code)
	if err != nil || parsed.URL != "pix.wallet.example/qr/v2/cob/"+c.Location.Token || parsed.Name != "Ana Souza de Albuquerque" ||
		parsed.City != "RECIFE" || !parsed.OneUse {
		t.Fatalf("BR Code %s = %+v, %v", code, parsed, err)
	}

	generated, err := f.svc.Create(ctx, anaID, "", Input{Key: anaKey, Editable: true})
	if err != nil || len(generated.TxID) != 32 || generated.AmountCents != 0 {
		t.Fatalf("POST /cob = %+v, %v", generated, err)
	}
}

func TestPayload(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c, _ := f.svc.Create(ctx, anaID, txID, input())
	f.clock = f.clock.Add(time.Minute)

	token, err := f.svc.Payload(ctx, c.Location.Token)
	if err != nil {
		t.Fatal(err)
	}
	p := f.verify(t, token)
	if p.TxID != txID || p.Chave != anaKey || p.Valor.Original != "12.50" || p.Valor.ModalidadeAlteracao != 0 ||
		p.Status != pix.CobActive || !p.Calendario.Criacao.Equal(c.CreatedAt) || !p.Calendario.Apresentacao.Equal(f.clock) ||
		p.Calendario.Expiracao != pix.DefaultExpiration || p.SolicitacaoPagador != "Número do pedido?" || p.Devedor.CPF != "12345678909" {
		t.Fatalf("payload = %+v", p)
	}

	f.payments.paid = []payment.Payment{{EndToEndID: "E1", TxID: txID, AmountCents: 1250}}
	if p := f.verify(t, mustPayload(t, f, c.Location.Token)); p.Status != pix.CobConcluded {
		t.Fatalf("paid: %s", p.Status)
	}

	free, _ := f.svc.NewLocation(ctx, anaID)
	for _, tok := range []string{free.Token, "nope"} {
		if _, err := f.svc.Payload(ctx, tok); !errors.Is(err, ErrLocationNotFound) {
			t.Fatalf("%s: %v", tok, err)
		}
	}
	f.payments.err = errors.New("db down")
	if _, err := f.svc.Payload(ctx, c.Location.Token); err == nil {
		t.Fatal("payments down")
	}
}

func mustPayload(t *testing.T, f *fixture, token string) string {
	t.Helper()
	s, err := f.svc.Payload(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// verify checks the JWS against the signer's JWKS, served by a test server standing for the wallet's host.
func (f *fixture) verify(t *testing.T, token string) pix.CobPayload {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(f.signer.JWKS()) }))
	defer srv.Close()
	client := srv.Client()
	client.Transport = rewrite{to: srv.URL}
	raw, err := jws.Verifier{Client: client, Scheme: "http"}.Verify(context.Background(), token, "pix.wallet.example")
	if err != nil {
		t.Fatal(err)
	}
	var p pix.CobPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

type rewrite struct{ to string }

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	u := *req.URL
	u.Scheme, u.Host = "http", strings.TrimPrefix(r.to, "http://")
	out.URL = &u
	return http.DefaultTransport.RoundTrip(out)
}

func TestCreateInvalid(t *testing.T) {
	tests := map[string]struct {
		account, txid string
		change        func(*Input)
		want          error
	}{
		"short txid":         {anaID, "abc", nil, ErrInvalid},
		"no key":             {anaID, txID, func(in *Input) { in.Key = "" }, ErrInvalid},
		"key of another":     {anaID, txID, func(in *Input) { in.Key = "bruno@example.com" }, ErrInvalid},
		"unknown key":        {anaID, txID, func(in *Input) { in.Key = "who@example.com" }, ErrInvalid},
		"zero, fixed":        {anaID, txID, func(in *Input) { in.AmountCents = 0 }, ErrInvalid},
		"negative":           {anaID, txID, func(in *Input) { in.AmountCents = -1 }, ErrInvalid},
		"expiration":         {anaID, txID, func(in *Input) { in.Expiration = -5 }, ErrInvalid},
		"long request":       {anaID, txID, func(in *Input) { in.PayerRequest = strings.Repeat("a", 141) }, ErrInvalid},
		"info without value": {anaID, txID, func(in *Input) { in.Info = []pix.InfoAdicional{{Nome: "Mesa"}} }, ErrInvalid},
		"many infos": {anaID, txID, func(in *Input) {
			in.Info = make([]pix.InfoAdicional, 51)
		}, ErrInvalid},
		"cpf and cnpj":     {anaID, txID, func(in *Input) { in.Debtor.CNPJ = "12345678000195" }, ErrInvalid},
		"debtor no name":   {anaID, txID, func(in *Input) { in.Debtor.Nome = "" }, ErrInvalid},
		"bad cpf":          {anaID, txID, func(in *Input) { in.Debtor.CPF = "123" }, ErrInvalid},
		"no account":       {"", txID, nil, ErrInvalid},
		"unknown account":  {"3ebf9f8f-cdbf-4f88-bf9f-3f9f5faf4d44", txID, nil, ledger.ErrAccountNotFound},
		"closed account":   {closed, txID, func(in *Input) { in.Key = "closed@example.com" }, ledger.ErrAccountNotActive},
		"unknown location": {anaID, txID, func(in *Input) { in.LocationID = 999 }, ErrLocationNotFound},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			in := input()
			if tt.change != nil {
				tt.change(&in)
			}
			if _, err := f.svc.Create(context.Background(), tt.account, tt.txid, in); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v; want %v", err, tt.want)
			}
		})
	}
}

func TestCreateLongHost(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.svc.host = strings.Repeat("h", brcode.MaxURL-len(dueLocationPath)-tokenLen+1)
	if _, err := f.svc.Create(ctx, anaID, txID, input()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v; want ErrInvalid", err)
	}
	if _, err := f.svc.Get(ctx, anaID, txID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after a refused charge: %v", err)
	}

	f.svc.host = f.svc.host[1:]
	c, err := f.svc.Create(ctx, anaID, txID, input())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.BRCode(ctx, c); err != nil {
		t.Fatalf("BR Code at the longest host: %v", err)
	}
}

func TestCheckHost(t *testing.T) {
	longest := strings.Repeat("h", brcode.MaxURL-len(dueLocationPath)-tokenLen)
	for host, ok := range map[string]bool{
		"pix.wallet.example":         true,
		"localhost:9091":             true,
		longest:                      true,
		longest + "h":                false,
		"https://pix.wallet.example": false,
		"":                           false,
	} {
		if err := CheckHost(host); (err == nil) != ok {
			t.Errorf("CheckHost(%q) = %v", host, err)
		}
	}
}

func TestLocations(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	l, err := f.svc.NewLocation(ctx, anaID)
	if err != nil || l.ID == 0 || len(l.Token) != 32 || l.TxID != "" {
		t.Fatalf("location = %+v, %v", l, err)
	}
	if f.svc.URL(l) != "pix.wallet.example/qr/v2/cob/"+l.Token {
		t.Fatal(f.svc.URL(l))
	}
	in := input()
	in.LocationID = l.ID
	c, err := f.svc.Create(ctx, anaID, txID, in)
	if err != nil || c.Location.ID != l.ID {
		t.Fatalf("charge on the location = %+v, %v", c, err)
	}
	got, err := f.svc.GetLocation(ctx, anaID, l.ID)
	if err != nil || got.TxID != txID {
		t.Fatalf("GetLocation = %+v, %v", got, err)
	}
	if _, err := f.svc.Create(ctx, anaID, txID+"b", in); !errors.Is(err, ErrInvalid) {
		t.Fatalf("location taken: %v", err)
	}
	if _, err := f.svc.Create(ctx, anaID, txID, input()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("txid taken: %v", err)
	}
	if _, err := f.svc.GetLocation(ctx, brunoID, l.ID); !errors.Is(err, ErrLocationNotFound) {
		t.Fatalf("location of another: %v", err)
	}
	if _, err := f.svc.NewLocation(ctx, closed); !errors.Is(err, ledger.ErrAccountNotActive) {
		t.Fatalf("closed account: %v", err)
	}
	if _, err := f.svc.NewLocation(ctx, "not-a-uuid"); err == nil {
		t.Fatal("bad account")
	}
}

func TestTxIDPerHolder(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Create(ctx, anaID, txID, input()); err != nil {
		t.Fatal(err)
	}
	in := input()
	in.Key = "ana2@example.com"
	if _, err := f.svc.Create(ctx, ana2ID, txID, in); !errors.Is(err, ErrInvalid) {
		t.Fatalf("same holder, other account: %v", err)
	}
	in.Key = "bruno@example.com"
	if _, err := f.svc.Create(ctx, brunoID, txID, in); err != nil {
		t.Fatalf("other holder: %v", err)
	}
}

func TestCreateChargeWithLocationConflict(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Create(ctx, anaID, txID, input()); err != nil {
		t.Fatal(err)
	}
	locations := func() int {
		var n int
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM charge_locations`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := locations()
	c := Charge{AccountID: anaID, TxID: txID, Status: pix.CobActive, Key: anaKey, AmountCents: 1, Expiration: 60,
		CreatedAt: f.clock, Location: Location{Token: newToken(), AccountID: anaID, CreatedAt: f.clock}}
	l, created, err := NewPostgres(f.pool).CreateChargeWithLocation(ctx, c)
	if err != nil || created || l.ID != 0 {
		t.Fatalf("CreateChargeWithLocation = %+v, %v, %v", l, created, err)
	}
	if after := locations(); after != before {
		t.Fatalf("locations %d -> %d: an orphan was kept", before, after)
	}
}

func TestRevise(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Create(ctx, anaID, txID, input()); err != nil {
		t.Fatal(err)
	}
	amount, editable, req, exp := int64(0), true, "", 600
	info := []pix.InfoAdicional{}
	var noDebtor *pix.Devedor
	c, err := f.svc.Revise(ctx, anaID, txID, Revision{
		AmountCents: &amount, Editable: &editable, PayerRequest: &req, Expiration: &exp, Info: &info, Debtor: &noDebtor,
	})
	if err != nil || c.Revision != 1 || c.AmountCents != 0 || !c.Editable || c.PayerRequest != "" || c.Expiration != 600 ||
		len(c.Info) != 0 || c.Debtor != nil || c.Key != anaKey {
		t.Fatalf("revised = %+v, %v", c, err)
	}
	got, _ := f.svc.Get(ctx, anaID, txID)
	if got.Revision != 1 || !got.Editable || got.Debtor != nil {
		t.Fatalf("stored = %+v", got)
	}

	bad := "bruno@example.com"
	if _, err := f.svc.Revise(ctx, anaID, txID, Revision{Key: &bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("key of another: %v", err)
	}
	if c, err = f.svc.Revise(ctx, anaID, txID, Revision{Remove: true}); err != nil || c.Status != pix.CobRemovedByUser || c.Revision != 2 {
		t.Fatalf("removed = %+v, %v", c, err)
	}
	if _, err := f.svc.Revise(ctx, anaID, txID, Revision{Remove: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("removed twice: %v", err)
	}
	if _, err := f.svc.Revise(ctx, anaID, "nope", Revision{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}

	other := "pedido43abcdefghijklmnopqrst"
	if _, err := f.svc.Create(ctx, anaID, other, input()); err != nil {
		t.Fatal(err)
	}
	f.payments.paid = []payment.Payment{{TxID: other}}
	if _, err := f.svc.Revise(ctx, anaID, other, Revision{Remove: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("paid: %v", err)
	}
}

func TestRemovedByPSP(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(t *testing.T, f *fixture){
		"chave deleted":    func(_ *testing.T, f *fixture) { delete(f.keys, anaKey) },
		"chave of another": func(_ *testing.T, f *fixture) { f.keys[anaKey] = brunoID },
		"account closed":   func(t *testing.T, f *fixture) { setStatus(t, f, ledger.Closed) },
		"account blocked":  func(t *testing.T, f *fixture) { setStatus(t, f, ledger.Blocked) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			c, err := f.svc.Create(ctx, anaID, txID, input())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.svc.Revise(ctx, anaID, txID, Revision{PayerRequest: new(string)}); err != nil {
				t.Fatal(err)
			}
			change(t, f)

			got, err := f.svc.Get(ctx, anaID, txID)
			if err != nil || got.Status != pix.CobRemovedByPSP || got.Revision != 1 {
				t.Fatalf("Get = %+v, %v", got, err)
			}
			var status string
			var revision int
			if err := f.pool.QueryRow(ctx, `SELECT status, revision FROM charges WHERE account_id = $1 AND tx_id = $2`,
				anaID, txID).Scan(&status, &revision); err != nil || status != pix.CobRemovedByPSP || revision != 1 {
				t.Fatalf("stored = %s, %d, %v", status, revision, err)
			}
			if p := f.verify(t, mustPayload(t, f, c.Location.Token)); p.Status != pix.CobRemovedByPSP || p.Revisao != 1 {
				t.Fatalf("payload = %s, revisao %d", p.Status, p.Revisao)
			}
			if _, err := f.svc.Revise(ctx, anaID, txID, Revision{Remove: true}); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Revise a removed charge: %v", err)
			}
			if reason, err := f.svc.PaymentReason(ctx, anaID, txID, 1250, nil); err != nil || reason != "BE17" {
				t.Fatalf("PaymentReason = %q, %v", reason, err)
			}
		})
	}

	t.Run("paid stays concluded", func(t *testing.T) {
		f := newFixture(t)
		if _, err := f.svc.Create(ctx, anaID, txID, input()); err != nil {
			t.Fatal(err)
		}
		f.payments.paid = []payment.Payment{{TxID: txID, Status: payment.Settled}}
		delete(f.keys, anaKey)
		if got, err := f.svc.Get(ctx, anaID, txID); err != nil || got.Status != pix.CobConcluded {
			t.Fatalf("Get = %+v, %v", got, err)
		}
	})

	t.Run("removed by the receiver stays so", func(t *testing.T) {
		f := newFixture(t)
		if _, err := f.svc.Create(ctx, anaID, txID, input()); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.Revise(ctx, anaID, txID, Revision{Remove: true}); err != nil {
			t.Fatal(err)
		}
		delete(f.keys, anaKey)
		if got, err := f.svc.Get(ctx, anaID, txID); err != nil || got.Status != pix.CobRemovedByUser {
			t.Fatalf("Get = %+v, %v", got, err)
		}
	})
}

func setStatus(t *testing.T, f *fixture, s ledger.AccountStatus) {
	t.Helper()
	if err := f.accounts.SetStatus(context.Background(), anaID, s); err != nil {
		t.Fatal(err)
	}
}

func TestAmount(t *testing.T) {
	for cents, want := range map[int64]string{0: "0.00", 5: "0.05", 1250: "12.50", 100000: "1000.00"} {
		if got := Amount(cents); got != want {
			t.Errorf("Amount(%d) = %s", cents, got)
		}
	}
}

func TestPaymentReason(t *testing.T) {
	ctx := context.Background()
	for name, tt := range map[string]struct {
		in      func(*Input)
		setup   func(t *testing.T, f *fixture)
		account string
		txid    string
		cents   int64
		want    string
	}{
		"accepted":        {want: ""},
		"no such charge":  {txid: "outro42abcdefghijklmnopqrst", want: "BE17"},
		"other account":   {account: brunoID, want: "BE17"},
		"wrong amount":    {cents: 1251, want: "INDT"},
		"editable amount": {in: func(i *Input) { i.Editable = true }, cents: 9999, want: ""},
		"removed": {setup: func(t *testing.T, f *fixture) {
			if _, err := f.svc.Revise(ctx, anaID, txID, Revision{Remove: true}); err != nil {
				t.Fatal(err)
			}
		}, want: "BE17"},
		"expired": {in: func(i *Input) { i.Expiration = 60 }, setup: func(_ *testing.T, f *fixture) {
			f.clock = f.clock.Add(time.Minute)
		}, want: "BE17"},
		"paid": {setup: func(_ *testing.T, f *fixture) {
			f.payments.paid = []payment.Payment{{TxID: txID, Status: payment.Settled}}
		}, want: "DUPL"},
		"paid, waiting for the settlement": {setup: func(_ *testing.T, f *fixture) {
			f.payments.paid = []payment.Payment{{TxID: txID, Status: payment.Pending}}
		}, want: "DUPL"},
		"a rejected payment": {setup: func(_ *testing.T, f *fixture) {
			f.payments.paid = []payment.Payment{{TxID: txID, Status: payment.Rejected}}
		}, want: ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			in := input()
			if tt.in != nil {
				tt.in(&in)
			}
			if _, err := f.svc.Create(ctx, anaID, txID, in); err != nil {
				t.Fatal(err)
			}
			if tt.setup != nil {
				tt.setup(t, f)
			}
			account, txid, cents := anaID, txID, int64(1250)
			if tt.account != "" {
				account = tt.account
			}
			if tt.txid != "" {
				txid = tt.txid
			}
			if tt.cents != 0 {
				cents = tt.cents
			}
			got, err := f.svc.PaymentReason(ctx, account, txid, cents, nil)
			if err != nil || got != tt.want {
				t.Fatalf("PaymentReason = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}
