package pixapi

import (
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/oauth"
	"pixfake/wallet/internal/pixapi/contract"
)

const form = "Content-Type"

// oauthFixture is the API behind tokens, with a clock the test moves.
type oauthFixture struct {
	*mtlsFixture
	now time.Time
}

func newOAuthFixture(t *testing.T) *oauthFixture {
	t.Helper()
	o := &oauthFixture{now: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)}
	o.mtlsFixture = newMTLSFixtureWith(t, oauth.NewIssuer().WithClock(func() time.Time { return o.now }))
	return o
}

// token asks for a token as the holder of the customer certificate id, with the scopes given (none: the default).
func (o *oauthFixture) token(t *testing.T, id string, scopes ...string) string {
	t.Helper()
	body := "grant_type=client_credentials"
	if len(scopes) > 0 {
		body += "&scope=" + strings.Join(scopes, "+")
	}
	code, out, err := o.do(t, o.cert("customer", id), http.MethodPost, "/oauth/token", body, "", form, "application/x-www-form-urlencoded")
	if err != nil || code != http.StatusOK {
		t.Fatalf("token: %d %s, %v", code, out, err)
	}
	var tok oauth.Token
	if err := json.Unmarshal([]byte(out), &tok); err != nil {
		t.Fatal(err)
	}
	return tok.AccessToken
}

func bearer(token string) []string { return []string{"Authorization", "Bearer " + token} }

func TestTheTokenEndpointIssuesABearerTokenToTheHolderOfACertificate(t *testing.T) {
	o := newOAuthFixture(t)

	code, out, err := o.do(t, o.cert("customer", anaID), http.MethodPost, "/oauth/token", "grant_type=client_credentials&scope=cob.read+pix.read", "",
		form, "application/x-www-form-urlencoded")

	var tok oauth.Token
	if err != nil || code != http.StatusOK || json.Unmarshal([]byte(out), &tok) != nil {
		t.Fatalf("answer %d %s, %v", code, out, err)
	}
	if tok.TokenType != "Bearer" || tok.ExpiresIn != 3600 || tok.Scope != "cob.read pix.read" || len(tok.AccessToken) < 43 {
		t.Errorf("token = %+v; want a Bearer token of one hour with the scopes asked", tok)
	}
}

func TestTheTokenEndpointRefusesWhatRFC6749Refuses(t *testing.T) {
	o := newOAuthFixture(t)
	for name, c := range map[string]struct{ body, error string }{
		"another grant": {"grant_type=password&username=a&password=b", "unsupported_grant_type"},
		"no grant":      {"scope=cob.read", "unsupported_grant_type"},
		"unknown scope": {"grant_type=client_credentials&scope=cob.read+cob.delete", "invalid_scope"},
		"not a form":    {"%zz", "invalid_request"},
	} {
		t.Run(name, func(t *testing.T) {
			code, out, err := o.do(t, o.cert("customer", anaID), http.MethodPost, "/oauth/token", c.body, "", form, "application/x-www-form-urlencoded")
			if err != nil || code != http.StatusBadRequest || !strings.Contains(out, c.error) {
				t.Errorf("answer %d %s, %v; want 400 %s", code, out, err, c.error)
			}
		})
	}
}

func TestACallWithoutAValidTokenIs401AndNeverReachesAHandler(t *testing.T) {
	o := newOAuthFixture(t)
	valid := o.token(t, anaID)
	o.now = o.now.Add(2 * time.Hour)
	for name, h := range map[string][]string{
		"no token":         nil,
		"not a bearer":     {"Authorization", "Basic YTpi"},
		"garbage":          bearer("garbage"),
		"an expired token": bearer(valid),
		"empty":            {"Authorization", "Bearer "},
	} {
		t.Run(name, func(t *testing.T) {
			code, _, err := o.do(t, o.cert("customer", anaID), http.MethodGet, "/api/v2/cob/"+txID, "", anaID, h...)
			if err != nil || code != http.StatusUnauthorized || o.charges.accountID != "" {
				t.Errorf("answer %d, %v, handlers acted for %q; want 401 and no handler", code, err, o.charges.accountID)
			}
		})
	}
}

func TestATokenOverAnotherCertificateIsRefused(t *testing.T) {
	o := newOAuthFixture(t)
	anas := o.token(t, anaID)

	code, _, err := o.do(t, o.cert("customer", brunoID), http.MethodGet, "/api/v2/cob/"+txID, "", brunoID, bearer(anas)...)

	if err != nil || code != http.StatusUnauthorized || o.charges.accountID != "" {
		t.Errorf("Ana's token over Bruno's certificate: %d, %v, handlers acted for %q; want 401", code, err, o.charges.accountID)
	}
}

func TestATokenWithoutTheScopeOfTheRouteIs403AndNamesIt(t *testing.T) {
	o := newOAuthFixture(t)
	read := o.token(t, anaID, "cob.read")

	for name, r := range map[string]struct{ method, path, body, scope string }{
		"write a charge":   {http.MethodPut, "/api/v2/cob/" + txID, putCobBody, "cob.write"},
		"read a due one":   {http.MethodGet, "/api/v2/cobv/" + txID, "", "cobv.read"},
		"list Pix":         {http.MethodGet, "/api/v2/pix" + window, "", "pix.read"},
		"create a payload": {http.MethodPost, "/api/v2/loc", "{}", "payloadlocation.write"},
	} {
		t.Run(name, func(t *testing.T) {
			code, _, err := o.do(t, o.cert("customer", anaID), r.method, r.path, r.body, anaID, bearer(read)...)
			if err != nil || code != http.StatusForbidden || o.charges.accountID != "" {
				t.Errorf("answer %d, %v, handlers acted for %q; want 403 and no handler", code, err, o.charges.accountID)
			}
		})
	}
}

func TestATokenWithTheScopeReachesTheHandlerAndTheAccountIsStillChecked(t *testing.T) {
	o := newOAuthFixture(t)
	read := o.token(t, anaID, "cob.read")

	code, body, err := o.do(t, o.cert("customer", anaID), http.MethodGet, "/api/v2/cob/"+txID, "", anaID, bearer(read)...)
	if err != nil || code >= 400 || o.charges.accountID != anaID {
		t.Fatalf("Ana on her account: %d %s, %v, handlers acted for %q", code, body, err, o.charges.accountID)
	}

	o.charges.accountID = ""
	code, _, err = o.do(t, o.cert("customer", anaID), http.MethodGet, "/api/v2/cob/"+txID, "", brunoID, bearer(read)...)
	if err != nil || code != http.StatusForbidden || o.charges.accountID != "" {
		t.Errorf("a token does not open another customer's account: %d, %v, handlers acted for %q; want 403", code, err, o.charges.accountID)
	}
}

func TestTheLocationsAndTheKeysNeedNoToken(t *testing.T) {
	o := newOAuthFixture(t)

	code, _, err := o.do(t, o.cert("customer", anaID), http.MethodGet, "/qr/v2/jwks", "", "")

	if err != nil || code != http.StatusOK {
		t.Errorf("jwks without a token: %d, %v; want 200", code, err)
	}
}

func TestWithoutOAuthTheCertificateAloneStillWorks(t *testing.T) {
	m := newMTLSFixture(t)

	code, _, err := m.do(t, m.cert("customer", anaID), http.MethodGet, "/api/v2/cob/"+txID, "", anaID)

	if err != nil || code >= 400 {
		t.Errorf("no issuer set: %d, %v; want the call to pass as before", code, err)
	}
}

// The scopes of the OpenAPI are the scopes of the package, and each route of /api/v2 asks for the scope the OpenAPI gives
// the same operation: a route cannot be added without one, or with one the contract does not name.
const openAPI = "../../docs/api-pix/openapi-2.10.0.yaml"

func TestTheScopesAreTheOnesOfTheOpenAPI(t *testing.T) {
	raw, err := os.ReadFile(openAPI)
	if err != nil {
		t.Fatal(err)
	}
	block := string(raw)[strings.Index(string(raw), "securitySchemes:"):]
	var want []string
	for _, m := range regexp.MustCompile(`(?m)^            ([a-z]+\.(?:read|write)):`).FindAllStringSubmatch(block, -1) {
		want = append(want, m[1])
	}
	got := slices.Clone(oauth.Scopes)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("scopes = %v\nOpenAPI = %v", got, want)
	}
}

func TestEveryRouteAsksForTheScopeTheOpenAPIGivesIt(t *testing.T) {
	raw, err := os.ReadFile(openAPI)
	if err != nil {
		t.Fatal(err)
	}
	spec := map[string]string{} // "GET /cob/{txid}" -> scope
	var path, method string
	for _, l := range strings.Split(string(raw), "\n") {
		if m := regexp.MustCompile(`^  ["']?(/[^:"']*)["']?:`).FindStringSubmatch(l); m != nil {
			path = m[1]
		}
		if m := regexp.MustCompile(`^    (get|put|post|patch|delete):`).FindStringSubmatch(l); m != nil {
			method = strings.ToUpper(m[1])
		}
		if m := regexp.MustCompile(`^        - OAuth2: \[([a-z.]+)\]`).FindStringSubmatch(l); m != nil {
			spec[method+" "+path] = m[1]
		}
	}
	s := New(nil, nil, nil).WithRecurrences(&fakeRecurrences{}).WithWebhooks(noWebhooks{}).WithLocRec(noLocations{}) // registering needs nothing behind them
	s.Handler()
	served := map[string]bool{}
	for _, r := range s.routes {
		served[strings.Replace(r.Pattern, " /api/v2", " ", 1)] = true
	}
	for op := range spec {
		if _, explained := contract.Unserved[op]; served[op] == explained {
			t.Errorf("%s: a route and in contract.Unserved, or neither", op)
		}
	}
	if len(s.routes) < 26 {
		t.Fatalf("only %d routes registered", len(s.routes))
	}
	for _, r := range s.routes {
		verb, p, _ := strings.Cut(r.Pattern, " ")
		p = strings.TrimPrefix(p, "/api/v2")
		want, ok := spec[verb+" "+p]
		switch {
		case !ok:
			t.Errorf("%s: the OpenAPI has no such operation", r.Pattern)
		case r.Scope != want:
			t.Errorf("%s asks for %q; the OpenAPI says %q", r.Pattern, r.Scope, want)
		}
	}
}

type noWebhooks struct{ Webhooks }
type noLocations struct{ Locations }
