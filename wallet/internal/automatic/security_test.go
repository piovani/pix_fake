package automatic

import (
	"context"
	"testing"
	"time"
)

func TestFDefense_ChargeOverTheMaximumIsRefusedOnEveryPurpose(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(0)
	f.active(t, r, 10000)
	f.svc.WithAllowToday(false)

	for i, purpose := range []string{"AGND", "NTAG"} {
		c := charge(r, "E99000003202612121500overmax0000"+string(rune('a'+i)), "2026-12-12", 10001, purpose)
		if err := f.svc.OnInstruction(ctx, c); err != nil {
			t.Fatal(err)
		}
		if got := f.status(t); got.Reason == "" {
			t.Fatalf("purpose %s: a charge of 10001 over a maximum of 10000 was accepted: %+v", purpose, got)
		}
	}
	if in, found, _ := f.store.Instruction(ctx, "E99000003202612121500overmax0000a"); found && in.Status != Refused {
		t.Fatalf("the refused charge was stored as %s; want it refused or not stored", in.Status)
	}
}

func TestFDefense_ChargeOnAMandateThatIsNotActiveIsRefused(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(0)
	f.active(t, r, 10000)
	f.svc.WithAllowToday(false)
	if _, err := f.svc.Cancel(ctx, anaID, r.ID); err != nil {
		t.Fatal(err)
	}

	if err := f.svc.OnInstruction(ctx, charge(r, "E99000003202612121500cancelled00001", "2026-12-12", 100, "AGND")); err != nil {
		t.Fatal(err)
	}

	if got := f.status(t); got.Reason != "MSUC" {
		t.Fatalf("charge on a cancelled mandate: %+v; want MSUC", got)
	}
}

func TestFDefense_ChargeOutsideTheMandateWindowIsRefused(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(0)
	r.FinalDate = "2026-12-20"
	f.active(t, r, 10000)
	f.svc.WithAllowToday(false)
	f.set(time.Date(2026, 12, 19, 13, 0, 0, 0, time.UTC))

	if err := f.svc.OnInstruction(ctx, charge(r, "E99000003202612211500afterfinal0001", "2026-12-21", 100, "AGND")); err != nil {
		t.Fatal(err)
	}

	if got := f.status(t); got.Reason != "DTED" {
		t.Fatalf("charge after the final date: %+v; want DTED", got)
	}
}

func TestExploitF1_NothingLimitsTheChargesOfOneCycle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := request(0)
	f.active(t, r, 10000)
	f.svc.WithAllowToday(false)

	var accepted []string
	for i, txid := range []string{"txidaaaaaaaaaaaaaaaaaaaaaaaaaaa1", "txidaaaaaaaaaaaaaaaaaaaaaaaaaaa2", "txidaaaaaaaaaaaaaaaaaaaaaaaaaaa3"} {
		c := charge(r, "E99000003202612121500samecycle0000"+string(rune('a'+i)), "2026-12-12", 9000, "AGND")
		c.TxID = txid
		if err := f.svc.OnInstruction(ctx, c); err != nil {
			t.Fatal(err)
		}
		if got := f.status(t); got.Reason == "" {
			accepted = append(accepted, c.EndToEndID)
		}
	}

	if len(accepted) != 3 {
		t.Fatalf("%d of 3 charges of 9000 for the same date were accepted; the finding is that all of them are, 27000 against a maximum of 10000", len(accepted))
	}
}
