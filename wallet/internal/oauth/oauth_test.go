package oauth_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"pixfake/wallet/internal/identity"
	"pixfake/wallet/internal/oauth"
)

var ana = identity.Principal{Kind: identity.Customer, ID: "11111111-1111-4111-8111-111111111111"}

func clock(t *time.Time) func() time.Time { return func() time.Time { return *t } }

func TestATokenIsBoundToTheCertificateItWasIssuedTo(t *testing.T) {
	i := oauth.NewIssuer()
	tok, err := i.Issue(ana, "thumb-a", []string{"cob.read"})
	if err != nil {
		t.Fatal(err)
	}
	g, err := i.Verify(tok.AccessToken, "thumb-a")
	if err != nil || g.Principal != ana || !slices.Equal(g.Scopes, []string{"cob.read"}) {
		t.Fatalf("grant = %+v, %v; want Ana with cob.read", g, err)
	}
	if _, err := i.Verify(tok.AccessToken, "thumb-b"); !errors.Is(err, oauth.ErrInvalidToken) {
		t.Errorf("the token over another certificate: %v; want ErrInvalidToken", err)
	}
}

func TestATokenExpiresAfterAnHour(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	i := oauth.NewIssuer().WithClock(clock(&now))
	tok, _ := i.Issue(ana, "t", nil)
	if tok.ExpiresIn != 3600 {
		t.Errorf("expires_in = %d, want 3600", tok.ExpiresIn)
	}
	now = now.Add(time.Hour - time.Second)
	if _, err := i.Verify(tok.AccessToken, "t"); err != nil {
		t.Errorf("a second before the end: %v", err)
	}
	now = now.Add(time.Second)
	if _, err := i.Verify(tok.AccessToken, "t"); !errors.Is(err, oauth.ErrInvalidToken) {
		t.Errorf("at the end: %v; want ErrInvalidToken", err)
	}
}

func TestNoScopeRequestedGrantsEveryScopeOfTheAPI(t *testing.T) {
	i := oauth.NewIssuer()
	tok, err := i.Issue(ana, "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	g, _ := i.Verify(tok.AccessToken, "t")
	if !slices.Equal(g.Scopes, oauth.Scopes) {
		t.Errorf("scopes = %v, want all %d", g.Scopes, len(oauth.Scopes))
	}
}

func TestAnUnknownScopeIsRefusedAndRepeatedOnesCountOnce(t *testing.T) {
	i := oauth.NewIssuer()
	if _, err := i.Issue(ana, "t", []string{"cob.read", "cob.delete"}); !errors.Is(err, oauth.ErrInvalidScope) {
		t.Errorf("unknown scope: %v; want ErrInvalidScope", err)
	}
	tok, err := i.Issue(ana, "t", []string{"pix.read", "cob.read", "pix.read"})
	if err != nil {
		t.Fatal(err)
	}
	if tok.Scope != "pix.read cob.read" {
		t.Errorf("scope = %q, want %q", tok.Scope, "pix.read cob.read")
	}
}

func TestUnknownAndEmptyTokensAreInvalid(t *testing.T) {
	i := oauth.NewIssuer()
	for _, tok := range []string{"", "nope", "AAAA"} {
		if _, err := i.Verify(tok, "t"); !errors.Is(err, oauth.ErrInvalidToken) {
			t.Errorf("token %q: %v; want ErrInvalidToken", tok, err)
		}
	}
}

func TestExpiredTokensAreForgottenWhenAnotherIsIssued(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	i := oauth.NewIssuer().WithClock(clock(&now))
	for range 5 {
		_, _ = i.Issue(ana, "t", nil)
	}
	now = now.Add(2 * time.Hour)
	_, _ = i.Issue(ana, "t", nil)
	if n := i.Len(); n != 1 {
		t.Errorf("tokens held = %d, want 1", n)
	}
}

func TestTwoTokensAreNeverTheSame(t *testing.T) {
	i := oauth.NewIssuer()
	a, _ := i.Issue(ana, "t", nil)
	b, _ := i.Issue(ana, "t", nil)
	if a.AccessToken == b.AccessToken || len(a.AccessToken) < 43 {
		t.Errorf("tokens %q and %q: want distinct and at least 256 bits", a.AccessToken, b.AccessToken)
	}
}
