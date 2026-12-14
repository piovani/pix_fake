package pixapi

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestJDefense_AStorageErrorOfTheChargesIsAGenericProblem(t *testing.T) {
	secret := `pq: relation "charges" does not exist at /var/lib/postgres for tax_id 52998224725 password=hunter2`
	requests := map[string]struct{ method, path, body string }{
		"create": {http.MethodPut, "/api/v2/cob/" + txID, putCobBody},
		"read":   {http.MethodGet, "/api/v2/cob/" + txID, ""},
		"list":   {http.MethodGet, "/api/v2/cob" + window, ""},
	}
	for name, r := range requests {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			f.charges.err = errors.New(secret)

			rec := f.doAs(t, r.method, r.path, r.body, anaID)

			body := rec.Body.String()
			if rec.Code != http.StatusInternalServerError || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/problem+json") {
				t.Fatalf("answer %d %s", rec.Code, body)
			}
			for _, leak := range []string{"charges", "/var/lib", "52998224725", "hunter2", "pq:"} {
				if strings.Contains(body, leak) {
					t.Fatalf("the answer carries %q: %s", leak, body)
				}
			}
		})
	}
}

func TestJDefense_ABodyErrorEchoesNoSecret(t *testing.T) {
	f := newFixture()

	rec := f.doAs(t, http.MethodPut, "/api/v2/cob/"+txID, `{"chave":"ana@example.com","valor":"hunter2-52998224725"}`, anaID)

	if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "hunter2") || strings.Contains(rec.Body.String(), "52998224725") {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
}

func TestJDefense_APublicLocationRepeatsNoStoreError(t *testing.T) {
	f := newFixture()
	f.charges.payloadErr = errors.New(`pq: relation "charge_locations" does not exist`)

	rec := f.do(t, http.MethodGet, "/qr/v2/cob/nope", "", false)

	if rec.Code < 400 || strings.Contains(rec.Body.String(), "charge_locations") || strings.Contains(rec.Body.String(), "pq:") {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
}

func TestJDefense_ResponsesNameNoServerSoftware(t *testing.T) {
	f := newFixture()

	for _, path := range []string{"/api/v2/cob/" + txID, "/qr/v2/jwks", "/qr/v2/cob/tok7", "/nothing-here"} {
		rec := f.doAs(t, http.MethodGet, path, "", anaID)
		for _, h := range []string{"Server", "X-Powered-By", "X-Aspnet-Version"} {
			if v := rec.Header().Get(h); v != "" {
				t.Errorf("%s: header %s = %q", path, h, v)
			}
		}
	}
}
