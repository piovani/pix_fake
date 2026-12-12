package pix_test

import (
	"testing"

	"pixfake/mock/spi/internal/iso"
	"pixfake/mock/spi/internal/pix"
)

const dynTxID = "7978c0c97ea847e78e8849634473c1f1"

func withdrawalOrder(purpose, mode, issuer, amount, cash, purchase string) order {
	return order{key: "39053344705", amount: amount, mutateTx: func(tx *iso.CreditTransfer) {
		tx.Mandate.Tp.LclInstrm.Prtry, tx.PmtID.TxID = "QRDN", dynTxID
		tx.SetWithdrawal(purpose, mode, issuer, cash, purchase)
	}}
}

func TestWithdrawalSettles(t *testing.T) {
	tests := []struct {
		name string
		o    order
		want pix.Withdrawal
	}{
		{"Pix Saque", withdrawalOrder("OTHR", "AGTEC", alfa, "100.00", "100.00", ""),
			pix.Withdrawal{Purpose: "OTHR", AgentMode: "AGTEC", Facilitator: alfa, CashCents: 10000}},
		{"Pix Saque by the facilitator", withdrawalOrder("OTHR", "AGFSS", alfa, "50.00", "50.00", ""),
			pix.Withdrawal{Purpose: "OTHR", AgentMode: "AGFSS", Facilitator: alfa, CashCents: 5000}},
		{"Pix Troco", withdrawalOrder("GSCB", "AGTOT", beta, "150.00", "50.00", "100.00"),
			pix.Withdrawal{Purpose: "GSCB", AgentMode: "AGTOT", Facilitator: beta, CashCents: 5000, PurchaseCents: 10000}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var heard *pix.Withdrawal
			e := newEnv(t, responderFunc(func(p pix.Payment) pix.Decision {
				heard = p.Withdrawal
				return pix.Decision{Accept: true}
			}))
			e.sendOrder(tt.o)
			if p := e.payment(e2eA); p.Status != pix.StatusSettled || p.Purpose != tt.want.Purpose {
				t.Fatalf("payment = %+v", p)
			}
			if heard == nil || *heard != tt.want {
				t.Fatalf("the receiver heard %+v, want %+v", heard, tt.want)
			}
		})
	}
}

func TestWithdrawalRejected(t *testing.T) {
	tests := []struct {
		name string
		o    order
		want string
	}{
		{"saque without Strd", order{purpose: "OTHR"}, "FF07"},
		{"IPAY with Strd", func() order {
			o := withdrawalOrder("OTHR", "AGTEC", alfa, "10.50", "10.50", "")
			inner := o.mutateTx
			o.mutateTx = func(tx *iso.CreditTransfer) { inner(tx); tx.Purpose.Cd = "IPAY" }
			return o
		}(), "FF07"},
		{"saque with a purchase", withdrawalOrder("OTHR", "AGTEC", alfa, "20.00", "10.00", "10.00"), "FF07"},
		{"troco without a purchase", withdrawalOrder("GSCB", "AGTEC", alfa, "10.00", "10.00", ""), "FF07"},
		{"amounts do not add up", withdrawalOrder("GSCB", "AGTEC", alfa, "30.00", "10.00", "10.00"), "AM12"},
		{"saque of another amount", withdrawalOrder("OTHR", "AGTEC", alfa, "10.50", "10.00", ""), "AM12"},
		{"unknown modality", withdrawalOrder("OTHR", "AGXXX", alfa, "10.50", "10.50", ""), "CH16"},
		{"troco by the facilitator", withdrawalOrder("GSCB", "AGFSS", alfa, "20.00", "10.00", "10.00"), "CH16"},
		{"facilitator ISPB malformed", withdrawalOrder("OTHR", "AGTEC", "123", "10.50", "10.50", ""), "CH16"},
		{"facilitator not a participant", withdrawalOrder("OTHR", "AGTEC", "12345678", "10.50", "10.50", ""), "MD01"},
		{"zero cash", withdrawalOrder("GSCB", "AGTEC", alfa, "10.50", "0.00", "10.50"), "AM01"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, nil)
			e.sendOrder(tt.o)
			sts := e.readStatuses(wallet)
			if len(sts) != 1 || sts[0].Status != iso.StatusRejected || sts[0].ReasonCode() != tt.want {
				t.Fatalf("statuses = %+v; want RJCT %s", sts, tt.want)
			}
			e.noPayment(e2eA)
		})
	}
}

func TestWithdrawalForwarded(t *testing.T) {
	e := newEnv(t, nil)
	o := withdrawalOrder("GSCB", "AGTEC", alfa, "150.00", "50.00", "100.00")
	o.sender, o.payee = alfa, wallet
	o.e2e = "E99000002202611141200AAAAAAAAAAA"
	e.sendOrder(o)
	msgs := e.read(wallet)
	if len(msgs) != 1 {
		t.Fatalf("got %d messages", len(msgs))
	}
	m, err := iso.ParsePacs008(msgs[0].Body)
	if err != nil {
		t.Fatal(err)
	}
	tx := m.Transactions()[0]
	if tx.Purpose.Cd != "GSCB" || tx.RmtInf == nil || tx.RmtInf.Strd == nil || len(tx.RmtInf.Strd.RfrdDocAmt.AdjstmntAmtAndRsn) != 2 {
		t.Fatalf("forwarded tx = %+v", tx)
	}
}

// A return SL02 settles for a Pix Saque or Troco; of any other payment the payer's participant refuses it with SL02.
func TestReturnSL02(t *testing.T) {
	tests := []struct {
		name         string
		purpose      string
		status, code string
	}{
		{"saque", "OTHR", pix.StatusSettled, ""},
		{"troco", "GSCB", pix.StatusSettled, ""},
		{"plain payment", "IPAY", pix.StatusRejected, "SL02"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newRulesEnv(t)
			e.sendOrder(order{sender: alfa, payee: wallet, mutateTx: func(tx *iso.CreditTransfer) {
				carlosPays(tx)
				switch tt.purpose {
				case "OTHR":
					tx.SetWithdrawal("OTHR", "AGTEC", wallet, "10.50", "")
				case "GSCB":
					tx.SetWithdrawal("GSCB", "AGTEC", wallet, "0.50", "10.00")
				}
			}})
			e.read(wallet)
			e.send(wallet, statusFrom(t, wallet, e2eA, iso.StatusAcceptedByReceiver, ""))
			e.sendReturn(returnReq{sender: wallet, destinatario: alfa, mutate: func(r *iso.Return) { r.RtrRsnInf.Rsn.Cd = "SL02" }})
			if r := e.payment(rtr1); r.Status != tt.status || r.ReasonCode != tt.code || r.ReturnReason != "SL02" {
				t.Fatalf("return = %+v", r)
			}
		})
	}
}
