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

	"pixfake/mock/sta/internal/config"
	"pixfake/mock/sta/internal/control"
	"pixfake/mock/sta/internal/fault"
	"pixfake/mock/sta/internal/httpapi"
	"pixfake/mock/sta/internal/postgres"
	"pixfake/mock/sta/internal/seed"
	"pixfake/mock/sta/internal/sta"
	"pixfake/mock/sta/internal/telemetry"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "error", err)
		os.Exit(1)
	}
	log, shutdown, err := telemetry.Setup(context.Background(), "sta-mock", cfg.OTLP)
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

	cas, err := sta.LoadCAs(cfg.Root, cfg.Intermediate)
	if err != nil {
		return err
	}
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
	svc, err := sta.New(repo, sta.Config{
		Env: cfg.Env, ActivationDelay: cfg.ActivationDelay, DeactivateBefore: cfg.DeactivateBefore, NoticeLead: cfg.NoticeLead,
		CAs: cas, CRLPath: cfg.CRLPath, Operators: cfg.Operators,
	}, time.Now)
	if err != nil {
		return err
	}
	faults := &fault.Set{}
	api := httpapi.New(svc, log, pool.Ping).WithFaults(faults)
	if cfg.Control {
		reseed := func(ctx context.Context) error { _, err := seed.Apply(ctx, repo); return err }
		api.WithControl(control.New(repo, svc, reseed, faults).Handler())
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           telemetry.Handler(api.Handler(), "sta-mock"),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go sweepLoop(ctx, svc, cfg.SweepEvery, log)

	errCh := make(chan error, 1)
	go func() {
		log.Info("STA mock listening", "addr", cfg.Addr, "env", cfg.Env)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func sweepLoop(ctx context.Context, svc *sta.Service, every time.Duration, log *slog.Logger) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			res, err := svc.Sweep(ctx)
			if err != nil {
				log.Error("sweep", "error", err)
			}
			if res.Activated+res.Deactivated > 0 {
				log.Info("sweep", "activated", res.Activated, "deactivated", res.Deactivated)
			}
		}
	}
}
