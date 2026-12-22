package payment

import "testing"

func TestMaskTaxID(t *testing.T) {
	for in, want := range map[string]string{"52998224725": "***.982.247-**", "12345678000195": "12345678000195", "": ""} {
		if got := maskTaxID(in); got != want {
			t.Errorf("maskTaxID(%q) = %q, want %q", in, got, want)
		}
	}
}
