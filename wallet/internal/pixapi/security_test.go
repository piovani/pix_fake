package pixapi

import (
	"net/http"
	"strings"
	"testing"

	"pixfake/wallet/internal/cob"
)

const brunoID = "0b8f6f5e-9a8e-4c55-8d4a-0d6f2b7f2b22"

const window = "?inicio=2026-03-01T00:00:00Z&fim=2026-03-02T00:00:00Z"

const putCobBody = `{"chave":"ana@example.com","valor":{"original":"1.00"},"calendario":{"expiracao":3600}}`

func newTwoAccountFixture() *fixture {
	f := newFixture()
	f.accounts.known[brunoID] = true
	return f
}

func TestExploitA5_AnyCallerWhoKnowsAnAccountIDActsAsItsOwner(t *testing.T) {
	requests := map[string]struct {
		method, path, body string
		reached            func(f *fixture) string
	}{
		"read a charge":   {http.MethodGet, "/api/v2/cob/" + txID, "", func(f *fixture) string { return f.charges.accountID }},
		"list charges":    {http.MethodGet, "/api/v2/cob" + window, "", func(f *fixture) string { return f.charges.accountID }},
		"list Pix":        {http.MethodGet, "/api/v2/pix" + window, "", func(f *fixture) string { return f.payments.q.AccountID }},
		"create a charge": {http.MethodPut, "/api/v2/cob/" + txID, putCobBody, func(f *fixture) string { return f.charges.accountID }},
	}
	for name, r := range requests {
		t.Run(name, func(t *testing.T) {
			f := newTwoAccountFixture()

			rec := f.doAs(t, r.method, r.path, r.body, brunoID)

			if rec.Code >= 400 {
				t.Fatalf("answer %d %s", rec.Code, rec.Body)
			}
			if got := r.reached(f); got != brunoID {
				t.Fatalf("the handlers acted for %q; the finding is that the header alone makes the caller %s", got, brunoID)
			}
		})
	}
}

func TestADefense_MissingUnknownAndNonUUIDHeaderRefused(t *testing.T) {
	headers := map[string]string{
		"blank":        "   ",
		"unknown uuid": "00000000-0000-0000-0000-000000000000",
		"not a uuid":   "not-a-uuid",
		"sql-looking":  "' OR '1'='1",
		"huge":         strings.Repeat("a", 10<<10),
	}
	for name, id := range headers {
		t.Run(name, func(t *testing.T) {
			f := newTwoAccountFixture()

			rec := f.doAs(t, http.MethodGet, "/api/v2/cob", "", id)

			if rec.Code != http.StatusForbidden || f.charges.accountID != "" {
				t.Fatalf("answer %d, reached the handlers as %q; want 403 and no access", rec.Code, f.charges.accountID)
			}
		})
	}
	t.Run("no header", func(t *testing.T) {
		f := newTwoAccountFixture()

		rec := f.do(t, http.MethodGet, "/api/v2/cob", "", false)

		if rec.Code != http.StatusForbidden || f.charges.accountID != "" {
			t.Fatalf("answer %d, reached the handlers as %q; want 403 and no access", rec.Code, f.charges.accountID)
		}
	})
}

func TestADefense_SurroundingWhitespaceNeverMakesAnotherAccount(t *testing.T) {
	for name, header := range map[string]string{"leading space": " " + anaID, "trailing tab": anaID + "\t", "both": "  " + anaID + " \t"} {
		t.Run(name, func(t *testing.T) {
			f := newTwoAccountFixture()

			rec := f.doAs(t, http.MethodGet, "/api/v2/cob"+window, "", header)

			if rec.Code >= 400 || f.charges.accountID != anaID {
				t.Fatalf("answer %d, acted for %q; want Ana (%s)", rec.Code, f.charges.accountID, anaID)
			}
		})
	}
}

func TestADefense_PublicLocationRouteNeedsNoHeaderButOnlyServesTheToken(t *testing.T) {
	f := newTwoAccountFixture()
	f.charges.payload = "header.payload.signature"

	known := f.do(t, http.MethodGet, "/qr/v2/cob/tok7", "", false)
	f.charges.payload, f.charges.payloadErr = "", cob.ErrLocationNotFound
	unknown := f.do(t, http.MethodGet, "/qr/v2/cob/nope", "", false)

	if known.Code != http.StatusOK || known.Body.String() != "header.payload.signature" || !strings.HasPrefix(known.Header().Get("Content-Type"), "application/jose") {
		t.Fatalf("known token: %d %q %q", known.Code, known.Body, known.Header().Get("Content-Type"))
	}
	if unknown.Code != http.StatusNotFound || f.charges.token != "nope" {
		t.Fatalf("unknown token: %d, asked for %q", unknown.Code, f.charges.token)
	}
}
