package grpcapi

import (
	"context"
	"crypto/tls"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/identity"
	"pixfake/wallet/internal/identity/identitytest"
	"pixfake/wallet/internal/ledger"
)

const (
	accountA = "0a1b2c3d-0001-4000-8000-000000000001"
	accountB = "0a1b2c3d-0002-4000-8000-000000000002"
)

func asPrincipal(ctx context.Context, kind identity.Kind, id string) context.Context {
	return identity.WithPrincipal(ctx, identity.Principal{Kind: kind, ID: id})
}

func TestACustomerPrincipalIsTheActorWhateverTheHeaderSays(t *testing.T) {
	a := &fakeAuthorizer{}
	ctx := asPrincipal(asActor("bruno"), identity.Customer, "ana")

	called, err := run(a, false, ctx, "/wallet.v1.AccountService/GetBalance", &walletv1.GetBalanceRequest{AccountId: "acc-1"})

	if !called || err != nil {
		t.Fatalf("called = %v, error = %v", called, err)
	}
	if len(a.calls) != 1 || a.calls[0].actor != "ana" {
		t.Fatalf("authorizer asked %+v; want the customer of the certificate, not the header", a.calls)
	}
}

func TestACustomerPrincipalCannotWidenItselfWithAHeader(t *testing.T) {
	a := &fakeAuthorizer{}
	ctx := asPrincipal(asActor("ana"), identity.Customer, "eve")

	called, err := run(a, false, ctx, "/wallet.v1.AccountService/GetBalance", &walletv1.GetBalanceRequest{AccountId: "acc-1"})

	if called || status.Code(err) != codes.PermissionDenied {
		t.Fatalf("called = %v, error = %v; the header of an owner must not lend its access to another certificate", called, err)
	}
}

func TestAnOperatorIsAllowedOnEveryMethodWithoutAskingTheAuthorizer(t *testing.T) {
	ctx := asPrincipal(context.Background(), identity.Operator, "simulator")
	for method, req := range requestsByMethod {
		a := &fakeAuthorizer{}
		if called, err := run(a, false, ctx, method, req); !called || err != nil || len(a.calls) != 0 {
			t.Errorf("%s as an operator: called = %v, error = %v, authorizer asked %d times", method, called, err, len(a.calls))
		}
	}
	for method, reqs := range objectRequests {
		a, o := &fakeAuthorizer{}, owned()
		if called, err := runWith(a, o, false, ctx, method, reqs[1]); !called || err != nil || len(a.calls) != 0 {
			t.Errorf("%s as an operator: called = %v, error = %v, authorizer asked %d times", method, called, err, len(a.calls))
		}
	}
}

func TestAPrincipalWithNoAccessIsPermissionDeniedNotInternal(t *testing.T) {
	ctx := asPrincipal(context.Background(), identity.Customer, "0a1b2c3d-ffff-4000-8000-00000000ffff")

	called, err := run(&fakeAuthorizer{}, false, ctx, "/wallet.v1.AccountService/GetBalance", &walletv1.GetBalanceRequest{AccountId: "acc-1"})

	if called || status.Code(err) != codes.PermissionDenied {
		t.Fatalf("called = %v, error = %v; a customer the wallet does not know has no access", called, err)
	}
}

func TestWithAPrincipalTheRequirementOfAnActorIsMoot(t *testing.T) {
	ctx := asPrincipal(context.Background(), identity.Customer, "ana")

	called, err := run(&fakeAuthorizer{}, true, ctx, "/wallet.v1.AccountService/GetBalance", &walletv1.GetBalanceRequest{AccountId: "acc-1"})

	if !called || err != nil {
		t.Fatalf("called = %v, error = %v; the certificate is the actor", called, err)
	}
}

// grants maps a customer to the one account it owns.
type grants map[string]string

func (g grants) Authorize(_ context.Context, actor, account string, _ customer.Action, _ int64) error {
	if account != "" && g[actor] == account {
		return nil
	}
	return customer.ErrDenied
}

// mtlsServer serves the wallet over a real TLS handshake on a bufconn and returns a dialer for clients holding certs.
func mtlsServer(t *testing.T, l Ledger, chain *identitytest.Chain, a Authorizer) func(certs ...tls.Certificate) *grpc.ClientConn {
	t.Helper()
	certFile, keyFile := chain.ServerPair()
	v, err := identity.NewVerifier(identity.Config{RootsFile: chain.Roots(), CertFile: certFile, KeyFile: keyFile, Env: "t"})
	if err != nil {
		t.Fatal(err)
	}
	lis := bufconn.Listen(1 << 20)
	srv := New(l, nil, nil, append(Identity(v), Authorization(a, nil, false))...)
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)
	return func(certs ...tls.Certificate) *grpc.ClientConn {
		conn, err := grpc.NewClient("passthrough:///bufnet",
			grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
			grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: chain.RootPool(), ServerName: "wallet-h", Certificates: certs})))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		return conn
	}
}

func TestA1_ABalanceIsReadOnlyThroughACertificateWithAccess(t *testing.T) {
	chain := identitytest.New(t)
	l := fakeLedger{balances: map[string]ledger.Balance{
		accountA: {AvailableCents: 100000},
		accountB: {AvailableCents: 50000, ReservedCents: 700},
	}}
	dial := mtlsServer(t, l, chain, grants{accountA: accountA})
	ana := chain.Client(identitytest.Principal{Kind: "customer", ID: accountA})
	operator := chain.Client(identitytest.Principal{Kind: "operator", ID: "simulator"})
	get := func(conn *grpc.ClientConn, account string, header string) (*walletv1.GetBalanceResponse, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if header != "" {
			ctx = metadata.AppendToOutgoingContext(ctx, ActorHeader, header)
		}
		return walletv1.NewAccountServiceClient(conn).GetBalance(ctx, &walletv1.GetBalanceRequest{AccountId: account})
	}

	if res, err := get(dial(), accountB, ""); err == nil {
		t.Errorf("no certificate: GetBalance(B) = %v; the connection must be refused", res)
	}
	if res, err := get(dial(ana), accountB, ""); status.Code(err) != codes.PermissionDenied {
		t.Errorf("A's certificate on B: %v, %v; want PermissionDenied", res, err)
	}
	if res, err := get(dial(ana), accountB, accountB); status.Code(err) != codes.PermissionDenied {
		t.Errorf("A's certificate with the header of B: %v, %v; want PermissionDenied", res, err)
	}
	if res, err := get(dial(ana), accountA, ""); err != nil || res.AvailableCents != 100000 {
		t.Errorf("A's certificate on A: %v, %v", res, err)
	}
	if res, err := get(dial(operator), accountB, ""); err != nil || res.AvailableCents != 50000 {
		t.Errorf("the operator on B: %v, %v", res, err)
	}
}
