package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"

	"pixfake/simulator/scenarios"
	walletv1 "pixfake/wallet/gen/wallet/v1"
)

func serveAPI(s *sim, method, path, body string) *httptest.ResponseRecorder {
	m := http.NewServeMux()
	s.routes(m)
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

// Every RPC of the wallet is offered, and what is offered is a request the wallet reads.
func TestEveryOperationIsOffered(t *testing.T) {
	var list []operation
	if err := json.Unmarshal(serveAPI(&sim{}, http.MethodGet, "/api/wallet/rpc", "").Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	offered := map[string]bool{}
	for _, op := range list {
		offered[op.Service+"/"+op.Method] = true
		d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName("wallet.v1." + op.Service + "." + op.Method))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(op.Request)
		if err := protojson.Unmarshal(raw, dynamicpb.NewMessage(d.(protoreflect.MethodDescriptor).Input())); err != nil {
			t.Errorf("%s/%s: %v", op.Service, op.Method, err)
		}
	}
	for _, want := range []string{"ScheduleService/SchedulePayment", "AutomaticService/AcceptAuthorization", "KeyService/ClaimKey",
		"ContestService/ContestPayment", "ContactService/AddContact", "AccountService/SetLimits"} {
		if !offered[want] {
			t.Errorf("%s is not offered: %v", want, offered)
		}
	}
}

type balances struct {
	walletv1.UnimplementedAccountServiceServer
}

func (balances) GetBalance(_ context.Context, r *walletv1.GetBalanceRequest) (*walletv1.GetBalanceResponse, error) {
	if r.GetAccountId() != "acc" {
		return nil, status.Error(codes.NotFound, "no account")
	}
	return &walletv1.GetBalanceResponse{AvailableCents: 700}, nil
}

func TestOperateCallsTheWallet(t *testing.T) {
	lis := bufconn.Listen(1 << 16)
	server := grpc.NewServer()
	walletv1.RegisterAccountServiceServer(server, balances{})
	go func() { _ = server.Serve(lis) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///wallet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	s := &sim{world: scenarios.World{Wallet: conn}}

	for _, tt := range []struct {
		path, body, want string
		code             int
	}{
		{"AccountService/GetBalance", `{"account_id":"acc"}`, `"700"`, http.StatusOK},
		{"AccountService/GetBalance", `{"account_id":"x"}`, "NotFound", http.StatusUnprocessableEntity},
		{"AccountService/GetBalance", `{"nope":1}`, "unknown field", http.StatusBadRequest},
		{"AccountService/Nothing", `{}`, "no such operation", http.StatusNotFound},
	} {
		rec := serve(s, http.MethodPost, "/api/wallet/rpc/"+tt.path, tt.body)
		if rec.Code != tt.code || !strings.Contains(rec.Body.String(), tt.want) {
			t.Errorf("%s %s = %d %s", tt.path, tt.body, rec.Code, rec.Body)
		}
	}
}

func TestPixOperateForwardsAsTheAccount(t *testing.T) {
	var got string
	pix := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.String() + " " + r.Header.Get("X-Account-Id")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"title":"no"}`))
	}))
	defer pix.Close()
	s := &sim{cfg: config{PixAPI: pix.URL}, http: pix.Client()}
	rec := serve(s, http.MethodPost, "/api/wallet/pix", `{"account":"acc","method":"GET","path":"/webhook?x=1"}`)
	if got != "GET /api/v2/webhook?x=1 acc" || rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":404`) {
		t.Fatalf("sent %q, answered %d %s", got, rec.Code, rec.Body)
	}
	for _, bad := range []string{`{"method":"TRACE","path":"/cob"}`, `{"method":"GET","path":"http://x"}`, `{"method":"GET","path":"/../oauth"}`} {
		if rec := serve(s, http.MethodPost, "/api/wallet/pix", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d", bad, rec.Code)
		}
	}
}
