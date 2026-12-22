package config_test

import (
	"reflect"
	"testing"
	"time"

	"pixfake/mock/sta/internal/config"
	"pixfake/mock/sta/internal/sta"
)

var keys = []string{
	"OTEL_EXPORTER_OTLP_ENDPOINT", "STA_ADDR", "STA_DATABASE_URL", "STA_CONTROL", "PKI_ROOT", "PKI_INTERMEDIATE", "STA_CRL",
	"STA_ENV", "STA_ACTIVATION_DELAY", "STA_DEACTIVATE_BEFORE", "STA_SWEEP_EVERY", "STA_OPERATORS",
}

func setenv(t *testing.T, kv map[string]string) {
	t.Helper()
	for _, k := range keys {
		t.Setenv(k, "")
	}
	for k, v := range kv {
		t.Setenv(k, v)
	}
}

func TestDefaults(t *testing.T) {
	setenv(t, nil)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":8082" || cfg.Env != "t" || cfg.ActivationDelay != 0 || cfg.DeactivateBefore != 24*time.Hour ||
		cfg.SweepEvery != time.Minute || !cfg.Control || cfg.Root != "" || cfg.Operators != nil ||
		cfg.DatabaseURL != "postgres://sta:sta@localhost:5435/sta?sslmode=disable" {
		t.Fatalf("defaults = %+v", cfg)
	}
}

func TestValues(t *testing.T) {
	setenv(t, map[string]string{
		"STA_ADDR": ":9", "STA_DATABASE_URL": "postgres://x", "STA_CONTROL": "off", "PKI_ROOT": "/r.pem", "PKI_INTERMEDIATE": "/i.pem",
		"STA_CRL": "/crl.pem", "STA_ENV": "p", "STA_ACTIVATION_DELAY": "168h", "STA_DEACTIVATE_BEFORE": "1m", "STA_SWEEP_EVERY": "5s",
		"OTEL_EXPORTER_OTLP_ENDPOINT": "http://otel:4318",
		"STA_OPERATORS":               `[{"name":"ana","role":"proponent","token":"a"},{"name":"bia","role":"confirmacao","token":"b"}]`,
	})
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	want := config.Config{
		OTLP: "http://otel:4318", Addr: ":9", DatabaseURL: "postgres://x", Control: false, Root: "/r.pem", Intermediate: "/i.pem", CRLPath: "/crl.pem",
		Env: "p", ActivationDelay: 168 * time.Hour, DeactivateBefore: time.Minute, SweepEvery: 5 * time.Second, NoticeLead: 168 * time.Hour,
		Operators: []sta.Operator{{Name: "ana", Role: "proponent", Token: "a"}, {Name: "bia", Role: "confirmacao", Token: "b"}},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("config = %+v\nwant     %+v", cfg, want)
	}
}

func TestInvalidValues(t *testing.T) {
	good := `[{"name":"ana","role":"proponent","token":"a"}]`
	for name, kv := range map[string]map[string]string{
		"environment":             {"STA_ENV": "x"},
		"activation delay":        {"STA_ACTIVATION_DELAY": "soon"},
		"negative delay":          {"STA_ACTIVATION_DELAY": "-1h"},
		"sweep interval":          {"STA_SWEEP_EVERY": "0s"},
		"deactivation lead":       {"STA_DEACTIVATE_BEFORE": "0s"},
		"operators JSON":          {"STA_OPERATORS": "{"},
		"operator role":           {"STA_OPERATORS": `[{"name":"ana","role":"admin","token":"a"}]`},
		"operator without token":  {"STA_OPERATORS": `[{"name":"ana","role":"proponent"}]`},
		"operator without name":   {"STA_OPERATORS": `[{"role":"proponent","token":"a"}]`},
		"duplicate operator":      {"STA_OPERATORS": `[{"name":"ana","role":"proponent","token":"a"},{"name":"ana","role":"confirmacao","token":"b"}]`},
		"good operators, bad env": {"STA_OPERATORS": good, "STA_ENV": "q"},
	} {
		t.Run(name, func(t *testing.T) {
			setenv(t, kv)
			if _, err := config.Load(); err == nil {
				t.Fatal("no error")
			}
		})
	}
}
