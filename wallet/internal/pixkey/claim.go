package pixkey

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/clock"
)

var (
	ErrClaimNotFound = errors.New("pixkey: claim not found")
	ErrClaimRefused  = errors.New("pixkey: claim operation refused")
)

// ClaimDirectory is what claims need from the DICT.
type ClaimDirectory interface {
	CreateClaim(ctx context.Context, claimType, key string, kt pix.KeyType, a pix.Account, o pix.Owner) (pix.Claim, error)
	GetClaim(ctx context.Context, id string) (pix.Claim, error)
	DonorClaims(ctx context.Context, statuses ...string) ([]pix.Claim, error)
	ClaimerClaims(ctx context.Context) ([]pix.Claim, error)
	AcknowledgeClaim(ctx context.Context, id string) (pix.Claim, error)
	ConfirmClaim(ctx context.Context, id, reason string) (pix.Claim, error)
	CancelClaim(ctx context.Context, id, reason string) (pix.Claim, error)
	CompleteClaim(ctx context.Context, id, requestID string) (pix.Claim, error)
}

// ClaimStore remembers which accounts a claim concerns: the DICT only knows participants.
type ClaimStore interface {
	SaveClaim(ctx context.Context, claimID, accountID string) error
	ClaimsOf(ctx context.Context, accountID string) ([]string, error)
}

// WithClaims turns the claims of keys on.
func (s *Service) WithClaims(dict ClaimDirectory, store ClaimStore) *Service {
	s.claimDict, s.claimStore = dict, store
	return s
}

type ClaimInput struct {
	AccountID string
	ClaimType string // pix.ClaimPortability or pix.ClaimOwnership
	Type      pix.KeyType
	Key       string
}

// Claim asks for a key registered elsewhere. Its donor has to confirm it before Complete.
func (s *Service) Claim(ctx context.Context, in ClaimInput) (pix.Claim, error) {
	if in.AccountID == "" || in.Key == "" {
		return pix.Claim{}, fmt.Errorf("%w: account and key required", ErrInvalid)
	}
	acct, err := s.accounts.Account(ctx, in.AccountID)
	if err != nil {
		return pix.Claim{}, err
	}
	if (in.Type == pix.KeyCPF || in.Type == pix.KeyCNPJ) && in.Key != acct.TaxID {
		return pix.Claim{}, fmt.Errorf("%w: %s key must match the holder", ErrInvalid, in.Type)
	}
	e := s.entry(RegisterInput{Type: in.Type, Key: in.Key}, acct)
	c, err := s.claimDict.CreateClaim(ctx, in.ClaimType, in.Key, in.Type, e.Account, e.Owner)
	var api *pix.APIError
	if errors.As(err, &api) && api.Kind == "ClaimAlreadyExistsForKey" {
		// an earlier call may have opened it and stopped before noting it
		made, lerr := s.claimDict.ClaimerClaims(ctx)
		if lerr != nil {
			return pix.Claim{}, claimError(lerr)
		}
		for _, m := range made {
			if m.Key == in.Key && m.Type == in.ClaimType && m.Account.Branch == acct.Branch && m.Account.AccountNumber == acct.Number {
				c, err = m, nil
			}
		}
	}
	if err != nil {
		return pix.Claim{}, claimError(err)
	}
	return c, s.claimStore.SaveClaim(ctx, c.ID, acct.ID)
}

// Claims lists the claims an account made and those on its keys.
func (s *Service) Claims(ctx context.Context, accountID string) ([]pix.Claim, error) {
	if accountID == "" {
		return nil, fmt.Errorf("%w: account required", ErrInvalid)
	}
	if _, err := s.accounts.Account(ctx, accountID); err != nil {
		return nil, err
	}
	if _, err := s.incoming(ctx); err != nil {
		return nil, claimError(err)
	}
	ids, err := s.claimStore.ClaimsOf(ctx, accountID)
	if err != nil {
		return nil, err
	}
	out := make([]pix.Claim, 0, len(ids))
	for _, id := range ids {
		c, err := s.claimDict.GetClaim(ctx, id)
		if errors.Is(err, pix.ErrNotFound) {
			continue // the DICT was reset
		}
		if err != nil {
			return nil, claimError(err)
		}
		out = append(out, c)
	}
	return out, nil
}

// incoming reads the claims on the wallet's keys that are not over and notes which account each one concerns.
func (s *Service) incoming(ctx context.Context) ([]pix.Claim, error) {
	claims, err := s.claimDict.DonorClaims(ctx, pix.ClaimOpen, pix.ClaimWaiting, pix.ClaimConfirmed)
	if err != nil {
		return nil, err
	}
	for _, c := range claims {
		k, found, err := s.store.ByKey(ctx, c.Key)
		if err != nil {
			return nil, err
		}
		if found {
			if err := s.claimStore.SaveClaim(ctx, c.ID, k.AccountID); err != nil {
				return nil, err
			}
		}
	}
	return claims, nil
}

// SweepClaims follows the claims on the wallet's keys: it tells the DICT they were received, drops the keys given away
// and, when the customer did not answer in time, does what the DICT expects of the donor by default: an ownership claim
// is confirmed and a portability cancelled.
func (s *Service) SweepClaims(ctx context.Context) (acted int, _ error) {
	claims, err := s.incoming(ctx)
	if err != nil {
		return 0, err
	}
	for _, c := range claims {
		var err error
		lapsed := !c.ResolutionPeriodEnd.IsZero() && clock.Now().After(c.ResolutionPeriodEnd)
		switch {
		case c.Status == pix.ClaimOpen:
			_, err = s.claimDict.AcknowledgeClaim(ctx, c.ID)
		case c.Status == pix.ClaimWaiting && lapsed && c.Type == pix.ClaimOwnership:
			if _, err = s.claimDict.ConfirmClaim(ctx, c.ID, "DEFAULT_OPERATION"); err == nil {
				err = s.store.Delete(ctx, c.Key)
			}
		case c.Status == pix.ClaimWaiting && lapsed:
			_, err = s.claimDict.CancelClaim(ctx, c.ID, "DEFAULT_OPERATION")
		case c.Status == pix.ClaimConfirmed: // a confirmation whose local removal did not happen
			err = s.store.Delete(ctx, c.Key)
		}
		if err != nil {
			slog.Warn("follow claim", "claim", c.ID, "err", err)
		} else if c.Status == pix.ClaimOpen || lapsed && c.Status == pix.ClaimWaiting {
			acted++
		}
	}
	return acted, nil
}

// claimOf returns a claim that concerns the account.
func (s *Service) claimOf(ctx context.Context, accountID, id string) (pix.Claim, error) {
	if accountID == "" || id == "" {
		return pix.Claim{}, fmt.Errorf("%w: account and claim required", ErrInvalid)
	}
	if _, err := s.accounts.Account(ctx, accountID); err != nil {
		return pix.Claim{}, err
	}
	if _, err := s.incoming(ctx); err != nil {
		return pix.Claim{}, claimError(err)
	}
	ids, err := s.claimStore.ClaimsOf(ctx, accountID)
	if err != nil {
		return pix.Claim{}, err
	}
	for _, known := range ids {
		if known == id {
			c, err := s.claimDict.GetClaim(ctx, id)
			return c, claimError(err)
		}
	}
	return pix.Claim{}, ErrClaimNotFound
}

// donorOf tells whether the account holds, or held, the claimed key: the claim is not one it made.
func (s *Service) donorOf(c pix.Claim, number string) bool {
	return c.DonorParticipant == s.ispb && (c.Account.Participant != s.ispb || c.Account.AccountNumber != number)
}

// Incoming tells a claim on the account's key from one the account made.
func (s *Service) Incoming(ctx context.Context, accountID string, c pix.Claim) bool {
	acct, err := s.accounts.Account(ctx, accountID)
	return err == nil && s.donorOf(c, acct.Number)
}

// ConfirmClaim is the customer agreeing to give the key away.
func (s *Service) ConfirmClaim(ctx context.Context, accountID, id string) (pix.Claim, error) {
	c, err := s.claimOf(ctx, accountID, id)
	if err != nil {
		return pix.Claim{}, err
	}
	acct, err := s.accounts.Account(ctx, accountID)
	if err != nil {
		return pix.Claim{}, err
	}
	if !s.donorOf(c, acct.Number) {
		return pix.Claim{}, fmt.Errorf("%w: only the holder of the key confirms", ErrClaimRefused)
	}
	if c.Status == pix.ClaimOpen {
		if _, err := s.claimDict.AcknowledgeClaim(ctx, id); err != nil {
			return pix.Claim{}, claimError(err)
		}
	}
	if c, err = s.claimDict.ConfirmClaim(ctx, id, string(pix.ReasonUserRequested)); err != nil {
		return pix.Claim{}, claimError(err)
	}
	return c, s.store.Delete(ctx, c.Key)
}

// CancelClaim is the customer giving up a claim made, or refusing one on their key.
func (s *Service) CancelClaim(ctx context.Context, accountID, id string) (pix.Claim, error) {
	if _, err := s.claimOf(ctx, accountID, id); err != nil {
		return pix.Claim{}, err
	}
	c, err := s.claimDict.CancelClaim(ctx, id, string(pix.ReasonUserRequested))
	return c, claimError(err)
}

// CompleteClaim takes the key once its donor let it go. It can be repeated.
func (s *Service) CompleteClaim(ctx context.Context, accountID, id string) (pix.Claim, error) {
	c, err := s.claimOf(ctx, accountID, id)
	if err != nil {
		return pix.Claim{}, err
	}
	acct, err := s.accounts.Account(ctx, accountID)
	if err != nil {
		return pix.Claim{}, err
	}
	if s.donorOf(c, acct.Number) {
		return pix.Claim{}, fmt.Errorf("%w: only who made the claim completes it", ErrClaimRefused)
	}
	// the claim id, a UUID v4, is the RequestId of the entry it makes
	if c, err = s.claimDict.CompleteClaim(ctx, id, id); err != nil {
		return pix.Claim{}, claimError(err)
	}
	_, err = s.store.Insert(ctx, Key{Key: c.Key, Type: c.KeyType, AccountID: accountID, RequestID: id})
	return c, err
}

func claimError(err error) error {
	var api *pix.APIError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pix.ErrNotFound):
		return ErrClaimNotFound
	case errors.Is(err, pix.ErrForbidden), errors.Is(err, pix.ErrConflict):
		return fmt.Errorf("%w: %v", ErrClaimRefused, err)
	case errors.As(err, &api) && (api.Kind == "ClaimKeyNotFound" || api.Kind == "ClaimTypeInconsistent"):
		return fmt.Errorf("%w: %v", ErrClaimRefused, err)
	case errors.Is(err, pix.ErrBadRequest):
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return err
}
