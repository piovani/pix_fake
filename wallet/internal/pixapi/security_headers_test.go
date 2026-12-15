package pixapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var headerRoutes = []struct {
	name, path string
	auth       bool
}{
	{"api", "/api/v2/cob/" + txID, true},
	{"api error", "/api/v2/cob" + window + "&paginacao.itensPorPagina=0", true},
	{"api without account", "/api/v2/cob", false},
	{"public qr", "/qr/v2/cob/tok7", false},
	{"jwks", "/qr/v2/jwks", false},
	{"unknown", "/nothing-here", false},
}

func (f *fixture) fromOrigin(t *testing.T, method, path string, auth bool, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if auth {
		req.Header.Set(AccountHeader, anaID)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

func TestKDefense_NoRouteGrantsAnyCrossOriginAccess(t *testing.T) {
	f := newFixture()
	f.charges.payload = "eyJhbGciOiJQUzI1NiJ9.e30.sig"
	evil := map[string]string{"Origin": "https://evil.example"}
	preflight := map[string]string{
		"Origin": "https://evil.example", "Access-Control-Request-Method": "PUT", "Access-Control-Request-Headers": "x-account-id",
	}

	for _, route := range headerRoutes {
		t.Run(route.name, func(t *testing.T) {
			for label, rec := range map[string]*httptest.ResponseRecorder{
				"simple":    f.fromOrigin(t, http.MethodGet, route.path, route.auth, evil),
				"preflight": f.fromOrigin(t, http.MethodOptions, route.path, route.auth, preflight),
			} {
				for name := range rec.Header() {
					if strings.HasPrefix(strings.ToLower(name), "access-control-") {
						t.Errorf("%s: header %s = %q", label, name, rec.Header().Get(name))
					}
				}
				if label == "preflight" && rec.Code >= 200 && rec.Code < 300 {
					t.Errorf("preflight answered %d; a cross-origin write must not be allowed", rec.Code)
				}
			}
		})
	}
}

func TestKDefense_EveryAnswerNamesItsContentType(t *testing.T) {
	f := newFixture()
	f.charges.payload = "eyJhbGciOiJQUzI1NiJ9.e30.sig"
	want := map[string]string{
		"api": "application/json", "api error": "application/problem+json", "api without account": "application/problem+json",
		"public qr": "application/jose",
	}

	for _, route := range headerRoutes {
		t.Run(route.name, func(t *testing.T) {
			rec := f.fromOrigin(t, http.MethodGet, route.path, route.auth, nil)

			got := rec.Header().Get("Content-Type")
			if got == "" || strings.HasPrefix(got, "text/html") {
				t.Fatalf("answer %d has Content-Type %q; a body without a type is left to the browser to sniff", rec.Code, got)
			}
			if exact, ok := want[route.name]; ok && got != exact {
				t.Fatalf("Content-Type = %q, want %q", got, exact)
			}
		})
	}
}

func TestKDefense_EveryAnswerCarriesTheSecurityHeaders(t *testing.T) {
	f := newFixture()
	f.charges.payload = "eyJhbGciOiJQUzI1NiJ9.e30.sig"

	for _, route := range headerRoutes {
		t.Run(route.name, func(t *testing.T) {
			h := f.fromOrigin(t, http.MethodGet, route.path, route.auth, nil).Header()

			if h.Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q", h.Get("X-Content-Type-Options"))
			}
			if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "frame-ancestors 'none'") {
				t.Errorf("Content-Security-Policy = %q", csp)
			}
			wantStore := route.path != "/qr/v2/jwks"
			if got := h.Get("Cache-Control") == "no-store"; got != wantStore {
				t.Errorf("Cache-Control = %q, want no-store: %v", h.Get("Cache-Control"), wantStore)
			}
		})
	}
}
