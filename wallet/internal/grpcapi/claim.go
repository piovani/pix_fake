package grpcapi

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/pixkey"
)

// Claims is what the key service needs, on top of Keys, to claim keys.
type Claims interface {
	Claim(ctx context.Context, in pixkey.ClaimInput) (pix.Claim, error)
	Claims(ctx context.Context, accountID string) ([]pix.Claim, error)
	ConfirmClaim(ctx context.Context, accountID, id string) (pix.Claim, error)
	CancelClaim(ctx context.Context, accountID, id string) (pix.Claim, error)
	CompleteClaim(ctx context.Context, accountID, id string) (pix.Claim, error)
}

var claimTypes = map[walletv1.ClaimType]string{
	walletv1.ClaimType_CLAIM_TYPE_PORTABILITY: pix.ClaimPortability,
	walletv1.ClaimType_CLAIM_TYPE_OWNERSHIP:   pix.ClaimOwnership,
}

var claimStatuses = map[string]walletv1.ClaimStatus{
	pix.ClaimOpen:      walletv1.ClaimStatus_CLAIM_STATUS_OPEN,
	pix.ClaimWaiting:   walletv1.ClaimStatus_CLAIM_STATUS_WAITING_RESOLUTION,
	pix.ClaimConfirmed: walletv1.ClaimStatus_CLAIM_STATUS_CONFIRMED,
	pix.ClaimCancelled: walletv1.ClaimStatus_CLAIM_STATUS_CANCELLED,
	pix.ClaimCompleted: walletv1.ClaimStatus_CLAIM_STATUS_COMPLETED,
}

func (s *keyService) claims() (Claims, error) {
	c, ok := s.keys.(Claims)
	if !ok {
		return nil, status.Error(codes.Unimplemented, "claims are not available")
	}
	return c, nil
}

// incoming is told by the accounts of the two sides: the claimer's is in the claim.
func (s *keyService) toProtoClaim(ctx context.Context, accountID string, c pix.Claim) *walletv1.Claim {
	out := &walletv1.Claim{Id: c.ID, Key: c.Key, Status: claimStatuses[c.Status]}
	for p, d := range claimTypes {
		if d == c.Type {
			out.Type = p
		}
	}
	for p, d := range keyTypes {
		if d == c.KeyType {
			out.KeyType = p
		}
	}
	if !c.ResolutionPeriodEnd.IsZero() {
		out.ResolutionPeriodEnd = timestamppb.New(c.ResolutionPeriodEnd)
	}
	if !c.CompletionPeriodEnd.IsZero() {
		out.CompletionPeriodEnd = timestamppb.New(c.CompletionPeriodEnd)
	}
	if i, ok := s.keys.(interface {
		Incoming(ctx context.Context, accountID string, c pix.Claim) bool
	}); ok {
		out.Incoming = i.Incoming(ctx, accountID, c)
	}
	return out
}

func (s *keyService) ClaimKey(ctx context.Context, req *walletv1.ClaimKeyRequest) (*walletv1.ClaimKeyResponse, error) {
	claims, err := s.claims()
	if err != nil {
		return nil, err
	}
	c, err := claims.Claim(ctx, pixkey.ClaimInput{AccountID: req.GetAccountId(), ClaimType: claimTypes[req.GetType()],
		Type: keyTypes[req.GetKeyType()], Key: req.GetKey()})
	if err != nil {
		return nil, keyError("claim key", err)
	}
	return &walletv1.ClaimKeyResponse{Claim: s.toProtoClaim(ctx, req.GetAccountId(), c)}, nil
}

func (s *keyService) ListClaims(ctx context.Context, req *walletv1.ListClaimsRequest) (*walletv1.ListClaimsResponse, error) {
	claims, err := s.claims()
	if err != nil {
		return nil, err
	}
	list, err := claims.Claims(ctx, req.GetAccountId())
	if err != nil {
		return nil, keyError("list claims", err)
	}
	res := &walletv1.ListClaimsResponse{}
	for _, c := range list {
		res.Claims = append(res.Claims, s.toProtoClaim(ctx, req.GetAccountId(), c))
	}
	return res, nil
}

func (s *keyService) operate(ctx context.Context, op string, req *walletv1.ClaimRequest,
	run func(Claims) func(context.Context, string, string) (pix.Claim, error)) (*walletv1.ClaimResponse, error) {
	claims, err := s.claims()
	if err != nil {
		return nil, err
	}
	c, err := run(claims)(ctx, req.GetAccountId(), req.GetClaimId())
	if err != nil {
		return nil, keyError(op, err)
	}
	return &walletv1.ClaimResponse{Claim: s.toProtoClaim(ctx, req.GetAccountId(), c)}, nil
}

func (s *keyService) ConfirmClaim(ctx context.Context, req *walletv1.ClaimRequest) (*walletv1.ClaimResponse, error) {
	return s.operate(ctx, "confirm claim", req, func(c Claims) func(context.Context, string, string) (pix.Claim, error) { return c.ConfirmClaim })
}

func (s *keyService) CancelClaim(ctx context.Context, req *walletv1.ClaimRequest) (*walletv1.ClaimResponse, error) {
	return s.operate(ctx, "cancel claim", req, func(c Claims) func(context.Context, string, string) (pix.Claim, error) { return c.CancelClaim })
}

func (s *keyService) CompleteClaim(ctx context.Context, req *walletv1.ClaimRequest) (*walletv1.ClaimResponse, error) {
	return s.operate(ctx, "complete claim", req, func(c Claims) func(context.Context, string, string) (pix.Claim, error) { return c.CompleteClaim })
}
