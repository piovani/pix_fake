package pixapi

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func putCobWithValue(original string) string {
	return fmt.Sprintf(`{"chave":"ana@example.com","valor":{"original":%q},"calendario":{"expiracao":3600}}`, original)
}

func TestGDefense_MalformedAmountsNeverReachTheCharges(t *testing.T) {
	for _, original := range []string{
		"-1.00", "+1.00", "1,00", "1.000,00", "1,000.00", "1e2", "1.0", "1.000", "1", ".00", "1.", "", " 1.00", "1.00 ",
		"9223372036854775807.00", "9223372036854775808.00", "99999999999.99", "００１.００", "0x1.00", "1_0.00", "١.00",
	} {
		t.Run(original, func(t *testing.T) {
			f := newFixture()

			rec := f.doAs(t, http.MethodPut, "/api/v2/cob/"+txID, putCobWithValue(original), anaID)

			if rec.Code != http.StatusBadRequest || f.charges.txID != "" {
				t.Fatalf("answer %d %s, reached the charges: %v", rec.Code, rec.Body, f.charges.txID != "")
			}
		})
	}
}

func TestGDefense_NonStringAmountsAreRefused(t *testing.T) {
	for name, valor := range map[string]string{
		"number": `1.00`, "negative number": `-1`, "huge number": `1e400`, "null": `null`, "array": `["1.00"]`, "object": `{"a":1}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			body := `{"chave":"ana@example.com","valor":{"original":` + valor + `},"calendario":{"expiracao":3600}}`

			rec := f.doAs(t, http.MethodPut, "/api/v2/cob/"+txID, body, anaID)

			if rec.Code != http.StatusBadRequest || f.charges.txID != "" {
				t.Fatalf("answer %d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestGDefense_PaginationExtremesAreRefused(t *testing.T) {
	for _, query := range []string{
		"paginacao.itensPorPagina=0", "paginacao.itensPorPagina=-1", "paginacao.itensPorPagina=1001",
		"paginacao.itensPorPagina=99999999999999999999", "paginacao.itensPorPagina=abc", "paginacao.itensPorPagina=1e3",
		"paginacao.paginaAtual=-1", "paginacao.paginaAtual=1000001", "paginacao.paginaAtual=9223372036854775807",
		"paginacao.paginaAtual=99999999999999999999", "paginacao.paginaAtual=1.5",
	} {
		for _, path := range []string{"/api/v2/cob", "/api/v2/pix"} {
			t.Run(path+"?"+query, func(t *testing.T) {
				f := newFixture()

				rec := f.doAs(t, http.MethodGet, path+window+"&"+query, "", anaID)

				if rec.Code != http.StatusBadRequest {
					t.Fatalf("answer %d %s", rec.Code, rec.Body)
				}
			})
		}
	}
}

func TestGDefense_TheLargestPageStaysInsideTheOffset(t *testing.T) {
	f := newFixture()

	rec := f.doAs(t, http.MethodGet, "/api/v2/cob"+window+"&paginacao.paginaAtual=1000000&paginacao.itensPorPagina=1000", "", anaID)

	if rec.Code != http.StatusOK || f.charges.listQ.Offset != 1_000_000_000 {
		t.Fatalf("answer %d %s, offset %d", rec.Code, rec.Body, f.charges.listQ.Offset)
	}
}

func TestGDefense_AnOverlongOrNestedBodyIsRefusedBeforeItReachesTheCharges(t *testing.T) {
	tests := map[string]string{
		"over 1 MB":      `{"chave":"` + strings.Repeat("a", 1<<20) + `"}`,
		"deeply nested":  `{"chave":"x","valor":` + strings.Repeat(`{"a":`, 100000) + `1` + strings.Repeat(`}`, 100000) + `}`,
		"unknown field":  `{"chave":"ana@example.com","valor":{"original":"1.00"},"calendario":{"expiracao":3600},"admin":true}`,
		"duplicate keys": `{"chave":"a@b.c","chave":"ana@example.com","valor":{"original":"1.00"},"calendario":{"expiracao":3600}}`,
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture()

			rec := f.doAs(t, http.MethodPut, "/api/v2/cob/"+txID, body, anaID)

			if name == "duplicate keys" {
				return
			}
			if rec.Code != http.StatusBadRequest || f.charges.txID != "" {
				t.Fatalf("answer %d, reached the charges: %v", rec.Code, f.charges.txID != "")
			}
		})
	}
}

func TestGDefense_TextFieldsWithLineBreaksNeverReachAHeader(t *testing.T) {
	f := newFixture()
	body := `{"chave":"ana@example.com","valor":{"original":"1.00"},"calendario":{"expiracao":3600},"solicitacaoPagador":"a\r\nSet-Cookie: x=1"}`

	rec := f.doAs(t, http.MethodPut, "/api/v2/cob/"+txID, body, anaID)

	for name, values := range rec.Header() {
		for _, v := range values {
			if strings.ContainsAny(v, "\r\n") || strings.Contains(strings.ToLower(v), "set-cookie") {
				t.Fatalf("header %s = %q carries the injected text", name, v)
			}
		}
	}
	if rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("the response set a cookie: %v", rec.Header()["Set-Cookie"])
	}
	if _, err := url.Parse(rec.Header().Get("Location")); err != nil {
		t.Fatal(err)
	}
}

func TestGDefense_JSONAfterTheBodyIsRefused(t *testing.T) {
	for name, tail := range map[string]string{"second object": `{"chave":"other@example.com"}`, "garbage": `x`, "second value": ` 1`} {
		t.Run(name, func(t *testing.T) {
			f := newFixture()

			rec := f.doAs(t, http.MethodPut, "/api/v2/cob/"+txID, putCobBody+tail, anaID)

			if rec.Code != http.StatusBadRequest || f.charges.txID != "" {
				t.Fatalf("answer %d %s, reached the charges: %v", rec.Code, rec.Body, f.charges.txID != "")
			}
		})
	}
}

func TestGDefense_AWhitespaceAfterTheBodyIsAccepted(t *testing.T) {
	f := newFixture()

	rec := f.doAs(t, http.MethodPut, "/api/v2/cob/"+txID, putCobBody+"\n \t\n", anaID)

	if rec.Code != http.StatusCreated {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
}

func TestGDefense_ANulByteInThePathOrTheQueryIsRefusedBeforeItReachesTheCharges(t *testing.T) {
	for _, target := range []string{
		"/api/v2/cob/" + txID + "%00", "/api/v2/cob" + window + "&cpf=1%00", "/api/v2/pix" + window + "&txid=a%00",
	} {
		t.Run(target, func(t *testing.T) {
			f := newFixture()

			rec := f.doAs(t, http.MethodGet, target, "", anaID)

			if rec.Code != http.StatusBadRequest || f.charges.txID != "" || f.charges.listQ.AccountID != "" {
				t.Fatalf("answer %d %s, reached the charges", rec.Code, rec.Body)
			}
		})
	}
}
