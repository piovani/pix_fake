package pix_test

import (
	"testing"

	"pixfake/mock/spi/internal/iso"
)

// Banco Gama (99000004) has no connection to the SPI: Banco Alfa, which settles for it, reports its transactions.
func TestReportForIndirectParticipant(t *testing.T) {
	const gama = "99000004"
	tests := map[string]struct {
		sender, payer, payee, scenario, want string
	}{
		"inside the indirect one":       {alfa, gama, gama, "BOK1", ""},
		"indirect to its direct":        {alfa, gama, alfa, "BOK2", ""},
		"direct to its indirect":        {alfa, alfa, gama, "BOK2", ""},
		"not the one that settles":      {wallet, gama, gama, "BOK1", "RC09"},
		"settling in different account": {wallet, wallet, gama, "BOK2", "AG01"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			e := newRulesEnv(t)
			e.sendReport(report{sender: tt.sender, txs: []iso.TrackedTx{bookTx(e2eBook1, func(tx *iso.TrackedTx) {
				tx.SetDebtor("52998224725", tt.payer, "0001", "00123456", "CACC")
				tx.SetCreditor("11144477735", tt.payee, "0001", "00234567", "SVGS", "")
				tx.PmtScnro.Prtry = tt.scenario
			})}})
			rs := e.readReceipts(tt.sender)
			if len(rs) != 1 || rs[0].ReasonCode() != tt.want {
				t.Fatalf("receipts = %+v; want reason %q", rs, tt.want)
			}
			if tt.want != "" {
				e.notReported(e2eBook1)
				return
			}
			if got := e.reported(e2eBook1); got.PayerISPB != tt.payer || got.PayeeISPB != tt.payee || got.ReportedBy != tt.sender {
				t.Fatalf("recorded = %+v", got)
			}
		})
	}
}
