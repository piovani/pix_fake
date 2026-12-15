package config

import (
	"testing"
	"time"
)

func TestLoadDefaultsKeepTodaysBehaviour(t *testing.T) {
	for _, k := range []string{"PKI_MODE", "DICT_ADMIN_ADDR", "PKI_REFRESH", "PKI_MIN_REFRESH", "STA_ENV", "STA_URL"} {
		t.Setenv(k, "")
	}
	cfg := Load()

	if cfg.PKIMode || cfg.AdminAddr != "" {
		t.Fatalf("mode %v admin %q", cfg.PKIMode, cfg.AdminAddr)
	}
	if cfg.STAEnv != "t" || cfg.STAURL != "http://localhost:8082" || cfg.PKIRefresh != time.Minute || cfg.PKIMinRefresh != 5*time.Second {
		t.Fatalf("%+v", cfg)
	}
}

func TestPKIModeOnDefaultsTheAdminListener(t *testing.T) {
	t.Setenv("PKI_MODE", "on")
	t.Setenv("DICT_ADMIN_ADDR", "")

	cfg := Load()

	if !cfg.PKIMode || cfg.AdminAddr != ":9080" {
		t.Fatalf("mode %v admin %q", cfg.PKIMode, cfg.AdminAddr)
	}
}

func TestPKIModeOnKeepsAnExplicitAdminListener(t *testing.T) {
	t.Setenv("PKI_MODE", "on")
	t.Setenv("DICT_ADMIN_ADDR", ":7000")

	if got := Load().AdminAddr; got != ":7000" {
		t.Fatalf("admin %q", got)
	}
}

func TestAnyOtherPKIModeIsOff(t *testing.T) {
	for _, v := range []string{"off", "ON", "true", ""} {
		t.Setenv("PKI_MODE", v)
		if Load().PKIMode {
			t.Fatalf("PKI_MODE=%q turned it on", v)
		}
	}
}

func TestDurationsFallBackWhenInvalid(t *testing.T) {
	cases := map[string]time.Duration{"30s": 30 * time.Second, "nonsense": time.Minute, "-1s": time.Minute, "0s": time.Minute}
	for in, want := range cases {
		t.Setenv("PKI_REFRESH", in)
		if got := Load().PKIRefresh; got != want {
			t.Fatalf("%q: got %v want %v", in, got, want)
		}
	}
}

func TestSTASettingsAreRead(t *testing.T) {
	t.Setenv("STA_URL", "http://sta:8082")
	t.Setenv("STA_TOKEN", "x")
	t.Setenv("STA_ENV", "p")
	t.Setenv("PKI_SERVER_CERT", "/c.pem")

	cfg := Load()

	if cfg.STAURL != "http://sta:8082" || cfg.STAToken != "x" || cfg.STAEnv != "p" || cfg.PKIServerCert != "/c.pem" {
		t.Fatalf("%+v", cfg)
	}
}
