package pixapi

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/identity"
	"pixfake/wallet/internal/identity/identitytest"
	"pixfake/wallet/internal/oauth"
)

// grants maps a customer to the one account it owns.
type grants map[string]string

func (g grants) Authorize(_ context.Context, actor, account string, _ customer.Action, _ int64) error {
	if account != "" && g[actor] == account {
		return nil
	}
	return customer.ErrDenied
}

type mtlsFixture struct {
	*fixture
	chain *identitytest.Chain
	srv   *httptest.Server
	certs map[string]*tls.Certificate
}

func newMTLSFixture(t *testing.T) *mtlsFixture { return newMTLSFixtureWith(t, nil) }

// newMTLSFixtureWith is the fixture with the API behind the bearer tokens of issuer, when it is not nil.
func newMTLSFixtureWith(t *testing.T, issuer *oauth.Issuer) *mtlsFixture {
	t.Helper()
	f := newTwoAccountFixture()
	chain := identitytest.New(t)
	certFile, keyFile := chain.ServerPair()
	v, err := identity.NewVerifier(identity.Config{RootsFile: chain.Roots(), CertFile: certFile, KeyFile: keyFile, Env: "t"})
	if err != nil {
		t.Fatal(err)
	}
	srvAPI := New(f.charges, f.payments, []byte(`{"keys":[]}`)).WithAccounts(f.accounts).WithIdentity(v, grants{anaID: anaID, brunoID: brunoID})
	if issuer != nil {
		srvAPI.WithOAuth(issuer)
	}
	f.h = checked(srvAPI.Handler())
	srv := httptest.NewUnstartedServer(f.h)
	srv.TLS = v.TLSConfig()
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return &mtlsFixture{fixture: f, chain: chain, srv: srv}
}

// do sends the request as the holder of cert (none when nil), naming account in X-Account-Id.
func (m *mtlsFixture) do(t *testing.T, cert *tls.Certificate, method, path, body, account string, headers ...string) (int, string, error) {
	t.Helper()
	cfg := &tls.Config{RootCAs: m.chain.RootPool(), ServerName: "wallet-h"}
	if cert != nil {
		cfg.Certificates = []tls.Certificate{*cert}
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}
	t.Cleanup(client.CloseIdleConnections)
	req, err := http.NewRequest(method, m.srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(AccountHeader, account)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), nil
}

// cert is the certificate of the principal: always the same one, as a client keeps its own.
func (m *mtlsFixture) cert(kind, id string) *tls.Certificate {
	if c, ok := m.certs[kind+":"+id]; ok {
		return c
	}
	c := m.chain.Client(identitytest.Principal{Kind: kind, ID: id})
	if m.certs == nil {
		m.certs = map[string]*tls.Certificate{}
	}
	m.certs[kind+":"+id] = &c
	return &c
}

func TestA5_ACustomerCertificateActsOnlyOnItsOwnAccount(t *testing.T) {
	requests := map[string]struct {
		method, path, body string
		reached            func(f *fixture) string
	}{
		"read a charge":   {http.MethodGet, "/api/v2/cob/" + txID, "", func(f *fixture) string { return f.charges.accountID }},
		"list charges":    {http.MethodGet, "/api/v2/cob" + window, "", func(f *fixture) string { return f.charges.accountID }},
		"list Pix":        {http.MethodGet, "/api/v2/pix" + window, "", func(f *fixture) string { return f.payments.q.AccountID }},
		"create a charge": {http.MethodPut, "/api/v2/cob/" + txID, putCobBody, func(f *fixture) string { return f.charges.accountID }},
	}
	for name, r := range requests {
		t.Run(name, func(t *testing.T) {
			m := newMTLSFixture(t)
			ana := m.cert("customer", anaID)

			code, _, err := m.do(t, ana, r.method, r.path, r.body, brunoID)
			if err != nil || code != http.StatusForbidden {
				t.Fatalf("Ana's certificate naming Bruno's account: %d, %v; want 403", code, err)
			}
			if got := r.reached(m.fixture); got != "" {
				t.Fatalf("the handlers acted for %q although the call was refused", got)
			}

			code, body, err := m.do(t, ana, r.method, r.path, r.body, anaID)
			if err != nil || code >= 400 {
				t.Fatalf("Ana's certificate on her own account: %d %s, %v", code, body, err)
			}
			if got := r.reached(m.fixture); got != anaID {
				t.Fatalf("the handlers acted for %q; want %s", got, anaID)
			}
		})
	}
}

func TestA5_ACallWithoutACertificateNeverReachesAHandler(t *testing.T) {
	m := newMTLSFixture(t)

	_, _, err := m.do(t, nil, http.MethodGet, "/api/v2/cob/"+txID, "", anaID)

	if err == nil || m.charges.accountID != "" {
		t.Fatalf("error = %v, handlers acted for %q; the handshake must refuse the call", err, m.charges.accountID)
	}
}

func TestAHeaderOfACustomerChangesNothingOverMTLS(t *testing.T) {
	m := newMTLSFixture(t)

	code, _, err := m.do(t, m.cert("customer", anaID), http.MethodGet, "/api/v2/cob/"+txID, "", brunoID, "x-customer-id", brunoID)

	if err != nil || code != http.StatusForbidden || m.charges.accountID != "" {
		t.Fatalf("%d, %v, handlers acted for %q; want 403", code, err, m.charges.accountID)
	}
}

func TestAnOperatorCertificateReachesAnyExistingAccount(t *testing.T) {
	m := newMTLSFixture(t)

	code, body, err := m.do(t, m.cert("operator", "simulator"), http.MethodGet, "/api/v2/cob/"+txID, "", brunoID)

	if err != nil || code >= 400 || m.charges.accountID != brunoID {
		t.Fatalf("%d %s, %v, handlers acted for %q; want an answer for Bruno's account", code, body, err, m.charges.accountID)
	}
}

func TestEveryRefusalOverMTLSReadsTheSame(t *testing.T) {
	m := newMTLSFixture(t)
	const ghost = "0b8f6f5e-ffff-4000-8000-00000000ffff"
	path := "/api/v2/cob/" + txID

	codeOther, bodyOther, _ := m.do(t, m.cert("customer", anaID), http.MethodGet, path, "", brunoID)
	codeGhost, bodyGhost, _ := m.do(t, m.cert("customer", anaID), http.MethodGet, path, "", ghost)
	codeOpGhost, bodyOpGhost, _ := m.do(t, m.cert("operator", "simulator"), http.MethodGet, path, "", ghost)
	codeNone, bodyNone, _ := m.do(t, m.cert("customer", anaID), http.MethodGet, path, "", "")

	for name, got := range map[string][2]any{"unknown account": {codeGhost, bodyGhost}, "operator, unknown account": {codeOpGhost, bodyOpGhost}, "no account named": {codeNone, bodyNone}} {
		if got[0] != codeOther || got[1] != bodyOther || codeOther != http.StatusForbidden {
			t.Errorf("%s: %v %v; want the answer of an account of someone else: %d %s", name, got[0], got[1], codeOther, bodyOther)
		}
	}
}
