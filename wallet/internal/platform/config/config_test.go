package config

import (
	"strings"
	"testing"
	"time"
)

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

func TestLoadSchedule(t *testing.T) {
	t.Setenv("WALLET_SCHEDULE_EVERY", "")
	t.Setenv("WALLET_SCHEDULE_RUN_AT", "")
	t.Setenv("WALLET_SCHEDULE_ALLOW_TODAY", "")
	c := Load()
	if c.ScheduleEvery != time.Minute || c.ScheduleRunAt != "06:00" || c.ScheduleAllowToday {
		t.Fatalf("defaults: got %v %q %v", c.ScheduleEvery, c.ScheduleRunAt, c.ScheduleAllowToday)
	}

	t.Setenv("WALLET_SCHEDULE_EVERY", "2s")
	t.Setenv("WALLET_SCHEDULE_RUN_AT", "00:00")
	t.Setenv("WALLET_SCHEDULE_ALLOW_TODAY", "true")
	c = Load()
	if c.ScheduleEvery != 2*time.Second || c.ScheduleRunAt != "00:00" || !c.ScheduleAllowToday {
		t.Fatalf("overrides: got %v %q %v", c.ScheduleEvery, c.ScheduleRunAt, c.ScheduleAllowToday)
	}
	t.Setenv("WALLET_SCHEDULE_EVERY", "soon")
	if got := Load().ScheduleEvery; got != time.Minute {
		t.Fatalf("unreadable every: got %v", got)
	}
}

func TestLoadCobV(t *testing.T) {
	t.Setenv("WALLET_PAYER_MUNICIPALITY", "")
	t.Setenv("WALLET_COBV_ALLOW_PAST_DUE", "")
	if c := Load(); c.PayerMunicipality != "3550308" || c.CobVAllowPastDue {
		t.Fatalf("defaults: got %q %v", c.PayerMunicipality, c.CobVAllowPastDue)
	}
	t.Setenv("WALLET_PAYER_MUNICIPALITY", "2611606")
	t.Setenv("WALLET_COBV_ALLOW_PAST_DUE", "true")
	if c := Load(); c.PayerMunicipality != "2611606" || !c.CobVAllowPastDue {
		t.Fatalf("overrides: got %q %v", c.PayerMunicipality, c.CobVAllowPastDue)
	}
}

func TestLoadWithdrawalLimits(t *testing.T) {
	t.Setenv("WALLET_WITHDRAWAL_DAY_LIMIT_CENTS", "")
	t.Setenv("WALLET_WITHDRAWAL_NIGHT_LIMIT_CENTS", "")
	if c := Load(); c.WithdrawalDayLimitCents != 50000 || c.WithdrawalNightLimitCents != 10000 {
		t.Fatalf("defaults: got %d %d", c.WithdrawalDayLimitCents, c.WithdrawalNightLimitCents)
	}
	t.Setenv("WALLET_WITHDRAWAL_DAY_LIMIT_CENTS", "30000")
	t.Setenv("WALLET_WITHDRAWAL_NIGHT_LIMIT_CENTS", "abc")
	if c := Load(); c.WithdrawalDayLimitCents != 30000 || c.WithdrawalNightLimitCents != 10000 {
		t.Fatalf("overrides: got %d %d", c.WithdrawalDayLimitCents, c.WithdrawalNightLimitCents)
	}
}

func TestRequireActorIsOffUnlessSetToTrue(t *testing.T) {
	for value, want := range map[string]bool{"": false, "false": false, "1": false, "TRUE": false, "true": true} {
		t.Setenv("WALLET_REQUIRE_ACTOR", value)
		if got := Load().RequireActor; got != want {
			t.Errorf("WALLET_REQUIRE_ACTOR=%q: RequireActor = %v, want %v", value, got, want)
		}
	}
}

func TestTheChannelSettingsHaveSafeDefaults(t *testing.T) {
	for _, k := range []string{"WALLET_PKI_MODE", "WALLET_TLS_CERT", "WALLET_TLS_KEY", "WALLET_PIA_CERT", "WALLET_PIA_KEY", "WALLET_TLS_ROOTS", "WALLET_TLS_SERVER_NAME", "WALLET_STA_URL", "WALLET_BACEN_REFRESH"} {
		t.Setenv(k, "")
	}

	c := Load()

	if c.PKIMode != "off" || c.TLSCertFile != "" || c.TLSKeyFile != "" || c.TLSRootsFile != "" || c.TLSServerName != "" ||
		c.STAURL != "http://localhost:8082" || c.BacenRefresh != time.Hour {
		t.Fatalf("%+v", c)
	}
	t.Setenv("WALLET_PKI_MODE", "on")
	t.Setenv("WALLET_TLS_CERT", "/c.pem")
	t.Setenv("WALLET_TLS_KEY", "/c.key")
	t.Setenv("WALLET_PIA_CERT", "/s.pem")
	t.Setenv("WALLET_PIA_KEY", "/s.key")
	t.Setenv("WALLET_TLS_ROOTS", "/r.pem")
	t.Setenv("WALLET_TLS_SERVER_NAME", "bacen")
	t.Setenv("WALLET_STA_URL", "http://sta:8082")
	t.Setenv("WALLET_BACEN_REFRESH", "10m")
	c = Load()
	if c.PKIMode != "on" || c.TLSCertFile != "/c.pem" || c.TLSKeyFile != "/c.key" || c.PIACertFile != "/s.pem" || c.PIAKeyFile != "/s.key" || c.TLSRootsFile != "/r.pem" || c.TLSServerName != "bacen" ||
		c.STAURL != "http://sta:8082" || c.BacenRefresh != 10*time.Minute {
		t.Fatalf("%+v", c)
	}
}

func TestTheServerIdentityIsOffByDefault(t *testing.T) {
	for _, k := range []string{"WALLET_SERVER_MTLS", "WALLET_SERVER_CERT", "WALLET_SERVER_KEY", "WALLET_PKI_ENV", "WALLET_TLS_ROOTS", "WALLET_QR_ADDR"} {
		t.Setenv(k, "")
	}
	c := Load()

	if c.ServerMTLS != "off" || c.ServerCertFile != "" || c.ServerKeyFile != "" || c.PKIEnv != "t" || c.QRAddr != "" || c.CheckServerMTLS() != nil {
		t.Fatalf("%+v, check: %v", c, c.CheckServerMTLS())
	}
}

func TestServerMTLSNeedsItsFilesAndAKnownValue(t *testing.T) {
	good := map[string]string{"WALLET_SERVER_MTLS": "on", "WALLET_SERVER_CERT": "/s.pem", "WALLET_SERVER_KEY": "/s.key", "WALLET_TLS_ROOTS": "/root.pem", "WALLET_PKI_ENV": "t", "WALLET_QR_ADDR": ":9092"}
	set := func(drop, key, value string) {
		for k, v := range good {
			t.Setenv(k, v)
		}
		if drop != "" {
			t.Setenv(drop, "")
		}
		if key != "" {
			t.Setenv(key, value)
		}
	}

	set("", "", "")
	if err := Load().CheckServerMTLS(); err != nil {
		t.Fatalf("a full configuration: %v", err)
	}
	for _, missing := range []string{"WALLET_SERVER_CERT", "WALLET_SERVER_KEY", "WALLET_TLS_ROOTS", "WALLET_QR_ADDR"} {
		set(missing, "", "")
		if err := Load().CheckServerMTLS(); err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("without %s: %v; want an error that names it", missing, err)
		}
	}
	set("", "WALLET_SERVER_MTLS", "maybe")
	if err := Load().CheckServerMTLS(); err == nil {
		t.Error("WALLET_SERVER_MTLS=maybe was accepted")
	}
	set("", "WALLET_PKI_ENV", "x")
	if err := Load().CheckServerMTLS(); err == nil {
		t.Error("WALLET_PKI_ENV=x was accepted")
	}
	set("", "WALLET_SERVER_MTLS", "off")
	t.Setenv("WALLET_SERVER_CERT", "")
	if err := Load().CheckServerMTLS(); err != nil {
		t.Errorf("off needs no files: %v", err)
	}
}
