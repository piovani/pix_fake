package e2e

import (
	"encoding/json"
	"net/http"
	"strings"

	"testing"

	"google.golang.org/grpc/codes"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/seed"
)

// A2 to A4 were the findings that any caller read and moved any account. Over mTLS a customer's certificate reaches only
// the accounts that customer has access to.
func TestA2_AnotherCustomersStatementAndPaymentsAreRefused(t *testing.T) {
	e := setup(t)
	needMTLS(t)
	ana, bruno := e.asCustomer(t, "ana"), e.asCustomer(t, "bruno")

	_, err := ana.accounts.GetStatement(ctx(t), &walletv1.GetStatementRequest{AccountId: seed.BrunoID, PageSize: 100})
	wantRefused(t, "GetStatement of Bruno as Ana", err, codes.PermissionDenied)
	_, err = bruno.payments.ListPayments(ctx(t), &walletv1.ListPaymentsRequest{AccountId: seed.AnaID, PageSize: 100})
	wantRefused(t, "ListPayments of Ana as Bruno", err, codes.PermissionDenied)
	if _, err := ana.accounts.GetStatement(ctx(t), &walletv1.GetStatementRequest{AccountId: seed.AnaID, PageSize: 10}); err != nil {
		t.Errorf("GetStatement of her own account as Ana: %v", err)
	}
}

func TestA3_PayingFromAnotherCustomersAccountIsRefused(t *testing.T) {
	e := setup(t)
	needMTLS(t)
	ana := e.asCustomer(t, "ana")
	before := e.balanceOf(t, seed.BrunoID)

	_, err := ana.payments.ResolveKey(ctx(t), &walletv1.ResolveKeyRequest{AccountId: seed.BrunoID, Key: carlosPhone})

	wantRefused(t, "ResolveKey from Bruno's account as Ana", err, codes.PermissionDenied)
	if got := e.balanceOf(t, seed.BrunoID); got.AvailableCents != before.AvailableCents {
		t.Errorf("Bruno: %v -> %v; nothing may leave his account on Ana's request", before, got)
	}
}

func TestA4_AnotherCustomersKeysAreRefused(t *testing.T) {
	e := setup(t)
	needMTLS(t)
	ana := e.asCustomer(t, "ana")

	_, err := ana.keys.ListKeys(ctx(t), &walletv1.ListKeysRequest{AccountId: seed.BrunoID})

	wantRefused(t, "ListKeys of Bruno as Ana", err, codes.PermissionDenied)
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
