package config

import (
	"bytes"
	"log/slog"
	"os"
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
	for _, k := range []string{"WALLET_PKI_MODE", "WALLET_TLS_CERT", "WALLET_TLS_KEY", "WALLET_TLS_ROOTS", "WALLET_TLS_SERVER_NAME", "WALLET_STA_URL", "WALLET_BACEN_REFRESH"} {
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
	t.Setenv("WALLET_TLS_ROOTS", "/r.pem")
	t.Setenv("WALLET_TLS_SERVER_NAME", "bacen")
	t.Setenv("WALLET_STA_URL", "http://sta:8082")
	t.Setenv("WALLET_BACEN_REFRESH", "10m")
	c = Load()
	if c.PKIMode != "on" || c.TLSCertFile != "/c.pem" || c.TLSKeyFile != "/c.key" || c.TLSRootsFile != "/r.pem" || c.TLSServerName != "bacen" ||
		c.STAURL != "http://sta:8082" || c.BacenRefresh != 10*time.Minute {
		t.Fatalf("%+v", c)
	}
}

func TestInvalidConfigWarnings(t *testing.T) {
	const key = "WALLET_TEST_CONFIG_VALUE"
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	t.Setenv(key, "")
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
	if duration(key, time.Second) != time.Second || count(key, 7) != 7 || logs.Len() != 0 {
		t.Fatalf("unset variables should silently use defaults, got %q", logs.String())
	}

	readDuration := func() any { return duration(key, time.Second) }
	readCount := func() any { return count(key, 7) }
	for _, tc := range []struct {
		name, value string
		read        func() any
		want        any
		warn        bool
	}{
		{"missing unit", "5", readDuration, time.Second, true},
		{"negative duration", "-1s", readDuration, time.Second, true},
		{"valid duration", "2s", readDuration, 2 * time.Second, false},
		{"empty count", "", readCount, 7, true},
		{"invalid count", "bad-input", readCount, 7, true},
		{"zero count", "0", readCount, 7, true},
		{"valid count", "3", readCount, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			t.Setenv(key, tc.value)
			if got := tc.read(); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			msg := logs.String()
			if tc.warn {
				if !strings.Contains(msg, "level=WARN") || !strings.Contains(msg, key) || strings.Contains(msg, "bad-input") {
					t.Fatalf("unexpected warning: %q", msg)
				}
			} else if msg != "" {
				t.Fatalf("unexpected log: %q", msg)
			}
		})
	}
}
