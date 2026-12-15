package payment

import (
	"context"
	"errors"
	"testing"

	"pixfake/wallet/internal/platform/db/dbtest"
)

func TestHDefense_InjectionInTheReceivedFiltersNeverReachesTheSQL(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	at := f.clock
	if _, _, err := f.store.Insert(ctx, Payment{
		AccountID: anaID, Direction: Inbound, Type: TypePix, Status: Settled, AmountCents: 1250,
		EndToEndID: "E9900000220261121120000000000001", TxID: "pedidoAaaaaaaaaaaaaaaaaaaaaaaa", CreatedAt: at, FinishedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	filters := map[string]func(string) ReceivedQuery{
		"txid":    func(p string) ReceivedQuery { return ReceivedQuery{AccountID: anaID, TxID: p} },
		"payer":   func(p string) ReceivedQuery { return ReceivedQuery{AccountID: anaID, PayerTaxID: p} },
		"account": func(p string) ReceivedQuery { return ReceivedQuery{AccountID: p} },
	}
	for name, build := range filters {
		for _, payload := range dbtest.InjectionPayloads {
			t.Run(name+"/"+payload, func(t *testing.T) {
				list, total, err := f.svc.ReceivedPix(ctx, build(payload))

				if err != nil && !errors.Is(err, ErrInvalid) {
					t.Fatalf("the filter reached the database as a storage error: %v", err)
				}
				if len(list) != 0 || total != 0 {
					t.Fatalf("the filter %q matched %d payments (total %d); want none", payload, len(list), total)
				}
			})
		}
	}

	all, total, err := f.svc.ReceivedPix(ctx, ReceivedQuery{AccountID: anaID})
	if err != nil || total != 1 || len(all) != 1 {
		t.Fatalf("after the payloads the received payments are %d (total %d), %v; want the 1 inserted", len(all), total, err)
	}
}
