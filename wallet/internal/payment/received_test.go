package payment

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestReceivedPix(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for i, txid := range []string{"pedido1", "", "pedido1"} {
		o := anaOrder()
		o.EndToEndID = inboundID[:len(inboundID)-1] + string(rune('a'+i))
		o.TxID, o.Initiation = txid, InitiationStatic
		if err := f.svc.OnPaymentOrder(ctx, o); err != nil {
			t.Fatal(err)
		}
		st := credited(o.EndToEndID)
		st.SettledAt = st.SettledAt.Add(time.Duration(i) * time.Minute)
		if err := f.svc.OnStatus(ctx, st); err != nil {
			t.Fatal(err)
		}
	}
	pending := anaOrder()
	pending.EndToEndID = inboundID[:len(inboundID)-1] + "z"
	if err := f.svc.OnPaymentOrder(ctx, pending); err != nil {
		t.Fatal(err)
	}

	all, total, err := f.svc.ReceivedPix(ctx, ReceivedQuery{AccountID: anaID})
	if err != nil || total != 3 || len(all) != 3 || all[0].EndToEndID[len(inboundID)-1] != 'a' || all[2].EndToEndID[len(inboundID)-1] != 'c' {
		t.Fatalf("all = %d %+v, %v", total, all, err)
	}
	byTx, total, _ := f.svc.ReceivedPix(ctx, ReceivedQuery{AccountID: anaID, TxID: "pedido1", Limit: 1, Offset: 1})
	if total != 2 || len(byTx) != 1 || byTx[0].EndToEndID != all[2].EndToEndID {
		t.Fatalf("by txid = %d %+v", total, byTx)
	}
	from := time.Date(2026, 11, 21, 12, 1, 0, 0, time.UTC)
	window, total, _ := f.svc.ReceivedPix(ctx, ReceivedQuery{AccountID: anaID, From: from, To: from.Add(time.Minute)})
	if total != 1 || window[0].EndToEndID != all[1].EndToEndID {
		t.Fatalf("window = %d %+v", total, window)
	}
	if _, total, err := f.svc.ReceivedPix(ctx, ReceivedQuery{AccountID: "not-a-uuid"}); err != nil || total != 0 {
		t.Fatalf("bad account = %d, %v", total, err)
	}
	for _, q := range []ReceivedQuery{{}, {AccountID: anaID, Limit: -1}, {AccountID: anaID, Limit: 1001}, {AccountID: anaID, Offset: -1}} {
		if _, _, err := f.svc.ReceivedPix(ctx, q); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v: %v", q, err)
		}
	}

	if p, err := f.svc.ReceivedByEndToEnd(ctx, anaID, all[0].EndToEndID); err != nil || p.TxID != "pedido1" {
		t.Fatalf("by e2e = %+v, %v", p, err)
	}
	for _, c := range []struct{ account, e2e string }{{brunoID, all[0].EndToEndID}, {anaID, pending.EndToEndID}, {anaID, "E000"}} {
		if _, err := f.svc.ReceivedByEndToEnd(ctx, c.account, c.e2e); !errors.Is(err, ErrPaymentNotFound) {
			t.Fatalf("%+v: %v", c, err)
		}
	}
}

func TestReceivedPixFilters(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	var got []Payment
	for i, c := range []struct{ txid, key, payer string }{
		{"pedido1", "ana@example.com", carlosTax}, {"", "", brunoTaxID}, {"", "ana@example.com", carlosTax},
	} {
		o := anaOrder()
		o.EndToEndID = inboundID[:len(inboundID)-1] + string(rune('a'+i))
		o.TxID, o.Key, o.Payer.TaxID = c.txid, c.key, c.payer
		if err := f.svc.OnPaymentOrder(ctx, o); err != nil {
			t.Fatal(err)
		}
		st := credited(o.EndToEndID)
		st.SettledAt = st.SettledAt.Add(time.Duration(i) * time.Minute)
		if err := f.svc.OnStatus(ctx, st); err != nil {
			t.Fatal(err)
		}
		p, _, err := f.store.ByEndToEnd(ctx, o.EndToEndID, Inbound)
		if err != nil || p.ReceivedKey != c.key {
			t.Fatalf("received key = %q, %v", p.ReceivedKey, err)
		}
		got = append(got, p)
	}
	f.giveBack(t, got[2], 100)

	yes, no := true, false
	for name, c := range map[string]struct {
		q    ReceivedQuery
		want []int
	}{
		"payer":        {ReceivedQuery{PayerTaxID: brunoTaxID}, []int{1}},
		"with txid":    {ReceivedQuery{TxIDPresent: &yes}, []int{0}},
		"without txid": {ReceivedQuery{TxIDPresent: &no}, []int{1, 2}},
		"returned":     {ReceivedQuery{ReturnPresent: &yes}, []int{2}},
		"not returned": {ReceivedQuery{ReturnPresent: &no, PayerTaxID: carlosTax}, []int{0}},
	} {
		c.q.AccountID = anaID
		list, total, err := f.svc.ReceivedPix(ctx, c.q)
		if err != nil || total != len(c.want) || len(list) != len(c.want) {
			t.Fatalf("%s: %d %+v, %v", name, total, list, err)
		}
		for i, w := range c.want {
			if list[i].ID != got[w].ID {
				t.Fatalf("%s: [%d] = %s, want %s", name, i, list[i].EndToEndID, got[w].EndToEndID)
			}
		}
	}
}
