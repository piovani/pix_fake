package e2e

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"slices"
	"testing"
	"time"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/seed"
)

func uniquePhone(t *testing.T) string {
	n, err := rand.Int(rand.Reader, big.NewInt(100_000_000))
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("+55619%08d", n.Int64())
}

// alfaAccount is an account at Banco Alfa, the other side of the claims.
var alfaAccount = pix.Account{Participant: bankAlfa, Branch: "0001", AccountNumber: "0007654321", AccountType: "CACC",
	OpeningDate: time.Date(2020, 1, 10, 3, 0, 0, 0, time.UTC)}

func alfaOwner(taxID string) pix.Owner {
	return pix.Owner{Type: pix.NaturalPerson, TaxIDNumber: taxID, Name: "Cliente Alfa"}
}

func (e env) claim(t *testing.T, account string, typ walletv1.ClaimType, keyType walletv1.KeyType, key string) *walletv1.Claim {
	t.Helper()
	res, err := e.keys.ClaimKey(ctx(t), &walletv1.ClaimKeyRequest{AccountId: account, Type: typ, KeyType: keyType, Key: key})
	if err != nil {
		t.Fatalf("ClaimKey: %v", err)
	}
	return res.GetClaim()
}

func (e env) claimOf(t *testing.T, account, id string) *walletv1.Claim {
	t.Helper()
	res, err := e.keys.ListClaims(ctx(t), &walletv1.ListClaimsRequest{AccountId: account})
	if err != nil {
		t.Fatalf("ListClaims: %v", err)
	}
	for _, c := range res.GetClaims() {
		if c.GetId() == id {
			return c
		}
	}
	t.Fatalf("claim %s is not listed for %s", id, account)
	return nil
}

// A key moves to the wallet: the holder's bank confirms and the customer completes.
func TestClaimPortabilityIn(t *testing.T) {
	e := setup(t)
	key := uniqueEmail(t)
	if _, err := e.bank.CreateEntry(ctx(t), pix.Entry{Key: key, KeyType: pix.KeyEmail, Account: alfaAccount, Owner: alfaOwner(anaCPF)},
		requestID(t)); err != nil {
		t.Fatal(err)
	}
	c := e.claim(t, seed.AnaID, walletv1.ClaimType_CLAIM_TYPE_PORTABILITY, walletv1.KeyType_KEY_TYPE_EMAIL, key)
	if c.GetIncoming() || c.GetStatus() != walletv1.ClaimStatus_CLAIM_STATUS_OPEN {
		t.Fatalf("claim = %v", c)
	}
	if again := e.claim(t, seed.AnaID, walletv1.ClaimType_CLAIM_TYPE_PORTABILITY, walletv1.KeyType_KEY_TYPE_EMAIL, key); again.GetId() != c.GetId() {
		t.Fatalf("claiming again = %v", again)
	}
	if _, err := e.bank.AcknowledgeClaim(ctx(t), c.GetId()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.bank.ConfirmClaim(ctx(t), c.GetId(), "USER_REQUESTED"); err != nil {
		t.Fatal(err)
	}
	req := &walletv1.ClaimRequest{AccountId: seed.AnaID, ClaimId: c.GetId()}
	for range 2 { // completing again is harmless
		res, err := e.keys.CompleteClaim(ctx(t), req)
		if err != nil || res.GetClaim().GetStatus() != walletv1.ClaimStatus_CLAIM_STATUS_COMPLETED {
			t.Fatalf("CompleteClaim = %v, %v", res, err)
		}
	}
	if !slices.Contains(e.list(t, seed.AnaID), key) {
		t.Error("the key is not the account's")
	}
	if got, err := e.lookup(t, key); err != nil || got.Account.Participant != walletISPB {
		t.Errorf("lookup = %+v, %v", got.Account, err)
	}
	t.Cleanup(func() { _, _ = e.keys.RemoveKey(ctx(t), &walletv1.RemoveKeyRequest{AccountId: seed.AnaID, Key: key}) })
}

// A key leaves the wallet: the worker tells the DICT the claim arrived and the customer confirms it.
func TestClaimPortabilityOut(t *testing.T) {
	e := setup(t)
	key := uniqueEmail(t)
	if _, err := e.register(t, seed.AnaID, walletv1.KeyType_KEY_TYPE_EMAIL, key, requestID(t)); err != nil {
		t.Fatal(err)
	}
	c, err := e.bank.CreateClaim(ctx(t), pix.ClaimPortability, key, pix.KeyEmail, alfaAccount, alfaOwner(anaCPF))
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); c.Status != pix.ClaimWaiting; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the wallet did not acknowledge the claim: %s", c.Status)
		}
		if c, err = e.bank.GetClaim(ctx(t), c.ID); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.claimOf(t, seed.AnaID, c.ID); !got.GetIncoming() {
		t.Fatalf("claim = %v", got)
	}
	if _, err := e.keys.RemoveKey(ctx(t), &walletv1.RemoveKeyRequest{AccountId: seed.AnaID, Key: key}); err == nil {
		t.Fatal("a claimed key was removed")
	}
	req := &walletv1.ClaimRequest{AccountId: seed.AnaID, ClaimId: c.ID}
	if _, err := e.keys.ConfirmClaim(ctx(t), req); err != nil {
		t.Fatalf("ConfirmClaim: %v", err)
	}
	if slices.Contains(e.list(t, seed.AnaID), key) {
		t.Error("the key is still the account's")
	}
	if _, err := e.bank.CompleteClaim(ctx(t), c.ID, requestID(t)); err != nil {
		t.Fatal(err)
	}
	if got, err := e.wallet.GetClaim(ctx(t), c.ID); err != nil || got.Status != pix.ClaimCompleted {
		t.Errorf("claim = %+v, %v", got, err)
	}
}

// A phone registered to another person is claimed and the claim given up.
func TestClaimOwnershipCancelled(t *testing.T) {
	e := setup(t)
	phone := uniquePhone(t)
	if _, err := e.bank.CreateEntry(ctx(t), pix.Entry{Key: phone, KeyType: pix.KeyPhone, Account: alfaAccount, Owner: alfaOwner("39053344705")},
		requestID(t)); err != nil {
		t.Fatal(err)
	}
	c := e.claim(t, seed.AnaID, walletv1.ClaimType_CLAIM_TYPE_OWNERSHIP, walletv1.KeyType_KEY_TYPE_PHONE, phone)
	req := &walletv1.ClaimRequest{AccountId: seed.AnaID, ClaimId: c.GetId()}
	if _, err := e.keys.CompleteClaim(ctx(t), req); err == nil {
		t.Fatal("completed before the holder confirmed")
	}
	res, err := e.keys.CancelClaim(ctx(t), req)
	if err != nil || res.GetClaim().GetStatus() != walletv1.ClaimStatus_CLAIM_STATUS_CANCELLED {
		t.Fatalf("CancelClaim = %v, %v", res, err)
	}
}
