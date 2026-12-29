package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"pixfake/wallet/internal/seed"
)

// tokenAs asks the wallet for a token as the holder of the certificate of who.
func tokenAs(t *testing.T, e env, who, scope string) (int, string) {
	t.Helper()
	body := "grant_type=client_credentials"
	if scope != "" {
		body += "&scope=" + scope
	}
	req, err := http.NewRequestWithContext(ctx(t), http.MethodPost, e.pixAPI+"/oauth/token", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := rawHTTPClient(t, who).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out.AccessToken
}

func callWith(t *testing.T, e env, who, token, method, path, account string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx(t), method, e.pixAPI+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Account-Id", account)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := rawHTTPClient(t, who).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestTheAPIPixAsksForATokenOfTheCertificateThatCalls(t *testing.T) {
	needMTLS(t)
	e := setup(t)
	if e.pixAPI == "" {
		t.Skip("no API Pix")
	}
	list := "/api/v2/cob" + "?inicio=2020-01-01T00:00:00Z&fim=2030-01-01T00:00:00Z"
	status, anas := tokenAs(t, e, "customer-ana", "cob.read")
	if status != http.StatusOK || anas == "" {
		t.Fatalf("token for Ana: %d", status)
	}

	if st := callWith(t, e, "customer-ana", "", http.MethodGet, list, seed.AnaID); st != http.StatusUnauthorized {
		t.Errorf("no token: %d, want 401", st)
	}
	if st := callWith(t, e, "customer-ana", anas, http.MethodGet, list, seed.AnaID); st != http.StatusOK {
		t.Errorf("Ana's token with cob.read: %d, want 200", st)
	}
	if st := callWith(t, e, "customer-ana", anas, http.MethodGet, "/api/v2/pix?inicio=2020-01-01T00:00:00Z&fim=2030-01-01T00:00:00Z", seed.AnaID); st != http.StatusForbidden {
		t.Errorf("Ana's token on a Pix route: %d, want 403 (no pix.read)", st)
	}
	if st := callWith(t, e, "customer-bruno", anas, http.MethodGet, list, seed.BrunoID); st != http.StatusUnauthorized {
		t.Errorf("Ana's token over Bruno's certificate: %d, want 401", st)
	}
	if st := callWith(t, e, "customer-ana", anas, http.MethodGet, list, seed.BrunoID); st != http.StatusForbidden {
		t.Errorf("Ana's token on Bruno's account: %d, want 403", st)
	}
}

func TestTheTokenEndpointRefusesAnUnknownScopeAndAnotherGrant(t *testing.T) {
	needMTLS(t)
	e := setup(t)
	if e.pixAPI == "" {
		t.Skip("no API Pix")
	}
	if st, _ := tokenAs(t, e, "customer-ana", "cob.delete"); st != http.StatusBadRequest {
		t.Errorf("unknown scope: %d, want 400", st)
	}
	req, _ := http.NewRequestWithContext(ctx(t), http.MethodPost, e.pixAPI+"/oauth/token", strings.NewReader("grant_type=password&username=a&password=b"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := rawHTTPClient(t, "customer-ana").Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("another grant: %d, want 400", resp.StatusCode)
	}
}
