package brcode

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestGDefense_AHugePayloadIsReadInBoundedTime(t *testing.T) {
	const pixKey = "26330014br.gov.bcb.pix0111123456789005204000053039865802BR5903Ana6006Recife"
	tests := map[string]string{
		"a million unknown fields":  withCRC("000201" + pixKey + strings.Repeat("9904abcd", 125000)),
		"a million digits":          strings.Repeat("0", 1<<20),
		"a million nested bytes":    withCRC("000201" + "26" + "99" + strings.Repeat("0014", 24) + strings.Repeat("a", 1<<20)),
		"the length of every field": withCRC("000201" + strings.Repeat("99", 500000)),
	}
	for name, payload := range tests {
		t.Run(name, func(t *testing.T) {
			start := time.Now()

			_, err := Parse(payload)

			if elapsed := time.Since(start); elapsed > 10*time.Second { // room for -race; a quadratic parse takes far longer
				t.Fatalf("Parse took %s on %d bytes", elapsed, len(payload))
			}
			if err != nil && !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v; want success or ErrInvalid", err)
			}
		})
	}
}

func TestGDefense_AFieldThatLiesAboutItsLengthIsRefused(t *testing.T) {
	const head = "000201"
	for name, tail := range map[string]string{
		"longer than the rest":      "5999Ana",
		"length of letters":         "59ABAna",
		"negative length":           "59-3Ana",
		"inner template longer":     "2650" + "0014br.gov.bcb.pix",
		"inner length past the end": "26200014br.gov.bcb.pix0199",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse(withCRC(head + tail)); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v; want ErrInvalid", err)
			}
		})
	}
}
