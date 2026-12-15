package config

import (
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
