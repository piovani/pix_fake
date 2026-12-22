// Package config reads the service configuration from environment variables.
package config

import (
	"os"
	"time"
)

type Config struct {
	OTLP        string // OTEL_EXPORTER_OTLP_ENDPOINT: where traces, metrics and logs go; empty sends nothing
	Addr        string // DICT_ADDR
	DatabaseURL string // DICT_DATABASE_URL
	Control     bool   // DICT_CONTROL: serve the control API under /mock (on unless set to "off")

	AdminAddr     string
	PKIMode       bool
	PKIRoot       string
	PKIInter      string
	PKIServerCert string
	PKIServerKey  string
	PKISignCert   string
	PKISignKey    string
	PKINextCert   string
	PKINextKey    string
	STAURL        string
	STAToken      string
	STAEnv        string
	PKIRefresh    time.Duration
	PKIMinRefresh time.Duration
	// deadlines of the claims; zero keeps the DICT defaults
	ClaimResolution time.Duration
	ClaimCompletion time.Duration
}

func Load() Config {
	cfg := Config{
		OTLP:            os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"),
		Addr:            getenv("DICT_ADDR", ":8080"),
		DatabaseURL:     getenv("DICT_DATABASE_URL", "postgres://dict:dict@localhost:5432/dict?sslmode=disable"),
		Control:         os.Getenv("DICT_CONTROL") != "off",
		AdminAddr:       os.Getenv("DICT_ADMIN_ADDR"),
		PKIMode:         os.Getenv("PKI_MODE") == "on",
		PKIRoot:         getenv("PKI_ROOT", ".pki/root.pem"),
		PKIInter:        getenv("PKI_INTERMEDIATE", ".pki/intermediate.pem"),
		PKIServerCert:   getenv("PKI_SERVER_CERT", ".pki/dict-server-chain.pem"),
		PKIServerKey:    getenv("PKI_SERVER_KEY", ".pki/keys/dict-server.key"),
		PKISignCert:     getenv("PKI_SIGN_CERT", ".pki/certs/bc-sign.pem"),
		PKISignKey:      getenv("PKI_SIGN_KEY", ".pki/keys/bc-sign.key"),
		PKINextCert:     getenv("PKI_SIGN_NEXT_CERT", ".pki/certs/bc-sign-next.pem"),
		PKINextKey:      getenv("PKI_SIGN_NEXT_KEY", ".pki/keys/bc-sign-next.key"),
		STAURL:          getenv("STA_URL", "http://localhost:8082"),
		STAToken:        getenv("STA_TOKEN", "dev-proponent"),
		STAEnv:          getenv("STA_ENV", "t"),
		PKIRefresh:      duration("PKI_REFRESH", time.Minute),
		PKIMinRefresh:   duration("PKI_MIN_REFRESH", 5*time.Second),
		ClaimResolution: duration("DICT_CLAIM_RESOLUTION_PERIOD", 0),
		ClaimCompletion: duration("DICT_CLAIM_COMPLETION_PERIOD", 0),
	}
	if cfg.PKIMode && cfg.AdminAddr == "" {
		cfg.AdminAddr = ":9080"
	}
	return cfg
}

func duration(key string, fallback time.Duration) time.Duration {
	d, err := time.ParseDuration(os.Getenv(key))
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
