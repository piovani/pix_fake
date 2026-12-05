// Package config reads the wallet's configuration from the environment. The mocks' URLs live here and nowhere else:
// switching to the real Bacen endpoints means changing these values.
package config

import (
	"os"
	"time"
)

type Config struct {
	GRPCAddr    string // where the gRPC API listens
	DatabaseURL string // the wallet's own database
	DictBaseURL string
	SPIBaseURL  string
	ISPB        string // the wallet's ISPB as a Pix participant
	OTLP        string // where traces, metrics and logs go; OTEL_SDK_DISABLED=true turns them off
	// How the other participants of a funds recovery of the MED reach the wallet's fraud team.
	MEDContactEmail string
	MEDContactPhone string
	// The city written in the QR codes the wallet makes: up to 15 characters.
	QRCity string
	// How the locations of dynamic QR codes are read: https in the real world. The default is http, which the local
	// mocks serve.
	QRLocationScheme string
	// A PEM file (PKCS#1 or PKCS#8) with the RSA key that signs the locations' payloads. Empty makes a new key at each
	// start, which only works with a single instance.
	QRSigningKeyFile string
	// Where the API Pix (/api/v2) and the locations of the wallet's charges (/qr/v2) listen, and the host payers reach
	// them at: the BR Codes carry it.
	HTTPAddr   string
	PublicHost string
	// Pix Agendado: how often the worker looks for due payments, and from what time of day (HH:MM in Brasília) it
	// executes those of the day. AllowToday lets a payment be scheduled for today, only for tests: with RunAt 00:00
	// the worker executes it at its next look.
	ScheduleEvery      time.Duration
	ScheduleRunAt      string
	ScheduleAllowToday bool
	// Pix Cobrança (cobv): the IBGE code of the municipality the wallet tells a receiver its payers are in (codMun), and
	// whether a cobv may be made with a due date already gone, only for tests (the API Pix refuses it) to see the fines
	// and interest of a late payment.
	PayerMunicipality string
	CobVAllowPastDue  bool
}

// Load reads the environment, with the defaults of the local environment started by `make up`.
func Load() Config {
	return Config{
		GRPCAddr:    env("WALLET_GRPC_ADDR", ":9090"),
		DatabaseURL: env("WALLET_DATABASE_URL", "postgres://wallet:wallet@localhost:5434/wallet?sslmode=disable"),
		DictBaseURL: env("DICT_BASE_URL", "http://localhost:8080/api/v2"),
		SPIBaseURL:  env("SPI_BASE_URL", "http://localhost:8081/api/v1"),
		ISPB:        env("WALLET_ISPB", "99000001"),
		OTLP:        env("OTEL_EXPORTER_OTLP_ENDPOINT", "http://localhost:4318"),

		MEDContactEmail:  env("WALLET_MED_CONTACT_EMAIL", "med@wallet.example"),
		MEDContactPhone:  env("WALLET_MED_CONTACT_PHONE", "+5511900000000"),
		QRCity:           env("WALLET_QR_CITY", "SAO PAULO"),
		QRLocationScheme: env("WALLET_QR_LOCATION_SCHEME", "http"),
		QRSigningKeyFile: os.Getenv("WALLET_QR_SIGNING_KEY_FILE"),
		HTTPAddr:         env("WALLET_HTTP_ADDR", ":9091"),
		PublicHost:       env("WALLET_PUBLIC_HOST", "localhost:9091"),

		ScheduleEvery:      duration("WALLET_SCHEDULE_EVERY", time.Minute),
		ScheduleRunAt:      env("WALLET_SCHEDULE_RUN_AT", "06:00"),
		ScheduleAllowToday: os.Getenv("WALLET_SCHEDULE_ALLOW_TODAY") == "true",

		PayerMunicipality: env("WALLET_PAYER_MUNICIPALITY", "3550308"),
		CobVAllowPastDue:  os.Getenv("WALLET_COBV_ALLOW_PAST_DUE") == "true",
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// duration falls back on an unset, unreadable or non-positive value.
func duration(key string, fallback time.Duration) time.Duration {
	d, err := time.ParseDuration(os.Getenv(key))
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}
