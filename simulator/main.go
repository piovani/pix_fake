// Command simulator is a web page that drives every situation of the Pix environment (payments from the wallet or from a
// simulated bank, returns, QR codes, keys in the wallet and in the DICT, account status, faults) and links each action to its
// traces and logs in Grafana. It talks to the wallet over gRPC and to the mocks over their HTTP APIs, like any client.
package main

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	"pixfake/simulator/internal/telemetry"
)

//go:embed web
var web embed.FS

type config struct {
	Addr, Wallet, PixAPI, DICT, SPI, Grafana, WalletDir, OTLP string
	Notification                                              string
	OpenFinance                                               string
	// The operator certificate the wallet requires (phase 8), the roots that sign the wallet's server certificate and its host name.
	TLSCert, TLSKey, TLSRoots, TLSServerName string
	// With the mocks in PKI mode (phase 32): DICT and SPI are the admin ports, and a call to the DICT API goes to DICTAPI
	// with the certificates of PKIDir. STA and its operators are for the certificates page.
	// The wallet's operator API and the token of the operator the page acts as.
	Backoffice, BackofficeToken                                      string
	PKIDir, DICTAPI, DICTServerName, STA, STAProponent, STAConfirmer string
}

func load() config {
	return config{
		Addr: env("SIM_ADDR", ":8090"),

		Backoffice:      env("SIM_BACKOFFICE_URL", "http://127.0.0.1:9093"),
		BackofficeToken: env("SIM_BACKOFFICE_TOKEN", "dev-supervisor-token"),
		Wallet:          env("SIM_WALLET_ADDR", "localhost:9090"),
		PixAPI:          env("SIM_WALLET_PIX_URL", "http://localhost:9091"),
		DICT:            env("SIM_DICT_URL", "http://localhost:8080"),
		SPI:             env("SIM_SPI_URL", "http://localhost:8081"),
		Notification:    env("SIM_NOTIFICATION_URL", "http://localhost:8083"),
		OpenFinance:     env("SIM_OPENFINANCE_URL", "http://localhost:8084"),
		Grafana:         env("SIM_GRAFANA_URL", "http://localhost:3000"),
		WalletDir:       env("SIM_WALLET_DIR", "../wallet"),
		OTLP:            env("OTEL_EXPORTER_OTLP_ENDPOINT", "http://localhost:4318"),

		TLSCert:       os.Getenv("SIM_WALLET_TLS_CERT"),
		TLSKey:        os.Getenv("SIM_WALLET_TLS_KEY"),
		TLSRoots:      os.Getenv("SIM_WALLET_TLS_ROOTS"),
		TLSServerName: os.Getenv("SIM_WALLET_TLS_SERVER_NAME"),

		PKIDir:         os.Getenv("SIM_PKI_DIR"),
		DICTAPI:        env("SIM_DICT_API_URL", "https://localhost:8080"),
		DICTServerName: env("SIM_DICT_SERVER_NAME", "dict-h"),
		STA:            env("SIM_STA_URL", "http://localhost:8082"),
		STAProponent:   env("SIM_STA_PROPONENT_TOKEN", "dev-proponent"),
		STAConfirmer:   env("SIM_STA_CONFIRMER_TOKEN", "dev-confirmacao"),
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	cfg := load()
	log, shutdown, err := telemetry.Setup(context.Background(), "simulator", cfg.OTLP)
	if err != nil {
		slog.Error("telemetry", "err", err)
		os.Exit(1)
	}
	slog.SetDefault(log)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdown(ctx)
	}()

	tc, err := tlsConfig(cfg)
	if err != nil {
		slog.Error("wallet tls", "err", err)
		os.Exit(1)
	}
	creds := credentials.TransportCredentials(insecure.NewCredentials())
	if tc != nil {
		creds = credentials.NewTLS(tc)
	}
	conn, err := grpc.NewClient(cfg.Wallet, grpc.WithTransportCredentials(creds), grpc.WithDisableServiceConfig(),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()))
	if err != nil {
		slog.Error("wallet client", "err", err)
		os.Exit(1)
	}
	defer conn.Close()

	sim := newSim(cfg, conn, newHTTPClient(tc, cfg.PixAPI))
	static, _ := fs.Sub(web, "web")
	mux := http.NewServeMux()
	sim.routes(mux)
	mux.Handle("GET /", http.FileServerFS(static))

	srv := &http.Server{
		Addr: cfg.Addr,
		Handler: otelhttp.NewHandler(withTraceID(mux), "simulator",
			otelhttp.WithFilter(func(r *http.Request) bool { return isAction(r) }),
			otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string { return "sim " + r.Method + " " + r.URL.Path })),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	slog.Info("simulator listening", "url", "http://localhost"+cfg.Addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("serve", "err", err)
	}
}

// Only actions get a trace; the page polls a lot, and tracing every read would bury what the user did.
func isAction(r *http.Request) bool {
	return r.Method != http.MethodGet
}
