package config

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"pixfake/mock/sta/internal/sta"
)

type Config struct {
	OTLP             string
	Addr             string
	DatabaseURL      string
	Control          bool
	Root             string
	Intermediate     string
	CRLPath          string
	Env              string
	ActivationDelay  time.Duration
	DeactivateBefore time.Duration
	SweepEvery       time.Duration
	NoticeLead       time.Duration
	Operators        []sta.Operator
}

func Load() (Config, error) {
	cfg := Config{
		OTLP:         os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"),
		Addr:         getenv("STA_ADDR", ":8082"),
		DatabaseURL:  getenv("STA_DATABASE_URL", "postgres://sta:sta@localhost:5435/sta?sslmode=disable"),
		Control:      os.Getenv("STA_CONTROL") != "off",
		Root:         os.Getenv("PKI_ROOT"),
		Intermediate: os.Getenv("PKI_INTERMEDIATE"),
		CRLPath:      os.Getenv("STA_CRL"),
		Env:          getenv("STA_ENV", "t"),
	}
	if cfg.Env != "p" && cfg.Env != "t" {
		return cfg, fmt.Errorf("STA_ENV must be p or t, got %q", cfg.Env)
	}
	for _, d := range []struct {
		key, fallback string
		dst           *time.Duration
	}{
		{"STA_ACTIVATION_DELAY", "0", &cfg.ActivationDelay},
		{"STA_DEACTIVATE_BEFORE", "24h", &cfg.DeactivateBefore},
		{"STA_SWEEP_EVERY", "1m", &cfg.SweepEvery},
		{"STA_NOTICE_LEAD", "168h", &cfg.NoticeLead},
	} {
		v, err := time.ParseDuration(getenv(d.key, d.fallback))
		if err != nil || v < 0 {
			return cfg, fmt.Errorf("%s must be a duration such as 30s or 7h, not negative", d.key)
		}
		*d.dst = v
	}
	if cfg.SweepEvery == 0 || cfg.DeactivateBefore == 0 {
		return cfg, fmt.Errorf("STA_SWEEP_EVERY and STA_DEACTIVATE_BEFORE must be positive")
	}
	if raw := os.Getenv("STA_OPERATORS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &cfg.Operators); err != nil {
			return cfg, fmt.Errorf("STA_OPERATORS must be a JSON list of {name, role, token}: %w", err)
		}
		seen := map[string]bool{}
		for _, op := range cfg.Operators {
			if op.Name == "" || op.Token == "" || (op.Role != sta.RoleProponent && op.Role != sta.RoleConfirmation) || seen[op.Name] {
				return cfg, fmt.Errorf("STA_OPERATORS: each operator needs a unique name, a token and the role %s or %s", sta.RoleProponent, sta.RoleConfirmation)
			}
			seen[op.Name] = true
		}
	}
	return cfg, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
