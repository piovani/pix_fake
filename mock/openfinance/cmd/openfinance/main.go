// Command openfinance runs the mock of an account holder institution of Open Finance.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/mock/openfinance/internal/httpapi"
	"pixfake/mock/openfinance/internal/memstore"
	"pixfake/mock/openfinance/internal/openfinance"
	"pixfake/mock/openfinance/internal/postgres"
)

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var store openfinance.Store = memstore.New()
	if url := env("OPENFINANCE_DATABASE_URL", "postgres://openfinance:openfinance@localhost:5437/openfinance?sslmode=disable"); url != "memory" {
		pool, err := pgxpool.New(ctx, url)
		if err != nil {
			return err
		}
		defer pool.Close()
		if store, err = postgres.New(ctx, pool); err != nil {
			return err
		}
	}
	ispb := env("OPENFINANCE_ISPB", "99000002")
	handler := httpapi.New(store, httpapi.Config{
		Token:     env("OPENFINANCE_TOKEN", "dev-initiator"),
		PublicURL: env("OPENFINANCE_PUBLIC_URL", "https://api.banco.com.br"+httpapi.Base),
		Control:   env("OPENFINANCE_CONTROL", "on") == "on",
		Debtor:    openfinance.Account{ISPB: ispb, Issuer: "0001", Number: "90000001", AccountType: "CACC"},
	})
	srv := &http.Server{Addr: env("OPENFINANCE_ADDR", ":8084"), ReadHeaderTimeout: 5 * time.Second, Handler: handler}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()
	slog.Info("listening", "addr", srv.Addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
