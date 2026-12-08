package payment

import (
	"context"
	"fmt"
)

const maxReceivedPage = 1000

// ReceivedPix lists the settled payments an account received, for the API Pix (GET /pix). Limit 0 means 100.
func (s *Service) ReceivedPix(ctx context.Context, q ReceivedQuery) ([]Payment, int, error) {
	switch {
	case q.AccountID == "":
		return nil, 0, fmt.Errorf("%w: account required", ErrInvalid)
	case q.Limit < 0 || q.Limit > maxReceivedPage || q.Offset < 0:
		return nil, 0, fmt.Errorf("%w: page out of range", ErrInvalid)
	case q.Limit == 0:
		q.Limit = 100
	}
	return s.store.Received(ctx, q)
}

// ReceivedByEndToEnd is a settled payment the account received.
func (s *Service) ReceivedByEndToEnd(ctx context.Context, accountID, endToEndID string) (Payment, error) {
	p, found, err := s.store.ByEndToEnd(ctx, endToEndID, Inbound)
	if err != nil {
		return Payment{}, err
	}
	if !found || p.AccountID != accountID || p.Status != Settled || p.Type == TypeReturn {
		return Payment{}, ErrPaymentNotFound
	}
	return p, nil
}
