// Package config reads the wallet's configuration from the environment. The mocks' URLs live here and nowhere else:
// switching to the real Bacen endpoints means changing these values.
package config

import (
	"log/slog"
	"os"
	"strconv"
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
	// Refuses a gRPC call that does not say which customer it acts as (the x-customer-id metadata). Off by default, so
	// callers that send no customer keep working; phase 8 turns it on.
	RequireActor bool
	// The channel to the DICT and the SPI (phase 32): PKIMode "on" makes the clients present TLSCertFile and TLSKeyFile
	// (the wallet's CERTPIC), check the servers against TLSRootsFile and the active certificates the STA at STAURL
	// publishes for the Bacen, re-reading the Bacen's list every BacenRefresh. TLSServerName, when set, is the host the
	// servers' certificates must name; it defaults to the host of each URL.
	PKIMode       string
	TLSCertFile   string
	TLSKeyFile    string
	TLSRootsFile  string
	TLSServerName string
	STAURL        string
	BacenRefresh  time.Duration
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
	// Pix Saque and Pix Troco: the most cash, in cents, a payment may give by day and from 20:00 to 06:00 in Brasília
	// (the regulation's ceilings are R$ 500 and R$ 100).
	WithdrawalDayLimitCents   int64
	WithdrawalNightLimitCents int64
	// Pix Automático: how many times a charge is tried on its due date while the balance is short, and how far apart.
	AutomaticRetries    int
	AutomaticRetryEvery time.Duration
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
		RequireActor:     os.Getenv("WALLET_REQUIRE_ACTOR") == "true",
		PKIMode:          env("WALLET_PKI_MODE", "off"),
		TLSCertFile:      os.Getenv("WALLET_TLS_CERT"),
		TLSKeyFile:       os.Getenv("WALLET_TLS_KEY"),
		TLSRootsFile:     os.Getenv("WALLET_TLS_ROOTS"),
		TLSServerName:    os.Getenv("WALLET_TLS_SERVER_NAME"),
		STAURL:           env("WALLET_STA_URL", "http://localhost:8082"),
		BacenRefresh:     duration("WALLET_BACEN_REFRESH", time.Hour),

		ScheduleEvery:      duration("WALLET_SCHEDULE_EVERY", time.Minute),
		ScheduleRunAt:      env("WALLET_SCHEDULE_RUN_AT", "06:00"),
		ScheduleAllowToday: os.Getenv("WALLET_SCHEDULE_ALLOW_TODAY") == "true",

		PayerMunicipality: env("WALLET_PAYER_MUNICIPALITY", "3550308"),
		CobVAllowPastDue:  os.Getenv("WALLET_COBV_ALLOW_PAST_DUE") == "true",

		WithdrawalDayLimitCents:   int64(count("WALLET_WITHDRAWAL_DAY_LIMIT_CENTS", 50000)),
		WithdrawalNightLimitCents: int64(count("WALLET_WITHDRAWAL_NIGHT_LIMIT_CENTS", 10000)),

		AutomaticRetries:    count("WALLET_AUTOMATIC_RETRIES", 3),
		AutomaticRetryEvery: duration("WALLET_AUTOMATIC_RETRY_EVERY", 2*time.Hour),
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
	value, set := os.LookupEnv(key)
	if !set {
		return fallback
	}
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		slog.Warn("invalid duration, using default", "key", key, "default", fallback)
		return fallback
	}
	return d
}

// count falls back on an unset, unreadable or non-positive value.
func count(key string, fallback int) int {
	value, set := os.LookupEnv(key)
	if !set {
		return fallback
	}
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		slog.Warn("invalid count, using default", "key", key, "default", fallback)
		return fallback
	}
	return n
}
