package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"testing"

	"google.golang.org/grpc/codes"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/seed"
)

func TestExploitA2_StatementAndPaymentsOfAnotherAccount(t *testing.T) {
	e := setup(t)
	r := e.resolve(t, brunoPhone)
	paid, err := e.pay(t, r.ResolutionId, 3, "bola statement")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}

	statement, err := e.accounts.GetStatement(ctx(t), &walletv1.GetStatementRequest{AccountId: seed.BrunoID, PageSize: 100})
	if err != nil {
		t.Fatalf("GetStatement(Bruno): %v", err)
	}
	if len(statement.Entries) == 0 {
		t.Fatal("the statement of Bruno, read with no credential, is empty")
	}
	newest := statement.Entries[0]
	if newest.Type != walletv1.EntryType_ENTRY_TYPE_CREDIT || newest.AmountCents != 3 || newest.CounterpartyName != "Ana Souza" {
		t.Fatalf("the newest entry of Bruno's statement is %v; want the credit of 3 centavos from Ana Souza", newest)
	}

	list, err := e.payments.ListPayments(ctx(t), &walletv1.ListPaymentsRequest{AccountId: seed.AnaID, PageSize: 100})
	if err != nil {
		t.Fatalf("ListPayments(Ana): %v", err)
	}
	found := false
	for _, p := range list.Payments {
		found = found || p.Id == paid.Id
	}
	if !found {
		t.Fatalf("the payments of Ana, listed with no credential, do not include %s", paid.Id)
	}
}

func TestExploitA3_PayFromAnotherAccount(t *testing.T) {
	e := setup(t)
	ana, bruno := e.balance(t), e.balanceOf(t, seed.BrunoID)

	r, err := e.payments.ResolveKey(ctx(t), &walletv1.ResolveKeyRequest{AccountId: seed.BrunoID, Key: carlosPhone})
	if err != nil {
		t.Fatalf("ResolveKey as Bruno: %v", err)
	}
	p, err := e.pay(t, r.ResolutionId, 1, "bola pay")
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	e.waitFinished(t, p.Id, 30*time.Second)

	if got := e.balanceOf(t, seed.BrunoID); got.AvailableCents != bruno.AvailableCents-1 {
		t.Fatalf("Bruno: %v -> %v; the finding is that money left his account on a request from nobody", bruno, got)
	}
	if got := e.balance(t); got.AvailableCents != ana.AvailableCents {
		t.Fatalf("Ana: %v -> %v; she took no part", ana, got)
	}
}

func TestExploitA4_KeysOfAnotherAccount(t *testing.T) {
	e := setup(t)

	if keys := e.list(t, seed.BrunoID); !contains(keys, brunoPhone) {
		t.Fatalf("the keys of Bruno, listed with no credential, are %v; want %s among them", keys, brunoPhone)
	}
}

func TestADefense_UnknownAccountIDIsNotFoundOnEveryAccountCall(t *testing.T) {
	e := setup(t)
	const unknown = "00000000-0000-0000-0000-00000000dead"

	_, err := e.accounts.GetBalance(ctx(t), &walletv1.GetBalanceRequest{AccountId: unknown})
	wantCode(t, "GetBalance", err, codes.NotFound)
	_, err = e.accounts.GetStatement(ctx(t), &walletv1.GetStatementRequest{AccountId: unknown})
	wantCode(t, "GetStatement", err, codes.NotFound)
	_, err = e.payments.ListPayments(ctx(t), &walletv1.ListPaymentsRequest{AccountId: unknown})
	wantCode(t, "ListPayments", err, codes.NotFound)
	_, err = e.payments.ResolveKey(ctx(t), &walletv1.ResolveKeyRequest{AccountId: unknown, Key: carlosPhone})
	wantCode(t, "ResolveKey", err, codes.NotFound)
	_, err = e.keys.ListKeys(ctx(t), &walletv1.ListKeysRequest{AccountId: unknown})
	wantCode(t, "ListKeys", err, codes.NotFound)
}

func TestADefense_MalformedAccountIDIsRefusedByTheRealLedger(t *testing.T) {
	e := setup(t)

	for name, id := range map[string]string{
		"not a uuid":  "x",
		"sql-looking": "' OR '1'='1",
		"huge":        strings.Repeat("a", 10<<10),
	} {
		t.Run(name, func(t *testing.T) {
			res, err := e.accounts.GetBalance(ctx(t), &walletv1.GetBalanceRequest{AccountId: id})

			wantCode(t, "GetBalance", err, codes.NotFound)
			if res != nil {
				t.Fatalf("a malformed id returned a balance: %v", res)
			}
		})
	}
	_, err := e.accounts.GetBalance(ctx(t), &walletv1.GetBalanceRequest{})
	wantCode(t, "GetBalance with no id", err, codes.InvalidArgument)
}

func TestADefense_PixAPIAccountIDCaseNeverReachesAnotherAccount(t *testing.T) {
	e := needPixAPI(t)
	e.createCob(t, seed.AnaID, uniqueTxID("seccase"), anaEmail, "1.00", "")
	const window = "?inicio=2020-01-01T00:00:00Z&fim=2035-01-01T00:00:00Z"
	var canonical, upper struct {
		Cobs []json.RawMessage `json:"cobs"`
	}

	if status := e.pixAPIDo(t, http.MethodGet, "/api/v2/cob"+window, seed.AnaID, "", &canonical); status != http.StatusOK || len(canonical.Cobs) == 0 {
		t.Fatalf("Ana's own list: status %d, %d charges", status, len(canonical.Cobs))
	}
	status := e.pixAPIDo(t, http.MethodGet, "/api/v2/cob"+window, strings.ToUpper(seed.AnaID), "", &upper)

	if status != http.StatusForbidden && (status != http.StatusOK || len(upper.Cobs) != len(canonical.Cobs)) {
		t.Fatalf("the upper-case id answered %d with %d charges; want 403 or exactly Ana's %d", status, len(upper.Cobs), len(canonical.Cobs))
	}
}
