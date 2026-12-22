package grpcapi

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/contact"
)

// Contacts is what the API needs from the contact module.
type Contacts interface {
	Add(ctx context.Context, c contact.Contact) (contact.Contact, error)
	List(ctx context.Context, accountID string) ([]contact.Contact, error)
	Remove(ctx context.Context, accountID, id string) error
}

type contactService struct {
	walletv1.UnimplementedContactServiceServer
	contacts Contacts
}

// RegisterContacts serves wallet.v1.ContactService.
func RegisterContacts(s *grpc.Server, c Contacts) {
	walletv1.RegisterContactServiceServer(s, &contactService{contacts: c})
}

func (s *contactService) AddContact(ctx context.Context, req *walletv1.AddContactRequest) (*walletv1.AddContactResponse, error) {
	c, err := s.contacts.Add(ctx, contact.Contact{AccountID: req.GetAccountId(), Nickname: req.GetNickname(), Key: req.GetKey(),
		KeyType: keyTypes[req.GetKeyType()]})
	if err != nil {
		return nil, contactError("add contact", err)
	}
	return &walletv1.AddContactResponse{Contact: toProtoContact(c)}, nil
}

func (s *contactService) ListContacts(ctx context.Context, req *walletv1.ListContactsRequest) (*walletv1.ListContactsResponse, error) {
	list, err := s.contacts.List(ctx, req.GetAccountId())
	if err != nil {
		return nil, contactError("list contacts", err)
	}
	res := &walletv1.ListContactsResponse{}
	for _, c := range list {
		res.Contacts = append(res.Contacts, toProtoContact(c))
	}
	return res, nil
}

func (s *contactService) RemoveContact(ctx context.Context, req *walletv1.RemoveContactRequest) (*walletv1.RemoveContactResponse, error) {
	if err := s.contacts.Remove(ctx, req.GetAccountId(), req.GetContactId()); err != nil {
		return nil, contactError("remove contact", err)
	}
	return &walletv1.RemoveContactResponse{}, nil
}

func toProtoContact(c contact.Contact) *walletv1.Contact {
	out := &walletv1.Contact{Id: c.ID, Nickname: c.Nickname, Key: c.Key, CreatedAt: timestamppb.New(c.CreatedAt)}
	for p, d := range keyTypes {
		if d == c.KeyType {
			out.KeyType = p
		}
	}
	return out
}

func contactError(op string, err error) error {
	switch {
	case errors.Is(err, contact.ErrInvalid):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, contact.ErrExists):
		return status.Error(codes.AlreadyExists, "the key is already a contact")
	case errors.Is(err, contact.ErrFull):
		return status.Error(codes.FailedPrecondition, "too many contacts")
	case errors.Is(err, contact.ErrNotFound):
		return status.Error(codes.NotFound, "account not found")
	}
	slog.Error(op, "err", err)
	return status.Error(codes.Internal, "internal error")
}
