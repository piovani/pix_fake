package e2e

import (
	"testing"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/seed"
)

func TestAJointAccountPaysAndIsPaid(t *testing.T) {
	e := setup(t)
	key, err := e.register(t, seed.ConjuntaID, walletv1.KeyType_KEY_TYPE_EVP, "", requestID(t))
	if err != nil {
		t.Fatal(err)
	}
	e.cleanup(t, seed.ConjuntaID, key.Key)
	ana, joint, bruno := e.balance(t), e.balanceOf(t, seed.ConjuntaID), e.balanceOf(t, seed.BrunoID)

	toJoint := e.resolve(t, key.Key)
	if !toJoint.BookTransfer || toJoint.Payee.Name != "Ana Souza" { // the holder of the account, its first owner (27.4); it used to be the account's own "Ana Souza e Bruno Lima"
		t.Fatalf("resolution of the joint account's key: %v", toJoint)
	}
	in, err := e.pay(t, toJoint.ResolutionId, 300, "to the joint account")
	if err != nil || in.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED {
		t.Fatalf("Ana pays the joint account: %v, %v", in, err)
	}
	if got := e.balanceOf(t, seed.ConjuntaID); got.AvailableCents != joint.AvailableCents+300 {
		t.Errorf("joint account: %v -> %v", joint, got)
	}
	if got := e.balance(t); got.AvailableCents != ana.AvailableCents-300 {
		t.Errorf("Ana: %v -> %v", ana, got)
	}

	res, err := e.payments.ResolveKey(ctx(t), &walletv1.ResolveKeyRequest{AccountId: seed.ConjuntaID, Key: "+5511999990002"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.pay(t, res.ResolutionId, 120, "from the joint account")
	if err != nil || out.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || out.AccountId != seed.ConjuntaID {
		t.Fatalf("the joint account pays Bruno: %v, %v", out, err)
	}
	if got := e.balanceOf(t, seed.ConjuntaID); got.AvailableCents != joint.AvailableCents+300-120 {
		t.Errorf("joint account after paying: %v", got)
	}
	if got := e.balanceOf(t, seed.BrunoID); got.AvailableCents != bruno.AvailableCents+120 {
		t.Errorf("Bruno: %v -> %v", bruno, got)
	}
}
