package cob

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestGDefense_ATxIDWithControlCharactersOrSeparatorsIsRefused(t *testing.T) {
	f := newFixture(t)
	for name, id := range map[string]string{
		"crlf": "pedido42abcdefghijklmnopqr\r\nx", "nul": "pedido42abcdefghijklmnopqr\x00x", "slash": "pedido42abcdefghijklmnopqr/x",
		"traversal": "../../cob/pedido42abcdefghijklm", "space": "pedido42abcdefghijklmnopqr x", "bidi": "pedido42abcdefghijklmnopqr\u202eabc",
		"short": "abc", "36 chars": strings.Repeat("a", 36), "dash": "pedido42abcdefghijklmnopqr-x", "accent": "pedido42abcdefghijklmnopqrç",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := f.svc.Create(context.Background(), anaID, id, input()); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v; want ErrInvalid", err)
			}
		})
	}
}

func TestJDefense_LocationTokensAreLongRandomAndUnique(t *testing.T) {
	seen := map[string]bool{}
	for range 5000 {
		token := newToken()
		if len(token) < 32 {
			t.Fatalf("token %q has %d hex digits; want at least 32 (128 bits) so it cannot be enumerated", token, len(token))
		}
		if strings.Trim(token, "0123456789abcdef") != "" {
			t.Fatalf("token %q has characters outside lower-case hex", token)
		}
		if seen[token] {
			t.Fatalf("token %q came up twice", token)
		}
		seen[token] = true
	}
}
