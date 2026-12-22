package postgres_test

import (
	"context"
	"errors"
	"testing"

	"pixfake/mock/dict/internal/dict"
)

// A portability on PostgreSQL: the claim is written and read back, the entry moves, and the key holds one open claim.
func TestRepositoryClaim(t *testing.T) {
	ctx := context.Background()
	repo := newRepo(t)
	const key = "pix@bcb.gov.br"
	old := stamp(t, entry(key), reqA)
	if err := repo.Create(ctx, old, reqA); err != nil {
		t.Fatal(err)
	}
	claims := dict.NewClaimService(repo)
	donor, claimer := old.Account.Participant, "87654321"
	if donor == claimer {
		claimer = "12345678"
	}
	account := old.Account
	account.Participant = claimer
	in := dict.CreateClaimInput{Type: dict.ClaimPortability, Key: key, KeyType: old.KeyType, Account: account, Claimer: old.Owner}
	c, err := claims.Create(ctx, claimer, in)
	if err != nil {
		t.Fatal(err)
	}
	// the index, not only the service, keeps a second open claim out
	again := c
	again.ID = dict.NewEVP()
	if err := repo.InClaimTx(ctx, func(tx dict.ClaimTx) error { return tx.SaveClaim(ctx, again) }); !errors.Is(err, dict.ErrClaimExists) {
		t.Fatalf("second open claim = %v", err)
	}
	if _, err := claims.Acknowledge(ctx, donor, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := claims.Confirm(ctx, donor, c.ID, dict.ClaimUserRequested); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Get(ctx, key); !errors.Is(err, dict.ErrNotFound) {
		t.Fatalf("entry after confirm = %v", err)
	}
	done, err := claims.Complete(ctx, claimer, c.ID, dict.NewEVP())
	if err != nil {
		t.Fatal(err)
	}
	e, err := repo.Get(ctx, key)
	if err != nil || e.Account.Participant != claimer || !e.KeyOwnershipDate.Equal(old.KeyOwnershipDate) {
		t.Fatalf("entry after complete = %+v, %v", e, err)
	}
	list, more, err := claims.List(ctx, donor, dict.ListClaimsInput{Participant: donor, Status: []dict.ClaimStatus{dict.ClaimCompleted}})
	if err != nil || more || len(list) != 1 || list[0].ID != done.ID || !list[0].LastModified.Equal(done.LastModified) {
		t.Fatalf("list = %+v, %v, %v", list, more, err)
	}
}
