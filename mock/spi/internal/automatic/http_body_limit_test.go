package automatic_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"pixfake/mock/spi/internal/automatic"
)

func TestControlJSONBodyLimit(t *testing.T) {
	h := (&automatic.Service{}).Control()
	const prefix = `{"amount":"invalid","description":"`
	const suffix = `"}`
	for _, tc := range []struct {
		name, body string
		status     int
		errorText  string
	}{
		{"small valid JSON", prefix + "short" + suffix, http.StatusUnprocessableEntity, "amount"},
		{"exact limit", prefix + strings.Repeat("x", (1<<20)-len(prefix)-len(suffix)) + suffix, http.StatusUnprocessableEntity, "amount"},
		{"over limit", prefix + strings.Repeat("x", (1<<20)-len(prefix)-len(suffix)+1) + suffix, http.StatusBadRequest, "request body too large"},
		{"unknown field", `{"unexpected":true}`, http.StatusBadRequest, "unknown field"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/mock/automatic/recurrences", strings.NewReader(tc.body))
			req.ContentLength = -1 // a streaming request also has to be bounded
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.errorText) {
				t.Fatalf("status %d, body %q; want %d containing %q", rec.Code, rec.Body.String(), tc.status, tc.errorText)
			}
		})
	}
}
