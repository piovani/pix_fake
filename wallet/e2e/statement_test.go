package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/timestamppb"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/seed"
)

// A transfer between two customers shows up under its filters, has a receipt and leaves as CSV.
func TestStatementFiltersReceiptAndExport(t *testing.T) {
	e := needSPI(t)
	start := timestamppb.New(time.Now().Add(-time.Second))
	p, err := e.pay(t, e.resolve(t, "+5511999990002").GetResolutionId(), 7, "=1+1")
	if err != nil {
		t.Fatal(err)
	}
	statement := func(req *walletv1.GetStatementRequest) *walletv1.GetStatementResponse {
		t.Helper()
		req.AccountId = seed.AnaID
		res, err := e.accounts.GetStatement(ctx(t), req)
		if err != nil {
			t.Fatalf("GetStatement: %v", err)
		}
		return res
	}
	has := func(req *walletv1.GetStatementRequest) bool {
		for _, entry := range statement(req).GetEntries() {
			if entry.GetPaymentId() == p.GetId() {
				return true
			}
		}
		return false
	}
	out, in := walletv1.EntryType_ENTRY_TYPE_DEBIT, walletv1.EntryType_ENTRY_TYPE_CREDIT
	if !has(&walletv1.GetStatementRequest{From: start, Direction: out, Kind: walletv1.EntryKind_ENTRY_KIND_TRANSFER}) {
		t.Error("the transfer is not under its own filters")
	}
	for name, req := range map[string]*walletv1.GetStatementRequest{
		"incoming": {From: start, Direction: in},
		"returns":  {Kind: walletv1.EntryKind_ENTRY_KIND_RETURN},
		"before":   {To: start},
	} {
		if has(req) {
			t.Errorf("the transfer is under %s", name)
		}
	}
	first := statement(&walletv1.GetStatementRequest{PageSize: 1})
	_, err = e.accounts.GetStatement(ctx(t), &walletv1.GetStatementRequest{
		AccountId: seed.AnaID, PageSize: 1, PageToken: first.GetNextPageToken(), Direction: out})
	wantCode(t, "a token of another listing", err, codes.InvalidArgument)

	r, err := e.payments.GetReceipt(ctx(t), &walletv1.GetReceiptRequest{PaymentId: p.GetId()})
	if err != nil {
		t.Fatalf("GetReceipt: %v", err)
	}
	if r.GetPayer().GetTaxId() != "***.982.247-**" || !strings.HasPrefix(r.GetPayee().GetTaxId(), "***.") ||
		r.GetPayment().GetEndToEndId() != p.GetEndToEndId() || r.GetPayment().GetCounterparty().GetTaxId() != "" {
		t.Errorf("receipt = %v", r)
	}

	if bin := os.Getenv("WALLET_E2E_BIN"); bin != "" {
		csv, err := exec.Command(filepath.Join(bin, "wallet-reports"), "statement", seed.AnaID, "--from", start.AsTime().Format(time.RFC3339)).Output() //nolint:gosec
		if err != nil || !strings.Contains(string(csv), "DEBIT,TRANSFER,0.07,") || !strings.Contains(string(csv), "'=1+1") {
			t.Errorf("csv = %s, %v", csv, err)
		}
	}
}
