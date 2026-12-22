package e2e

import (
	"testing"

	"google.golang.org/grpc/codes"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/seed"
)

// A saved key is resolved and paid like any other.
func TestPayAContact(t *testing.T) {
	e := needSPI(t)
	contacts := walletv1.NewContactServiceClient(dialWallet(t, operator))
	const key = "+5511999990002"
	add := &walletv1.AddContactRequest{AccountId: seed.AnaID, Nickname: "Bruno", Key: key, KeyType: walletv1.KeyType_KEY_TYPE_PHONE}
	res, err := contacts.AddContact(ctx(t), add)
	if err != nil {
		t.Fatalf("AddContact: %v", err)
	}
	id := res.GetContact().GetId()
	remove := &walletv1.RemoveContactRequest{AccountId: seed.AnaID, ContactId: id}
	t.Cleanup(func() { _, _ = contacts.RemoveContact(ctx(t), remove) })
	_, err = contacts.AddContact(ctx(t), add)
	wantCode(t, "adding it again", err, codes.AlreadyExists)

	list, err := contacts.ListContacts(ctx(t), &walletv1.ListContactsRequest{AccountId: seed.AnaID})
	if err != nil || len(list.GetContacts()) != 1 {
		t.Fatalf("ListContacts = %v, %v", list, err)
	}
	if _, err := e.pay(t, e.resolve(t, list.GetContacts()[0].GetKey()).GetResolutionId(), 3, "contact"); err != nil {
		t.Fatalf("paying the contact: %v", err)
	}

	// Bruno cannot reach Ana's contacts
	needMTLS(t)
	other := walletv1.NewContactServiceClient(dialWallet(t, "customer-bruno"))
	_, err = other.ListContacts(ctx(t), &walletv1.ListContactsRequest{AccountId: seed.AnaID})
	wantCode(t, "listing another's contacts", err, codes.PermissionDenied)
	_, err = other.RemoveContact(ctx(t), remove)
	wantCode(t, "removing another's contact", err, codes.PermissionDenied)
}
