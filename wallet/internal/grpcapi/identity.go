package grpcapi

import (
	"context"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"pixfake/wallet/internal/identity"
)

// Identity serves the API over TLS with a required client certificate, and puts the principal that the certificate names
// in the context of every call. It goes before Authorization in the options of New.
func Identity(v *identity.Verifier) []grpc.ServerOption {
	return []grpc.ServerOption{
		grpc.Creds(credentials.NewTLS(v.TLSConfig())),
		grpc.ChainUnaryInterceptor(principalInterceptor(v)),
	}
}

func principalInterceptor(v *identity.Verifier) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		p, ok := peer.FromContext(ctx)
		if !ok {
			return nil, status.Error(codes.Unauthenticated, "unauthenticated")
		}
		info, ok := p.AuthInfo.(credentials.TLSInfo)
		if !ok {
			return nil, status.Error(codes.Unauthenticated, "unauthenticated")
		}
		principal, err := v.Principal(info.State)
		if err != nil {
			return nil, status.Error(codes.Unauthenticated, "unauthenticated")
		}
		return next(identity.WithPrincipal(ctx, principal), req)
	}
}
