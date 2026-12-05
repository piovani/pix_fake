package config

import "testing"

func TestLoadDefaultsAndOverrides(t *testing.T) {
	t.Setenv("WALLET_GRPC_ADDR", "")
	t.Setenv("WALLET_ISPB", "")
	t.Setenv("WALLET_QR_LOCATION_SCHEME", "")
	t.Setenv("WALLET_QR_SIGNING_KEY_FILE", "")

	c := Load()

	if c.GRPCAddr != ":9090" || c.ISPB != "99000001" || c.QRLocationScheme != "http" || c.QRSigningKeyFile != "" {
		t.Fatalf("defaults: got %+v", c)
	}

	t.Setenv("WALLET_ISPB", "12345678")
	if got := Load().ISPB; got != "12345678" {
		t.Fatalf("override: got %q", got)
	}
	t.Setenv("WALLET_QR_SIGNING_KEY_FILE", "/etc/wallet/qr.pem")
	if got := Load().QRSigningKeyFile; got != "/etc/wallet/qr.pem" {
		t.Fatalf("signing key file: got %q", got)
	}
}
