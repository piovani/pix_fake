// Package identity says who is calling the wallet: a customer or an operator, named by the client certificate that the
// caller presented in the TLS handshake (phase 8). Nothing the caller writes in a header decides it.
package identity

import (
	"context"
	"errors"
	"net/url"
	"regexp"
)

// Kind is what a principal is.
type Kind string

const (
	// Customer is a customer of the wallet; it acts only as itself.
	Customer Kind = "customer"
	// Operator is staff or a tool (the simulator, a back office); it is allowed on every account.
	Operator Kind = "operator"
)

// Principal is the identity a certificate names.
type Principal struct {
	Kind Kind
	ID   string
}

// ErrNoPrincipal is what a certificate whose URI SAN is not ours gets.
var ErrNoPrincipal = errors.New("identity: the certificate names no principal")

var grammar = regexp.MustCompile(`^urn:pixfake:(customer:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|operator:[a-z][a-z0-9-]{1,30})$`)

// ParsePrincipal reads urn:pixfake:customer:<uuid> and urn:pixfake:operator:<name>.
func ParsePrincipal(uri *url.URL) (Principal, error) {
	if uri == nil || !grammar.MatchString(uri.String()) {
		return Principal{}, ErrNoPrincipal
	}
	rest := uri.Opaque[len("pixfake:"):]
	if uri.Scheme != "urn" || len(rest) == 0 {
		return Principal{}, ErrNoPrincipal
	}
	kind, id, _ := cutColon(rest)
	return Principal{Kind: Kind(kind), ID: id}, nil
}

func cutColon(s string) (before, after string, found bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == ':' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

type contextKey struct{}

// WithPrincipal returns ctx carrying p.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, contextKey{}, p)
}

// FromContext is the principal a server put in ctx, if it did.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(contextKey{}).(Principal)
	return p, ok
}
