// Package config reads the service configuration from environment variables.
package config

import (
	"os"
	"time"
)

type Config struct {
	OTLP        string        // OTEL_EXPORTER_OTLP_ENDPOINT: where traces, metrics and logs go; empty sends nothing
	Addr        string        // SPI_ADDR
	DatabaseURL string        // SPI_DATABASE_URL
	PollWait    time.Duration // SPI_POLL_WAIT: how long a read waits for a message before answering 204
	Timeout     time.Duration // SPI_TIMEOUT: how long a payment waits for the receiving participant
	Retention   time.Duration // SPI_RETENTION: how long read messages are kept before they are deleted
	Control     bool          // SPI_CONTROL: serve the control API under /mock (on unless set to "off")
	DICTURL     string        // SPI_DICT_URL: the DICT mock told of every settled payment (MED) and asked for charge keys; empty: neither
	QRAddr      string        // SPI_QR_ADDR: with PKI_MODE=on, where the QR code locations are served over HTTPS
	QRCert      string        // SPI_QR_CERT and SPI_QR_KEY: the CERTQRC of that site, followed by its issuers
	QRKey       string
	PublicURL   string // SPI_PUBLIC_URL: where payers reach the simulated banks' QR code locations

	AdminAddr     string
	PKIMode       bool
	PKIRoot       string
	PKIInter      string
	PKIServerCert string
	PKIServerKey  string
	STAURL        string
	STAToken      string
	STAEnv        string
	PKIRefresh    time.Duration
	PKIMinRefresh time.Duration
	PKISimDir     string
}

func Load() Config {
	cfg := Config{
		OTLP:        os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"),
		PollWait:    duration("SPI_POLL_WAIT", 5*time.Second),
		Timeout:     duration("SPI_TIMEOUT", 40*time.Second),
		Retention:   duration("SPI_RETENTION", 7*24*time.Hour),
		Control:     os.Getenv("SPI_CONTROL") != "off",
		DICTURL:     os.Getenv("SPI_DICT_URL"),
		Addr:        getenv("SPI_ADDR", ":8081"),
		QRAddr:      os.Getenv("SPI_QR_ADDR"),
		QRCert:      getenv("SPI_QR_CERT", ".pki/spi-qr-chain.pem"),
		QRKey:       getenv("SPI_QR_KEY", ".pki/keys/spi-qr.key"),
		PublicURL:   getenv("SPI_PUBLIC_URL", "http://localhost:8081"),
		DatabaseURL: getenv("SPI_DATABASE_URL", "postgres://spi:spi@localhost:5433/spi?sslmode=disable"),

		AdminAddr:     os.Getenv("SPI_ADMIN_ADDR"),
		PKIMode:       os.Getenv("PKI_MODE") == "on",
		PKIRoot:       getenv("PKI_ROOT", ".pki/root.pem"),
		PKIInter:      getenv("PKI_INTERMEDIATE", ".pki/intermediate.pem"),
		PKIServerCert: getenv("PKI_SERVER_CERT", ".pki/spi-server-chain.pem"),
		PKIServerKey:  getenv("PKI_SERVER_KEY", ".pki/keys/spi-server.key"),
		STAURL:        getenv("STA_URL", "http://localhost:8082"),
		STAToken:      getenv("STA_TOKEN", "dev-proponent"),
		STAEnv:        getenv("STA_ENV", "t"),
		PKIRefresh:    duration("PKI_REFRESH", time.Minute),
		PKIMinRefresh: duration("PKI_MIN_REFRESH", 5*time.Second),
		PKISimDir:     getenv("PKI_SIM_DIR", ".pki"),
	}
	if cfg.PKIMode && cfg.AdminAddr == "" {
		cfg.AdminAddr = ":9081"
	}
	return cfg
}

// duration reads a duration such as "40s" or "500ms"; a missing or invalid value gives the fallback.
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
