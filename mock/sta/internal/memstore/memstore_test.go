package memstore_test

import (
	"context"
	"testing"
	"time"

	"pixfake/mock/sta/internal/memstore"
	"pixfake/mock/sta/internal/sta"
	"pixfake/mock/sta/internal/storetest"
)

func TestStoreContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) sta.Store { return memstore.New() })
}

func TestStoredValuesAreCopies(t *testing.T) {
	s := memstore.New()
	ctx := context.Background()
	at := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	c := sta.Certificate{Serial: "a", KeyHash: "k", PublicKey: []byte{1}, ActivatedAt: &at}
	if err := s.InsertCertificate(ctx, c); err != nil {
		t.Fatal(err)
	}
	want := at
	c.PublicKey[0] = 9
	*c.ActivatedAt = at.Add(time.Hour)
	got, _ := s.GetCertificate(ctx, "a")
	if got.PublicKey[0] != 1 || !got.ActivatedAt.Equal(want) {
		t.Fatalf("the store shares memory with the caller: %+v", got)
	}
}
