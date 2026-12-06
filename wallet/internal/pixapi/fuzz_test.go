package pixapi

import (
	"fmt"
	"strings"
	"testing"
)

func FuzzCents(f *testing.F) {
	for _, s := range []string{"10.50", "0.01", "0.00", "", ".", "1.5", "1.505", "-1.00", "+1.00", "9999999999.99", "10000000000.00", "1,50", "١.00"} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, v string) {
		n, err := cents(v)
		if err != nil {
			return
		}
		if n < 0 || n >= 1e12 {
			t.Fatalf("cents(%q) = %d, outside what a valor.original can be", v, n)
		}
		whole, _, _ := strings.Cut(v, ".")
		if whole == "0" || !strings.HasPrefix(whole, "0") {
			if got := fmt.Sprintf("%d.%02d", n/100, n%100); got != v {
				t.Fatalf("cents(%q) = %d, which formats back as %q", v, n, got)
			}
		}
	})
}
