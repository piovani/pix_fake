package cob

import (
	"context"
	"errors"
	"testing"
	"time"

	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
)

const (
	txA = "pedidoAaaaaaaaaaaaaaaaaaaaaaaa"
	txB = "pedidoBbbbbbbbbbbbbbbbbbbbbbbb"
	txC = "pedidoCcccccccccccccccccccccccc"
)

func (f *fixture) create(t *testing.T, txid string, in Input) Charge {
	t.Helper()
	c, err := f.svc.Create(context.Background(), anaID, txid, in)
	if err != nil {
		t.Fatal(err)
	}
	f.clock = f.clock.Add(time.Minute)
	return c
}

func TestList(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	start := f.clock
	f.create(t, txA, input())
	cnpj := input()
	cnpj.Debtor = &pix.Devedor{CNPJ: "12345678000195", Nome: "Loja"}
	f.create(t, txB, cnpj)
	f.create(t, txC, input())
	if _, err := f.svc.Revise(ctx, anaID, txC, Revision{Remove: true}); err != nil {
		t.Fatal(err)
	}
	// A settled payment of txA, as the payment module stores it: the list reads it to give CONCLUIDA.
	if _, _, err := payment.NewPostgres(f.pool).Insert(ctx, payment.Payment{
		AccountID: anaID, Direction: payment.Inbound, Type: payment.TypePix, Status: payment.Settled, AmountCents: 1250,
		EndToEndID: "E9900000220261204120000000000001", TxID: txA, CreatedAt: start, FinishedAt: start,
	}); err != nil {
		t.Fatal(err)
	}
	f.payments.paid = []payment.Payment{{TxID: txA, Status: payment.Settled}}

	yes := true
	q := func(change func(*ListQuery)) ListQuery {
		q := ListQuery{AccountID: anaID, From: start, To: start.Add(time.Hour), Limit: 10}
		if change != nil {
			change(&q)
		}
		return q
	}
	for name, c := range map[string]struct {
		q    ListQuery
		want []string
	}{
		"all":       {q(nil), []string{txA, txB, txC}},
		"page":      {q(func(q *ListQuery) { q.Limit, q.Offset = 1, 1 }), []string{txB}},
		"window":    {q(func(q *ListQuery) { q.From = start.Add(time.Minute) }), []string{txB, txC}},
		"cpf":       {q(func(q *ListQuery) { q.CPF = "12345678909" }), []string{txA, txC}},
		"cnpj":      {q(func(q *ListQuery) { q.CNPJ = "12345678000195" }), []string{txB}},
		"concluded": {q(func(q *ListQuery) { q.Status = pix.CobConcluded }), []string{txA}},
		"active":    {q(func(q *ListQuery) { q.Status = pix.CobActive }), []string{txB}},
		"removed":   {q(func(q *ListQuery) { q.Status = pix.CobRemovedByUser }), []string{txC}},
		"with loc":  {q(func(q *ListQuery) { q.LocationPresent = &yes }), []string{txA, txB, txC}},
		"other":     {q(func(q *ListQuery) { q.AccountID = brunoID }), nil},
		"not uuid":  {q(func(q *ListQuery) { q.AccountID = "x" }), nil},
	} {
		list, total, err := f.svc.List(ctx, c.q)
		want := len(c.want)
		if name == "page" {
			want = 3
		}
		if err != nil || total != want || len(list) != len(c.want) {
			t.Fatalf("%s: %d %+v, %v", name, total, list, err)
		}
		for i, txid := range c.want {
			if list[i].TxID != txid || list[i].Location.ID == 0 {
				t.Fatalf("%s: [%d] = %+v", name, i, list[i])
			}
		}
	}
	all, _, _ := f.svc.List(ctx, q(nil))
	if all[0].Status != pix.CobConcluded || len(all[0].Paid) != 1 {
		t.Fatalf("paid charge = %+v", all[0])
	}

	for name, bad := range map[string]ListQuery{
		"status":        q(func(q *ListQuery) { q.Status = "PAGA" }),
		"cpf and cnpj":  q(func(q *ListQuery) { q.CPF, q.CNPJ = "12345678909", "12345678000195" }),
		"no account":    q(func(q *ListQuery) { q.AccountID = "" }),
		"window":        q(func(q *ListQuery) { q.To = q.From }),
		"page size":     q(func(q *ListQuery) { q.Limit = 0 }),
		"big page size": q(func(q *ListQuery) { q.Limit = 1001 }),
		"offset":        q(func(q *ListQuery) { q.Offset = -1 }),
	} {
		if _, _, err := f.svc.List(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestRevisions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	first := f.create(t, txA, input())
	amount := int64(990)
	if _, err := f.svc.Revise(ctx, anaID, txA, Revision{AmountCents: &amount}); err != nil {
		t.Fatal(err)
	}
	other, err := f.svc.NewLocation(ctx, anaID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Revise(ctx, anaID, txA, Revision{LocationID: &other.ID}); err != nil {
		t.Fatal(err)
	}

	r0, err := f.svc.GetRevision(ctx, anaID, txA, 0)
	if err != nil || r0.Revision != 0 || r0.AmountCents != 1250 || r0.Location.ID != first.Location.ID ||
		!r0.CreatedAt.Equal(first.CreatedAt) || r0.Debtor == nil || len(r0.Info) != 1 {
		t.Fatalf("revision 0 = %+v, %v", r0, err)
	}
	r1, err := f.svc.GetRevision(ctx, anaID, txA, 1)
	if err != nil || r1.AmountCents != 990 || r1.Location.ID != first.Location.ID {
		t.Fatalf("revision 1 = %+v, %v", r1, err)
	}
	r2, err := f.svc.GetRevision(ctx, anaID, txA, 2)
	if err != nil || r2.Revision != 2 || r2.Location.ID != other.ID || r2.Location.TxID != txA {
		t.Fatalf("revision 2 = %+v, %v", r2, err)
	}
	for _, n := range []int{-1, 3} {
		if _, err := f.svc.GetRevision(ctx, anaID, txA, n); !errors.Is(err, ErrNotFound) {
			t.Fatalf("revision %d: %v", n, err)
		}
	}
	if _, err := f.svc.GetRevision(ctx, brunoID, txA, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other account: %v", err)
	}
	// Made before charge_revisions: only the current revision is known.
	if _, err := f.pool.Exec(ctx, `DELETE FROM charge_revisions WHERE revision = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.GetRevision(ctx, anaID, txA, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("lost revision: %v", err)
	}

	// The first location is free again, and takes payers to nothing.
	if l, _ := f.svc.GetLocation(ctx, anaID, first.Location.ID); l.TxID != "" {
		t.Fatalf("old location = %+v", l)
	}
	if _, err := f.svc.Payload(ctx, first.Location.Token); !errors.Is(err, ErrLocationNotFound) {
		t.Fatalf("payload at the old location: %v", err)
	}
	if got := f.verify(t, mustPayload(t, f, other.Token)); got.TxID != txA || got.Revisao != 2 {
		t.Fatalf("payload at the new location = %+v", got)
	}
}

func TestReviseLocationInvalid(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.create(t, txA, input())
	b := f.create(t, txB, input())
	missing := int64(999)
	for name, c := range map[string]struct {
		id   int64
		want error
	}{
		"taken":   {b.Location.ID, ErrInvalid},
		"unknown": {missing, ErrLocationNotFound},
	} {
		if _, err := f.svc.Revise(ctx, anaID, txA, Revision{LocationID: &c.id}); !errors.Is(err, c.want) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	same := a.Location.ID
	if got, err := f.svc.Revise(ctx, anaID, txA, Revision{LocationID: &same}); err != nil || got.Location.ID != same || got.Revision != 1 {
		t.Fatalf("same location = %+v, %v", got, err)
	}
	brunos, err := f.svc.NewLocation(ctx, brunoID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Revise(ctx, anaID, txA, Revision{LocationID: &brunos.ID}); !errors.Is(err, ErrLocationNotFound) {
		t.Fatalf("location of another account: %v", err)
	}
}

func TestReviseLocationTakenMeanwhile(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.create(t, txA, input())
	b := f.create(t, txB, input())
	// What Revise would store had it read the location as free before txB took it.
	a.Revision++
	a.Location = b.Location
	if updated, err := f.svc.store.UpdateCharge(ctx, a); err != nil || updated {
		t.Fatalf("UpdateCharge = %v, %v", updated, err)
	}
}

func TestUnbindAndListLocations(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	start := f.clock
	a := f.create(t, txA, input())
	free, err := f.svc.NewLocation(ctx, anaID)
	if err != nil {
		t.Fatal(err)
	}

	yes, no := true, false
	q := LocationQuery{AccountID: anaID, From: start, To: start.Add(time.Hour), Limit: 10}
	list, total, err := f.svc.Locations(ctx, q)
	if err != nil || total != 2 || list[0].ID != a.Location.ID || list[0].TxID != txA || list[1].ID != free.ID {
		t.Fatalf("locations = %d %+v, %v", total, list, err)
	}
	q.TxIDPresent = &yes
	if list, total, _ := f.svc.Locations(ctx, q); total != 1 || list[0].ID != a.Location.ID {
		t.Fatalf("with txid = %d %+v", total, list)
	}

	for range 2 {
		l, err := f.svc.Unbind(ctx, anaID, a.Location.ID)
		if err != nil || l.ID != a.Location.ID || l.TxID != "" {
			t.Fatalf("Unbind = %+v, %v", l, err)
		}
	}
	q.TxIDPresent = &no
	if _, total, _ := f.svc.Locations(ctx, q); total != 2 {
		t.Fatalf("without txid = %d", total)
	}
	c, err := f.svc.Get(ctx, anaID, txA)
	if err != nil || c.Location.ID != 0 || c.Status != pix.CobActive {
		t.Fatalf("unbound charge = %+v, %v", c, err)
	}
	if code, err := f.svc.BRCode(ctx, c); code != "" || err != nil {
		t.Fatalf("BR Code without location = %q, %v", code, err)
	}
	absent := false
	if list, _, _ := f.svc.List(ctx, ListQuery{AccountID: anaID, From: start, To: start.Add(time.Hour), Limit: 10,
		LocationPresent: &absent}); len(list) != 1 || list[0].TxID != txA {
		t.Fatalf("charges without location = %+v", list)
	}
	if _, err := f.svc.Payload(ctx, a.Location.Token); !errors.Is(err, ErrLocationNotFound) {
		t.Fatalf("payload of an unbound location: %v", err)
	}

	// A PATCH gives it a location again, the old one included.
	got, err := f.svc.Revise(ctx, anaID, txA, Revision{LocationID: &a.Location.ID})
	if err != nil || got.Location.ID != a.Location.ID || got.Location.TxID != txA {
		t.Fatalf("rebind = %+v, %v", got, err)
	}

	if _, err := f.svc.Unbind(ctx, brunoID, a.Location.ID); !errors.Is(err, ErrLocationNotFound) {
		t.Fatalf("Unbind by another account: %v", err)
	}
	for name, bad := range map[string]LocationQuery{
		"no account": {From: start, To: start.Add(time.Hour), Limit: 10},
		"window":     {AccountID: anaID, From: start, To: start, Limit: 10},
		"page":       {AccountID: anaID, From: start, To: start.Add(time.Hour)},
	} {
		if _, _, err := f.svc.Locations(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, total, err := f.svc.Locations(ctx, LocationQuery{AccountID: "x", From: start, To: start.Add(time.Hour), Limit: 1}); err != nil || total != 0 {
		t.Fatalf("not a uuid: %d, %v", total, err)
	}
}
