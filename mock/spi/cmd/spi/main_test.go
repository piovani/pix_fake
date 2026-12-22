package main

import (
	"os"
	"strings"
	"testing"

	"pixfake/mock/spi/internal/pix"
)

// With PKI on, a charge of a bank without a JWS certificate can be created and never paid.
func TestEverySimulatedBankSignsItsPayloads(t *testing.T) {
	seed, err := os.ReadFile("../../../../scripts/pki-seed.sh")
	if err != nil {
		t.Skip("scripts/pki-seed.sh is outside this build:", err)
	}
	participants := pix.DefaultParticipants()
	for ispb := range participants {
		if !participants.Simulated(ispb) {
			continue
		}
		name, ok := strings.CutSuffix(jwsCerts[ispb], "-jws")
		if !ok || !strings.Contains(string(seed), " "+name+":"+ispb) {
			t.Errorf("%s: certificate %q is not issued by scripts/pki-seed.sh", ispb, jwsCerts[ispb])
		}
	}
}
