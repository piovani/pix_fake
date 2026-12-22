// Command dict runs the DICT mock (the Bacen Pix key directory).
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

	"pixfake/mock/dict/internal/config"
	"pixfake/mock/dict/internal/control"
	"pixfake/mock/dict/internal/dict"
	"pixfake/mock/dict/internal/fault"
	"pixfake/mock/dict/internal/httpapi"
	"pixfake/mock/dict/internal/pki"
	"pixfake/mock/dict/internal/postgres"
	"pixfake/mock/dict/internal/seed"
	"pixfake/mock/dict/internal/telemetry"
)

func main() {
	cfg := config.Load()
	log, shutdown, err := telemetry.Setup(context.Background(), "dict-mock", cfg.OTLP)
	if err != nil {
		slog.Error("telemetry", "error", err)
		os.Exit(1)
	}
	err = run(cfg, log)
	flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = shutdown(flushCtx)
	if err != nil {
		log.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run(cfg config.Config, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return err
	}
	if err := postgres.Migrate(ctx, pool); err != nil {
		return err
	}

	repo := postgres.NewRepository(pool)
	claims := dict.NewClaimService(repo).WithPeriods(cfg.ClaimResolution, cfg.ClaimCompletion)
	svc := dict.NewService(repo).WithClaims(claims)
	faults := &fault.Set{}
	api := httpapi.New(svc, log, pool.Ping).WithFaults(faults).WithClaims(claims)
	signingFaults := &pki.Faults{}
	rotation := &pki.Rotation{STAURL: cfg.STAURL, NextCert: cfg.PKINextCert}
	if cfg.Control {
		reseed := func(ctx context.Context) error { _, err := svc.Seed(ctx, seed.Entries()); return err }
		ctl := control.New(repo, reseed, faults).WithTransactions(svc).Handler()
		if cfg.PKIMode {
			mux := http.NewServeMux()
			mux.Handle("/mock/signing", rotation)
			mux.Handle("/mock/signing-faults", signingFaults)
			mux.Handle("/mock/", ctl)
			ctl = mux
		}
		api.WithControl(ctl)
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           telemetry.Handler(api.Handler(), "dict-mock"),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	servers := []*http.Server{srv}
	errCh := make(chan error, 2)
	if cfg.PKIMode {
		guard, err := pki.New(pki.Config{Root: cfg.PKIRoot, Intermediate: cfg.PKIInter, ServerCert: cfg.PKIServerCert,
			ServerKey: cfg.PKIServerKey, STAURL: cfg.STAURL, STAToken: cfg.STAToken, Env: cfg.STAEnv,
			SignCert: cfg.PKISignCert, SignKey: cfg.PKISignKey,
			NextSignCert: cfg.PKINextCert, NextSignKey: cfg.PKINextKey, Rotation: rotation, Faults: signingFaults,
			Refresh: cfg.PKIRefresh, MinRefresh: cfg.PKIMinRefresh})
		if err != nil {
			return err
		}
		api.WithAuth(guard).WithSignatures(guard)
		srv.Handler = telemetry.Handler(api.APIHandler(), "dict-mock")
		srv.TLSConfig = guard.TLSConfig()
		go func() {
			log.Info("DICT mock listening with mTLS", "addr", cfg.Addr, "env", cfg.STAEnv)
			errCh <- srv.ListenAndServeTLS("", "")
		}()
	} else {
		go func() {
			log.Info("DICT mock listening", "addr", cfg.Addr)
			errCh <- srv.ListenAndServe()
		}()
	}
	if cfg.AdminAddr != "" {
		admin := &http.Server{
			Addr:              cfg.AdminAddr,
			Handler:           telemetry.Handler(api.AdminHandler(), "dict-mock"),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
		servers = append(servers, admin)
		go func() {
			log.Info("DICT mock admin listening", "addr", cfg.AdminAddr)
			errCh <- admin.ListenAndServe()
		}()
	}

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var errs []error
	for _, s := range servers {
		if err := s.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
