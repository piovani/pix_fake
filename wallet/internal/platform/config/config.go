// Package config reads the wallet's configuration from the environment. The mocks' URLs live here and nowhere else:
// switching to the real Bacen endpoints means changing these values.
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/risk"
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
	PKIMode     string
	TLSCertFile string
	TLSKeyFile  string
	// PIACertFile and PIAKeyFile are the wallet's CERTPIA, which signs its SPI messages when PKIMode is on.
	PIACertFile   string
	PIAKeyFile    string
	TLSRootsFile  string
	TLSServerName string
	// DICTServerName and SPIServerName override TLSServerName for one of the two.
	DICTServerName string
	SPIServerName  string
	STAURL         string
	// Where a webhook may point.
	WebhookAllowHTTP    bool
	WebhookAllowPrivate bool
	// With PKIMode on (phase 32.10): STAEnv picks the list of QR code sites, read again every SitesRefresh; QRHosts
	// ("name=address,...") says where a host name that only exists in development is; QRCertFile and QRKeyFile are the
	// CERTQRC of the wallet's own site, and QRSignCertFile (with its chain) and QRSignKeyFile sign the payloads.
	STAEnv         string
	SitesRefresh   time.Duration
	QRHosts        string
	QRCertFile     string
	QRKeyFile      string
	QRSignCertFile string
	QRSignKeyFile  string
	BacenRefresh   time.Duration
	// The wallet's own servers (gRPC and API Pix) over mTLS (phase 8): ServerMTLS "on" serves them with the server
	// certificate ServerCertFile/ServerKeyFile (a qrc certificate, with the intermediate behind it), requires a
	// client certificate (a CERTCLI) from the root in TLSRootsFile, and takes the actor from it; "off" keeps the header
	// identity (RequireActor). PKIEnv is the environment letter a client certificate must carry, "t" or "p".
	ServerMTLS     string
	ServerCertFile string
	ServerKeyFile  string
	PKIEnv         string
	// With ServerMTLS on, the API Pix (/api/) listens on HTTPAddr over TLS and the public locations of the QR codes (/qr/),
	// which payers read with no certificate, listen on QRAddr in plain HTTP (until they get a CERTQRC, phase 32.10);
	// PublicHost is then the host of QRAddr. Empty with ServerMTLS off: one listener serves both.
	QRAddr string
	// Pix Agendado: how often the worker looks for due payments, and from what time of day (HH:MM in Brasília) it
	// executes those of the day. AllowToday lets a payment be scheduled for today, only for tests: with RunAt 00:00
	// the worker executes it at its next look.
	MaxContacts        int                // per account
	Limits             ledger.LimitPolicy // what an account that chose nothing may send
	Risk               risk.Policy
	ClockControl       bool   // development only: the clock can be moved
	ClockOffset        string // where it starts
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
	// The operators' HTTP API, served only with operators: a JSON list of {"name","role","token"}.
	BackofficeAddr      string
	BackofficeOperators string
	// Where the users' notifications are sent; empty sends none (phase 17).
	NotificationURL string
	// The account holder the wallet initiates payments at (Open Finance, phase 16), empty to turn it off: the base of its
	// Payments API, the initiator's token and its CNPJ.
	OpenFinanceURL, OpenFinanceToken, OpenFinanceCNPJ string
}

// Load reads the environment, with the defaults of the local environment started by `make up`.
func Load() Config {
	return Config{
		GRPCAddr: env("WALLET_GRPC_ADDR", ":9090"),
		// plain HTTP with bearer tokens: on the loopback unless told otherwise
		BackofficeAddr:      env("WALLET_BACKOFFICE_ADDR", "127.0.0.1:9093"),
		BackofficeOperators: os.Getenv("WALLET_BACKOFFICE_OPERATORS"),
		NotificationURL:     os.Getenv("WALLET_NOTIFICATION_URL"),
		OpenFinanceURL:      os.Getenv("WALLET_OPENFINANCE_URL"),
		OpenFinanceToken:    env("WALLET_OPENFINANCE_TOKEN", "dev-initiator"),
		OpenFinanceCNPJ:     env("WALLET_OPENFINANCE_CNPJ", "99000001000191"),
		DatabaseURL:         env("WALLET_DATABASE_URL", "postgres://wallet:wallet@localhost:5434/wallet?sslmode=disable"),
		DictBaseURL:         env("DICT_BASE_URL", "http://localhost:8080/api/v2"),
		SPIBaseURL:          env("SPI_BASE_URL", "http://localhost:8081/api/v1"),
		ISPB:                env("WALLET_ISPB", "99000001"),
		OTLP:                env("OTEL_EXPORTER_OTLP_ENDPOINT", "http://localhost:4318"),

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
		PIACertFile:      os.Getenv("WALLET_PIA_CERT"),
		PIAKeyFile:       os.Getenv("WALLET_PIA_KEY"),
		TLSRootsFile:     os.Getenv("WALLET_TLS_ROOTS"),
		TLSServerName:    os.Getenv("WALLET_TLS_SERVER_NAME"),
		DICTServerName:   env("WALLET_DICT_SERVER_NAME", os.Getenv("WALLET_TLS_SERVER_NAME")),
		SPIServerName:    env("WALLET_SPI_SERVER_NAME", os.Getenv("WALLET_TLS_SERVER_NAME")),
		STAURL:           env("WALLET_STA_URL", "http://localhost:8082"),
		STAEnv:           env("WALLET_STA_ENV", "t"),
		SitesRefresh:     duration("WALLET_SITES_REFRESH", 24*time.Hour),
		QRHosts:          os.Getenv("WALLET_QR_HOSTS"),
		QRCertFile:       os.Getenv("WALLET_QR_CERT"),
		QRKeyFile:        os.Getenv("WALLET_QR_KEY"),
		QRSignCertFile:   os.Getenv("WALLET_QR_SIGN_CERT"),
		QRSignKeyFile:    os.Getenv("WALLET_QR_SIGN_KEY"),
		BacenRefresh:     duration("WALLET_BACEN_REFRESH", time.Hour),
		ServerMTLS:       env("WALLET_SERVER_MTLS", "off"),
		ServerCertFile:   os.Getenv("WALLET_SERVER_CERT"),
		ServerKeyFile:    os.Getenv("WALLET_SERVER_KEY"),
		PKIEnv:           env("WALLET_PKI_ENV", "t"),
		QRAddr:           os.Getenv("WALLET_QR_ADDR"),

		ScheduleEvery:       duration("WALLET_SCHEDULE_EVERY", time.Minute),
		ScheduleRunAt:       env("WALLET_SCHEDULE_RUN_AT", "06:00"),
		ScheduleAllowToday:  os.Getenv("WALLET_SCHEDULE_ALLOW_TODAY") == "true",
		WebhookAllowHTTP:    os.Getenv("WALLET_WEBHOOK_ALLOW_HTTP") == "true",
		WebhookAllowPrivate: os.Getenv("WALLET_WEBHOOK_ALLOW_PRIVATE") == "true",

		PayerMunicipality: env("WALLET_PAYER_MUNICIPALITY", "3550308"),
		CobVAllowPastDue:  os.Getenv("WALLET_COBV_ALLOW_PAST_DUE") == "true",

		MaxContacts:  count("WALLET_MAX_CONTACTS", 200),
		ClockControl: os.Getenv("WALLET_CLOCK_CONTROL") == "true",
		ClockOffset:  os.Getenv("WALLET_CLOCK_OFFSET"),
		Risk: risk.Policy{
			FraudMarkers: count("WALLET_RISK_FRAUD_MARKERS", 1), Reporters: count("WALLET_RISK_REPORTERS", 3),
			NewKeyAge:        duration("WALLET_RISK_NEW_KEY_AGE", 7*24*time.Hour),
			AmountFactor:     count("WALLET_RISK_AMOUNT_FACTOR", 5),
			AmountFloorCents: int64(count("WALLET_RISK_AMOUNT_FLOOR_CENTS", 100_000)), AmountHistory: 5,
		},
		Limits: ledger.LimitPolicy{
			VelocityMax: count("WALLET_VELOCITY_MAX", 30), VelocityWindow: duration("WALLET_VELOCITY_WINDOW", 10*time.Minute),
			Default: ledger.Limits{
				PerTransaction: int64(count("WALLET_LIMIT_PER_TRANSACTION_CENTS", 10_000_000)),
				Daily:          int64(count("WALLET_LIMIT_DAILY_CENTS", 10_000_000)),
				Night:          int64(count("WALLET_LIMIT_NIGHT_CENTS", 100_000)),
			},
			NightStart:    count("WALLET_LIMIT_NIGHT_START", 20),
			NightEnd:      count("WALLET_LIMIT_NIGHT_END", 6),
			IncreaseDelay: duration("WALLET_LIMIT_INCREASE_DELAY", 24*time.Hour),
		},
		WithdrawalDayLimitCents:   int64(count("WALLET_WITHDRAWAL_DAY_LIMIT_CENTS", 50000)),
		WithdrawalNightLimitCents: int64(count("WALLET_WITHDRAWAL_NIGHT_LIMIT_CENTS", 10000)),

		AutomaticRetries:    count("WALLET_AUTOMATIC_RETRIES", 3),
		AutomaticRetryEvery: duration("WALLET_AUTOMATIC_RETRY_EVERY", 2*time.Hour),
	}
}

// CheckServerMTLS says what is wrong with the settings of the server identity, naming the variable.
func (c Config) CheckServerMTLS() error {
	switch c.ServerMTLS {
	case "off":
		return nil
	case "on":
	default:
		return fmt.Errorf("WALLET_SERVER_MTLS is on or off, not %q", c.ServerMTLS)
	}
	for name, value := range map[string]string{"WALLET_SERVER_CERT": c.ServerCertFile, "WALLET_SERVER_KEY": c.ServerKeyFile, "WALLET_TLS_ROOTS": c.TLSRootsFile, "WALLET_QR_ADDR": c.QRAddr} {
		if value == "" {
			return fmt.Errorf("%s is required with WALLET_SERVER_MTLS=on", name)
		}
	}
	if c.PKIEnv != "t" && c.PKIEnv != "p" {
		return fmt.Errorf("WALLET_PKI_ENV is t or p, not %q", c.PKIEnv)
	}
	return nil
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

// count falls back on an unset, unreadable or non-positive value.
func count(key string, fallback int) int {
	n, err := strconv.Atoi(os.Getenv(key))
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}
