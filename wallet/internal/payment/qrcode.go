package payment

import (
	"context"
	"errors"
	"fmt"

	"pixfake/wallet/internal/brcode"
	"pixfake/wallet/internal/ledger"
)

var (
	ErrQRCodeInvalid     = errors.New("payment: invalid QR code")
	ErrQRCodeUnsupported = errors.New("payment: QR code not supported")
)

const (
	InitiationStatic  = "QRES"
	InitiationDynamic = "QRDN"

	DefaultCity = "SAO PAULO"
)

type StaticQRInput struct {
	AccountID   string
	Key         string
	AmountCents int64  // 0 lets the payer choose
	TxID        string // up to 25 letters and digits; empty for none
	Info        string
}

// StaticQRCode makes the BR Code ("Pix Copia e Cola") of a static QR code for a key of the account. Nothing is stored: the
// payment comes back with the txid.
func (s *Service) StaticQRCode(ctx context.Context, in StaticQRInput) (string, error) {
	if in.AccountID == "" || in.Key == "" {
		return "", fmt.Errorf("%w: account and key required", ErrInvalid)
	}
	acct, err := s.accounts.Account(ctx, in.AccountID)
	if err != nil {
		return "", err
	}
	if acct.Status != ledger.Active {
		return "", fmt.Errorf("%w: account not active", ErrInvalid)
	}
	owner, found, err := s.keys.AccountOf(ctx, in.Key)
	if err != nil {
		return "", err
	}
	if !found || owner != acct.ID {
		return "", fmt.Errorf("%w: the key is not of the account", ErrInvalid)
	}
	name := brcode.Fold(acct.HolderName)
	if len(name) > brcode.MaxName {
		name = name[:brcode.MaxName]
	}
	payload, err := brcode.Encode(brcode.Code{
		Key: in.Key, Info: in.Info, AmountCents: in.AmountCents, TxID: in.TxID, Name: name, City: s.city,
	})
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return payload, nil
}

// QRResolution is a resolution of a QR code, with what the payer is shown besides the payee.
type QRResolution struct {
	Resolution
	Info string
}

// ResolveQRCode reads a BR Code and resolves its key as ResolveKey does; the payment then carries the code's txid and
// amount.
func (s *Service) ResolveQRCode(ctx context.Context, accountID, payload string) (QRResolution, error) {
	code, err := brcode.Parse(payload)
	switch {
	case errors.Is(err, brcode.ErrUnsupported):
		return QRResolution{}, fmt.Errorf("%w: %v", ErrQRCodeUnsupported, err)
	case err != nil:
		return QRResolution{}, fmt.Errorf("%w: %v", ErrQRCodeInvalid, err)
	case code.Dynamic():
		return QRResolution{}, fmt.Errorf("%w: dynamic QR codes are not supported yet", ErrQRCodeUnsupported)
	}
	res, err := s.resolve(ctx, Resolution{
		AccountID: accountID, Key: code.Key, Initiation: InitiationStatic, TxID: code.TxID, AmountCents: code.AmountCents,
	})
	if err != nil {
		return QRResolution{}, err
	}
	return QRResolution{Resolution: res, Info: code.Info}, nil
}
