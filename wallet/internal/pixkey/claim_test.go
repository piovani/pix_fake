package pixkey

import (
	"context"
	"slices"
	"testing"
	"time"

	"pixfake/wallet/internal/pix"
)

// claimsAtDICT answers what the sweep asks and records what it did.
type claimsAtDICT struct {
	ClaimDirectory
	claims []pix.Claim
	did    []string
}

func (d *claimsAtDICT) DonorClaims(context.Context, ...string) ([]pix.Claim, error) {
	return d.claims, nil
}

func (d *claimsAtDICT) AcknowledgeClaim(_ context.Context, id string) (pix.Claim, error) {
	d.did = append(d.did, "acknowledge "+id)
	return pix.Claim{}, nil
}

func (d *claimsAtDICT) ConfirmClaim(_ context.Context, id, reason string) (pix.Claim, error) {
	d.did = append(d.did, "confirm "+id+" "+reason)
	return pix.Claim{}, nil
}

func (d *claimsAtDICT) CancelClaim(_ context.Context, id, reason string) (pix.Claim, error) {
	d.did = append(d.did, "cancel "+id+" "+reason)
	return pix.Claim{}, nil
}

type keptKeys struct {
	Store
	deleted []string
}

func (k *keptKeys) ByKey(_ context.Context, key string) (Key, bool, error) {
	return Key{Key: key, AccountID: "acc-1"}, true, nil
}

func (k *keptKeys) Delete(_ context.Context, key string) error {
	k.deleted = append(k.deleted, key)
	return nil
}

type noted struct{ ClaimStore }

func (noted) SaveClaim(context.Context, string, string) error { return nil }

func TestSweepClaims(t *testing.T) {
	past, ahead := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	d := &claimsAtDICT{claims: []pix.Claim{
		{ID: "new", Type: pix.ClaimPortability, Status: pix.ClaimOpen, Key: "a", ResolutionPeriodEnd: ahead},
		{ID: "waiting", Type: pix.ClaimPortability, Status: pix.ClaimWaiting, Key: "b", ResolutionPeriodEnd: ahead},
		{ID: "lapsed-ownership", Type: pix.ClaimOwnership, Status: pix.ClaimWaiting, Key: "c", ResolutionPeriodEnd: past},
		{ID: "lapsed-portability", Type: pix.ClaimPortability, Status: pix.ClaimWaiting, Key: "d", ResolutionPeriodEnd: past},
		{ID: "confirmed", Type: pix.ClaimPortability, Status: pix.ClaimConfirmed, Key: "e"},
	}}
	keys := &keptKeys{}
	s := (&Service{store: keys}).WithClaims(d, noted{})

	acted, err := s.SweepClaims(context.Background())
	if err != nil || acted != 3 {
		t.Fatalf("acted = %d, %v", acted, err)
	}
	want := []string{"acknowledge new", "confirm lapsed-ownership DEFAULT_OPERATION", "cancel lapsed-portability DEFAULT_OPERATION"}
	if !slices.Equal(d.did, want) {
		t.Errorf("did %q, want %q", d.did, want)
	}
	if !slices.Equal(keys.deleted, []string{"c", "e"}) {
		t.Errorf("deleted %q", keys.deleted)
	}
}
