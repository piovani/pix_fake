package automatic

import (
	"context"
	"testing"

	"pixfake/wallet/internal/pix"
)

// Every kind of the stream reaches its handler, bad bodies are skipped, and the Pix Automático messages of the wallet's
// own recurrences go to the receiver.
func TestHandleMessageKinds(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(4990)
	f.active(t, r, 0)
	in := f.scheduled(t, r, "E99000003202612121500handlekind1", "2026-12-12")

	_, pain011, _ := pix.NewPain011(bankISPB, pix.MandateCancellation{Originator: cnpj, Reason: "SLCR", Mandate: func() pix.Mandate {
		m := r
		m.RequestID = "IC" + bankISPB + "20261210handlecanc"
		return m
	}()}, start)
	_, pain012, _ := pix.NewPain012(bankISPB, pix.MandateReport{Reason: "AP07", Mandate: r}, start)
	_, camt055, _ := pix.NewCamt055(bankISPB, receiverRequest(in, "handlexxxxx"), start)
	_, camt029, _ := pix.NewCamt029(bankISPB, pix.CancellationAnswer{ID: "CA" + bankISPB + "20261210unknownunkn", To: walletISPB}, start)
	_, pain014, _ := pix.NewPain014(bankISPB, pix.InstructionStatus{TxID: in.TxID, EndToEndID: in.EndToEndID}, start)
	_, pain013, _ := pix.NewPain013(bankISPB, charge(r, "E99000003202612131500handlekind2", "2026-12-13", 4990, "AGND"), start)

	for kind, body := range map[string][]byte{
		pix.KindPain011: pain011, pix.KindPain012: pain012, pix.KindPain013: pain013, pix.KindCamt055: camt055,
		pix.KindCamt029: camt029, pix.KindPain014: pain014,
	} {
		if handled, err := f.svc.HandleMessage(ctx, kind, pix.Message{Body: body}); !handled || err != nil {
			t.Errorf("%s: handled %v, %v", kind, handled, err)
		}
		if handled, err := f.svc.HandleMessage(ctx, kind, pix.Message{Body: []byte("<x")}); !handled || err != nil {
			t.Errorf("%s unreadable: handled %v, %v", kind, handled, err)
		}
	}
}

func TestHandleMessageOfTheReceiver(t *testing.T) {
	f := newReceiverFixture(t)
	rec := f.approved(t)
	c, err := f.recv.CreateCharge(context.Background(), padariaID, "", chargeIn(rec, nil))
	if err != nil {
		t.Fatal(err)
	}
	_, pain014, _ := pix.NewPain014(payerISPB, pix.InstructionStatus{TxID: c.TxID, EndToEndID: c.Attempts[0].EndToEndID,
		ReceiverISPB: walletISPB, ReceiverTaxID: padariaCNPJ}, start)
	f.handle(t, pix.KindPain014, pain014)
	if got, _ := f.recv.Charge(context.Background(), padariaID, c.TxID); got.Status != ChargeActive {
		t.Fatalf("charge = %+v", got)
	}
	f.handle(t, pix.KindPain014, []byte("<x"))

	// without the receiver side a pain.014 is skipped
	plain := newFixture(t)
	if handled, err := plain.svc.HandleMessage(context.Background(), pix.KindPain014, pix.Message{Body: pain014}); !handled || err != nil {
		t.Errorf("no receiver: %v, %v", handled, err)
	}
}
