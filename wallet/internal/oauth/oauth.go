// Package oauth is the OAuth 2.0 of the API Pix (phase 8, stage 2): the client credentials grant over mTLS, as the API Pix
// OpenAPI describes it (securitySchemes.OAuth2, tokenUrl /oauth/token). The client is the one its certificate names
// (RFC 8705, tls_client_auth), so there is no client secret, and every token is bound to the certificate it was issued to
// (RFC 8705 section 3, the x5t#S256 thumbprint): a token stolen without the key is useless.
package oauth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"pixfake/wallet/internal/identity"
)

// Scopes are the scopes of securitySchemes.OAuth2 in wallet/docs/api-pix/openapi-2.10.0.yaml. A test keeps the list equal to it.
var Scopes = []string{
	"cob.write", "cob.read", "cobr.write", "cobr.read", "rec.write", "rec.read", "solicrec.write", "solicrec.read",
	"cobv.write", "cobv.read", "lotecobv.write", "lotecobv.read", "pix.write", "pix.read",
	"webhook.read", "webhook.write", "webhookrec.read", "webhookrec.write", "webhookcobr.read", "webhookcobr.write",
	"payloadlocation.write", "payloadlocation.read", "payloadlocationrec.write", "payloadlocationrec.read",
}

// TTL is how long a token lasts, the one hour the Bacen examples use.
const TTL = time.Hour

var (
	// ErrInvalidToken is a token that is unknown, expired or presented over a certificate that is not its own: all alike,
	// so the answer tells nothing about which.
	ErrInvalidToken = errors.New("oauth: invalid token")
	// ErrInvalidScope is a scope the API does not have.
	ErrInvalidScope = errors.New("oauth: invalid scope")
)

// Grant is what a valid token stands for.
type Grant struct {
	Principal identity.Principal
	Scopes    []string
}

// Has reports whether the grant carries scope.
func (g Grant) Has(scope string) bool { return slices.Contains(g.Scopes, scope) }

// Token is the answer of the token endpoint (RFC 6749 section 5.1).
type Token struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	Scope       string `json:"scope"`
}

type entry struct {
	grant      Grant
	thumbprint string
	expires    time.Time
}

// Issuer makes and checks the tokens. They live in memory: a restart of the wallet drops them and the clients ask again,
// as they do when a token expires.
type Issuer struct {
	mu     sync.Mutex
	tokens map[[32]byte]entry // by the SHA-256 of the token, so what the issuer holds cannot be presented
	now    func() time.Time
}

func NewIssuer() *Issuer { return &Issuer{tokens: map[[32]byte]entry{}, now: time.Now} }

// WithClock is for tests.
func (i *Issuer) WithClock(now func() time.Time) *Issuer {
	i.now = now
	return i
}

// Thumbprint is the x5t#S256 of a certificate: the base64url SHA-256 of its DER.
func Thumbprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Issue makes a token for p, bound to the certificate with the given thumbprint. No requested scope means every scope of the
// API; an unknown one is ErrInvalidScope.
func (i *Issuer) Issue(p identity.Principal, thumbprint string, requested []string) (Token, error) {
	var scopes []string
	for _, s := range requested {
		if !slices.Contains(Scopes, s) {
			return Token{}, ErrInvalidScope
		}
		if !slices.Contains(scopes, s) {
			scopes = append(scopes, s)
		}
	}
	if len(scopes) == 0 {
		scopes = slices.Clone(Scopes)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return Token{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)

	i.mu.Lock()
	defer i.mu.Unlock()
	now := i.now()
	for k, e := range i.tokens {
		if !now.Before(e.expires) {
			delete(i.tokens, k)
		}
	}
	i.tokens[sha256.Sum256([]byte(token))] = entry{grant: Grant{Principal: p, Scopes: scopes}, thumbprint: thumbprint, expires: now.Add(TTL)}
	return Token{AccessToken: token, TokenType: "Bearer", ExpiresIn: int(TTL / time.Second), Scope: strings.Join(scopes, " ")}, nil
}

// Verify is what token stands for, when it is presented over the certificate with the given thumbprint.
func (i *Issuer) Verify(token, thumbprint string) (Grant, error) {
	i.mu.Lock()
	e, ok := i.tokens[sha256.Sum256([]byte(token))]
	now := i.now()
	i.mu.Unlock()
	if !ok || !now.Before(e.expires) || subtle.ConstantTimeCompare([]byte(e.thumbprint), []byte(thumbprint)) != 1 {
		return Grant{}, ErrInvalidToken
	}
	return e.grant, nil
}

// Len is how many tokens the issuer holds, expired ones included until the next Issue.
func (i *Issuer) Len() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return len(i.tokens)
}

// TokenEndpoint is POST /oauth/token: the client credentials grant, for the client the certificate of the connection names
// (v has already checked the chain in the handshake). The body is the form of RFC 6749: grant_type=client_credentials and,
// optionally, scope as a space separated list. Errors are the ones of RFC 6749 section 5.2.
func (i *Issuer) TokenEndpoint(v *identity.Verifier) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		fail := func(status int, code string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
		}
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			fail(http.StatusUnauthorized, "invalid_client")
			return
		}
		p, err := v.Principal(*r.TLS)
		if err != nil {
			fail(http.StatusUnauthorized, "invalid_client")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		if err := r.ParseForm(); err != nil || r.PostForm == nil {
			fail(http.StatusBadRequest, "invalid_request")
			return
		}
		if r.PostForm.Get("grant_type") != "client_credentials" {
			fail(http.StatusBadRequest, "unsupported_grant_type")
			return
		}
		tok, err := i.Issue(p, Thumbprint(r.TLS.PeerCertificates[0]), strings.Fields(r.PostForm.Get("scope")))
		if errors.Is(err, ErrInvalidScope) {
			fail(http.StatusBadRequest, "invalid_scope")
			return
		}
		if err != nil {
			fail(http.StatusInternalServerError, "server_error")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(tok)
	})
}
