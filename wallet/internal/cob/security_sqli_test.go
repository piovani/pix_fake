package cob

import (
	"context"
	"errors"
	"testing"
	"time"

	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/db/dbtest"
)

func TestHDefense_InjectionInTheChargeFiltersNeverReachesTheSQL(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	start := f.clock
	f.create(t, txA, input())
	cnpj := input()
	cnpj.Debtor = &pix.Devedor{CNPJ: "12345678000195", Nome: "Loja"}
	f.create(t, txB, cnpj)
	window := func(q ListQuery) ListQuery {
		q.AccountID, q.From, q.To, q.Limit = anaID, start, start.Add(time.Hour), 10
		return q
	}
	filters := map[string]func(string) ListQuery{
		"cpf":    func(p string) ListQuery { return window(ListQuery{CPF: p}) },
		"cnpj":   func(p string) ListQuery { return window(ListQuery{CNPJ: p}) },
		"status": func(p string) ListQuery { return window(ListQuery{Status: p}) },
		"kind":   func(p string) ListQuery { return window(ListQuery{Kind: p}) },
		"account": func(p string) ListQuery {
			q := window(ListQuery{})
			q.AccountID = p
			return q
		},
	}
	for name, build := range filters {
		for _, payload := range dbtest.InjectionPayloads {
			t.Run(name+"/"+payload, func(t *testing.T) {
				list, total, err := f.svc.List(ctx, build(payload))

				if err != nil && !errors.Is(err, ErrInvalid) {
					t.Fatalf("the filter reached the database as a storage error: %v", err)
				}
				if len(list) != 0 || total != 0 {
					t.Fatalf("the filter %q matched %d charges (total %d); want none", payload, len(list), total)
				}
			})
		}
	}

	all, total, err := f.svc.List(ctx, window(ListQuery{}))
	if err != nil || total != 2 || len(all) != 2 {
		t.Fatalf("after the payloads the charges are %d (total %d), %v; want the 2 created", len(all), total, err)
	}
}

func TestHDefense_InjectionInTheLocationFiltersNeverReachesTheSQL(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	start := f.clock
	f.create(t, txA, input())
	window := func(q LocationQuery) LocationQuery {
		q.AccountID, q.From, q.To, q.Limit = anaID, start, start.Add(time.Hour), 10
		return q
	}

	for _, payload := range dbtest.InjectionPayloads {
		t.Run(payload, func(t *testing.T) {
			list, total, err := f.svc.Locations(ctx, window(LocationQuery{Kind: payload}))

			if err != nil && !errors.Is(err, ErrInvalid) {
				t.Fatalf("the filter reached the database as a storage error: %v", err)
			}
			if len(list) != 0 || total != 0 {
				t.Fatalf("the filter %q matched %d locations (total %d); want none", payload, len(list), total)
			}
		})
	}

	all, total, err := f.svc.Locations(ctx, window(LocationQuery{}))
	if err != nil || total != 1 || len(all) != 1 {
		t.Fatalf("after the payloads the locations are %d (total %d), %v; want the 1 created", len(all), total, err)
	}
}

func TestHDefense_InjectionInATxIDNeverReadsAnotherCharge(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.create(t, txA, input())

	for _, payload := range dbtest.InjectionPayloads {
		t.Run(payload, func(t *testing.T) {
			got, err := f.svc.Get(ctx, anaID, payload)

			if err == nil || got.TxID != "" {
				t.Fatalf("txid %q read the charge %q (error %v)", payload, got.TxID, err)
			}
			if !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrNotFound) {
				t.Fatalf("txid %q gave %v; want invalid or not found, never a storage error", payload, err)
			}
		})
	}
}

func TestHDefense_ANulByteInAFilterIsAnAnswerNotAStorageError(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	start := f.clock
	f.create(t, txA, input())
	window := ListQuery{AccountID: anaID, From: start, To: start.Add(time.Hour), Limit: 10}
	byCPF, byKind := window, window
	byCPF.CPF, byKind.Kind = "12345678909\x00", "cob\x00"

	for name, q := range map[string]ListQuery{"cpf": byCPF, "kind": byKind} {
		list, total, err := f.svc.List(ctx, q)
		if err != nil || len(list) != 0 || total != 0 {
			t.Fatalf("%s with a NUL byte: %d charges (total %d), %v; want an empty list", name, len(list), total, err)
		}
	}
	if _, err := f.svc.Get(ctx, anaID, txA+"\x00"); !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrInvalid) {
		t.Fatalf("txid with a NUL byte gave %v; want not found or invalid", err)
	}
}
