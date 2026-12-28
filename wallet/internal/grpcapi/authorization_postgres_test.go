package grpcapi_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/grpcapi"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pixkey"
	"pixfake/wallet/internal/platform/db/dbtest"
	"pixfake/wallet/internal/seed"
)

func TestTheCustomerModuleDecidesWhoReadsWhichBalance(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPool(t)
	accounts := ledger.New(pool)
	if err := seed.Run(ctx, accounts, pixkey.NewPostgres(pool)); err != nil {
		t.Fatal(err)
	}
	customers := customer.New(customer.NewPostgres(pool))
	if err := seed.Customers(ctx, customers); err != nil {
		t.Fatal(err)
	}
	lis := bufconn.Listen(1 << 20)
	srv := grpcapi.New(accounts, nil, nil, grpcapi.Authorization(customers, nil, true))
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	client := walletv1.NewAccountServiceClient(conn)

	for _, tt := range []struct {
		name, actor, account string
		want                 codes.Code
	}{
		{"an owner reads her account", seed.AnaID, seed.AnaID, codes.OK},
		{"each owner of a joint account reads it (Ana)", seed.AnaID, seed.ConjuntaID, codes.OK},
		{"each owner of a joint account reads it (Bruno)", seed.BrunoID, seed.ConjuntaID, codes.OK},
		{"a delegate reads the company's account", seed.EduardaID, seed.PadariaID, codes.OK},
		{"a customer reads the account of another", seed.BrunoID, seed.AnaID, codes.PermissionDenied},
		{"the company does not read the joint account", seed.PadariaID, seed.ConjuntaID, codes.PermissionDenied},
		{"a delegate does not read an unrelated account", seed.EduardaID, seed.AnaID, codes.PermissionDenied},
		{"an actor that is no customer", "x'; DROP TABLE customers; --", seed.AnaID, codes.PermissionDenied},
		{"an unknown account", seed.AnaID, "0a1b2c3d-00ff-4000-8000-0000000000ff", codes.PermissionDenied},
	} {
		callCtx := metadata.AppendToOutgoingContext(ctx, grpcapi.ActorHeader, tt.actor)

		_, err := client.GetBalance(callCtx, &walletv1.GetBalanceRequest{AccountId: tt.account})

		if status.Code(err) != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.want)
		}
	}
	if _, err := client.GetBalance(ctx, &walletv1.GetBalanceRequest{AccountId: seed.AnaID}); status.Code(err) != codes.Unauthenticated {
		t.Errorf("no actor: %v", err)
	}
}
